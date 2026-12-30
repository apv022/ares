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

// The full player on a phone fills the screen, under the status and navigation bars, with
// its buttons clear of them (APV, Dec 25). The Android app tells the page the bars' heights
// as --safe-top and --safe-bottom; this sets them as a Pixel 9a's would be.
func TestPlayerFillsPhoneScreen(t *testing.T) {
	exe := browsertest.Executable()
	if exe == "" {
		t.Skip("set ARES_CHROMIUM")
	}
	n := openTestNode(t)
	importFixture(t, n, "Made Up Song.wav", beepWAV(t))
	srv := httptest.NewServer(n.PrivateHandler(PrivateOptions{Token: "test"}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	b, err := browsertest.Launch(ctx, exe)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	p, err := b.NewPage(ctx, 411, 923, true) // Pixel 9a: 1080 by 2424 at 2.625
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
	if err := p.WaitFor(ctx, `document.querySelector('#library .trow .trow-main')`, 15*time.Second); err != nil {
		t.Fatal(err, p.Errors)
	}
	_ = p.Eval(ctx, `document.documentElement.style.setProperty('--safe-top', '42px'); document.documentElement.style.setProperty('--safe-bottom', '24px');
		document.querySelector('#library .trow .trow-main').click()`, nil)
	if err := p.WaitFor(ctx, `document.querySelector('#audio').currentTime > 0.1`, 10*time.Second); err != nil {
		t.Fatal(err, p.Errors)
	}
	_ = p.Eval(ctx, `document.querySelector('#audio').pause(); document.querySelector('#now-playing').showModal()`, nil)
	time.Sleep(700 * time.Millisecond)
	var g struct {
		Top, Bottom, Height, Inner, Head, Pad float64
	}
	if err := p.Eval(ctx, `(() => { const d = document.querySelector('#now-playing').getBoundingClientRect(), i = document.querySelector('.np-inner'),
		h = document.querySelector('.np-head').getBoundingClientRect(), cs = getComputedStyle(i);
		return { top: d.top, bottom: d.bottom, height: innerHeight, inner: parseFloat(cs.paddingTop), head: h.top, pad: parseFloat(cs.paddingBottom) }; })()`, &g); err != nil {
		t.Fatal(err)
	}
	if g.Top != 0 || g.Bottom != g.Height {
		t.Fatalf("the full player doesn't fill the screen: %+v", g)
	}
	if g.Inner < 42 || g.Head < 42 || g.Pad < 24 {
		t.Fatalf("the player's controls sit under the status or navigation bar: %+v", g)
	}
	if dir := os.Getenv("ARES_SHOTS"); dir != "" {
		_ = p.Screenshot(ctx, filepath.Join(dir, "player-pixel9a.png"))
		_ = p.Eval(ctx, `document.querySelector('#now-playing').close()`, nil)
		time.Sleep(400 * time.Millisecond)
		_ = p.Screenshot(ctx, filepath.Join(dir, "library-pixel9a.png"))
	}
}
