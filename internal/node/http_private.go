package node

import (
	"archive/zip"
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"io"
	"io/fs"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/apv022/ares/internal/listener"
	"github.com/apv022/ares/internal/record"
	"github.com/apv022/ares/internal/web"
	"github.com/apv022/sol/sdk/go/sol"
	"github.com/apv022/sol/ui/kit"
)

// PrivateOptions says who may use the private handler.
type PrivateOptions struct {
	// Sol: require Sol's caller headers to name my own device or agent (Sol-Self).
	Sol bool
	// Token: standalone browser access needs a session cookie holding this token, set by
	// /login?token=. Empty disables the check (only for the admin socket, which is a 0600 file).
	Token string
	// Admin enables file-path actions (key export/import) for the CLI. Never set for browsers.
	Admin    bool
	Listener bool
}

const appCSP = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data: blob:; media-src 'self' blob:; font-src 'self'; connect-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'"

// PrivateHandler is the app: the UI and its API. It must only ever be reachable through Sol
// (which adds caller headers) or on loopback with the session token, or on the admin socket.
func (n *Node) PrivateHandler(opt PrivateOptions) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/action/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeErr(w, sol.Errorf("method_not_allowed", "POST"))
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/api/action/")
		if (operatorAcquisition(name) || name == "ares.songs" || name == "ares.yt_search" || name == "ares.yt_uploads" || name == "ares.yt_discography" || name == "ares.yt_album" || name == "ares.yt_artist" || name == "ares.song_radio" || name == "ares.song_save" || name == "ares.song_stream" || name == "ares.song_prepare" || name == "ares.index_play" || name == "ares.save_all" || name == "ares.save_retry") && opt.Sol && sol.CallerOf(r).IsAgent() {
			writeErr(w, sol.Errorf("forbidden", "only your human node operator can acquire media"))
			return
		}
		if a, ok := ActionByName(name); ok && a.Spec.OutputSecret && !opt.Admin {
			// Secrets never go to a browser: the CLI writes them to a 0600 file instead.
			writeErr(w, sol.Errorf("forbidden", "export the key with the CLI: ares keys export --out FILE"))
			return
		}
		args, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			writeErr(w, sol.Errorf("bad_request", err.Error()))
			return
		}
		if opt.Listener {
			if !listenerAction(name, args) {
				http.Error(w, "Listener only", 403)
				return
			}
			if name == "ares.library" {
				rows := n.Library()
				for i := range rows {
					rows[i].KeptPath = ""
					rows[i].Source = shareableSource(rows[i].Source)
				}
				writeJSON(w, rows)
				return
			}
		}
		out, err := n.Call(r.Context(), name, args, r.Header.Get("X-Ares-Dry-Run") == "1")
		if err != nil {
			writeErr(w, err)
			return
		}
		if opt.Listener && name == "ares.set" {
			out = map[string]bool{"saved": true}
		}
		writeJSON(w, out)
	})
	mux.HandleFunc("/api/state", func(w http.ResponseWriter, r *http.Request) {
		if opt.Listener {
			c := n.Config()
			writeJSON(w, map[string]any{"listener": true, "about": n.About(r.Context()), "appearance": n.Appearance(), "status": map[string]string{"artist": n.ArtistID()}, "config": map[string]any{"mode": "listener", "discovery": c.Discovery, "gapless": c.Gapless, "crossfade_s": c.CrossfadeS, "normalize": c.Normalize, "autoplay": c.Autoplay, "keep_played": c.KeepPlayed, "keep_format": c.KeepFormat}})
			return
		}
		cs := n.CreatorState()
		if cs.Tracks == nil {
			cs.Tracks = []*Track{}
		}
		cs.Published = nil
		writeJSON(w, map[string]any{"status": n.Status(), "about": n.About(r.Context()), "appearance": n.Appearance(), "creator": cs, "links": n.ShareLinks(), "config": n.Config(), "in_sol": n.sol != nil})
	})
	mux.HandleFunc("/api/upload", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeErr(w, sol.Errorf("method_not_allowed", "POST"))
			return
		}
		kind := r.URL.Query().Get("kind")
		if kind == "torrent" {
			if opt.Sol && sol.CallerOf(r).IsAgent() {
				writeErr(w, sol.Errorf("forbidden", "only your human node operator can acquire media"))
				return
			}
			// A .torrent file for the owner's Transmission; never stored or published by Ares.
			defer r.Body.Close()
			data, err := io.ReadAll(io.LimitReader(r.Body, 4<<20+1))
			if err != nil || len(data) > 4<<20 {
				writeErr(w, sol.Errorf("bad_request", "a .torrent file is at most 4 MB"))
				return
			}
			out, err := n.AddTorrents(r.Context(), nil, [][]byte{data})
			if err != nil {
				writeErr(w, err)
				return
			}
			writeJSON(w, out)
			return
		}
		if kind == "import" {
			// An audio file the listener dropped into the browser: filed into the library folder.
			defer r.Body.Close()
			res, err := n.ImportUpload(r.Context(), r.Body, r.URL.Query().Get("name"))
			if err != nil {
				writeErr(w, err)
				return
			}
			writeJSON(w, res)
			return
		}
		if err := n.needCreator(); err != nil {
			writeErr(w, err)
			return
		}
		name := r.URL.Query().Get("name")
		defer r.Body.Close()
		if kind == "artwork" {
			m, err := n.UploadArtwork(r.Context(), r.Body, name)
			if err != nil {
				writeErr(w, err)
				return
			}
			writeJSON(w, m)
			return
		}
		t, err := n.UploadAudio(r.Context(), r.Body, name)
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, t)
	})
	mux.HandleFunc("/api/owned/", func(w http.ResponseWriter, r *http.Request) {
		hash := n.currentHash("sha256:" + strings.TrimPrefix(r.URL.Path, "/api/owned/"))
		// Library-folder files are private listener imports. Resolve just the
		// requested one, including any previous hash, without statting every
		// track and looking up its metadata again on each seek.
		if f, lt, err := n.openLocal(hash); err == nil {
			defer f.Close()
			w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
			serveSeeker(w, r, lt.Type, lt.Size, f)
			return
		}
		// Keep the existing authorization check for other owned sources
		// (including imports held by another device). Never serve arbitrary drafts.
		for _, it := range n.Library() {
			if it.Available && it.LocalImport && it.Track != nil && it.Track.Media.Hash == hash {
				r.URL.Path = "/api/draft/" + strings.TrimPrefix(hash, "sha256:")
				mux.ServeHTTP(w, r)
				return
			}
		}
		http.NotFound(w, r)
	})
	mux.HandleFunc("/api/draft/", func(w http.ResponseWriter, r *http.Request) {
		// My own media by hash, drafts included: private preview only.
		// A song's hash from before its file was rewritten plays the file as it is now.
		hash := n.currentHash("sha256:" + strings.TrimPrefix(r.URL.Path, "/api/draft/"))
		n.mu.Lock()
		var m *record.Media
		for _, t := range n.creator.Tracks {
			if t.Media.Hash == hash {
				mm := t.Media
				m = &mm
			}
			if t.Artwork != nil && t.Artwork.Hash == hash {
				m = t.Artwork
			}
		}
		for _, a := range n.creator.ArtPool {
			if a.Hash == hash {
				aa := a
				m = &aa
			}
		}
		n.mu.Unlock()
		if m == nil {
			if a := n.localArt(hash); a != nil {
				n.serveLocalArt(w, r, a)
				return
			}
			// An audio file imported into the library folder.
			f, lt, err := n.openLocal(hash)
			if err != nil {
				// A library song whose file isn't on this device plays from my other
				// devices through Sol (docs/anchor-offload.md).
				if lt := n.localByHash(hash); lt != nil {
					n.serveFromDevices(w, r, lt)
					return
				}
				writeErr(w, sol.Errorf("not_found", "not my media"))
				return
			}
			defer f.Close()
			w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
			serveSeeker(w, r, lt.Type, lt.Size, f)
			return
		}
		f, size, err := n.blobs.Open(r.Context(), m.Hash)
		if err != nil {
			writeErr(w, sol.Errorf("not_found", "media missing"))
			return
		}
		defer f.Close()
		w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
		serveSeeker(w, r, m.Type, size, f)
	})
	mux.HandleFunc("/api/play/", func(w http.ResponseWriter, r *http.Request) {
		a, t, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/api/play/"), "/")
		n.ServePlay(w, r, a, t)
	})
	mux.HandleFunc("/api/cover/", n.serveAlbumCover)
	mux.HandleFunc("/api/ytimg", n.serveYTThumb)
	mux.HandleFunc("/api/partial/", n.servePartial)
	mux.HandleFunc("/api/share.zip", func(w http.ResponseWriter, r *http.Request) {
		if opt.Listener || opt.Sol && sol.CallerOf(r).IsAgent() {
			writeErr(w, sol.Errorf("forbidden", "export the share page from your own Studio"))
			return
		}
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		if _, err := n.ExportShare(r.Context(), zw); err != nil {
			writeErr(w, err)
			return
		}
		if err := zw.Close(); err != nil {
			writeErr(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition", `attachment; filename="ares-share-page.zip"`)
		_, _ = w.Write(buf.Bytes())
	})
	mux.HandleFunc("/api/art/", func(w http.ResponseWriter, r *http.Request) {
		a, h, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/api/art/"), "/")
		n.ServeArt(w, r, a, "sha256:"+h)
	})
	if opt.Admin {
		mux.HandleFunc("/api/admin/key_export", func(w http.ResponseWriter, r *http.Request) {
			var in struct{ Path string }
			if json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&in) != nil {
				writeErr(w, sol.Errorf("bad_request", "bad body"))
				return
			}
			out, err := n.ExportKeyTo(in.Path)
			if err != nil {
				writeErr(w, err)
				return
			}
			writeJSON(w, out)
		})
		mux.HandleFunc("/api/admin/library", func(w http.ResponseWriter, r *http.Request) {
			var in struct {
				LibraryDir *string `json:"library_dir"`
				Downloader *string `json:"downloader"`
			}
			if json.NewDecoder(io.LimitReader(r.Body, 8192)).Decode(&in) != nil {
				writeErr(w, sol.Errorf("bad_request", "bad body"))
				return
			}
			out, err := n.SetLocalPaths(in.LibraryDir, in.Downloader)
			if err != nil {
				writeErr(w, err)
				return
			}
			writeJSON(w, out)
		})
		mux.HandleFunc("/api/admin/share_export", func(w http.ResponseWriter, r *http.Request) {
			var in struct{ Path string }
			if json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&in) != nil {
				writeErr(w, sol.Errorf("bad_request", "bad body"))
				return
			}
			out, err := n.ExportShareTo(r.Context(), in.Path)
			if err != nil {
				writeErr(w, err)
				return
			}
			writeJSON(w, out)
		})
		mux.HandleFunc("/api/admin/key_import", func(w http.ResponseWriter, r *http.Request) {
			var in struct {
				Path  string
				Force bool
			}
			if json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&in) != nil {
				writeErr(w, sol.Errorf("bad_request", "bad body"))
				return
			}
			out, err := n.ImportKey(in.Path, in.Force)
			if err != nil {
				writeErr(w, err)
				return
			}
			writeJSON(w, out)
		})
	}
	mux.HandleFunc("/kit/", func(w http.ResponseWriter, r *http.Request) {
		http.StripPrefix("/kit/", http.FileServer(http.FS(kit.FS))).ServeHTTP(w, r)
	})
	mux.HandleFunc("/static/", func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/static/")
		b, err := fs.ReadFile(web.Static, "static/"+name)
		if err != nil || strings.Contains(name, "..") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(b))
	})
	mux.HandleFunc("/favicon.ico", func(w http.ResponseWriter, r *http.Request) { serveStatic(w, r, "favicon.ico", "image/x-icon") })
	mux.HandleFunc("/favicon.svg", func(w http.ResponseWriter, r *http.Request) {
		serveStatic(w, r, "favicon.svg", "image/svg+xml")
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		b, _ := fs.ReadFile(web.Static, "static/app.html")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Write(b)
	})

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Content-Security-Policy", appCSP)
		if opt.Listener {
			h.Set("X-Ares-Listener", "1")
			p := r.URL.Path
			if !listener.AllowedPath(p) {
				http.Error(w, "Listener only", 403)
				return
			}
		}
		if opt.Sol {
			if sol.IsStream(r) {
				n.acceptListener(w, r)
				return
			}
			if c := sol.CallerOf(r); !c.Self {
				writeErr(w, sol.Errorf("forbidden", "Ares's private app is only for your own devices"))
				return
			}
		}
		if opt.Token != "" {
			if !loopbackHost(r.Host) {
				writeErr(w, sol.Errorf("forbidden", "bad host"))
				return
			}
			if r.URL.Path == "/login" {
				tok := r.URL.Query().Get("token")
				if subtle.ConstantTimeCompare([]byte(tok), []byte(opt.Token)) != 1 {
					writeErr(w, sol.Errorf("unauthorized", "wrong or expired link: run `ares ui` for a new one"))
					return
				}
				http.SetCookie(w, &http.Cookie{Name: "ares_session", Value: opt.Token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
				http.Redirect(w, r, "/", http.StatusSeeOther)
				return
			}
			ck, err := r.Cookie("ares_session")
			if err != nil || subtle.ConstantTimeCompare([]byte(ck.Value), []byte(opt.Token)) != 1 {
				if r.URL.Path == "/favicon.ico" {
					serveStatic(w, r, "favicon.ico", "image/x-icon")
					return
				}
				if r.URL.Path == "/static/icon-192.png" {
					serveStatic(w, r, "icon-192.png", "image/png")
					return
				}
				if r.URL.Path == "/static/app.webmanifest" {
					serveStatic(w, r, "app.webmanifest", "application/manifest+json")
					return
				}
				if r.URL.Path == "/favicon.svg" {
					serveStatic(w, r, "favicon.svg", "image/svg+xml")
					return
				}
				writeErr(w, sol.Errorf("unauthorized", "open the link that `ares ui` prints"))
				return
			}
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			// Cross-site requests cannot set this header without a preflight, which is never allowed.
			if r.Header.Get("X-Ares") != "1" {
				writeErr(w, sol.Errorf("forbidden", "missing X-Ares header"))
				return
			}
			if o := r.Header.Get("Origin"); o != "" && !sameOrigin(o, r.Host) {
				writeErr(w, sol.Errorf("forbidden", "cross-origin request"))
				return
			}
		}
		// My Anchor on this computer: the person's own page on this address is the Anchor's,
		// until "This device" comes back here. An agent, the CLI and a listener are never sent on.
		if !opt.Listener && !opt.Admin && r.URL.Path == listener.BackPath {
			n.LeaveAnchor()
			http.Redirect(w, r, "/?home=device", http.StatusSeeOther)
			return
		}
		if view := n.anchorPage(); view != nil && !opt.Listener && !opt.Admin && !(opt.Sol && sol.CallerOf(r).IsAgent()) {
			for k := range h {
				delete(h, k) // the Anchor's Ares sends its own
			}
			view.ServeHTTP(w, r)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func loopbackHost(hostport string) bool {
	h, _, err := net.SplitHostPort(hostport)
	if err != nil {
		h = hostport
	}
	return h == "localhost" || record.IsLoopbackHost(h)
}

func sameOrigin(origin, host string) bool {
	o := strings.TrimPrefix(strings.TrimPrefix(origin, "http://"), "https://")
	return o == host
}
