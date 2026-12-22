package node

import (
	"context"
	"fmt"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/apv022/ares/internal/browsertest"
)

// Opening the full player with a tap on the mini player must not seek: the tap used to fall
// through to the full player's seek bar, which opened under the finger, and jump the song.
func TestOpeningFullPlayerKeepsPosition(t *testing.T) {
	exe := browsertest.Executable()
	if exe == "" || testing.Short() {
		t.Skip("set ARES_CHROMIUM")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	n := songsFixture(t)
	srv := httptest.NewServer(n.PrivateHandler(PrivateOptions{Listener: true, Token: "test"}))
	defer srv.Close()
	b, err := browsertest.Launch(ctx, exe)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	p, err := b.NewPage(ctx, 360, 732, true)
	if err != nil {
		t.Fatal(err)
	}
	if err = p.Go(ctx, srv.URL+"/login?token=test"); err != nil {
		t.Fatal(err)
	}
	check := func(q string) {
		t.Helper()
		if err := p.WaitFor(ctx, q, 8*time.Second); err != nil {
			t.Fatal(q, err, p.Errors)
		}
	}
	var rect struct{ X, Y, W, H float64 }
	measure := func(q string) {
		t.Helper()
		if err := p.Eval(ctx, `(()=>{const r=document.querySelector(`+"`"+q+"`"+`).getBoundingClientRect();return {X:r.x,Y:r.y,W:r.width,H:r.height}})()`, &rect); err != nil {
			t.Fatal(err)
		}
	}
	check(`document.querySelector('#bottom-nav [data-tab=search]')`)
	_ = p.Eval(ctx, `document.querySelector('#bottom-nav [data-tab=search]').click();document.querySelector('#q').value='Low Tide';document.querySelector('#search-form').requestSubmit()`, nil)
	check(`[...document.querySelectorAll('#results .trow.result .t2')].filter(x=>x.textContent.startsWith('YouTube Music')).length===2`)
	_ = p.Eval(ctx, `[...document.querySelectorAll('#results .trow.result')].find(r=>r.querySelector('.t2').textContent.startsWith('YouTube Music')).querySelector('.trow-main').click()`, nil)
	check(`!document.querySelector('#audio').paused && document.querySelector('#audio').currentTime>0.3`)
	// Find where the full player's seek bar sits, then tap the mini player at that height
	// (and in the middle, where the bug landed) when the two overlap.
	_ = p.Eval(ctx, `document.querySelector('#audio').pause();document.querySelector('#audio').currentTime=1`, nil)
	_ = p.Eval(ctx, `document.querySelector('#now-playing').showModal()`, nil)
	measure("#np-seek")
	seekY := rect.Y + rect.H/2
	_ = p.Eval(ctx, `document.querySelector('#now-playing').close()`, nil)
	measure("#p-left")
	y := rect.Y + rect.H/2
	if seekY >= rect.Y && seekY <= rect.Y+rect.H {
		y = seekY
	}
	x := 180.0
	var before float64
	_ = p.Eval(ctx, `document.querySelector('#audio').currentTime`, &before)
	if err := p.Tap(ctx, x, y); err != nil {
		t.Fatal(err)
	}
	check(`document.querySelector('#now-playing').open`)
	time.Sleep(600 * time.Millisecond)
	// Tap again on the full player where the seek bar is, as a finger lifting late would.
	var after float64
	_ = p.Eval(ctx, `document.querySelector('#audio').currentTime`, &after)
	if after-before > 1 || before-after > 1 {
		t.Fatalf("opening the full player moved playback from %.1fs to %.1fs (tap at %.0f,%.0f; seek bar at y=%.0f)", before, after, x, y, seekY)
	}
	// Closing it again must not seek either.
	_ = p.Eval(ctx, `document.querySelector('#np-close').click()`, nil)
	check(`!document.querySelector('#now-playing').open`)
	_ = p.Eval(ctx, `document.querySelector('#audio').currentTime`, &after)
	if after-before > 1 || before-after > 1 {
		t.Fatal(fmt.Sprintf("closing the full player moved playback to %.1fs", after))
	}

	// Back (Android's gesture calls aresBack; the browser's button fires popstate): close the
	// open sheet first, then step back through screens, and only then report nothing left.
	_ = p.Eval(ctx, `document.querySelector('#p-expand').click()`, nil)
	check(`document.querySelector('#now-playing').open`)
	var handled bool
	_ = p.Eval(ctx, `window.aresBack()`, &handled)
	check(`!document.querySelector('#now-playing').open && location.hash==='#search'`)
	_ = p.Eval(ctx, `document.querySelector('#bottom-nav [data-tab=library]').click()`, nil)
	check(`location.hash==='#library' && !document.querySelector('#library').hidden`)
	_ = p.Eval(ctx, `window.aresBack()`, &handled)
	check(`location.hash==='#search' && !document.querySelector('#search').hidden`)
	_ = p.Eval(ctx, `window.aresBack()`, &handled)
	check(`location.hash==='#home' && !document.querySelector('#home').hidden`)
	_ = p.Eval(ctx, `window.aresBack()`, &handled)
	if !handled {
		t.Log("back at the first screen leaves the app")
	} else {
		t.Fatal("back at the first screen should report nothing left")
	}
}
