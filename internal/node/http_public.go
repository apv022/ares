package node

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/apv022/ares/internal/record"
	"github.com/apv022/ares/internal/web"
	"github.com/apv022/sol/sdk/go/sol"
)

// publicHeaders sets headers every public response carries.
func publicHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; img-src 'self'; media-src 'self'; form-action 'none'; frame-ancestors 'none'; base-uri 'none'")
}

func readOnly(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeErr(w, sol.Errorf("method_not_allowed", "this listener is read-only"))
		return false
	}
	return true
}

func serveStatic(w http.ResponseWriter, r *http.Request, name, typ string) {
	b, err := fs.ReadFile(web.Static, "static/"+name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", typ)
	w.Header().Set("Cache-Control", "public, max-age=86400")
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(b))
}

// MediaHandler is the public media listener: the published catalog, the media it names and
// no-login pages for people and players. It answers GET and HEAD only and knows nothing else:
// drafts, uploads, settings and keys are unreachable from here.
func (n *Node) MediaHandler() http.Handler {
	return publicMedia{served: n.Served, open: func(ctx context.Context, hash string) (io.ReadSeekCloser, int64, error) {
		return n.blobs.Open(ctx, hash)
	}}.handler()
}

type publicMedia struct {
	served func() *record.Verified
	open   func(context.Context, string) (io.ReadSeekCloser, int64, error)
}

func (n publicMedia) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		publicHeaders(w)
		if !readOnly(w, r) {
			return
		}
		p := r.URL.Path
		switch {
		case p == "/favicon.ico":
			serveStatic(w, r, "favicon.ico", "image/x-icon")
		case p == "/favicon.svg":
			serveStatic(w, r, "favicon.svg", "image/svg+xml")
		case p == "/static/logo.svg":
			serveStatic(w, r, "logo.svg", "image/svg+xml")
		case p == "/static/public.css":
			serveStatic(w, r, "public.css", "text/css; charset=utf-8")
		case p == "/ares/v1/catalog":
			n.serveCatalog(w, r)
		case strings.HasPrefix(p, "/ares/v1/media/"):
			n.servePublicMedia(w, r, strings.TrimPrefix(p, "/ares/v1/media/"))
		case p == "/":
			n.servePage(w, r, "")
		case strings.HasPrefix(p, "/t/") && record.ValidTrackID(p[3:]):
			n.servePage(w, r, p[3:])
		default:
			writeErr(w, sol.Errorf("not_found", "not found"))
		}
	})
}

func (n publicMedia) serveCatalog(w http.ResponseWriter, r *http.Request) {
	v := n.served()
	if v == nil {
		writeErr(w, sol.Errorf("not_found", "nothing published"))
		return
	}
	raw := v.Envelope.Marshal()
	h := w.Header()
	h.Set("Content-Type", "application/json")
	h.Set("Cache-Control", "no-cache")
	h.Set("Access-Control-Allow-Origin", "*")
	h.Set("ETag", `"`+strconv.FormatInt(v.Seq, 10)+`"`)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(raw))
}

func (n publicMedia) servePublicMedia(w http.ResponseWriter, r *http.Request, hx string) {
	hash := "sha256:" + hx
	v := n.served()
	if !record.ValidHash(hash) || v == nil {
		writeErr(w, sol.Errorf("not_found", "not found"))
		return
	}
	if v.Catalog == nil {
		writeErr(w, sol.Errorf("gone", "the artist withdrew this catalog"))
		return
	}
	var m *record.Media
	if a := v.Catalog.Artwork; a != nil && a.Hash == hash {
		m = a
	}
	for _, t := range v.Catalog.Tracks {
		if t.Media.Hash == hash {
			mm := t.Media
			m = &mm
		}
		if t.Artwork != nil && t.Artwork.Hash == hash {
			m = t.Artwork
		}
	}
	if m == nil {
		// Only media the published catalog names; drafts are not served even by hash.
		writeErr(w, sol.Errorf("not_found", "not found"))
		return
	}
	f, size, err := n.open(r.Context(), m.Hash)
	if err != nil {
		writeErr(w, sol.Errorf("not_found", "media missing on this host"))
		return
	}
	defer f.Close()
	h := w.Header()
	h.Set("Content-Type", m.Type)
	h.Set("Accept-Ranges", "bytes")
	h.Set("Cache-Control", "public, max-age=31536000, immutable")
	h.Set("Access-Control-Allow-Origin", "*")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("ETag", `"`+hx+`"`)
	if size != m.Size {
		writeErr(w, sol.Errorf("unavailable", "media changed on disk"))
		return
	}
	http.ServeContent(w, r, "", time.Time{}, f)
}

var pageTmpl = template.Must(template.New("page").Funcs(template.FuncMap{
	"hex": record.HashHex,
	"dur": func(ms int64) string {
		if ms <= 0 {
			return ""
		}
		s := ms / 1000
		return fmt.Sprintf("%d:%02d", s/60, s%60)
	},
	"credits": func(cs []record.Credit) string {
		var parts []string
		for _, c := range cs {
			parts = append(parts, c.Name+" ("+c.Role+")")
		}
		return strings.Join(parts, ", ")
	},
}).Parse(`<!doctype html>
<html lang="en" data-theme="dark"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="referrer" content="no-referrer">
<title>{{if .Track}}{{.Track.Title}} · {{end}}{{.C.Name}} · Ares</title>
<link rel="icon" href="/favicon.svg" type="image/svg+xml">
<link rel="stylesheet" href="/static/public.css">
</head><body>
<header><img src="/static/logo.svg" alt=""><b>Ares</b></header>
<main>
<div class="artist">{{if .C.Artwork}}<img src="/ares/v1/media/{{hex .C.Artwork.Hash}}" alt="">{{end}}
<div><h1>{{.C.Name}}</h1><div class="key">Artist key {{.Artist}}</div></div></div>
{{if .C.Bio}}<p class="bio">{{.C.Bio}}</p>{{end}}
{{range .Tracks}}<section class="track" id="{{.ID}}">
<h2><a href="/t/{{.ID}}">{{.Title}}</a></h2>
<div class="meta">{{dur .DurationMS}}{{if .Credits}} · {{credits .Credits}}{{end}}{{if .Rights}} · {{.Rights}}{{end}}</div>
<audio controls preload="none" src="/ares/v1/media/{{hex .Media.Hash}}"></audio>
</section>{{else}}<p class="note">No tracks published yet.</p>{{end}}
{{if .Track}}<p><a href="/">All tracks by {{.C.Name}}</a></p>{{end}}
<p class="note">Follow this artist in Ares by pasting this page's address into Following. Following uses the artist key above, so it keeps working if the artist moves.</p>
</main>
<footer>Published with Ares. Signed catalog: <a href="/ares/v1/catalog">/ares/v1/catalog</a> (sequence {{.Seq}}).</footer>
</body></html>`))

var gonePage = `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Withdrawn · Ares</title><link rel="icon" href="/favicon.svg" type="image/svg+xml"><link rel="stylesheet" href="/static/public.css"></head><body><header><img src="/static/logo.svg" alt=""><b>Ares</b></header><main><h1>Withdrawn</h1><p class="note">The artist withdrew this catalog.</p></main></body></html>`

func (n publicMedia) servePage(w http.ResponseWriter, r *http.Request, track string) {
	v := n.served()
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	if v == nil {
		w.WriteHeader(http.StatusNotFound)
		io.WriteString(w, strings.Replace(gonePage, "<h1>Withdrawn</h1><p class=\"note\">The artist withdrew this catalog.</p>", "<h1>Nothing here yet</h1><p class=\"note\">This Ares host has not published a catalog.</p>", 1))
		return
	}
	if v.Catalog == nil {
		w.WriteHeader(http.StatusGone)
		io.WriteString(w, gonePage)
		return
	}
	data := struct {
		C      *record.Catalog
		Artist string
		Seq    int64
		Tracks []record.Track
		Track  *record.Track
	}{C: v.Catalog, Artist: v.Artist, Seq: v.Seq, Tracks: v.Catalog.Tracks}
	if track != "" {
		data.Tracks = nil
		for i := range v.Catalog.Tracks {
			if v.Catalog.Tracks[i].ID == track {
				data.Track = &v.Catalog.Tracks[i]
				data.Tracks = []record.Track{v.Catalog.Tracks[i]}
			}
		}
		if data.Track == nil {
			w.WriteHeader(http.StatusNotFound)
		}
	}
	var buf bytes.Buffer
	if err := pageTmpl.Execute(&buf, data); err != nil {
		writeErr(w, err)
		return
	}
	if r.Method == http.MethodHead {
		return
	}
	w.Write(buf.Bytes())
}

// IndexHandler is the public index listener: submit signed records, search, look up an
// artist, and export or stream the change log to peers. Anyone can read; anyone can submit a
// validly signed record, subject to the operator's rules and a rate limit.
func (n *Node) IndexHandler() http.Handler {
	ix := n.index
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		publicHeaders(w)
		w.Header().Set("Access-Control-Allow-Origin", "*")
		p := r.URL.Path
		if p == "/ares/v1/index/submit" {
			if r.Method != http.MethodPost {
				w.Header().Set("Allow", "POST")
				writeErr(w, sol.Errorf("method_not_allowed", "POST a signed record"))
				return
			}
			if !ix.limiter.allow() {
				writeErr(w, sol.Errorf("rate_limited", "too many submissions; try again soon"))
				return
			}
			body, err := io.ReadAll(io.LimitReader(r.Body, record.MaxRecordBytes+1))
			if err != nil || len(body) > record.MaxRecordBytes {
				writeErr(w, sol.Errorf("bad_request", "record too large"))
				return
			}
			changed, err := ix.Accept(body, "submit")
			if err != nil {
				writeErr(w, indexErr(err))
				return
			}
			writeJSON(w, map[string]any{"ok": true, "changed": changed})
			return
		}
		if !readOnly(w, r) {
			return
		}
		q := r.URL.Query()
		switch {
		case p == "/favicon.ico":
			serveStatic(w, r, "favicon.ico", "image/x-icon")
		case p == "/favicon.svg":
			serveStatic(w, r, "favicon.svg", "image/svg+xml")
		case p == "/" || p == "/ares/v1/index":
			writeJSON(w, ix.Info())
		case p == "/ares/v1/index/search":
			qs := strings.TrimSpace(q.Get("q"))
			if qs == "" || len(qs) > 200 {
				writeErr(w, sol.Errorf("bad_request", "q is 1 to 100 characters"))
				return
			}
			offset, err := strconv.Atoi(q.Get("offset"))
			if q.Has("offset") && (err != nil || offset < 0 || offset >= maxIndexSearchPageHits) {
				writeErr(w, sol.Errorf("bad_request", "invalid search offset"))
				return
			}
			hits, next := ix.SearchPage(qs, offset)
			writeJSON(w, map[string]any{"hits": hits, "next_offset": next})
		case strings.HasPrefix(p, "/ares/v1/index/artist/"):
			a := strings.TrimPrefix(p, "/ares/v1/index/artist/")
			raw := ix.Lookup(a)
			if raw == nil {
				writeErr(w, sol.Errorf("not_found", "this index does not list that artist"))
				return
			}
			writeJSON(w, map[string]any{"record": json.RawMessage(raw)})
		case p == "/ares/v1/index/records":
			since, _ := strconv.ParseInt(q.Get("since"), 10, 64)
			limit, _ := strconv.Atoi(q.Get("limit"))
			info := ix.Info()
			if q.Get("log_id") != info.LogID {
				since = 0
			}
			recs, next := ix.Since(since, limit)
			writeJSON(w, map[string]any{"log_id": info.LogID, "next": next, "records": recs})
		case p == "/ares/v1/index/stream":
			n.serveStream(w, r)
		default:
			writeErr(w, sol.Errorf("not_found", "not found"))
		}
	})
}

func indexErr(err error) error {
	if errors.Is(err, errIndexFull) {
		return sol.Errorf("unavailable", err.Error())
	}
	return asError(err)
}

// serveStream pushes the change log as server-sent events from ?since=, with a comment every
// 25 s so either side notices a dead path.
func (n *Node) serveStream(w http.ResponseWriter, r *http.Request) {
	ix := n.index
	fl, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, sol.Errorf("unavailable", "streaming unsupported"))
		return
	}
	ch, cancel, err := ix.subscribe()
	if err != nil {
		writeErr(w, err)
		return
	}
	defer cancel()
	q := r.URL.Query()
	since, _ := strconv.ParseInt(q.Get("since"), 10, 64)
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	if q.Get("log_id") != ix.Info().LogID && since != 0 {
		io.WriteString(w, "event: reset\ndata: {}\n\n")
		fl.Flush()
		return
	}
	send := func() bool {
		for {
			recs, next := ix.Since(since, 100)
			for _, e := range recs {
				b, _ := json.Marshal(e)
				if _, err := fmt.Fprintf(w, "event: record\nid: %d\ndata: %s\n\n", e.Pos, b); err != nil {
					return false
				}
			}
			since = next
			fl.Flush()
			if len(recs) < 100 {
				return true
			}
		}
	}
	if !send() {
		return
	}
	tick := time.NewTicker(25 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ch:
			if !send() {
				return
			}
		case <-tick.C:
			if _, err := io.WriteString(w, ": ping\n\n"); err != nil {
				return
			}
			fl.Flush()
		}
	}
}
