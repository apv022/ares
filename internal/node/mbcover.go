package node

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/apv022/ares/internal/media"
	"github.com/apv022/ares/internal/netx"
	"github.com/apv022/sol/sdk/go/sol"
)

// Album covers for the music index come from the Cover Art Archive, the image archive that
// goes with MusicBrainz. It grants no license for the images: they belong to the artists and
// labels, and the archive asks users to respect that. Ares only shows a small cover next to
// the album it belongs to, fetched by this host when the page shows it and kept in a private
// cache; it never publishes or shares them. Settings can turn covers off.

const coverDefaultBase = "https://coverartarchive.org"

var coverSem = make(chan struct{}, 4)

// coverHosts are the only hosts a cover request may be redirected to.
func coverHostOK(h string) bool {
	h = strings.ToLower(h)
	return h == "coverartarchive.org" || h == "archive.org" || strings.HasSuffix(h, ".archive.org")
}

// AlbumCover returns a small front cover for a release group, or not_found.
func (n *Node) AlbumCover(ctx context.Context, id string) ([]byte, error) {
	if !mbIDPattern.MatchString(id) {
		return nil, sol.Errorf("bad_request", "not an album")
	}
	if n.Config().NoCovers {
		return nil, sol.Errorf("not_found", "covers are off")
	}
	dir := n.path("covers")
	file := filepath.Join(dir, id+".jpg")
	if b, err := os.ReadFile(file); err == nil && len(b) > 0 {
		return b, nil
	}
	miss := filepath.Join(dir, id+".none")
	if info, err := os.Stat(miss); err == nil && time.Since(info.ModTime()) < 7*24*time.Hour {
		return nil, sol.Errorf("not_found", "no cover")
	}
	select {
	case coverSem <- struct{}{}:
		defer func() { <-coverSem }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	base := n.mbIndex().base
	coverBase := coverDefaultBase
	local := base != ""
	if local {
		coverBase = base // tests serve covers from the fake MusicBrainz
	}
	policy := netx.Policy{AllowClearnet: true, AllowLocal: local}
	if err := policy.Check(coverBase); err != nil {
		return nil, err
	}
	client := &http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{Proxy: nil, DialContext: (&net.Dialer{Timeout: 10 * time.Second}).DialContext},
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if len(via) > 4 || r.URL.Scheme != "https" && !local || !local && !coverHostOK(r.URL.Hostname()) {
				return http.ErrUseLastResponse
			}
			return nil
		}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, coverBase+"/release-group/"+url.PathEscape(id)+"/front-250", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Ares/1 ( https://github.com/apv022/ares )")
	resp, err := client.Do(req)
	if err != nil {
		return nil, sol.Errorf("unavailable", "cover archive not answering")
	}
	defer resp.Body.Close()
	_ = os.MkdirAll(dir, 0o700)
	if resp.StatusCode == http.StatusNotFound {
		_ = os.WriteFile(miss, nil, 0o600)
		return nil, sol.Errorf("not_found", "no cover")
	}
	if resp.StatusCode != http.StatusOK {
		return nil, sol.Errorf("unavailable", "cover archive answered "+resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20+1))
	if err != nil || len(data) > 2<<20 {
		return nil, sol.Errorf("unavailable", "cover too large")
	}
	if typ, err := media.SniffImage(bytes.NewReader(data)); err != nil || typ == "" {
		_ = os.WriteFile(miss, nil, 0o600)
		return nil, sol.Errorf("not_found", "not a picture")
	}
	// Square and small, like every other cover in the app.
	if sq, err := media.SquareCover(data, 300); err == nil {
		data = sq
	}
	_ = os.WriteFile(file, data, 0o600)
	return data, nil
}

func (n *Node) serveAlbumCover(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/api/cover/")
	data, err := n.AlbumCover(r.Context(), id)
	if err != nil {
		w.Header().Set("Cache-Control", "private, max-age=600")
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "image/jpeg")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "private, max-age=604800")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	_, _ = w.Write(data)
}
