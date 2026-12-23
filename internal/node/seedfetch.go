package node

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/apv022/ares/internal/netx"
	"github.com/apv022/ares/internal/store"
)

// The prebuilt music index is a file of the "music-index" release (built by cmd/aresseed in
// the Music index workflow, .github/workflows/music-index.yml), listed in that release's
// SHA256SUMS. Ares downloads it once, then looks for a newer one every month; a failed or
// mismatched download changes nothing.
const (
	seedAsset    = "ares-music-index.json.gz"
	seedMaxBytes = 128 << 20
	seedEvery    = 30 * 24 * time.Hour
)

// seedReleaseBase is where the release files are; tests point it at a fake server.
var seedReleaseBase = "https://github.com/apv022/ares/releases/download/music-index/"

// seedHosts are the only hosts a seed download may be sent on to (GitHub's file storage).
var seedHosts = []string{"github.com", "objects.githubusercontent.com", "release-assets.githubusercontent.com"}

func (n *Node) seedClient(local bool) *http.Client {
	c := netx.Policy{AllowClearnet: true, AllowLocal: local}.Client(5 * time.Minute)
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) > 3 {
			return errors.New("too many redirects")
		}
		for _, h := range seedHosts {
			if req.URL.Scheme == "https" && req.URL.Hostname() == h {
				return nil
			}
		}
		if local && req.URL.Hostname() == "127.0.0.1" {
			return nil
		}
		return fmt.Errorf("redirect to %s refused", req.URL.Hostname())
	}
	return c
}

func (n *Node) seedGet(ctx context.Context, c *http.Client, name string, max int64) ([]byte, error) {
	u, err := url.JoinPath(seedReleaseBase, name)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Ares/1 ( https://github.com/apv022/ares )")
	res, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("%s: HTTP %d", name, res.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > max {
		return nil, fmt.Errorf("%s is too big", name)
	}
	return b, nil
}

// FetchSeed downloads the release's music index when this device has none, or its copy is a
// month old and the release has another. It reports whether a new index is in place.
func (n *Node) FetchSeed(ctx context.Context) (bool, error) {
	path := n.path("music-seed.json.gz")
	if info, err := os.Stat(path); err == nil && time.Since(info.ModTime()) < seedEvery {
		return false, nil
	}
	local := strings.HasPrefix(seedReleaseBase, "http://127.0.0.1")
	c := n.seedClient(local)
	sums, err := n.seedGet(ctx, c, "SHA256SUMS", 64<<10)
	if err != nil {
		return false, err
	}
	want := ""
	for _, line := range strings.Split(string(sums), "\n") {
		f := strings.Fields(line)
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == seedAsset {
			want = f[0]
		}
	}
	if want == "" {
		return false, errors.New("this release has no music index")
	}
	if old, err := os.ReadFile(path); err == nil {
		if h := sha256.Sum256(old); hex.EncodeToString(h[:]) == want {
			now := time.Now()
			_ = os.Chtimes(path, now, now) // the same index: look again next month
			return false, nil
		}
	}
	body, err := n.seedGet(ctx, c, seedAsset, seedMaxBytes)
	if err != nil {
		return false, err
	}
	if h := sha256.Sum256(body); hex.EncodeToString(h[:]) != want {
		return false, errors.New("the music index didn't match the release's checksum")
	}
	if seed := loadSeedBytes(body); len(seed.Songs) == 0 {
		return false, errors.New("the music index couldn't be read")
	}
	if err := store.WriteFileAtomic(path, body, 0o600); err != nil {
		return false, err
	}
	m := n.mbIndex()
	m.mu.Lock()
	m.seed = loadSeedBytes(body)
	m.indexSeedLocked()
	m.mu.Unlock()
	n.logf("ares: music index updated (%d songs)", len(m.seed.Songs))
	return true, nil
}

func loadSeedBytes(b []byte) mbIndexFile { return loadSeedReader(bytes.NewReader(b)) }

// StartSeedFetch gets the music index in the background, soon after start and then daily
// (FetchSeed itself only downloads when the copy here is a month old).
func (n *Node) StartSeedFetch(ctx context.Context) {
	if n.runCtx != nil {
		ctx = n.runCtx
	} else {
		// Started on its own (phone-only mode): Stop has to end it too.
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		prev := n.stopping
		n.stopping = func() {
			cancel()
			if prev != nil {
				prev()
			}
		}
	}
	n.wg.Add(1)
	go func() {
		defer n.wg.Done()
		t := time.NewTimer(20 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			if _, err := n.FetchSeed(ctx); err != nil {
				n.logf("ares: music index not downloaded: %v", err)
			}
			t.Reset(24 * time.Hour)
		}
	}()
}
