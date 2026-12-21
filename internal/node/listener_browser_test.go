package node

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/apv022/ares/internal/browsertest"
	"github.com/apv022/ares/internal/media"
)

// TestListenerFlowsInBrowser drives the private player in headless Chromium against real
// nodes on loopback: search and play, like, queue editing, next and previous, shuffle and
// repeat, speed, sleep timer, lyrics, radio, history, swipe-to-skip, the desktop queue sidebar,
// session resume without autoplay and Studio. Set ARES_CHROMIUM to a Chromium executable to run
// it; it is skipped otherwise. This is a browser at phone and desktop sizes, not an Android test.
func TestListenerFlowsInBrowser(t *testing.T) {
	exe := browsertest.Executable()
	if exe == "" || testing.Short() {
		t.Skip("set ARES_CHROMIUM to run the browser test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()

	yes := true
	publish := func(name string, files []struct {
		file, title, credit string
		lyrics              string
	}) (*Node, string) {
		n := openTestNode(t)
		mode := ModeCreator
		if _, err := n.SetSettings(SettingsInput{Mode: &mode, AllowLocal: &yes}); err != nil {
			t.Fatal(err)
		}
		srv := httptest.NewServer(n.MediaHandler())
		t.Cleanup(srv.Close)
		cover, err := os.Open("../../fixtures/art/cover.png")
		if err != nil {
			t.Fatal(err)
		}
		art, err := n.UploadArtwork(ctx, cover, "cover.png")
		cover.Close()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := n.SetProfile(ProfileInput{Name: &name, Artwork: &art.Hash, Endpoints: []string{srv.URL}, Discoverable: &yes}); err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			data, err := os.ReadFile(filepath.Join("../../fixtures/audio", f.file))
			if err != nil {
				t.Fatal(err)
			}
			if f.lyrics != "" {
				if data, err = media.WithFLACComments(data, "LYRICS="+f.lyrics); err != nil {
					t.Fatal(err)
				}
			}
			tr, err := n.UploadAudio(ctx, bytes.NewReader(data), f.file)
			if err != nil {
				t.Fatal(err)
			}
			args, _ := json.Marshal(map[string]any{"id": tr.ID, "title": f.title, "visibility": "published",
				"credits": []map[string]string{{"name": f.credit, "role": "producer"}}})
			if _, err := n.Call(ctx, "ares.track_edit", args, false); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := n.Publish(ctx, false); err != nil {
			t.Fatal(err)
		}
		return n, srv.URL
	}
	type file = struct {
		file, title, credit string
		lyrics              string
	}
	ember, emberURL := publish("Ember Lines", []file{
		{"low-tide.flac", "Low Tide", "Ivo Lent", "[00:00.20]Low tide line one\n[00:02.00]Low tide line two"},
		{"first-light.ogg", "First Light", "Sana Oduya", ""},
	})
	_, harborURL := publish("Glass Harbor", []file{{"harbor-drift.mp3", "Harbor Drift", "Ivo Lent", ""}, {"beep.wav", "Beep", "Mara Quill", ""}})

	listener := openTestNode(t)
	if _, err := listener.SetSettings(SettingsInput{AllowLocal: &yes}); err != nil {
		t.Fatal(err)
	}
	for _, link := range []string{emberURL, harborURL} {
		if _, err := listener.FollowLink(ctx, link); err != nil {
			t.Fatal(err)
		}
	}
	ui := httptest.NewServer(listener.PrivateHandler(PrivateOptions{Token: "browser-test-token"}))
	defer ui.Close()

	b, err := browsertest.Launch(ctx, exe)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	p, err := b.NewPage(ctx, 390, 844, true)
	if err != nil {
		t.Fatal(err)
	}
	step := func(what string, fn func() error) {
		t.Helper()
		if err := fn(); err != nil {
			t.Fatalf("%s: %v (page errors: %v)", what, err, p.Errors)
		}
	}
	js := func(expr string) error { return p.Eval(ctx, expr, nil) }
	wait := func(cond string) error { return p.WaitFor(ctx, cond, 15*time.Second) }
	str := func(expr string) string { var s string; _ = p.Eval(ctx, expr, &s); return s }
	click := func(sel string) error { return js(fmt.Sprintf("document.querySelector(%q).click()", sel)) }
	menuItem := func(label string) error {
		return js(fmt.Sprintf("[...document.querySelectorAll('#menu .menu-item')].find(b => b.textContent.startsWith(%q)).click()", label))
	}
	search := func(q string) error {
		if err := js(fmt.Sprintf("document.querySelector('[data-tab=search]').click(); $q = document.getElementById('q'); $q.value = %q; document.getElementById('search-form').requestSubmit()", q)); err != nil {
			return err
		}
		return wait("document.querySelector('#results .trow-main')")
	}
	title := func() string { return str("document.getElementById('now-title').textContent") }
	queueTitles := func() string {
		return str("[...document.querySelectorAll('#np-panel .qrow .t1')].map(e => e.textContent).join('|')")
	}

	step("load the player", func() error {
		if err := p.Go(ctx, ui.URL+"/login?token=browser-test-token"); err != nil {
			return err
		}
		if err := wait("document.querySelector('.shelf')"); err != nil {
			return err
		}
		dup := str("(() => { const seen = new Set(), d = []; for (const e of document.querySelectorAll('[id]')) { if (seen.has(e.id)) d.push(e.id); seen.add(e.id); } return d.join(','); })()")
		if dup != "" {
			return fmt.Errorf("duplicate element ids: %s", dup)
		}
		return nil
	})
	step("search and play", func() error {
		if err := search("Low Tide"); err != nil {
			return err
		}
		if err := click("#results .result-sec .trow-main"); err != nil {
			return err
		}
		if err := wait("!document.getElementById('audio').paused && document.getElementById('audio').currentTime > 0.2 && document.getElementById('now-title').textContent === 'Low Tide'"); err != nil {
			return err
		}
		// The cover shows in the player and tints it.
		return wait("document.querySelector('#p-cover img') && document.querySelector('#p-cover img').naturalWidth > 0 && document.documentElement.style.getPropertyValue('--cover') !== ''")
	})
	step("like from the player", func() error {
		if err := click("#p-like"); err != nil {
			return err
		}
		if err := wait("document.getElementById('p-like').getAttribute('aria-pressed') === 'true'"); err != nil {
			return err
		}
		for _, it := range listener.Library() {
			if it.Title == "Low Tide" && it.Liked {
				return nil
			}
		}
		return fmt.Errorf("like not stored on the host: %+v", listener.Library())
	})
	step("add to queue and play next from track menus", func() error {
		if err := search("Harbor Drift"); err != nil {
			return err
		}
		if err := js("[...document.querySelectorAll('#results .trow')].find(r => r.textContent.includes('Harbor Drift')).querySelector('[aria-label^=\"More for\"]').click()"); err != nil {
			return err
		}
		if err := menuItem("Add to queue"); err != nil {
			return err
		}
		if err := search("First Light"); err != nil {
			return err
		}
		if err := js("[...document.querySelectorAll('#results .trow')].find(r => r.textContent.includes('First Light')).querySelector('[aria-label^=\"More for\"]').click()"); err != nil {
			return err
		}
		if err := menuItem("Play next"); err != nil {
			return err
		}
		return wait("document.getElementById('queue-count').textContent === '2'")
	})
	step("reorder and inspect Up next in the full player", func() error {
		if err := click("#p-expand"); err != nil {
			return err
		}
		if err := click("#np-queue"); err != nil {
			return err
		}
		if got := queueTitles(); got != "First Light|Harbor Drift" {
			return fmt.Errorf("queue %q", got)
		}
		if err := js("document.querySelector('#np-panel .qrow [data-act=Later]').click()"); err != nil {
			return err
		}
		if got := queueTitles(); got != "Harbor Drift|First Light" {
			return fmt.Errorf("after reorder %q", got)
		}
		return wait("document.activeElement && document.activeElement.dataset.act")
	})
	step("next and previous", func() error {
		if err := click("#np-next"); err != nil {
			return err
		}
		if err := wait("document.getElementById('now-title').textContent === 'Harbor Drift'"); err != nil {
			return err
		}
		if err := click("#np-prev"); err != nil {
			return err
		}
		if err := wait("document.getElementById('now-title').textContent === 'Low Tide'"); err != nil {
			return err
		}
		if got := queueTitles(); got != "Harbor Drift|First Light" {
			return fmt.Errorf("previous lost the queue: %q", got)
		}
		return nil
	})
	step("repeat, shuffle and speed", func() error {
		for _, want := range []string{"all", "one", "off"} {
			if err := click("#np-repeat"); err != nil {
				return err
			}
			if got := str("document.getElementById('np-repeat').dataset.mode"); got != want {
				return fmt.Errorf("repeat %q, want %q", got, want)
			}
		}
		if err := click("#np-shuffle"); err != nil {
			return err
		}
		if str("document.getElementById('np-shuffle').getAttribute('aria-pressed')") != "true" {
			return fmt.Errorf("shuffle not on")
		}
		if err := click("#np-shuffle"); err != nil {
			return err
		}
		if got := queueTitles(); got != "Harbor Drift|First Light" {
			return fmt.Errorf("shuffle off did not restore the order: %q", got)
		}
		if err := click("#np-speed"); err != nil {
			return err
		}
		if err := menuItem("1.5×"); err != nil {
			return err
		}
		return wait("document.getElementById('audio').playbackRate === 1.5")
	})
	step("lyrics from the artist's verified FLAC", func() error {
		if err := click("#np-lyrics"); err != nil {
			return err
		}
		if err := wait("document.querySelectorAll('#np-panel .lyric').length === 2"); err != nil {
			return err
		}
		return wait("document.querySelector('#np-panel .lyric.on')")
	})
	step("sleep timer stops at the end of the track", func() error {
		if err := click("#np-sleep"); err != nil {
			return err
		}
		if err := menuItem("End of this track"); err != nil {
			return err
		}
		if err := js("$a = document.getElementById('audio'); $a.currentTime = Math.max(0, $a.duration - 0.6); $a.play()"); err != nil {
			return err
		}
		if err := wait("document.getElementById('audio').paused && document.getElementById('audio').ended"); err != nil {
			return err
		}
		if title() != "Low Tide" {
			return fmt.Errorf("sleep timer advanced to %q", title())
		}
		return nil
	})
	step("radio from the catalogs on this host", func() error {
		if err := click("#np-radio"); err != nil {
			return err
		}
		if err := click("#np-queue"); err != nil {
			return err
		}
		// Harbor Drift (shared credit) and First Light are already queued, so radio adds Beep.
		return wait("[...document.querySelectorAll('#np-panel .qrow')].some(e => e.textContent.includes('Beep') && e.textContent.includes('From an artist you follow')) && document.getElementById('np-from').textContent.startsWith('Radio')")
	})
	step("lyrics unavailable state for an Ogg track", func() error {
		if err := js("[...document.querySelectorAll('#np-panel .qrow')].find(r => r.textContent.includes('First Light')).querySelector('[data-act=\"Play now\"]').click()"); err != nil {
			return err
		}
		if err := wait("document.getElementById('now-title').textContent === 'First Light'"); err != nil {
			return err
		}
		if err := click("#np-lyrics"); err != nil {
			return err
		}
		return wait("document.querySelector('#np-panel .empty') && document.querySelector('#np-panel .empty').textContent.includes('no lyrics field')")
	})
	step("history records plays on the host", func() error {
		if err := wait("document.getElementById('audio').currentTime > 3.2"); err != nil {
			return err
		}
		if err := js("document.getElementById('np-close').click(); document.querySelector('[data-tab=library]').click()"); err != nil {
			return err
		}
		if err := wait("document.querySelector('[data-lib=history]')"); err != nil {
			return err
		}
		if err := click("[data-lib=history]"); err != nil {
			return err
		}
		return wait("[...document.querySelectorAll('#library-list .trow .t1')].map(e => e.textContent).includes('Low Tide')")
	})
	step("swipe left on the mini player skips", func() error {
		before := title()
		var r struct{ X, Y, W float64 }
		if err := p.Eval(ctx, "(() => { const b = document.getElementById('p-left').getBoundingClientRect(); return {x: b.x, y: b.y + b.height / 2, w: b.width}; })()", &r); err != nil {
			return err
		}
		if err := p.Touch(ctx, r.X+r.W*0.8, r.Y, r.X+r.W*0.1, r.Y); err != nil {
			return err
		}
		return wait(fmt.Sprintf("document.getElementById('now-title').textContent !== %q", before))
	})
	var saved struct {
		Title string
		Count string
	}
	step("session resumes paused after reload", func() error {
		if err := js("document.getElementById('audio').pause()"); err != nil {
			return err
		}
		time.Sleep(900 * time.Millisecond) // the session save is debounced
		if err := p.Eval(ctx, "({title: document.getElementById('now-title').textContent, count: document.getElementById('queue-count').textContent})", &saved); err != nil {
			return err
		}
		if err := p.Go(ctx, ui.URL+"/"); err != nil {
			return err
		}
		if err := wait("document.getElementById('now-title').textContent !== ''"); err != nil {
			return err
		}
		time.Sleep(700 * time.Millisecond)
		var after struct {
			Title, Count string
			Paused       bool
			Speed        float64
		}
		if err := p.Eval(ctx, "({title: document.getElementById('now-title').textContent, count: document.getElementById('queue-count').textContent, paused: document.getElementById('audio').paused, speed: document.getElementById('audio').playbackRate})", &after); err != nil {
			return err
		}
		if after.Title != saved.Title || after.Count != saved.Count || !after.Paused || after.Speed != 1.5 {
			return fmt.Errorf("resumed %+v, saved %+v", after, saved)
		}
		return nil
	})

	// Desktop: the queue opens as a sidebar next to the content, and Studio is intact.
	d, err := b.NewPage(ctx, 1280, 800, false)
	if err != nil {
		t.Fatal(err)
	}
	phone := p
	p = d
	step("desktop queue sidebar", func() error {
		if err := p.Go(ctx, ui.URL+"/#library"); err != nil {
			return err
		}
		if err := wait("document.getElementById('now-title').textContent !== ''"); err != nil {
			return err
		}
		if err := click("#open-queue"); err != nil {
			return err
		}
		if err := wait("!document.getElementById('side').hidden && document.querySelectorAll('#side .qrow').length > 0"); err != nil {
			return err
		}
		var w float64
		if err := p.Eval(ctx, "document.getElementById('side').getBoundingClientRect().width", &w); err != nil || w < 300 {
			return fmt.Errorf("sidebar width %v %v", w, err)
		}
		return nil
	})
	studio := httptest.NewServer(ember.PrivateHandler(PrivateOptions{Token: "studio-token"}))
	defer studio.Close()
	step("studio still hosts and publishes", func() error {
		if err := p.Go(ctx, studio.URL+"/login?token=studio-token"); err != nil {
			return err
		}
		if err := wait("!document.querySelector('.rail [data-tab=studio]').hidden"); err != nil {
			return err
		}
		if err := click(".rail [data-tab=studio]"); err != nil {
			return err
		}
		if err := wait("document.querySelectorAll('#tracks .track-edit').length === 2 && document.getElementById('pub-state').textContent.startsWith('Published: 2 tracks')"); err != nil {
			return err
		}
		return nil
	})
	for _, pg := range []*browsertest.Page{phone, d} {
		pg.Drain()
		if errs := strings.Join(pg.Errors, "; "); errs != "" {
			t.Fatalf("page errors: %s", errs)
		}
	}
}
