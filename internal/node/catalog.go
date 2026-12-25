package node

import (
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/apv022/ares/internal/store"
)

// The Anchor's music catalog (APV, Dec 25: "Build the catalog"): whole discographies, with
// years and kinds, for about 212,000 artists (everyone in the phone's search index, and
// everyone with five or more albums, EPs or singles), from MusicBrainz's core data (CC0).
// GitHub builds it twice a month (.github/workflows/anchor-catalog.yml, cmd/aresdisco) and
// attaches it to the "music-index" release; only the Anchor downloads it (about 110 MB,
// about 200 MB unpacked), never a phone. Artist pages open from it with no network, and
// search finds its artists.
//
// It stays on disk: the file is one artist per line, and memory holds only where each
// artist's line starts and the first letters of each word of the names (a few tens of MB).
//
//	artist-mbid TAB name TAB rg-mbid|kind|year|title TAB ...   (kind A, E or S; newest first)

const (
	catalogAsset    = "ares-anchor-catalog.tsv.gz"
	catalogSums     = "ares-anchor-catalog.sha256"
	catalogMaxBytes = 400 << 20
	catalogEvery    = 14 * 24 * time.Hour
)

// catalogOnAnyHost lets tests use the catalog without being the Anchor.
var catalogOnAnyHost bool

type catalogState struct {
	mu      sync.Mutex
	loaded  bool
	path    string
	offsets map[string]int64 // artist id -> offset of its line
	names   []catalogName
	prefix  map[string][]int32 // first letters of a name's words -> names
	updated time.Time
	size    int64
}

type catalogName struct {
	id, name string
	count    int
}

func (n *Node) catalogPath() string { return n.path("anchor-catalog.tsv") }

// isAnchor reports whether this device is the person's Anchor.
func (n *Node) isAnchor(ctx context.Context) bool {
	if catalogOnAnyHost {
		return true
	}
	if n.sol == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	me, err := n.sol.WhoAmI(ctx)
	return err == nil && me.Device.Anchor
}

// FetchCatalog downloads the catalog when this device is the Anchor and has none, or its
// copy is two weeks old and the release has another. A failed or mismatched download
// changes nothing.
func (n *Node) FetchCatalog(ctx context.Context) (bool, error) {
	if !n.isAnchor(ctx) {
		return false, nil
	}
	path := n.catalogPath()
	if info, err := os.Stat(path); err == nil && time.Since(info.ModTime()) < catalogEvery {
		n.loadCatalog()
		return false, nil
	}
	local := strings.HasPrefix(seedReleaseBase, "http://127.0.0.1")
	c := n.seedClient(local)
	sums, err := n.seedGet(ctx, c, catalogSums, 4<<10)
	if err != nil {
		return false, err
	}
	want := ""
	if f := strings.Fields(string(sums)); len(f) == 2 && strings.TrimPrefix(f[1], "*") == catalogAsset {
		want = f[0]
	}
	if want == "" {
		return false, errors.New("this release has no catalog")
	}
	if old, err := os.ReadFile(path + ".sha256"); err == nil && strings.TrimSpace(string(old)) == want {
		now := time.Now()
		_ = os.Chtimes(path, now, now) // the same catalog: look again in two weeks
		n.loadCatalog()
		return false, nil
	}
	began := time.Now()
	tmp, err := n.downloadCatalog(ctx, c, want)
	if err != nil {
		return false, err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return false, err
	}
	_ = store.WriteFileAtomic(path+".sha256", []byte(want+"\n"), 0o600)
	n.catalog.mu.Lock()
	n.catalog.loaded = false
	n.catalog.mu.Unlock()
	k := n.loadCatalog()
	n.logf("ares: music catalog updated: %d artists, %.0fs", k, time.Since(began).Seconds())
	return true, nil
}

// downloadCatalog streams the gzipped catalog, checks its hash and unpacks it to a temporary
// file beside the catalog, which it returns.
func (n *Node) downloadCatalog(ctx context.Context, c *http.Client, want string) (string, error) {
	u, err := url.JoinPath(seedReleaseBase, catalogAsset)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Ares/1 ( https://github.com/apv022/ares )")
	c.Timeout = 30 * time.Minute
	res, err := c.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return "", fmt.Errorf("%s: HTTP %d", catalogAsset, res.StatusCode)
	}
	gz, err := os.CreateTemp(n.dir, ".catalog-*.gz")
	if err != nil {
		return "", err
	}
	defer os.Remove(gz.Name())
	defer gz.Close()
	h := sha256.New()
	k, err := io.Copy(io.MultiWriter(gz, h), io.LimitReader(res.Body, catalogMaxBytes+1))
	if err != nil {
		return "", err
	}
	if k > catalogMaxBytes {
		return "", errors.New("the catalog is too big")
	}
	if hex.EncodeToString(h.Sum(nil)) != want {
		return "", errors.New("the catalog didn't match the release's checksum")
	}
	if _, err := gz.Seek(0, 0); err != nil {
		return "", err
	}
	zr, err := gzip.NewReader(gz)
	if err != nil {
		return "", err
	}
	out, err := os.CreateTemp(n.dir, ".catalog-*.tsv")
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(out, io.LimitReader(zr, 2<<30)); err != nil {
		out.Close()
		os.Remove(out.Name())
		return "", err
	}
	if err := out.Close(); err != nil {
		os.Remove(out.Name())
		return "", err
	}
	return out.Name(), nil
}

// loadCatalog reads where each artist's line starts and indexes the names, once. It returns
// how many artists the catalog has.
func (n *Node) loadCatalog() int {
	c := &n.catalog
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.loaded {
		return len(c.names)
	}
	c.loaded = true
	f, err := os.Open(n.catalogPath())
	if err != nil {
		return 0
	}
	defer f.Close()
	st, _ := f.Stat()
	c.path, c.updated, c.size = n.catalogPath(), st.ModTime(), st.Size()
	c.offsets, c.names = map[string]int64{}, nil
	r := bufio.NewReaderSize(f, 1<<20)
	var off int64
	for {
		line, err := r.ReadString('\n')
		if len(line) > 0 {
			id, rest, ok1 := strings.Cut(line, "\t")
			name, groups, ok2 := strings.Cut(rest, "\t")
			if ok1 && ok2 && mbIDPattern.MatchString(id) {
				// Copies: a slice of the line would keep the whole discography in memory.
				id = strings.Clone(id)
				c.offsets[id] = off
				c.names = append(c.names, catalogName{id: id, name: strings.Clone(name), count: strings.Count(groups, "\t") + 1})
			}
			off += int64(len(line))
		}
		if err != nil {
			break
		}
	}
	c.prefix = map[string][]int32{}
	for i, a := range c.names {
		seen := map[string]bool{}
		for _, w := range strings.Fields(searchKey(a.name)) {
			p := wordPrefix(w)
			if !seen[p] {
				seen[p] = true
				c.prefix[p] = append(c.prefix[p], int32(i))
			}
		}
	}
	return len(c.names)
}

// catalogArtist reads one artist's line: its name and discography, newest first.
func (n *Node) catalogArtist(id string) (string, []IndexAlbum, bool) {
	c := &n.catalog
	c.mu.Lock()
	off, ok := c.offsets[id]
	path := c.path
	c.mu.Unlock()
	if !ok {
		return "", nil, false
	}
	f, err := os.Open(path)
	if err != nil {
		return "", nil, false
	}
	defer f.Close()
	if _, err := f.Seek(off, 0); err != nil {
		return "", nil, false
	}
	line, err := bufio.NewReaderSize(f, 64<<10).ReadString('\n')
	if err != nil && line == "" {
		return "", nil, false
	}
	fields := strings.Split(strings.TrimRight(line, "\n"), "\t")
	if len(fields) < 2 || fields[0] != id {
		return "", nil, false
	}
	kinds := map[string]string{"A": "Album", "E": "EP", "S": "Single"}
	var albums []IndexAlbum
	for _, g := range fields[2:] {
		p := strings.SplitN(g, "|", 4)
		if len(p) != 4 || !mbIDPattern.MatchString(p[0]) {
			continue
		}
		year := p[2]
		if year == "0" {
			year = ""
		}
		albums = append(albums, IndexAlbum{ID: p[0], Title: p[3], Type: kinds[p[1]], Artist: fields[1], ArtistID: id, Year: year})
	}
	return fields[1], albums, true
}

// searchCatalog finds artists whose name matches the query, the ones with the most
// releases first.
func (n *Node) searchCatalog(q string, limit int) []IndexArtist {
	c := &n.catalog
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.names) == 0 {
		return nil
	}
	words := strings.Fields(searchKey(q))
	if len(words) == 0 {
		return nil
	}
	var cand []int32
	for i, w := range words {
		list := c.prefix[wordPrefix(w)]
		if i == 0 || len(list) < len(cand) {
			cand = list
		}
	}
	type hit struct {
		i     int32
		score int
	}
	var hits []hit
	for _, i := range cand {
		a := c.names[i]
		if s := max(fuzzyContains(q, a.name), fuzzyContains(a.name, q)); s > 0 {
			hits = append(hits, hit{i, s*1000 + min(a.count, 999)})
		}
	}
	sort.Slice(hits, func(x, y int) bool { return hits[x].score > hits[y].score })
	var out []IndexArtist
	for _, h := range hits[:min(len(hits), limit)] {
		a := c.names[h.i]
		out = append(out, IndexArtist{ID: a.id, Name: a.name})
	}
	return out
}

// CatalogStatus says whether this device has the catalog, for Settings.
func (n *Node) CatalogStatus() map[string]any {
	c := &n.catalog
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.names) == 0 {
		return map[string]any{"artists": 0}
	}
	return map[string]any{"artists": len(c.names), "updated": c.updated.UTC(), "mb": strconv.FormatFloat(float64(c.size)/1e6, 'f', 0, 64)}
}

// StartCatalogFetch looks for the catalog soon after start and then daily, on the Anchor.
func (n *Node) StartCatalogFetch(ctx context.Context) {
	if n.runCtx != nil {
		ctx = n.runCtx
	}
	n.wg.Add(1)
	go func() {
		defer n.wg.Done()
		t := time.NewTimer(90 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			if _, err := n.FetchCatalog(ctx); err != nil {
				n.logf("ares: music catalog not downloaded: %v", err)
			}
			t.Reset(24 * time.Hour)
		}
	}()
}
