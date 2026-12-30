package node

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/apv022/ares/internal/browsertest"
)

// The YouTube pill: a search finds nothing in the catalogs, the page offers all of YouTube,
// the pill lists uploads (a live stream shown as not savable), a tap plays and saves the
// upload under its own name, the Library shows it under From YouTube, and it can be renamed.
func TestYouTubePillInBrowser(t *testing.T) {
	exe := browsertest.Executable()
	if exe == "" || testing.Short() {
		t.Skip("set ARES_CHROMIUM")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	n := uploadsFixture(t)
	srv := httptest.NewServer(n.PrivateHandler(PrivateOptions{Listener: true, Token: "test"}))
	defer srv.Close()
	b, err := browsertest.Launch(ctx, exe)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	for _, size := range []struct {
		name  string
		w, h  int
		touch bool
	}{{"phone", 390, 844, true}, {"desktop", 1280, 860, false}} {
		p, err := b.NewPage(ctx, size.w, size.h, size.touch)
		if err != nil {
			t.Fatal(err)
		}
		if err = p.Go(ctx, srv.URL+"/login?token=test#search"); err != nil {
			t.Fatal(err)
		}
		check := func(q string) {
			t.Helper()
			if err := p.WaitFor(ctx, q, 10*time.Second); err != nil {
				var dump string
				_ = p.Eval(ctx, `location.hash+' | '+document.querySelector('#toast').textContent+' | album: '+document.querySelector('#library-album').validationMessage+' | '+document.querySelector('#library-list').innerText.slice(0,300)`, &dump)
				t.Fatal(size.name, q, err, p.Errors, dump)
			}
		}
		run := func(q string) {
			t.Helper()
			if err := p.Eval(ctx, q, nil); err != nil {
				t.Fatal(err)
			}
		}
		shot := func(name string) {
			if dir := os.Getenv("ARES_SHOTS"); dir != "" {
				_ = p.Screenshot(ctx, filepath.Join(dir, name+"-"+size.name+".png"))
			}
		}
		check(`!document.querySelector('#search').hidden`)
		run(`document.querySelector('#search-filter [data-filter=all]').click(); document.querySelector('#q').value='fixture opera';document.querySelector('#search-form').requestSubmit()`)
		check(`!document.querySelector('#results').dataset.loading && document.querySelector('#results .yt-offer button')`)
		shot("nothing-found")
		run(`document.querySelector('#results .yt-offer button').click()`)
		check(`document.querySelector('#search-filter [data-filter=youtube]').getAttribute('aria-pressed')==='true' && [...document.querySelectorAll('#results .trow')].length===3`)
		check(`document.querySelector('#results').textContent.includes('Live streams can’t be saved') && document.querySelector('#results').textContent.includes('vinyl rips 77') && document.documentElement.scrollWidth<=innerWidth`)
		shot("youtube-pill")
		if size.name == "desktop" {
			continue
		}
		run(`[...document.querySelectorAll('#results .trow')].find(r=>r.textContent.includes('vinyl rips 77')).querySelector('.trow-main').click()`)
		check(`!document.querySelector('#audio').paused && document.querySelector('#audio').src.includes('/api/owned/') && document.querySelector('#now-title')?.textContent.includes('Fixture Opera (Full Album, 1990)')`)
		if l := n.Locals(); len(l) != 1 || !l[0].Upload || l[0].Artist != "vinyl rips 77" || l[0].Album != "" {
			t.Fatalf("saved: %+v", l)
		}
		run(`location.hash='#library'`)
		check(`document.querySelector('#history-on')`)
		run(`document.querySelector('[data-lib=saved]').click()`)
		check(`!document.querySelector('#library').hidden && [...document.querySelectorAll('#collections .collection')].some(c=>c.textContent.includes('From YouTube'))`)
		run(`[...document.querySelectorAll('#collections .collection')].find(c=>c.textContent.includes('From YouTube')).click()`)
		check(`document.querySelector('[data-lib=uploads]').getAttribute('aria-pressed')==='true' && document.querySelectorAll('#library-list .trow').length===1`)
		shot("from-youtube")
		// Rename from the song's menu: title and artist change in the library and the file.
		run(`document.querySelector('#library-list .trow [aria-label^="More for"]').click()`)
		check(`[...document.querySelectorAll('.menu-item')].some(b=>b.textContent.includes('Edit title'))`)
		run(`[...document.querySelectorAll('.menu-item')].find(b=>b.textContent.includes('Edit title')).click()`)
		check(`document.querySelector('#library-editor').open && !document.querySelector('#library-song-title-row').hidden && document.querySelector('#library-song-title').value.includes('Fixture Opera')`)
		run(`document.querySelector('#library-song-title').value='Fixture Opera'; document.querySelector('#library-artist').value='The Fixture Project'; document.querySelector('#library-editor-form').requestSubmit()`)
		check(`!document.querySelector('#library-editor').open && document.querySelector('#library-list').textContent.includes('The Fixture Project')`)
		if l := n.Locals(); l[0].Title != "Fixture Opera" || l[0].Artist != "The Fixture Project" {
			t.Fatalf("renamed: %+v", l[0])
		}
		// A pasted YouTube link opens that upload.
		run(`location.hash='#search'`)
		run(`document.querySelector('#q').value='https://youtu.be/uploadDDDDD';document.querySelector('#search-form').requestSubmit()`)
		check(`document.querySelector('#search-filter [data-filter=youtube]').getAttribute('aria-pressed')==='true' && [...document.querySelectorAll('#results .trow')].some(r=>r.textContent.includes('Pasted Upload'))`)
	}
}
