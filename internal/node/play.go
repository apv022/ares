package node

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/apv022/ares/internal/media"
	"github.com/apv022/ares/internal/record"
	"github.com/apv022/ares/internal/store"
	"github.com/apv022/sol/sdk/go/sol"
)

// Playback: my own media comes from my blob store. Anyone else's comes from the verified cache
// when present; otherwise the bytes are streamed from the artist's endpoints or mirrors (Range
// passed through, so seeking starts at once) while a background download checks the whole file
// against the hash in the signed record. A file that fails the check is dropped, remembered as
// bad, and refused from then on, so substituted media cannot keep playing.

// locate finds a track in the newest catalog I know for an artist.
func (n *Node) locate(artist, track string) (*record.Verified, *record.Track, error) {
	v := n.known(artist)
	if v == nil {
		return nil, nil, sol.Errorf("not_found", "unknown artist")
	}
	if v.Catalog == nil {
		return v, nil, sol.Errorf("gone", "the artist withdrew this catalog")
	}
	for i := range v.Catalog.Tracks {
		if v.Catalog.Tracks[i].ID == track {
			return v, &v.Catalog.Tracks[i], nil
		}
	}
	return v, nil, sol.Errorf("not_found", "no such track in the artist's current catalog")
}

// sourcesFor lists base URLs that serve media by hash for a catalog: its endpoints, then mirrors.
func sourcesFor(c *record.Catalog) []string {
	return append(append([]string(nil), c.Endpoints...), c.Mirrors...)
}

func (n *Node) isBad(hash string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	_, bad := n.bad[hash]
	return bad
}

func (n *Node) markBad(hash string) {
	n.mu.Lock()
	n.bad[hash] = n.now()
	n.mu.Unlock()
	_ = n.cache.Delete(hash)
}

// ServePlay writes a track's audio to w, honouring Range.
func (n *Node) ServePlay(w http.ResponseWriter, r *http.Request, artist, track string) {
	v, t, err := n.locate(artist, track)
	if err != nil {
		writeErr(w, err)
		return
	}
	n.serveMedia(w, r, v, t.Media)
	// Keep after serving, so the copy comes from the download the player just verified (or is
	// still running) instead of a second transfer.
	// A gapless preload (?preload=1) only warms the next track; it isn't a play.
	if r.Method == http.MethodGet && r.URL.Query().Get("preload") == "" && artist != n.ArtistID() && n.keptPath(t.Media.Hash) == "" {
		n.maybeKeep(artist, track)
	}
}

// ServeArt writes artwork the artist's catalog names (cover or a track's), verified first.
func (n *Node) ServeArt(w http.ResponseWriter, r *http.Request, artist, hash string) {
	if artist == n.ArtistID() {
		if m := n.localArt(hash); m != nil {
			n.serveLocalArt(w, r, m)
			return
		}
	}
	v := n.known(artist)
	if v == nil || v.Catalog == nil {
		writeErr(w, sol.Errorf("not_found", "unknown artist"))
		return
	}
	var m *record.Media
	if a := v.Catalog.Artwork; a != nil && a.Hash == hash {
		m = a
	}
	for _, t := range v.Catalog.Tracks {
		if t.Artwork != nil && t.Artwork.Hash == hash {
			m = t.Artwork
		}
	}
	if m == nil {
		writeErr(w, sol.Errorf("not_found", "not artwork in this catalog"))
		return
	}
	if v.Artist != n.ArtistID() && !n.cache.Has(r.Context(), hash) {
		// Artwork is small: download and verify it whole before serving any of it.
		if err := n.fetchVerified(r.Context(), v.Catalog, *m); err != nil {
			writeErr(w, err)
			return
		}
	}
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	n.serveMedia(w, r, v, *m)
}

func (n *Node) serveMedia(w http.ResponseWriter, r *http.Request, v *record.Verified, m record.Media) {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "private, max-age=3600")
	if v.Artist == n.ArtistID() {
		f, size, err := n.blobs.Open(r.Context(), m.Hash)
		if err != nil {
			writeErr(w, sol.Errorf("not_found", "media missing"))
			return
		}
		defer f.Close()
		serveSeeker(w, r, m.Type, size, f)
		return
	}
	if n.isBad(m.Hash) {
		writeErr(w, sol.Errorf("bad_media", "the artist's server sent audio that does not match the signed catalog"))
		return
	}
	if f, size, err := n.cache.Open(r.Context(), m.Hash); err == nil {
		if size == m.Size {
			defer f.Close()
			now := time.Now()
			_ = os.Chtimes(n.cachePath(m.Hash), now, now)
			serveSeeker(w, r, m.Type, size, f)
			return
		}
		_ = f.Close()
	}
	// A copy kept in the library folder plays without the artist's server.
	if f, ok := n.openKept(m); ok {
		defer f.Close()
		serveSeeker(w, r, m.Type, m.Size, f)
		return
	}
	// A metadata-only probe should never start a whole-track download.
	if r.Method == http.MethodHead {
		if err := n.proxy(w, r, v.Catalog, m); err != nil {
			writeErr(w, err)
		}
		return
	}
	// Verify small cold tracks before playback, using one upstream transfer including
	// subsequent seeks. For large tracks retain range-first playback so startup
	// doesn't depend on downloading the whole track.
	n.startFetch(v.Catalog, m)
	if r.Header.Get("X-Ares-Verified") == "1" || m.Size <= 2<<20 {
		n.WaitFetch(r.Context(), m.Hash)
		if n.isBad(m.Hash) {
			writeErr(w, sol.Errorf("bad_media", "the artist's server sent audio that does not match the signed catalog"))
			return
		}
		f, size, err := n.cache.Open(r.Context(), m.Hash)
		if err != nil || size != m.Size {
			if f != nil {
				_ = f.Close()
			}
			writeErr(w, sol.Errorf("origin_offline", "could not download a verified copy from the artist's server"))
			return
		}
		defer f.Close()
		serveSeeker(w, r, m.Type, size, f)
		return
	}
	if err := n.proxy(w, r, v.Catalog, m); err != nil {
		writeErr(w, err)
	}
}

func serveSeeker(w http.ResponseWriter, r *http.Request, typ string, size int64, f io.ReadSeeker) {
	w.Header().Set("Content-Type", typ)
	w.Header().Set("Accept-Ranges", "bytes")
	http.ServeContent(w, r, "", time.Time{}, f)
}

func (n *Node) cachePath(hash string) string {
	hx := record.HashHex(hash)
	return filepath.Join(n.cache.Dir, hx[:2], hx)
}

// proxy streams media from the first source that answers, passing the Range through. It checks
// the reply against the record (status, type, sizes) before sending a byte.
func (n *Node) proxy(w http.ResponseWriter, r *http.Request, c *record.Catalog, m record.Media) error {
	pol, cl := n.currentPolicy()
	var lastErr error
	for _, base := range sourcesFor(c) {
		if err := pol.Check(base); err != nil {
			lastErr = err
			continue
		}
		req, err := http.NewRequestWithContext(r.Context(), r.Method, base+"/ares/v1/media/"+record.HashHex(m.Hash), nil)
		if err != nil {
			continue
		}
		if rg := r.Header.Get("Range"); rg != "" && len(rg) < 100 {
			req.Header.Set("Range", rg)
		}
		resp, err := cl.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		ok := false
		switch resp.StatusCode {
		case http.StatusOK:
			ok = resp.ContentLength == m.Size || (r.Method == http.MethodHead && resp.ContentLength <= 0)
		case http.StatusPartialContent:
			ok = validPartialMedia(resp.Header.Get("Content-Range"), resp.ContentLength, m.Size)
		case http.StatusRequestedRangeNotSatisfiable:
			ok = req.Header.Get("Range") != "" && resp.Header.Get("Content-Range") == fmt.Sprintf("bytes */%d", m.Size)
		}
		if !ok {
			resp.Body.Close()
			lastErr = fmt.Errorf("%s answered %d with the wrong size", base, resp.StatusCode)
			continue
		}
		h := w.Header()
		h.Set("Content-Type", m.Type)
		h.Set("Accept-Ranges", "bytes")
		for _, k := range []string{"Content-Length", "Content-Range"} {
			if v := resp.Header.Get(k); v != "" {
				h.Set(k, v)
			}
		}
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, io.LimitReader(resp.Body, m.Size))
		resp.Body.Close()
		return nil
	}
	if lastErr == nil {
		lastErr = errors.New("no endpoint")
	}
	return sol.Errorf("origin_offline", "the artist's server is offline and this track is not saved on this device ("+errText(lastErr)+")")
}

func contentRangeTotal(cr string) int64 {
	i := strings.LastIndexByte(cr, '/')
	if i < 0 {
		return -1
	}
	v, err := strconv.ParseInt(cr[i+1:], 10, 64)
	if err != nil {
		return -1
	}
	return v
}

// validPartialMedia verifies the range envelope before any upstream bytes are
// forwarded. A signed whole-file hash still cannot authenticate a cold range.
func validPartialMedia(cr string, length, total int64) bool {
	interval, ok := strings.CutPrefix(cr, "bytes ")
	if !ok || total <= 0 || contentRangeTotal(cr) != total {
		return false
	}
	interval, suffix, ok := strings.Cut(interval, "/")
	if !ok || strings.Contains(suffix, "/") {
		return false
	}
	first, last, ok := strings.Cut(interval, "-")
	if !ok {
		return false
	}
	start, a := strconv.ParseUint(first, 10, 63)
	end, b := strconv.ParseUint(last, 10, 63)
	return a == nil && b == nil && start <= end && end < uint64(total) &&
		(length == -1 || length == int64(end-start+1))
}

// startFetch downloads and verifies media in the background, once per hash at a time.
func (n *Node) startFetch(c *record.Catalog, m record.Media) {
	n.mu.Lock()
	if _, busy := n.fetching[m.Hash]; busy {
		n.mu.Unlock()
		return
	}
	done := make(chan struct{})
	n.fetching[m.Hash] = done
	n.mu.Unlock()
	go func() {
		defer func() {
			n.mu.Lock()
			delete(n.fetching, m.Hash)
			n.mu.Unlock()
			close(done)
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		if err := n.fetchVerified(ctx, c, m); err != nil {
			n.logf("ares: background download of %s: %v", m.Hash[:19], err)
		}
	}()
}

// WaitFetch waits for a background download of hash (tests and the CLI's prefetch).
func (n *Node) WaitFetch(ctx context.Context, hash string) {
	n.mu.Lock()
	ch := n.fetching[hash]
	n.mu.Unlock()
	if ch == nil {
		return
	}
	select {
	case <-ch:
	case <-ctx.Done():
	}
}

// fetchVerified downloads m whole from the catalog's sources, checks size, hash and (for
// artwork) image type, and stores it in the cache. Sources that send other bytes are skipped;
// if one did, the hash is marked bad only when no source has the right bytes.
func (n *Node) fetchVerified(ctx context.Context, c *record.Catalog, m record.Media) error {
	if n.cacheHasMedia(m) {
		return nil
	}
	pol, cl := n.currentPolicy()
	var lastErr error
	mismatch := false
	for _, base := range sourcesFor(c) {
		if err := pol.Check(base); err != nil {
			lastErr = err
			continue
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/ares/v1/media/"+record.HashHex(m.Hash), nil)
		if err != nil {
			continue
		}
		resp, err := cl.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			lastErr = fmt.Errorf("%s: HTTP %d", base, resp.StatusCode)
			continue
		}
		hasher := sha256.New()
		var head bytes.Buffer
		body := io.TeeReader(io.LimitReader(resp.Body, m.Size+1), io.MultiWriter(hasher, &limitedBuf{&head, 64}))
		tmp := store.Disk{Dir: filepath.Join(n.dir, "cache", "incoming")}
		hash, size, err := tmp.Put(ctx, body, "", m.Size)
		resp.Body.Close()
		if err != nil || size != m.Size || hash != m.Hash || record.HashBytes(hasher.Sum(nil)) != m.Hash {
			if hash != "" {
				_ = tmp.Delete(hash)
			}
			if err == nil {
				mismatch = true
				lastErr = fmt.Errorf("%s sent bytes that do not match the signed hash", base)
			} else {
				lastErr = err
			}
			continue
		}
		if record.ImageTypes[m.Type] {
			if f, _, err := tmp.Open(ctx, hash); err == nil {
				typ, ierr := media.SniffImage(f)
				f.Close()
				if ierr != nil || typ != m.Type {
					_ = tmp.Delete(hash)
					mismatch = true
					lastErr = errors.New("artwork is not the image type the catalog names")
					continue
				}
			}
		} else if typ, err := media.SniffAudio(head.Bytes()); err != nil || typ != m.Type {
			_ = tmp.Delete(hash)
			mismatch = true
			lastErr = errors.New("audio is not the type the catalog names")
			continue
		}
		if err := n.moveIntoCache(tmp, hash); err != nil {
			return err
		}
		n.trimCache()
		return nil
	}
	if mismatch {
		n.markBad(m.Hash)
		return sol.Errorf("bad_media", lastErr.Error())
	}
	if lastErr == nil {
		lastErr = errors.New("no endpoint")
	}
	return sol.Errorf("origin_offline", "the artist's server is offline ("+errText(lastErr)+")")
}

type limitedBuf struct {
	b   *bytes.Buffer
	max int
}

func (l *limitedBuf) Write(p []byte) (int, error) {
	if room := l.max - l.b.Len(); room > 0 {
		if len(p) < room {
			room = len(p)
		}
		l.b.Write(p[:room])
	}
	return len(p), nil
}

func (n *Node) moveIntoCache(tmp store.Disk, hash string) error {
	hx := record.HashHex(hash)
	src := filepath.Join(tmp.Dir, hx[:2], hx)
	dst := n.cachePath(hash)
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	return os.Rename(src, dst)
}

// trimCache removes least recently played media until the cache fits CacheMB.
func (n *Node) trimCache() {
	limit := int64(n.Config().CacheMB) << 20
	type file struct {
		path string
		size int64
		t    time.Time
	}
	var files []file
	var total int64
	_ = filepath.Walk(n.cache.Dir, func(p string, info os.FileInfo, err error) error {
		if err == nil && info.Mode().IsRegular() {
			files = append(files, file{p, info.Size(), info.ModTime()})
			total += info.Size()
		}
		return nil
	})
	if total <= limit {
		return
	}
	sort.Slice(files, func(i, j int) bool { return files[i].t.Before(files[j].t) })
	for _, f := range files {
		if total <= limit {
			break
		}
		if os.Remove(f.path) == nil {
			total -= f.size
		}
	}
}

// cacheHasMedia checks the cache entry we previously admitted after full validation.
func (n *Node) cacheHasMedia(m record.Media) bool {
	info, err := os.Lstat(n.cachePath(m.Hash))
	return err == nil && info.Mode().IsRegular() && info.Size() == m.Size
}

// SaveOffline downloads and verifies tracks for playback on this host.
// Offline copies use the existing bounded cache and may be evicted.
func (n *Node) SaveOffline(ctx context.Context, artist, track string) (map[string]string, error) {
	v := n.known(artist)
	if v == nil || v.Catalog == nil {
		return nil, sol.Errorf("not_found", "unknown artist")
	}
	out := map[string]string{}
	for _, t := range v.Catalog.Tracks {
		if track != "" && t.ID != track {
			continue
		}
		if artist == n.ArtistID() {
			out[t.ID] = "This is your source track; no additional cache copy was made."
		} else if t.Media.Size > int64(n.Config().CacheMB)<<20 {
			out[t.ID] = "Track exceeds this host's cache limit."
		} else if err := n.fetchVerified(ctx, v.Catalog, t.Media); err != nil {
			out[t.ID] = err.Error()
		} else if n.isBad(t.Media.Hash) || !n.cacheHasMedia(t.Media) {
			out[t.ID] = "No verified copy remains in this host's cache."
		} else {
			out[t.ID] = "ok"
			if track != "" {
				// An explicit download also lands in the library folder.
				if _, err := n.Keep(ctx, artist, t.ID, true); err != nil && !errors.Is(err, errSkipped) {
					n.logf("ares: keep %s: %v", t.ID, err)
				}
			}
		}
	}
	return out, nil
}
