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
	pic := filepath.Join(t.TempDir(), "pic.jpg")
	writeTestJPEG(t, pic, 120, 120)
	picture, _ := os.ReadFile(pic)
	n.thumbFake = func(string) ([]byte, error) { return picture, nil }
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
			_ = p.Eval(ctx, `document.querySelector('#now-title')?.textContent+' | '+document.querySelector('#now-sub')?.textContent+' | '+document.querySelector('#now-playing').outerHTML.slice(0,210)+' | '+document.querySelector('#results').innerText.slice(0,300)`, &dump)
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
	// The row stays this song after it is saved: it shows as playing, and its heart and the
	// player's heart are one heart, either way round.
	check(row("Hotline Bling") + `.classList.contains('playing')`)
	run(`document.getElementById('p-like').click()`)
	check(row("Hotline Bling") + `.querySelector('.like').getAttribute('aria-pressed')==='true'`)
	run(row("Hotline Bling") + `.querySelector('.like').click()`)
	check(`document.getElementById('p-like').getAttribute('aria-pressed')==='false' && ` + row("Hotline Bling") + `.querySelector('.like').getAttribute('aria-pressed')==='false'`)
	run(`document.getElementById('p-like').click()`)
	check(row("Hotline Bling") + `.querySelector('.like').getAttribute('aria-pressed')==='true'`)
	// Search again: the fresh rows know it too.
	run(`document.querySelector('#search-form').requestSubmit()`)
	check(`!document.querySelector('#results').dataset.loading && ` + row("Hotline Bling") + `?.querySelector('.like').getAttribute('aria-pressed')==='true' && ` + row("Hotline Bling") + `.classList.contains('playing')`)
	// A search result plays with its radio after it, not the rest of the results.
	check(`document.getElementById('np-from').textContent==='Radio · Hotline Bling'`)
	tap(row("Gods Plan") + `.querySelector('.art')`)
	check(`!document.querySelector('#audio').paused && document.querySelector('#now-title')?.textContent.includes('Gods Plan')`)
	// Every song listed shows a cover (its saved copy's or its YouTube picture), never the
	// placeholder alone: search rows, the queue with radio's picks, the mini player.
	hasCover := func(sel string) string {
		return `[...document.querySelectorAll('` + sel + `')].every(a=>a.querySelector('img[src]'))`
	}
	check(hasCover(`#results .trow.result .art`) + ` && document.querySelectorAll('#results .trow.result .art').length>0`)
	check(`document.querySelector('#p-cover img[src]')`)
	run(`document.getElementById('p-expand').click(); document.getElementById('np-queue').click()`)
	check(`[...document.querySelectorAll('#np-panel .qrow .t1')].some(x=>x.textContent==='Passionfruit') && ` + hasCover(`#np-panel .qrow .art, #np-panel .q-now .art`))
	run(`document.getElementById('now-playing').close()`)
	// In the Library, a finger tap on a saved song plays it too, and its heart matches.
	run(`document.querySelector('#bottom-nav [data-tab=library]').click()`)
	lrow := `[...document.querySelectorAll('#library-list .trow')].find(r=>r.textContent.includes('Hotline Bling'))`
	check(lrow + ` && ` + lrow + `.querySelector('.like').getAttribute('aria-pressed')==='true'`)
	check(hasCover(`#library-list .trow .art`))
	tap(lrow + `.querySelector('.t1')`)
	check(`document.body.classList.contains('is-playing') && document.querySelector('#t-cur').textContent==='0:01' && document.querySelector('#now-title')?.textContent.includes('Hotline Bling') && ` + lrow + `.classList.contains('playing')`)
	// The mini player follows a finger up into the full player, and the full player follows
	// a finger down and closes.
	var mini struct{ X, Y float64 }
	if err := p.Eval(ctx, `(()=>{const r=document.querySelector('#player .p-meta').getBoundingClientRect(); return {X:r.left+r.width/2, Y:r.top+r.height/2}})()`, &mini); err != nil {
		t.Fatal(err)
	}
	if err := p.Touch(ctx, mini.X, mini.Y, mini.X, 120); err != nil {
		t.Fatal(err)
	}
	check(`document.getElementById('now-playing').open && !document.getElementById('now-playing').classList.contains('moving')`)
	// Reopen at the earliest possible moment. The dialog's open attribute
	// changes synchronously, but its close event runs in a later task.
	run(`(()=>{
		const player=document.getElementById('now-playing');
		const watch=new MutationObserver(()=>{
			if (player.open) return;
			watch.disconnect();
			window.sawPlayerClose=true;
			document.getElementById('p-expand').click();
		});
		watch.observe(player,{attributes:true,attributeFilter:['open']});
	})()`)
	if err := p.Touch(ctx, 195, 300, 195, 760); err != nil {
		t.Fatal(err)
	}
	check(`window.sawPlayerClose && document.getElementById('now-playing').open`)
	// The previous slide must be gone. A short pull stays open.
	time.Sleep(400 * time.Millisecond)
	if err := p.Touch(ctx, 195, 300, 195, 360); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	const visible = `document.getElementById('now-playing').open && getComputedStyle(document.getElementById('now-playing')).transform==='none'`
	check(visible)
	// System Back can close the dialog during the dismissal animation.
	// Its old timer must not shut the reopened player.
	run(`document.getElementById('np-close').click(); document.getElementById('now-playing').close(); document.getElementById('p-expand').click()`)
	time.Sleep(500 * time.Millisecond)
	check(visible)
}
