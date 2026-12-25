package node

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/apv022/ares/internal/browsertest"
)

// An index artist page opens from YouTube Music when the music index is down, slow or
// busy (Dec 25: Dion's page showed one song and a letter), and says so with a way to try
// again when YouTube Music doesn't know the artist either. Made-up names and pictures.
func TestArtistPageWithoutTheIndexInBrowser(t *testing.T) {
	exe := browsertest.Executable()
	if exe == "" || testing.Short() {
		t.Skip("set ARES_CHROMIUM")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	f := newFakeYTMArtists(t)
	known := true
	target, _ := url.Parse(f.srv.URL)
	pass := httputil.NewSingleHostReverseProxy(target)
	ytm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/search") {
			pass.ServeHTTP(w, r)
			return
		}
		b, _ := io.ReadAll(r.Body)
		var body struct{ Query string }
		_ = json.Unmarshal(b, &body)
		var rows []any
		if known {
			rows = append(rows, map[string]any{"musicResponsiveListItemRenderer": map[string]any{
				"navigationEndpoint": map[string]any{"browseEndpoint": map[string]any{"browseId": fakeArtist}},
				"thumbnail":          map[string]any{"musicThumbnailRenderer": map[string]any{"thumbnail": map[string]any{"thumbnails": []any{map[string]any{"url": "https://lh3.googleusercontent.com/madeup=w60-h60"}}}}},
				"flexColumns":        []any{map[string]any{"musicResponsiveListItemFlexColumnRenderer": map[string]any{"text": map[string]any{"runs": []any{map[string]any{"text": body.Query}}}}}},
			}})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"contents": map[string]any{"sectionListRenderer": map[string]any{"contents": []any{
			map[string]any{"musicShelfRenderer": map[string]any{"contents": rows}}}}}})
	}))
	defer ytm.Close()
	b, err := browsertest.Launch(ctx, exe)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	for _, tc := range []struct {
		name  string
		index http.HandlerFunc
		known bool
	}{
		{"index down", nil, true},
		{"index slow", func(w http.ResponseWriter, r *http.Request) { time.Sleep(20 * time.Second) }, true},
		{"index busy", func(w http.ResponseWriter, r *http.Request) { http.Error(w, "busy", 503) }, true},
		{"neither", func(w http.ResponseWriter, r *http.Request) { http.Error(w, "busy", 503) }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n, done := indexFixture(t)
			defer done()
			if _, err := n.SearchIndex(ctx, "radiohed karma", true); err != nil {
				t.Fatal(err)
			}
			mb := httptest.NewServer(tc.index)
			if tc.index == nil {
				mb.Close()
			} else {
				defer mb.Close()
			}
			n.mbIndex().base = mb.URL
			n.ytmURL = ytm.URL + "/"
			known = tc.known
			srv := httptest.NewServer(n.PrivateHandler(PrivateOptions{Listener: true, Token: "test"}))
			defer srv.Close()
			p, err := b.NewPage(ctx, 390, 844, true)
			if err != nil {
				t.Fatal(err)
			}
			began := time.Now()
			if err = p.Go(ctx, srv.URL+"/login?token=test#idx-artist/"+mbRadiohead); err != nil {
				t.Fatal(err)
			}
			check := func(q string) {
				t.Helper()
				if err := p.WaitFor(ctx, q, 15*time.Second); err != nil {
					var dump string
					_ = p.Eval(ctx, `location.hash+' | '+(document.querySelector('.view:not([hidden])')?.innerText||'').slice(0,400)`, &dump)
					t.Fatal(q, err, p.Errors, dump)
				}
			}
			if tc.known {
				check(`location.hash==='#yt-artist/` + fakeArtist + `' && document.querySelector('.artist-hero h1')?.textContent==='Fixture Artist' && document.querySelectorAll('#artist .shelf .card-tile').length>3`)
			} else {
				check(`document.querySelector('.artist-hero h1')?.textContent==='Radiohead' && [...document.querySelectorAll('#artist button')].some(b=>b.textContent==='Try again')`)
			}
			took := time.Since(began)
			t.Logf("%s: page filled in %v", tc.name, took.Round(100*time.Millisecond))
			if took > 6*time.Second {
				t.Fatalf("the page took %v", took)
			}
			if dir := os.Getenv("ARES_SHOTS"); dir != "" {
				_ = p.Screenshot(ctx, filepath.Join(dir, "artist-"+strings.ReplaceAll(tc.name, " ", "-")+".png"))
			}
		})
	}
}
