// Package phone runs a whole Ares node inside the Android app ("Use this
// phone"): search, yt-dlp downloads and the library live on the phone, and
// the library is copied to a Sol Drive folder. Decided Dec 21, 2026, so people
// can install Ares and play with no Sol host. This replaces the earlier
// listener-only phone; see "Decisions" in AGENTS.md before changing it.
package phone

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/apv022/ares/internal/node"
)

// Options says where the phone keeps things.
type Options struct {
	// Dir is the node's private data (app storage).
	Dir string
	// Library is the folder saved music goes to (app storage; the app mirrors it to the
	// Sol folder the owner picks).
	Library string
	// NativeDir is the app's native library directory, holding libpylaunch.so and the
	// interpreter's shared libraries. PythonHome holds stdlib.zip, yt-dlp.zip and lib-dynload.
	NativeDir  string
	PythonHome string
	Logf       func(string, ...any)
}

// Running is a started phone node.
type Running struct {
	Origin string // http://127.0.0.1:PORT/login?token=...
	node   *node.Node
	srv    *http.Server
}

// Start opens the node and serves its app on loopback.
func Start(o Options) (*Running, error) {
	if !filepath.IsAbs(o.Dir) || !filepath.IsAbs(o.Library) {
		return nil, errors.New("phone: absolute folders required")
	}
	if err := os.MkdirAll(o.Dir, 0o700); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(o.Library, 0o700); err != nil {
		return nil, err
	}
	opts := node.Options{Dir: o.Dir, Logf: o.Logf, Place: "this phone"}
	launcher := filepath.Join(o.NativeDir, "libpylaunch.so")
	if o.NativeDir != "" && o.PythonHome != "" {
		if _, err := os.Stat(launcher); err == nil {
			opts.Bundled, opts.PythonHome = launcher, o.PythonHome
			if qjs := filepath.Join(o.NativeDir, "libqjs.so"); fileExists(qjs) {
				opts.JSRuntime = qjs
			}
			opts.HelperEnv = []string{"LD_LIBRARY_PATH=" + o.NativeDir, "TMPDIR=" + filepath.Join(o.Dir, "tmp")}
			// yt-dlp checks YouTube's certificate against the phone's own trusted roots.
			if bundle, count, err := buildCABundle(o.Dir); err == nil {
				opts.HelperEnv = append(opts.HelperEnv, "SSL_CERT_FILE="+bundle)
				logf(o, "phone: %d trusted certificates for yt-dlp", count)
			} else {
				logf(o, "phone: %v", err)
			}
			_ = os.MkdirAll(filepath.Join(o.Dir, "tmp"), 0o700)
		}
	}
	n, err := node.Open(opts)
	if err != nil {
		return nil, err
	}
	if _, err := n.SetLocalPaths(&o.Library, nil); err != nil {
		n.Stop()
		return nil, err
	}
	// The phone's library sits beside .ares/devices, which the app copies to and from the
	// Sol Drive folder, so likes and playlists match the owner's other devices.
	n.StartLibrarySync(context.Background())
	go func() { // once: covers without video bars, lyrics for earlier songs, labels inside the files
		n.RepairCovers(context.Background())
		n.FillLyrics(context.Background())
		n.RetagFiles(context.Background())
	}()
	n.StartSeedFetch(context.Background()) // the music index searched while typing
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		n.Stop()
		return nil, err
	}
	var b [24]byte
	_, _ = rand.Read(b[:])
	token := hex.EncodeToString(b[:])
	srv := &http.Server{Handler: n.PrivateHandler(node.PrivateOptions{Token: token}), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	return &Running{Origin: "http://" + ln.Addr().String() + "/login?token=" + token, node: n, srv: srv}, nil
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}

func logf(o Options, format string, args ...any) {
	if o.Logf != nil {
		o.Logf(format, args...)
	}
}

// Stop closes the server and the node.
func (r *Running) Stop() {
	if r == nil {
		return
	}
	_ = r.srv.Close()
	r.node.Stop()
}

// Node is the running node (tests).
func (r *Running) Node() *node.Node { return r.node }
