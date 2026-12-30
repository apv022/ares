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

// Swipe a song right to play it next, left to add it to Up next (APV, Dec 25); in Up next,
// swipe right to play it next and left to take it out. Scrolling up and down, and a swipe
// from the screen's edge (Android's back gesture), do nothing. The menu has Go to album or
// Go to single.
func TestSwipeToPlayNext(t *testing.T) {
	exe := browsertest.Executable()
	if exe == "" {
		t.Skip("set ARES_CHROMIUM")
	}
	n := openTestNode(t)
	for i, name := range []string{"Alpha Song.wav", "Bravo Song.wav", "Charlie Song.wav"} {
		d := toneWAV(30)           // The song must outlast the swipes and assertions.
		d[len(d)-2] ^= byte(i + 1) // three different files
		importFixture(t, n, name, d)
	}
	srv := httptest.NewServer(n.PrivateHandler(PrivateOptions{Token: "test"}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	b, err := browsertest.Launch(ctx, exe)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	p, err := b.NewPage(ctx, 411, 923, true)
	if err != nil {
		t.Fatal(err)
	}
	if err = p.Go(ctx, srv.URL+"/login?token=test"); err != nil {
		t.Fatal(err)
	}
	_ = p.Go(ctx, srv.URL+"/#library")
	if err := p.WaitFor(ctx, `document.querySelector('#history-on')`, 15*time.Second); err != nil {
		t.Fatal(err)
	}
	_ = p.Eval(ctx, `document.querySelector('[data-lib=saved]').click()`, nil)
	rows := `[...document.querySelectorAll('#library .trow')]`
	if err := p.WaitFor(ctx, rows+`.length >= 3`, 15*time.Second); err != nil {
		t.Fatal(err, p.Errors)
	}
	type box struct{ X, Y, W, H float64 }
	rowBox := func(title string) box {
		var r box
		_ = p.Eval(ctx, `(() => { const row = `+rows+`.find(r => r.textContent.includes(`+jsq(title)+`)); row.scrollIntoView({block: 'center'}); const b = row.getBoundingClientRect(); return {x: b.left, y: b.top, w: b.width, h: b.height}; })()`, &r)
		return r
	}
	wait := func(what, cond string) {
		t.Helper()
		if err := p.WaitFor(ctx, cond, 6*time.Second); err != nil {
			var toast string
			_ = p.Eval(ctx, `document.querySelector('#toast')?.textContent || ''`, &toast)
			t.Fatalf("%s: %v (toast %q)", what, err, toast)
		}
	}
	// Play Alpha, then swipe Bravo right: it plays next.
	_ = p.Eval(ctx, rows+`.find(r => r.textContent.includes('Alpha Song')).querySelector('.trow-main').click()`, nil)
	wait("Alpha playing", `document.querySelector('#audio').currentTime > 0.05`)
	r := rowBox("Bravo Song")
	if err := p.Touch(ctx, r.X+60, r.Y+r.H/2, r.X+60+160, r.Y+r.H/2+4); err != nil {
		t.Fatal(err)
	}
	wait("Bravo playing next", `document.querySelector('#toast').textContent.includes('Playing next: Bravo Song')`)
	// A scroll up and down over Charlie, and a swipe from the screen's left edge, do nothing.
	r = rowBox("Charlie Song")
	_ = p.Eval(ctx, `document.querySelector('#toast').textContent = ''`, nil)
	_ = p.Touch(ctx, r.X+80, r.Y+r.H/2, r.X+95, r.Y+r.H/2-120)
	_ = p.Touch(ctx, 4, r.Y+r.H/2, 180, r.Y+r.H/2)
	time.Sleep(500 * time.Millisecond)
	var toast string
	_ = p.Eval(ctx, `document.querySelector('#toast').textContent`, &toast)
	if toast != "" {
		t.Fatalf("a scroll or an edge swipe acted on a song: %q", toast)
	}
	// Swipe Charlie left: added to Up next, after Bravo.
	r = rowBox("Charlie Song")
	_ = p.Touch(ctx, r.X+r.W-90, r.Y+r.H/2, r.X+r.W-90-170, r.Y+r.H/2)
	wait("Charlie added", `document.querySelector('#toast').textContent.includes('Added to Up next: Charlie Song')`)
	// Up next: Bravo, Charlie. Swipe Charlie right: it plays next; swipe Bravo left: removed.
	_ = p.Eval(ctx, `document.querySelector('#now-playing').showModal(); document.querySelector('#np-queue').click()`, nil)
	q := `[...document.querySelectorAll('#now-playing .qrow')]`
	wait("Up next open", q+`.length === 2 && `+q+`[0].textContent.includes('Bravo')`)
	time.Sleep(500 * time.Millisecond) // the sheet settles
	qBox := func(title string) box {
		var r box
		_ = p.Eval(ctx, `(() => { const b = `+q+`.find(r => r.textContent.includes(`+jsq(title)+`)).querySelector('.txt').getBoundingClientRect(); return {x: b.left, y: b.top, w: b.width, h: b.height}; })()`, &r)
		return r
	}
	r = qBox("Charlie")
	_ = p.Touch(ctx, r.X+20, r.Y+r.H/2, r.X+20+150, r.Y+r.H/2)
	wait("Charlie first in Up next", q+`[0]?.textContent.includes('Charlie')`)
	r = qBox("Bravo")
	_ = p.Touch(ctx, r.X+r.W-20, r.Y+r.H/2, r.X+r.W-20-170, r.Y+r.H/2)
	wait("Bravo removed", q+`.length === 1 && `+q+`[0].textContent.includes('Charlie')`)
	if dir := os.Getenv("ARES_SHOTS"); dir != "" {
		_ = p.Screenshot(ctx, filepath.Join(dir, "up-next-pixel9a.png"))
	}
	// The menu of a saved song names its release.
	_ = p.Eval(ctx, `document.querySelector('#now-playing').close()`, nil)
	_ = p.Eval(ctx, rows+`.find(r => r.textContent.includes('Bravo Song')).querySelector('.icon-btn[aria-label^="More"]').click()`, nil)
	wait("Go to album or single", `[...document.querySelectorAll('.menu button, [role=menu] button')].some(b => /^Go to (album|single)$/.test(b.textContent.trim()))`)
}

func jsq(s string) string { return "'" + s + "'" }
