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
	other, _ := filepath.Abs("../../fixtures/audio/first-light.ogg")
	third, _ := filepath.Abs("../../fixtures/audio/harbor-drift.mp3")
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
 ytsearch8:*) echo '%[1]s' ;;
 'https://music.youtube.com/search?q=karma+polise#songs'|'https://music.youtube.com/search?q=karma+police#songs')
   echo '{"entries":[{"id":"aaaaaaaaaaa","title":"Karma Police","artist":"Radiohead"}]}' ;;
 'https://music.youtube.com/search?q=drake#songs'|'https://music.youtube.com/search?q=Drake#songs')
   echo '{"entries":[{"id":"ddddddddddd","title":"Hotline Bling","artist":"Drake"},{"id":"eeeeeeeeeee","title":"Gods Plan","artist":"Drake"}]}' ;;
 https://music.youtube.com/search*) echo '{"entries":[]}' ;;
 'https://music.youtube.com/watch?v=eeeeeeeeeee&list=RDAMVMeeeeeeeeeee')
   echo '{"entries":[{"id":"eeeeeeeeeee","title":"Gods Plan","artist":"Drake"},{"id":"fffffffffff","title":"Passionfruit","channel":"Drake - Topic"}]}' ;;
 'https://music.youtube.com/watch?v=eeeeeeeeeee')
   mkdir -p 'NA - NA'; cp %[5]q 'NA - NA/NA Gods Plan.mp3'
   echo eeeeeeeeeee ;;
 'https://music.youtube.com/watch?v=ddddddddddd')
   mkdir -p 'NA - NA'; cp %[4]q 'NA - NA/NA Hotline Bling.ogg'
   echo ddddddddddd ;;
 'https://music.youtube.com/watch?v=aaaaaaaaaaa')
   mkdir -p 'NA - NA'; cp %[2]q 'NA - NA/NA Karma Police.flac'; cp %[3]q 'NA - NA/NA Karma Police.jpg'
   echo aaaaaaaaaaa ;;
 *) exit 2 ;;
esac
`, entries, src, thumb, other, third)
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
		// The YouTube Music result for the same song joins the index row instead of repeating it.
		check(`!document.querySelector('#results').dataset.loading && [...document.querySelectorAll('#results .trow.result .t1')].filter(x=>x.textContent==='Karma Police').length===1`)
		if size.name == "phone" {
			// Tap the song: yt-dlp finds the matching upload, it is saved, and it plays.
			run(`[...document.querySelectorAll('#results .trow.result')].find(r=>r.querySelector('.t1').textContent==='Karma Police').querySelector('.trow-main').click()`)
			check(`!document.querySelector('#audio').paused && document.querySelector('#audio').currentTime>0 && document.querySelector('#audio').src.includes('/api/owned/')`)
			check(`document.querySelector('#now-title')?.textContent.includes('Karma Police') || document.body.textContent.includes('Karma Police')`)
			if l := n.Locals(); len(l) != 1 || l[0].Recording != mbKarma || l[0].Artwork == nil {
				t.Fatalf("saved file: %+v", l)
			}
			// The expanded player's menu must actually expose the album.
			// A changed hash under a still-modal player is a failed navigation.
			run(`document.querySelector('#p-cover').click(); document.querySelector('#np-more').click()`)
			check(`[...document.querySelectorAll('#menu button')].some(b=>b.textContent==='Go to album')`)
			run(`[...document.querySelectorAll('#menu button')].find(b=>b.textContent==='Go to album').click()`)
			check(`location.hash==='#idx-album/` + mbOKC + `' && !document.querySelector('dialog[open]') && document.querySelector('#artist h1')?.textContent==='OK Computer'`)
			run(`window.aresBack()`)
			check(`!document.querySelector('#search').hidden`)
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
		if size.name == "desktop" {
			// Save album saves the songs not saved yet on the host, one after another; the
			// Library shows how far it got and offers to try failed songs again.
			check(`document.querySelector('#artist [data-save-title]') && !document.querySelector('#artist [data-save-title]').disabled`)
			run(`document.querySelector('#artist [data-save-title]').click()`)
			var job SaveAllJob
			for i := 0; i < 300; i++ {
				if jobs := n.SaveAllJobs(); len(jobs) == 1 && !jobs[0].Running {
					job = jobs[0]
					break
				}
				time.Sleep(100 * time.Millisecond)
			}
			if job.Total != 2 || job.Saved+len(job.Failed) != 2 {
				var dump string
				_ = p.Eval(ctx, `document.querySelector("#artist [data-save-title]")?.outerHTML + " toast: " + document.querySelector("#toast")?.textContent`, &dump)
				t.Fatalf("save album run: %+v %+v %v %s", job, n.SaveAllJobs(), p.Errors, dump)
			}
			if len(job.Failed) > 0 {
				check(`document.querySelector('#save-runs .save-run')?.textContent.includes('Try again')`)
			}
			shot("save-album")
			run(`location.hash='#library'`)
			check(`!document.querySelector('#library').hidden`)
			shot("save-runs")
			run(`history.back()`)
			check(`location.hash==='#idx-album/` + mbOKC + `'`)
		}
		run(`window.aresBack()`)
		check(`location.hash==='#idx-artist/` + mbRadiohead + `'`)
		if size.name == "phone" {
			// With the mini player showing, the last thing on the search page
			// must scroll clear of the player bar so it can be tapped.
			run(`location.hash='#search'`)
			check(`!document.querySelector('#search').hidden && !document.querySelector('#player').hidden`)
			run(`scrollTo(0, document.documentElement.scrollHeight); document.querySelectorAll('main, #search').forEach(e=>e.scrollTop=e.scrollHeight)`)
			var got string
			_ = p.Eval(ctx, `(()=>{const s=document.querySelector('#results > :last-child').getBoundingClientRect(), b=document.querySelector('#player').getBoundingClientRect(); return s.top+'..'+s.bottom+' player '+b.top+' scroller '+document.scrollingElement.scrollHeight+'/'+innerHeight})()`, &got)
			t.Log("extras", got)
			check(`(()=>{const s=document.querySelector('#results > :last-child').getBoundingClientRect(), b=document.querySelector('#player').getBoundingClientRect(); return s.bottom>0 && s.bottom<=b.top})()`)
			// An artist the index doesn't know still gets songs, straight from YouTube Music,
			// and tapping one saves and plays it.
			run(`document.querySelector('#q').value='drake';document.querySelector('#search-form').requestSubmit()`)
			check(`!document.querySelector('#results').dataset.loading && [...document.querySelectorAll('#results .trow.result')].some(r=>r.querySelector('.t1').textContent==='Hotline Bling' && r.dataset.source==='yt')`)
			shot("youtube")
			// A heart on a song that isn't saved yet saves it and likes that one copy.
			run(`[...document.querySelectorAll('#results .trow.result')].find(r=>r.querySelector('.t1').textContent==='Gods Plan').querySelector('.like').click()`)
			liked := false
			for i := 0; i < 50 && !liked; i++ {
				time.Sleep(100 * time.Millisecond)
				for _, l := range n.Locals() {
					liked = liked || l.Source == "youtube:eeeeeeeeeee" && l.Liked
				}
			}
			if !liked {
				t.Fatal("liking an unsaved song did not save and like it", n.Locals())
			}
			run(`[...document.querySelectorAll('#results .trow.result')].find(r=>r.querySelector('.t1').textContent==='Hotline Bling').querySelector('.trow-main').click()`)
			check(`!document.querySelector('#audio').paused && document.querySelector('#audio').src.includes('/api/owned/') && document.querySelector('#now-title')?.textContent.includes('Hotline Bling')`)
			// When Up next runs out, autoplay continues with YouTube Music's radio for the song.
			run(`[...document.querySelectorAll('#results .trow.result')].find(r=>r.querySelector('.t1').textContent==='Gods Plan').querySelector('.trow-main').click()`)
			check(`!document.querySelector('#audio').paused && document.querySelector('#now-title')?.textContent.includes('Gods Plan')`)
			run(`document.querySelector('#now-playing').showModal(); document.querySelector('#np-queue').click()`)
			check(`[...document.querySelectorAll('.queue-panel .qrow .t1')].some(x=>x.textContent==='Passionfruit')`)
			run(`document.querySelector('#now-playing').close()`)
			// With the index unreachable, search says so instead of "nothing found".
			n.mbIndex().base = "http://127.0.0.1:9"
			run(`document.querySelector('#q').value='zzqx';document.querySelector('#search-form').requestSubmit()`)
			check(`!document.querySelector('#results').dataset.loading && document.querySelector('#results').textContent.includes('Search didn’t work this time') && !document.querySelector('#results').textContent.includes('Nothing found')`)
		}
		_ = p
	}
}
