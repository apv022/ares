//go:build linux

package e2e

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/apv022/ares/internal/browsertest"
)

// Switching mid-song between This device and My Anchor on a computer, with real Sol devices
// and the page in a real browser (APV, Dec 24: "i will just use homelab on both my devices
// but i want there to be this ability to switch"). The same song carries on from the same
// place with the same Up next, playing; a like on one side shows on the other; with the
// Anchor off, This device keeps playing and My Anchor says why it can't open; once the
// Anchor is back, My Anchor opens where This device was. ARES_SHOTS saves each step.
func TestSwitchMidSong(t *testing.T) {
	solBin := os.Getenv("ARES_TEST_SOL")
	if solBin == "" {
		t.Skip("set ARES_TEST_SOL to a Sol executable")
	}
	exe := browsertest.Executable()
	if exe == "" {
		t.Skip("set ARES_CHROMIUM to a Chromium executable")
	}
	root, err := os.MkdirTemp("", "ares-switch-")
	if err != nil {
		t.Fatal(err)
	}
	var devs []*solDevice
	t.Cleanup(func() {
		for _, d := range devs {
			d.stop()
		}
		if t.Failed() {
			t.Logf("kept %s for the Sol logs", root)
			return
		}
		os.RemoveAll(root)
	})
	shots := os.Getenv("ARES_SHOTS")
	bundle := prepareBundle(t)
	laptop := &solDevice{t: t, who: "Laptop", root: root, bin: solBin}
	anchor := &solDevice{t: t, who: "Anchor", root: root, bin: solBin}
	devs = append(devs, laptop, anchor)
	// Fixed ports: the Anchor goes off and comes back.
	laptop.run("init", "--name", "Me", "--device", "Laptop", "--files", laptop.drive(), "--ui", freeAddr(t), "--listen", freeAddr(t), "--transport", "clearnet")
	laptop.start()
	anchor.run("init", "--join", "--device", "Anchor", "--files", anchor.drive(), "--ui", freeAddr(t), "--listen", freeAddr(t), "--transport", "clearnet")
	anchor.start()
	anchor.run("pair", laptop.run("invite", "--join"))
	makeAnchor(t, laptop, "Anchor")
	for _, d := range devs {
		d.run("app", "install", bundle)
		d.openAres()
	}
	work := filepath.Join(root, "work")
	os.MkdirAll(work, 0o700)
	ids := map[string]string{}
	songs := map[string][]byte{"Long Road": tone(t, work, "long-road.flac", "Long Road", 262, 90),
		"Second Song": tone(t, work, "second-song.flac", "Second Song", 392, 40)}
	addSong(t, anchor, "Long Road", songs["Long Road"], ids)
	addSong(t, anchor, "Second Song", songs["Second Song"], ids)
	// One library: the Anchor's songs reach the laptop's own Ares through Sol Drive.
	waitLong(t, "the Anchor's songs on the laptop", 4*time.Minute, func() bool {
		laptop.synced()
		lib := laptop.library()
		return lib["Long Road"].Available && lib["Second Song"].Available
	})
	lib := laptop.library()
	ref := func(title string) map[string]any {
		return map[string]any{"artist": lib[title].Artist, "track": lib[title].Track, "draft": sum(songs[title])}
	}
	laptop.do("session_save", map[string]any{"current": ref("Long Road"), "position_ms": 20000, "queue": []any{ref("Second Song")}, "played": []any{}})

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	b, err := browsertest.Launch(ctx, exe)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	p, err := b.NewPage(ctx, 1280, 800, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Go(ctx, laptop.run("open", "--print", "ares")); err != nil {
		t.Fatal(err)
	}
	origin := laptop.base
	eval := func(expr string, out any) {
		t.Helper()
		if err := p.Eval(ctx, expr, out); err != nil {
			t.Fatalf("%s: %v", expr, err)
		}
	}
	shot := func(name string) {
		if shots != "" {
			_ = p.Screenshot(ctx, filepath.Join(shots, "switch-"+name+".png"))
		}
	}
	type player struct {
		Listener bool
		Title    string
		At       float64
		Paused   bool
		Queue    string
		Note     string
	}
	read := func() player {
		var v player
		_ = p.Eval(ctx, `fetch('/api/state').then(r => r.json()).then(s => window.__st = s).catch(() => {}),
			fetch('/api/action/ares.listening', {method: 'POST', headers: {'X-Ares': '1', 'Content-Type': 'application/json'}, body: '{}'})
			  .then(r => r.json()).then(l => window.__q = ((l.session || {}).queue || []).map(v => v.title).join(', ')).catch(() => {}),
			({listener: !!(window.__st && window.__st.listener), title: (document.getElementById('np-title') || {}).textContent || '',
			  at: document.getElementById('seek').valueAsNumber / 1000 *
			    document.getElementById('t-dur').textContent.split(':').reduce((n, d) => n * 60 + Number(d), 0),
			  paused: !document.body.classList.contains('is-playing'),
			  queue: window.__q || '',
			  note: (document.getElementById('s-home-note') || {}).textContent || ''})`, &v)
		return v
	}
	waitPlayer := func(what string, limit time.Duration, ok func(player) bool) player {
		t.Helper()
		var last player
		end := time.Now().Add(limit)
		for {
			last = read()
			if ok(last) {
				return last
			}
			if time.Now().After(end) {
				shot("failed")
				t.Logf("laptop listening: %.600s", laptop.do("listening", map[string]any{}))
				var errs any
				_ = p.Eval(ctx, `JSON.stringify([window.__errs, localStorage.getItem('ares-handoff')])`, &errs)
				t.Logf("page errors: %v", errs)
				t.Fatalf("%s: the page shows %+v", what, last)
			}
			time.Sleep(250 * time.Millisecond)
		}
	}
	_ = p.InitScript(ctx, `window.__errs = []; addEventListener('error', e => window.__errs.push(e.message)); addEventListener('unhandledrejection', e => window.__errs.push(String(e.reason && e.reason.message || e.reason)))`)
	if err := p.WaitFor(ctx, `location.origin === `+jsString(origin)+` && document.querySelector('#s-home-anchor')`, 30*time.Second); err != nil {
		t.Fatal(err)
	}
	eval(`localStorage.setItem('ares-home', 'device'); location.reload()`, nil)
	time.Sleep(500 * time.Millisecond)
	waitPlayer("This device with Long Road at 0:20", 30*time.Second, func(v player) bool {
		return !v.Listener && v.Title == "Long Road" && v.At >= 19.5 && v.At < 22
	})
	eval(`document.getElementById('pp').click()`, nil)
	playing := waitPlayer("Long Road playing on This device", 15*time.Second, func(v player) bool { return !v.Paused && v.At > 20.5 })
	shot("1-device-playing")
	t.Logf("This device: Long Road playing at %.1fs", playing.At)

	// To My Anchor, mid-song.
	time.Sleep(2 * time.Second)
	before := read()
	click := time.Now()
	eval(`window.__st = null; document.getElementById('s-home-anchor').click()`, nil)
	time.Sleep(300 * time.Millisecond)
	on := waitPlayer("Long Road carrying on through My Anchor", 60*time.Second, func(v player) bool {
		return v.Listener && v.Title == "Long Road" && !v.Paused && v.At >= before.At-0.5 && contains(v.Queue, "Second Song")
	})
	gap := time.Since(click)
	if on.At > before.At+gap.Seconds()+2 {
		t.Fatalf("My Anchor jumped ahead: left at %.1fs, %.1fs later it is at %.1fs", before.At, gap.Seconds(), on.At)
	}
	if !contains(on.Queue, "Second Song") {
		t.Fatalf("Up next on My Anchor: %q", on.Queue)
	}
	shot("2-anchor-playing")
	t.Logf("to My Anchor: left This device at %.1fs, playing again on the Anchor at %.1fs, %.1fs after the click; Up next has Second Song", before.At, on.At, gap.Seconds())

	// A like on My Anchor shows on This device.
	alib := anchor.library()
	anchor.do("like", map[string]any{"artist": alib["Second Song"].Artist, "track": alib["Second Song"].Track, "liked": true})
	liked := time.Now()

	// Back to This device, mid-song.
	time.Sleep(3 * time.Second)
	before = read()
	click = time.Now()
	eval(`window.__st = null; document.getElementById('s-home-device').click()`, nil)
	time.Sleep(300 * time.Millisecond)
	back := waitPlayer("Long Road carrying on on This device", 60*time.Second, func(v player) bool {
		return !v.Listener && v.Title == "Long Road" && !v.Paused && v.At >= before.At-0.5 && contains(v.Queue, "Second Song")
	})
	gap = time.Since(click)
	if back.At > before.At+gap.Seconds()+2 || !contains(back.Queue, "Second Song") {
		t.Fatalf("This device after My Anchor: left at %.1fs, now %+v", before.At, back)
	}
	shot("3-device-again")
	t.Logf("to This device: left My Anchor at %.1fs, playing again on the laptop at %.1fs, %.1fs after the click", before.At, back.At, gap.Seconds())
	waitLong(t, "the like from My Anchor on This device", 3*time.Minute, func() bool {
		laptop.synced()
		return laptop.library()["Second Song"].Liked
	})
	t.Logf("the like made on My Anchor showed on This device %.0fs later", time.Since(liked).Seconds())

	// The Anchor goes off: This device keeps playing, My Anchor says why it can't open.
	anchor.stop()
	time.Sleep(2 * time.Second)
	still := waitPlayer("This device still playing with the Anchor off", 10*time.Second, func(v player) bool { return !v.Listener && !v.Paused })
	eval(`document.getElementById('s-home-anchor').click()`, nil)
	off := waitPlayer("My Anchor saying the Anchor is off", 90*time.Second, func(v player) bool {
		return !v.Listener && v.Note != "" && contains(v.Note, "Anchor")
	})
	if off.Paused {
		t.Fatalf("This device stopped playing when My Anchor couldn't open: %+v", off)
	}
	shot("4-anchor-off")
	t.Logf("Anchor off: This device kept playing (%.1fs → %.1fs) and My Anchor said: %s", still.At, off.At, off.Note)

	// The Anchor is back: My Anchor opens where This device is.
	anchor.start()
	anchor.openAres()
	waitLong(t, "the laptop seeing the Anchor online", 2*time.Minute, func() bool {
		st := laptop.synced()
		a, _ := st["anchor"].(map[string]any)
		return a != nil && a["online"] == true
	})
	before = read()
	click = time.Now()
	eval(`window.__st = null; document.getElementById('s-home-anchor').click()`, nil)
	time.Sleep(300 * time.Millisecond)
	again := waitPlayer("My Anchor again, where This device was", 90*time.Second, func(v player) bool {
		return v.Listener && v.Title == "Long Road" && !v.Paused && v.At >= before.At-0.5
	})
	shot("5-anchor-back")
	t.Logf("Anchor back: My Anchor opened at %.1fs (This device was at %.1fs), %.1fs after the click", again.At, before.At, time.Since(click).Seconds())
}

func contains(s, sub string) bool { return strings.Contains(s, sub) }
