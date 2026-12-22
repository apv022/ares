package node

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/apv022/ares/internal/browsertest"
)

// indexFixture is a node with a fake MusicBrainz and a fake yt-dlp that finds Karma Police.
func indexFixture(t *testing.T) (*Node, func()) {
	t.Helper()
	t.Setenv("SOL_FILES", t.TempDir())
	n := openTestNode(t)
	var calls atomic.Int32
	mb := fakeMusicBrainz(t, &calls)
	n.mbIndex().base = mb.URL
	src, _ := filepath.Abs("../../fixtures/audio/low-tide.flac")
	thumb := filepath.Join(t.TempDir(), "thumb.jpg")
	writeTestJPEG(t, thumb, 160, 90)
	entries, _ := json.Marshal(map[string]any{"entries": []map[string]any{
		{"id": "ccccccccccc", "title": "Karma Police (Live)", "channel": "Radiohead", "duration": 280},
		{"id": "aaaaaaaaaaa", "title": "Karma Police", "channel": "Radiohead - Topic", "duration": 263},
	}})
	n.bundled = filepath.Join(t.TempDir(), "fixture")
	script := fmt.Sprintf(`#!/bin/sh
set -eu
for last; do :; done
case "$last" in
 ytsearch8:*) echo '%s' ;;
 'https://music.youtube.com/watch?v=aaaaaaaaaaa')
   mkdir -p 'NA - NA'; cp %q 'NA - NA/NA Karma Police.flac'; cp %q 'NA - NA/NA Karma Police.jpg'
   echo aaaaaaaaaaa ;;
 *) exit 2 ;;
esac
`, entries, src, thumb)
	if err := os.WriteFile(n.bundled, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return n, mb.Close
}

func TestIndexSearchPlayAndPagesInBrowser(t *testing.T) {
	exe := browsertest.Executable()
	if exe == "" || testing.Short() {
		t.Skip("set ARES_CHROMIUM")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	n, done := indexFixture(t)
	defer done()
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
				_ = p.Eval(ctx, `(async()=>{const r=await fetch('/api/cover/`+mbOKC+`');return location.hash+' | cover '+r.status+' '+r.headers.get('content-type')+' | imgs '+[...document.querySelectorAll('#results img')].map(i=>i.src+':'+i.complete+':'+i.naturalWidth).join(',')+' | '+document.querySelector('#results').innerText.slice(0,300)})()`, &dump)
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
		run(`document.querySelector('#q').value='radiohed';document.querySelector('#search-form').requestSubmit()`)
		check(`document.querySelector('.top-card .top-title')?.textContent==='Radiohead' && document.querySelectorAll('#results .trow.result').length>=1 && !document.querySelector('#results .skeleton-row')`)
		check(`!document.body.textContent.includes('I have permission') && document.documentElement.scrollWidth<=innerWidth`)
		run(`document.querySelector('#q').value='karma polise';document.querySelector('#search-form').requestSubmit()`)
		check(`[...document.querySelectorAll('#results .trow.result .t1')].some(x=>x.textContent==='Karma Police') && document.querySelector('#results .trow.result .art')`)
		run(`document.querySelector('#q').value='ok computer';document.querySelector('#search-form').requestSubmit()`)
		check(`[...document.querySelectorAll('#results .card-tile img, #results .trow img')].some(i=>i.src.includes('/api/cover/` + mbOKC + `') && i.complete && i.naturalWidth>0)`)
		shot("covers")
		run(`document.querySelector('#q').value='karma polise';document.querySelector('#search-form').requestSubmit()`)
		check(`[...document.querySelectorAll('#results .trow.result .t1')].some(x=>x.textContent==='Karma Police')`)
		shot("search")
		if size.name == "phone" {
			// Tap the song: yt-dlp finds the matching upload, it is saved, and it plays.
			run(`[...document.querySelectorAll('#results .trow.result')].find(r=>r.querySelector('.t1').textContent==='Karma Police').querySelector('.trow-main').click()`)
			check(`!document.querySelector('#audio').paused && document.querySelector('#audio').currentTime>0 && document.querySelector('#audio').src.includes('/api/owned/')`)
			check(`document.querySelector('#now-title')?.textContent.includes('Karma Police') || document.body.textContent.includes('Karma Police')`)
			if l := n.Locals(); len(l) != 1 || l[0].Recording != mbKarma || l[0].Artwork == nil {
				t.Fatalf("saved file: %+v", l)
			}
			// The artist in the player opens the index artist page.
			run(`document.querySelector('#now-sub').click()`)
			check(`location.hash==='#idx-artist/` + mbRadiohead + `' && document.querySelector('.artist-hero h1')?.textContent==='Radiohead'`)
		} else {
			run(`document.querySelector('.top-card button.primary, #results .card-tile .tile-main')?.click()`)
			run(`document.querySelector('#q').value='radiohead';document.querySelector('#search-form').requestSubmit()`)
			check(`document.querySelector('.top-card .top-title')?.textContent==='Radiohead'`)
			run(`document.querySelector('.top-card button.primary').click()`)
			check(`document.querySelector('.artist-hero h1')?.textContent==='Radiohead' && document.body.textContent.includes('OK Computer')`)
		}
		shot("artist")
		run(`[...document.querySelectorAll('#artist .card-tile .tile-main')].find(b=>b.textContent.includes('OK Computer')).click()`)
		check(`location.hash==='#idx-album/` + mbOKC + `' && document.querySelectorAll('#artist .trow').length===3 && document.querySelector('#artist .trow-num')`)
		shot("album")
		run(`window.aresBack()`)
		check(`location.hash==='#idx-artist/` + mbRadiohead + `'`)
		if size.name == "phone" {
			// With the mini player showing, the last thing on the search page
			// must scroll clear of the player bar so it can be tapped.
			run(`location.hash='#search'`)
			check(`!document.querySelector('#search').hidden && !document.querySelector('#player').hidden`)
			run(`scrollTo(0, document.documentElement.scrollHeight); document.querySelectorAll('main, #search').forEach(e=>e.scrollTop=e.scrollHeight)`)
			var got string
			_ = p.Eval(ctx, `(()=>{const s=document.querySelector('#search-extras summary').getBoundingClientRect(), b=document.querySelector('#player').getBoundingClientRect(); return s.top+'..'+s.bottom+' player '+b.top+' scroller '+document.scrollingElement.scrollHeight+'/'+innerHeight})()`, &got)
			t.Log("extras", got)
			check(`(()=>{const s=document.querySelector('#search-extras summary').getBoundingClientRect(), b=document.querySelector('#player').getBoundingClientRect(); return s.bottom>0 && s.bottom<=b.top})()`)
		}
		_ = p
	}
}
