package node

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/apv022/ares/internal/media"
	"github.com/apv022/ares/internal/record"
	"github.com/apv022/ares/internal/web"
	"github.com/apv022/sol/sdk/go/sol"
)

// A share page is a folder anyone can put on any static web host (GitHub Pages, Codeberg Pages,
// Neocities, a USB stick): the published catalog's tracks as a page with plain audio players,
// no scripts and no Sol. It holds only what the signed catalog already publishes.

var shareTmpl = template.Must(template.New("share").Funcs(template.FuncMap{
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
	"file": func(m record.Media) string { return shareFile(m) },
}).Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="referrer" content="no-referrer">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; img-src 'self'; media-src 'self'; base-uri 'none'; form-action 'none'">
<title>{{.C.Name}} · Ares</title>
<meta property="og:title" content="{{.C.Name}}">
{{if .C.Bio}}<meta name="description" content="{{.C.Bio}}">{{end}}
<link rel="icon" href="favicon.svg" type="image/svg+xml">
<style>{{.CSS}}
.hero{display:flex;gap:20px;align-items:center;margin:8px 0 18px}
.hero img{width:140px;height:140px;border-radius:14px;object-fit:cover;background:var(--card);box-shadow:0 12px 36px rgba(0,0,0,.5)}
.track{display:grid;grid-template-columns:64px 1fr;gap:4px 14px;align-items:center}
.track img{grid-row:span 2;width:64px;height:64px;border-radius:8px;object-fit:cover;background:var(--card)}
.track audio{grid-column:1 / -1}
@media (max-width:480px){.hero{flex-direction:column;text-align:center}.hero img{width:180px;height:180px}}
</style>
</head><body>
<header><img src="favicon.svg" alt=""><b>Ares</b></header>
<main>
<div class="hero">{{if .C.Artwork}}<img src="{{file .C.Artwork}}" alt="">{{end}}
<div><h1>{{.C.Name}}</h1>{{if .C.Bio}}<p class="bio">{{.C.Bio}}</p>{{end}}</div></div>
{{range .C.Tracks}}<section class="track" id="{{.ID}}">
{{with .Artwork}}<img src="{{file .}}" alt="">{{else}}{{with $.C.Artwork}}<img src="{{file .}}" alt="">{{end}}{{end}}
<h2><a href="#{{.ID}}">{{.Title}}</a></h2>
<div class="meta">{{dur .DurationMS}}{{if .Credits}} · {{credits .Credits}}{{end}}{{if .Rights}} · {{.Rights}}{{end}}</div>
<audio controls preload="metadata" src="{{file .Media}}"></audio>
</section>{{else}}<p class="note">No tracks published yet.</p>{{end}}
</main>
<footer>Shared with <a href="https://github.com/apv022/ares">Ares</a>, a music player that runs on your own devices. {{if .Signed}}Signed catalog: <a href="catalog.json">catalog.json</a>.{{end}}</footer>
</body></html>`))

// shareFile names a media file in the share folder by hash, with an extension so static hosts
// serve it with the right type.
func shareFile(m record.Media) string {
	ext := media.Extension(m.Type)
	switch m.Type {
	case "image/jpeg":
		ext = ".jpg"
	case "image/png":
		ext = ".png"
	}
	return "media/" + record.HashHex(m.Hash)[:24] + ext
}

// ExportShare writes the share folder for the tracks marked published in Studio into zw. It
// needs no onion address or signed catalog; when one exists it is included as catalog.json.
func (n *Node) ExportShare(ctx context.Context, zw *zip.Writer) (int, error) {
	n.mu.Lock()
	c := &record.Catalog{Name: n.creator.Name, Bio: n.creator.Bio, Artwork: n.creator.Artwork}
	for _, t := range n.creator.Tracks {
		if t.Visibility == Published {
			c.Tracks = append(c.Tracks, record.Track{ID: t.ID, Title: t.Title, Credits: t.Credits, Rights: t.Rights,
				Media: t.Media, DurationMS: t.DurationMS, Artwork: t.Artwork})
		}
	}
	n.mu.Unlock()
	if len(c.Tracks) == 0 {
		return 0, sol.Errorf("not_found", "mark at least one track as published in Studio first")
	}
	if strings.TrimSpace(c.Name) == "" {
		c.Name = "My music"
	}
	v := n.Served()
	css, _ := fs.ReadFile(web.Static, "static/public.css")
	logo, _ := fs.ReadFile(web.Static, "static/favicon.svg")
	put := func(name string, data []byte) error {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: time.Unix(1704067200, 0)})
		if err != nil {
			return err
		}
		_, err = w.Write(data)
		return err
	}
	var page bytes.Buffer
	if err := shareTmpl.Execute(&page, struct {
		C      *record.Catalog
		CSS    template.CSS
		Signed bool
	}{c, template.CSS(css), v != nil && v.Catalog != nil && v.Artist == n.ArtistID()}); err != nil {
		return 0, err
	}
	if err := put("index.html", page.Bytes()); err != nil {
		return 0, err
	}
	if err := put("favicon.svg", logo); err != nil {
		return 0, err
	}
	signed := v != nil && v.Catalog != nil && v.Artist == n.ArtistID()
	if signed {
		if err := put("catalog.json", v.Envelope.Marshal()); err != nil {
			return 0, err
		}
	}
	readme := "This folder is a web page for " + c.Name + "'s music, made by Ares.\n\n" +
		"Put the whole folder on any static web host (GitHub Pages, Codeberg Pages, Neocities, Netlify) or open index.html\n" +
		"from disk. It has no scripts and needs no Sol: visitors press play. Everything in it is public once it is online.\n"
	if signed {
		readme += "catalog.json is the signed catalog, so anyone can check these files came from the artist key " + v.Artist + ".\n"
	}
	if err := put("README.txt", []byte(readme)); err != nil {
		return 0, err
	}
	done := map[string]bool{}
	add := func(m *record.Media) error {
		if m == nil || done[m.Hash] {
			return nil
		}
		done[m.Hash] = true
		f, _, err := n.blobs.Open(ctx, m.Hash)
		if err != nil {
			return sol.Errorf("not_found", "a published file is missing from this host")
		}
		defer f.Close()
		w, err := zw.CreateHeader(&zip.FileHeader{Name: shareFile(*m), Method: zip.Store, Modified: time.Unix(1704067200, 0)})
		if err != nil {
			return err
		}
		h := sha256.New()
		if _, err := io.Copy(io.MultiWriter(w, h), io.LimitReader(f, m.Size+1)); err != nil {
			return err
		}
		if record.HashBytes(h.Sum(nil)) != m.Hash {
			return sol.Errorf("conflict", "a published file changed on disk")
		}
		return nil
	}
	if err := add(c.Artwork); err != nil {
		return 0, err
	}
	for i := range c.Tracks {
		if err := add(&c.Tracks[i].Media); err != nil {
			return 0, err
		}
		if err := add(c.Tracks[i].Artwork); err != nil {
			return 0, err
		}
	}
	return len(c.Tracks), nil
}

// ExportShareTo writes the share page as a folder (path not existing yet) or, for a path ending
// in .zip, as a zip file. Only the local CLI may call it.
func (n *Node) ExportShareTo(ctx context.Context, path string) (map[string]any, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, sol.Errorf("bad_request", "give an absolute path")
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	count, err := n.ExportShare(ctx, zw)
	if err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	if strings.HasSuffix(path, ".zip") {
		if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
			return nil, err
		}
		return map[string]any{"zip": path, "tracks": count}, nil
	}
	if _, err := os.Stat(path); err == nil {
		return nil, sol.Errorf("conflict", "that folder already exists; choose a new one")
	}
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		return nil, err
	}
	for _, f := range zr.File {
		p := filepath.Join(path, filepath.FromSlash(f.Name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return nil, err
		}
		r, err := f.Open()
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			return nil, err
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			return nil, err
		}
	}
	return map[string]any{"folder": path, "page": filepath.Join(path, "index.html"), "tracks": count}, nil
}
