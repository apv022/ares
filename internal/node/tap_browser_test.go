package node

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/apv022/ares/internal/browsertest"
)

// A finger tap anywhere on a song row, its cover or its title plays it, on a phone-size page
// with touch, the way a person taps; the heart and the menu stay separate.
func TestFingerTapPlaysSongRowsInBrowser(t *testing.T) {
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
	p, err := b.NewPage(ctx, 390, 844, true)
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
			_ = p.Eval(ctx, `document.querySelector('#now-title')?.textContent+' | '+document.querySelector('#now-sub')?.textContent+' | '+document.querySelector('#results').innerText.slice(0,300)`, &dump)
			t.Fatal(q, err, p.Errors, dump)
		}
	}
	run := func(q string) {
		t.Helper()
		if err := p.Eval(ctx, q, nil); err != nil {
			t.Fatal(err)
		}
	}
	// tap taps the middle of the element sel finds, after scrolling it into view.
	tap := func(sel string) {
		t.Helper()
		var at struct{ X, Y float64 }
		if err := p.Eval(ctx, `(()=>{const e=`+sel+`; e.scrollIntoView({block:'center'}); const r=e.getBoundingClientRect(); return {X:r.left+r.width/2, Y:r.top+r.height/2}})()`, &at); err != nil {
			t.Fatal(sel, err)
		}
		if err := p.Tap(ctx, at.X, at.Y); err != nil {
			t.Fatal(err)
		}
	}
	row := func(title string) string {
		return `[...document.querySelectorAll('#results .trow.result')].find(r=>r.querySelector('.t1').textContent===` + "'" + title + "'" + `)`
	}
	check(`!document.querySelector('#search').hidden`)
	// Typed with the keyboard up, the way a phone searches.
	tap(`document.querySelector('#q')`)
	run(`document.querySelector('#q').value='drake'; document.querySelector('#q').dispatchEvent(new Event('input',{bubbles:true})); document.querySelector('#search-form').requestSubmit()`)
	check(`!document.querySelector('#results').dataset.loading && ` + row("Hotline Bling") + `?.dataset.source==='yt'`)
	tap(row("Hotline Bling") + `.querySelector('.t1')`)
	check(`!document.querySelector('#audio').paused && document.querySelector('#now-title')?.textContent.includes('Hotline Bling')`)
	tap(row("Gods Plan") + `.querySelector('.art')`)
	check(`!document.querySelector('#audio').paused && document.querySelector('#now-title')?.textContent.includes('Gods Plan')`)
}
