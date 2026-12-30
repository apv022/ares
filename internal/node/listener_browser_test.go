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
	no := false
	// Autoplay is on by default; the queue steps below expect Up next to stay as they leave it,
	// and a later step turns autoplay on to check it.
	if _, err := listener.SetSettings(SettingsInput{AllowLocal: &yes, Autoplay: &no}); err != nil {
		t.Fatal(err)
	}
	for _, link := range []string{emberURL, harborURL} {
		if _, err := listener.FollowLink(ctx, link); err != nil {
			t.Fatal(err)
		}
	}
	// A downloader and a search program in yt-dlp syntax, both fakes that stay on this machine.
	wav, err := os.ReadFile("../../fixtures/audio/beep.wav")
	if err != nil {
		t.Fatal(err)
	}
	wav[len(wav)-1] ^= 0x55 // a file no catalog here publishes
	found := filepath.Join(t.TempDir(), "found.wav")
	if err := os.WriteFile(found, wav, 0o644); err != nil {
		t.Fatal(err)
	}
	dl := writeScript(t, `out=""
while [ $# -gt 0 ]; do case "$1" in -o) out="$2"; shift 2;; --) break;; *) shift;; esac; done
p=$(printf '%s' "$out" | sed -e 's/%(artist,uploader)s/Open Tape/' -e 's/%(album,playlist_title)s/NA/' -e 's/%(track_number)02d/NA/' -e 's/%(title)s/Found Song/' -e 's/%(ext)s/wav/')
mkdir -p "$(dirname "$p")" && cp "`+found+`" "$p"
`)
	if _, err := ember.SetLocalPaths(nil, &dl); err != nil {
		t.Fatal(err)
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
		// What the person queued; the song played from search also queues its radio.
		return str("[...document.querySelectorAll('#np-panel .qrow:not(.auto) .t1')].map(e => e.textContent).join('|')")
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
		return wait("document.querySelector('#p-cover img') && document.querySelector('#p-cover img').naturalWidth > 0 && document.documentElement.style.getPropertyValue('--cover-r') !== ''")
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
		// The song played from search started its radio; clear radio's picks first so Up
		// next holds only what this step adds.
		if err := js("document.getElementById('p-expand').click(); document.getElementById('np-queue').click(); document.querySelector('#np-panel .q-clear').click(); document.getElementById('now-playing').close()"); err != nil {
			return err
		}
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
		return wait("Number(document.getElementById('queue-count').textContent) >= 2")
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
		if err := wait("document.activeElement && document.activeElement.dataset.act"); err != nil {
			return err
		}
		// Drag the second row up by its grip, twice: the order swaps and swaps back.
		drag := `(() => { const rows = document.querySelectorAll('#np-panel .qrow'); const g = rows[1].querySelector('.grip'); const r = g.getBoundingClientRect(); const y = r.y + r.height / 2, h = rows[1].getBoundingClientRect().height;
			g.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true, cancelable: true, clientX: r.x + 4, clientY: y, pointerId: 7, button: 0, isPrimary: true }));
			document.dispatchEvent(new PointerEvent('pointermove', { bubbles: true, clientX: r.x + 4, clientY: y - h, pointerId: 7 }));
			document.dispatchEvent(new PointerEvent('pointerup', { bubbles: true, clientX: r.x + 4, clientY: y - h, pointerId: 7 })); })()`
		if err := js(drag); err != nil {
			return err
		}
		if got := queueTitles(); got != "First Light|Harbor Drift" {
			return fmt.Errorf("after drag %q", got)
		}
		if err := js(drag); err != nil {
			return err
		}
		if got := queueTitles(); got != "Harbor Drift|First Light" {
			return fmt.Errorf("after second drag %q", got)
		}
		return nil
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
		if err := wait("document.querySelector('#np-panel .lyric.on')"); err != nil {
			return err
		}
		// On a phone the lyrics open in a sheet over the player, and the line being sung
		// also shows above the seek bar.
		if err := wait("document.querySelector('.np-sheet:not([hidden]) #np-panel') && document.getElementById('np-line').textContent === document.querySelector('#np-panel .lyric.on').textContent"); err != nil {
			return fmt.Errorf("%v: line %q", err, str("document.getElementById('np-line').textContent"))
		}
		return nil
	})
	step("sleep timer stops at the end of the track", func() error {
		if err := click("#np-sleep"); err != nil {
			return err
		}
		if err := menuItem("End of this track"); err != nil {
			return err
		}
		if err := js("$a = document.getElementById('audio'); $a.currentTime = Math.max(0, $a.duration - 3); $a.play()"); err != nil {
			return err
		}
		// The last 10 seconds fade out before it pauses.
		if err := wait("!document.getElementById('audio').ended && document.getElementById('audio').volume < 0.5"); err != nil {
			return fmt.Errorf("fade: %v (volume %s)", err, str("String(document.getElementById('audio').volume)"))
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
		// Radio opens its own mix and replaces the pending list.
		if err := wait("document.querySelector('#np-queue').getAttribute('aria-pressed')==='true' && !document.querySelector('#np-panel .qrow:not(.auto)')"); err != nil {
			return err
		}
		return wait("[...document.querySelectorAll('#np-panel .qrow')].some(e => e.textContent.includes('Beep') && e.textContent.includes('From an artist you follow')) && document.getElementById('np-from').textContent.startsWith('Radio')")
	})
	step("lyrics unavailable state for an Ogg track without them", func() error {
		if err := js("[...document.querySelectorAll('#np-panel .qrow')].find(r => r.textContent.includes('First Light')).querySelector('[data-act=\"Play now\"]').click()"); err != nil {
			return err
		}
		if err := wait("document.getElementById('now-title').textContent === 'First Light'"); err != nil {
			return err
		}
		if err := click("#np-lyrics"); err != nil {
			return err
		}
		return wait("document.querySelector('#np-panel .empty') && /did not embed lyrics|Download on host/.test(document.querySelector('#np-panel .empty').textContent)")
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
	step("played tracks are kept in the library folder", func() error {
		if err := click("[data-lib=downloads]"); err != nil {
			return err
		}
		if err := wait("!document.getElementById('get-music').hidden && [...document.querySelectorAll('#library-list .trow')].some(r => r.textContent.includes('Low Tide') && r.textContent.includes('Kept'))"); err != nil {
			return err
		}
		if _, err := os.Stat(filepath.Join(listener.LibraryDir(), "Ember Lines", "Singles", "Low Tide.flac")); err != nil {
			return fmt.Errorf("kept file: %v", err)
		}
		return nil
	})
	step("drop an audio file to import it, then play it", func() error {
		// A short silent WAV built in the page, dropped on the Add music area.
		if err := js(`(() => {
			const n = 16000, b = new ArrayBuffer(44 + n), v = new DataView(b);
			const w = (o, s) => [...s].forEach((c, i) => v.setUint8(o + i, c.charCodeAt(0)));
			w(0, 'RIFF'); v.setUint32(4, 36 + n, true); w(8, 'WAVE'); w(12, 'fmt '); v.setUint32(16, 16, true);
			v.setUint16(20, 1, true); v.setUint16(22, 1, true); v.setUint32(24, 8000, true); v.setUint32(28, 16000, true);
			v.setUint16(32, 2, true); v.setUint16(34, 16, true); w(36, 'data'); v.setUint32(40, n, true);
			const dt = new DataTransfer(); dt.items.add(new File([b], 'Tape Loop.wav', { type: 'audio/wav' }));
			document.getElementById('drop').dispatchEvent(new DragEvent('drop', { dataTransfer: dt, bubbles: true, cancelable: true }));
		})()`); err != nil {
			return err
		}
		if err := wait("[...document.querySelectorAll('#library-list .trow')].some(r => r.textContent.includes('Tape Loop') && r.textContent.includes('Imported'))"); err != nil {
			return err
		}
		if err := js("[...document.querySelectorAll('#library-list .trow')].find(r => r.textContent.includes('Tape Loop')).querySelector('.trow-main').click()"); err != nil {
			return err
		}
		return wait("document.getElementById('now-title').textContent === 'Tape Loop' && document.getElementById('audio').currentTime > 0.2")
	})
	step("listener library settings without operator imports", func() error {
		if err := click("#open-settings-top"); err != nil {
			return err
		}
		if err := wait("document.getElementById('settings').open && document.getElementById('s-keep').checked && document.getElementById('s-fetchers').hidden && document.getElementById('s-torrents').hidden"); err != nil {
			return err
		}
		if err := wait("/^Ares \\d+\\.\\d+\\.\\d+, running on .+\\.$/.test(document.getElementById('s-about').textContent)"); err != nil {
			return fmt.Errorf("%v: %q", err, str("document.getElementById('s-about').textContent"))
		}
		if err := click("#s-format [data-format=lossless]"); err != nil {
			return err
		}
		if err := wait("document.querySelector('#s-format [data-format=lossless]').getAttribute('aria-pressed') === 'true'"); err != nil {
			return err
		}
		if listener.Config().KeepFormat != KeepLossless {
			return fmt.Errorf("FLAC only not saved")
		}
		if err := click("#s-format [data-format=any]"); err != nil {
			return err
		}
		return js("document.getElementById('settings').close()")
	})
	step("listening stats, the clock and a playlist from them", func() error {
		if err := js("document.getElementById('settings').open && document.getElementById('settings').close(); document.querySelector('[data-tab=library]').click()"); err != nil {
			return err
		}
		if err := wait("document.querySelector('[data-lib=stats]')"); err != nil {
			return err
		}
		if err := click("[data-lib=stats]"); err != nil {
			return err
		}
		if err := wait("!document.getElementById('stats').hidden && document.querySelector('#stats .stats-hero .big') && Number(document.querySelector('#stats .stats-hero .big').textContent.replace(/[^0-9.]/g, '')) > 0"); err != nil {
			return fmt.Errorf("%v: %s", err, str("document.getElementById('stats').textContent.slice(0, 400)"))
		}
		if err := wait("[...document.querySelectorAll('#stats .rank .t1')].length > 0 && document.querySelectorAll('#stats .bars.hours i').length === 24 && document.querySelector('#stats .bars.hours i.peak') && document.querySelectorAll('#stats .trait').length >= 4"); err != nil {
			return fmt.Errorf("%v: %s", err, str("document.getElementById('stats').textContent.slice(0, 600)"))
		}
		if err := js("[...document.querySelectorAll('#stats button')].find(b => b.textContent === 'On repeat').click()"); err != nil {
			return err
		}
		if err := wait("document.getElementById('toast').textContent.startsWith('Saved “On repeat”')"); err != nil {
			return fmt.Errorf("%v: toast %q", err, str("document.getElementById('toast').textContent"))
		}
		for _, pl := range listener.Playlists() {
			if pl.Name == "On repeat" && len(pl.Tracks) > 0 {
				return nil
			}
		}
		return fmt.Errorf("On repeat playlist not saved")
	})
	step("playback settings, private session and autoplay", func() error {
		if err := click("#open-settings-top"); err != nil {
			return err
		}
		if err := wait("document.getElementById('settings').open && !document.getElementById('s-autoplay').checked && document.getElementById('s-gapless').checked && document.getElementById('s-normalize').checked"); err != nil {
			return err
		}
		if err := js("{ const r = document.getElementById('s-cf'); r.value = '3'; r.dispatchEvent(new Event('input')); r.dispatchEvent(new Event('change')) }"); err != nil {
			return err
		}
		if err := wait("document.getElementById('s-cf-out').textContent === '3 s' && document.getElementById('s-cf').getAttribute('aria-valuetext') === '3 seconds'"); err != nil {
			return err
		}
		if err := click("#s-private"); err != nil {
			return err
		}
		if err := wait("document.getElementById('s-private-note').textContent.startsWith('On until')"); err != nil {
			return err
		}
		if listener.Listening()["private_until"] == nil {
			return fmt.Errorf("private session not on the host")
		}
		if err := click("#s-private"); err != nil {
			return err
		}
		if err := click("#s-autoplay"); err != nil {
			return err
		}
		if err := wait("!document.getElementById('s-private').checked && document.getElementById('s-autoplay').checked"); err != nil {
			return err
		}
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(50 * time.Millisecond) {
			c := listener.Config()
			if c.CrossfadeS == 3 && c.Autoplay && listener.Listening()["private_until"] == nil {
				break
			}
			if time.Now().After(deadline) {
				return fmt.Errorf("settings not saved: %+v", c)
			}
		}
		if err := js("document.getElementById('settings').close()"); err != nil {
			return err
		}
		// Play the last track of a search with nothing queued: autoplay fills Up next with radio.
		if err := search("Harbor Drift"); err != nil {
			return err
		}
		if err := js("document.querySelector('#results .trow-main').click()"); err != nil {
			return err
		}
		if err := wait("document.getElementById('now-title').textContent === 'Harbor Drift' && Number(document.getElementById('queue-count').textContent || 0) > 0"); err != nil {
			return fmt.Errorf("%v: queue %q", err, str("document.getElementById('queue-count').textContent"))
		}
		// With a 3 s crossfade the next track starts, fading in, before Harbor Drift (10 s) ends.
		if err := js("document.getElementById('audio').currentTime = 5.5"); err != nil {
			return err
		}
		if err := wait("document.getElementById('now-title').textContent !== 'Harbor Drift' && document.getElementById('audio').volume < 0.95"); err != nil {
			return fmt.Errorf("crossfade: %v (volume %s)", err, str("String(document.getElementById('audio').volume)"))
		}
		if err := click("#open-settings-top"); err != nil {
			return err
		}
		if err := js("{ const r = document.getElementById('s-cf'); r.value = '0'; r.dispatchEvent(new Event('change')) }"); err != nil {
			return err
		}
		if err := wait("document.getElementById('s-cf-out').textContent === 'Off' && document.getElementById('s-cf').getAttribute('aria-valuetext') === 'Off'"); err != nil {
			return err
		}
		if err := js("document.getElementById('settings').close()"); err != nil {
			return err
		}
		_, err := listener.SetSettings(SettingsInput{Autoplay: &no})
		return err
	})
	step("search history and suggestions", func() error {
		if err := js("{ document.querySelector('[data-tab=search]').click(); const q = document.getElementById('q'); q.value = ''; q.focus(); q.dispatchEvent(new Event('input')) }"); err != nil {
			return err
		}
		if err := wait("!document.getElementById('search-suggest').hidden && document.getElementById('search-suggest').textContent.includes('Recent searches') && document.getElementById('search-suggest').textContent.includes('Harbor Drift')"); err != nil {
			return fmt.Errorf("%v: %s", err, str("document.getElementById('search-suggest').textContent"))
		}
		if err := js("{ const q = document.getElementById('q'); q.value = 'glass'; q.dispatchEvent(new Event('input')) }"); err != nil {
			return err
		}
		if err := wait("[...document.querySelectorAll('#search-suggest .sugg')].some(b => b.textContent.includes('Glass Harbor'))"); err != nil {
			return fmt.Errorf("%v: %s", err, str("document.getElementById('search-suggest').textContent"))
		}
		if err := js("[...document.querySelectorAll('#search-suggest .sugg')].find(b => b.textContent.includes('Glass Harbor')).click()"); err != nil {
			return err
		}
		return wait("document.getElementById('search-suggest').hidden && document.querySelector('#results .trow-main')")
	})
	step("swipe left on the mini player skips", func() error {
		// Make sure something is queued after whatever the steps above left playing.
		if err := js("document.querySelector('[data-tab=library]').click()"); err != nil {
			return err
		}
		if err := wait("document.querySelector('[data-lib=saved]')"); err != nil {
			return err
		}
		if err := click("[data-lib=saved]"); err != nil {
			return err
		}
		if err := wait("[...document.querySelectorAll('#library-list button')].some(b => b.textContent === 'Queue all')"); err != nil {
			return err
		}
		if err := js("[...document.querySelectorAll('#library-list button')].find(b => b.textContent === 'Queue all').click()"); err != nil {
			return err
		}
		if err := wait("Number(document.getElementById('queue-count').textContent || 0) > 0"); err != nil {
			return err
		}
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
		if err := click("[data-lib=saved]"); err != nil {
			return err
		}
		// Fill Up next from the saved tracks so the sidebar has rows whatever the phone left playing.
		if err := wait("[...document.querySelectorAll('#library-list button')].some(b => b.textContent === 'Queue all')"); err != nil {
			return err
		}
		if err := js("[...document.querySelectorAll('#library-list button')].find(b => b.textContent === 'Queue all').click()"); err != nil {
			return err
		}
		if err := click("#open-queue"); err != nil {
			return err
		}
		if err := wait("!document.getElementById('side').hidden && document.querySelectorAll('#side .qrow').length > 0"); err != nil {
			return fmt.Errorf("%v; side: %s", err, str("document.getElementById('now-title').textContent + ' | ' + document.getElementById('side').hidden + ' | ' + document.getElementById('side').textContent.slice(0, 300)"))
		}
		var w float64
		if err := p.Eval(ctx, "document.getElementById('side').getBoundingClientRect().width", &w); err != nil || w < 300 {
			return fmt.Errorf("sidebar width %v %v", w, err)
		}
		// The desktop volume slider sets the player's volume and is remembered in this browser.
		if err := js("{ const v = document.getElementById('vol'); v.value = '40'; v.dispatchEvent(new Event('input')) }"); err != nil {
			return err
		}
		if err := wait("document.getElementById('audio').volume <= 0.41 && localStorage.getItem('ares-volume') === '0.4'"); err != nil {
			return err
		}
		return js("{ const v = document.getElementById('vol'); v.value = '100'; v.dispatchEvent(new Event('input')) }")
	})
	// The Android app's media bridge: a stand-in records what the page sends, and the system's
	// buttons arrive through aresNativeControl. (The real MediaSession side runs on Android only.)
	step("android media bridge gets state and sends buttons back", func() error {
		if err := p.InitScript(ctx, "window.__native = []; window.AresNative = { update: (j) => window.__native.push(JSON.parse(j)), stop: () => window.__native.push({stopped: true}) };"); err != nil {
			return err
		}
		if err := p.Go(ctx, ui.URL+"/?app=android#library"); err != nil {
			return err
		}
		if err := wait("document.getElementById('now-title').textContent !== '' && window.__native.length > 0"); err != nil {
			return err
		}
		if err := js("window.aresNativeControl('play')"); err != nil {
			return err
		}
		if err := wait("window.__native.some(s => s.playing && s.title === document.getElementById('now-title').textContent && s.duration_ms > 0 && s.can_next)"); err != nil {
			return fmt.Errorf("%v: %s", err, str("JSON.stringify(window.__native.slice(-2))"))
		}
		before := title()
		if err := js("window.aresNativeControl('next')"); err != nil {
			return err
		}
		if err := wait(fmt.Sprintf("document.getElementById('now-title').textContent !== %q && window.__native.some(s => s.title === document.getElementById('now-title').textContent)", before)); err != nil {
			return err
		}
		if err := js("window.aresNativeControl('seek:1500')"); err != nil {
			return err
		}
		if err := wait("Math.abs(document.getElementById('audio').currentTime - 1.5) < 0.6"); err != nil {
			return err
		}
		if err := js("window.aresNativeControl('pause')"); err != nil {
			return err
		}
		return wait("document.getElementById('audio').paused && window.__native[window.__native.length - 1].playing === false")
	})
	studio := httptest.NewServer(ember.PrivateHandler(PrivateOptions{Token: "studio-token"}))
	defer studio.Close()
	step("studio still hosts and publishes", func() error {
		if err := p.Go(ctx, studio.URL+"/login?token=studio-token"); err != nil {
			return err
		}
		if err := wait("!document.querySelector('#s-open-studio').hidden"); err != nil {
			return err
		}
		if err := click("#s-open-studio"); err != nil {
			return err
		}
		if err := wait("document.querySelectorAll('#tracks .track-edit').length === 2 && document.getElementById('pub-state').textContent.startsWith('Published: 2 tracks')"); err != nil {
			return err
		}
		return nil
	})
	step("no external discovery program", func() error { return wait("!document.querySelector('#find-form')") })
	for _, pg := range []*browsertest.Page{phone, d} {
		pg.Drain()
		if errs := strings.Join(pg.Errors, "; "); errs != "" {
			t.Fatalf("page errors: %s", errs)
		}
	}
}

// The official 1080 × 2340 reference normalized at 3x leaves a 360 × 732
// viewport after simulated 24dp system bars. Test geometry in CSS pixels.
func TestPhoneListenerInBrowser(t *testing.T) {
	exe := browsertest.Executable()
	if exe == "" || testing.Short() {
		t.Skip("set ARES_CHROMIUM")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	n := openTestNode(t)
	enableOperatorImports(t, n)
	f, err := os.Open("../../fixtures/audio/vbr.mp3")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	result, err := n.ImportUpload(ctx, f, "Night song.mp3")
	if err != nil {
		t.Fatal(err)
	}
	song := result.Imported[0]
	ref := QueueRef{Artist: n.ArtistID(), Track: song.ID, Draft: song.Hash}
	if _, err = n.SaveSession(Session{Current: &ref, Speed: 1, Repeat: "off"}, false); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(n.PrivateHandler(PrivateOptions{Listener: true, Token: "phone-test"}))
	defer srv.Close()
	b, err := browsertest.Launch(ctx, exe)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	for _, size := range [][2]int{{360, 732}, {320, 520}, {412, 864}, {732, 312}} {
		t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
			p, e := b.NewPage(ctx, size[0], size[1], true)
			if e != nil {
				t.Fatal(e)
			}
			if e = p.Go(ctx, srv.URL+"/login?token=phone-test"); e != nil {
				t.Fatal(e)
			}
			check := func(js string) {
				t.Helper()
				if e := p.WaitFor(ctx, js, 6*time.Second); e != nil {
					t.Fatal(e, p.Errors)
				}
			}
			run := func(js string) {
				t.Helper()
				if e := p.Eval(ctx, js, nil); e != nil {
					t.Fatal(e)
				}
			}
			check(`!document.querySelector('#player').hidden && !document.querySelector('#studio, #get-music,[data-tab=studio]')`)
			run(`window.rect=s=>document.querySelector(s).getBoundingClientRect(); window.tap=s=>document.querySelector(s).click()`)
			check(`rect('#player').height===48 && rect('#bottom-nav').height===60 && rect('#player').bottom===rect('#bottom-nav').top && document.documentElement.scrollWidth<=innerWidth`)
			run(`tap('#bottom-nav [data-tab=library]');tap('[data-lib=saved]')`)
			check(`document.querySelector('#library-list .trow') && rect('#library-list .trow').height===56 && document.documentElement.scrollWidth<=innerWidth`)
			run(`tap('#bottom-nav [data-tab=search]');document.querySelector('#q').value='Night song';document.querySelector('#search-form').requestSubmit()`)
			check(`document.querySelectorAll('#results .trow').length===1`)
			run(`tap('#results .trow-main')`)
			check(`!document.querySelector('#audio').paused && document.querySelector('#audio').currentTime>0`)
			run(`tap('#p-cover')`)
			check(`document.querySelector('#now-playing').open && rect('#np-queue').bottom<=innerHeight+1 && (rect('#np-art').bottom<=rect('#np-pp').top || rect('#np-art').right<=rect('#np-pp').left)`)
			if size[0] < 1000 && size[1] > size[0] {
				// Phone player (APV's screenshot, Dec 23): the cover is as wide as the player
				// allows, nothing touches, and the room between the rows is even.
				check(`(()=>{const h=rect('.np-head'),a=rect('#np-art'),m=rect('.np-meta'),k=rect('.np-seek'),c=rect('.np-controls'),o=rect('.np-tools');
					const g=[a.top-h.bottom,m.top-a.bottom,c.top-k.bottom,o.top-c.bottom];
					const roomy=innerHeight>=600, ok=m.top-a.bottom>=8 && c.top-k.bottom>=8 && o.top-c.bottom>=8 &&
						(!roomy || a.width>=innerWidth*0.8 && Math.min(...g)>=12 && Math.max(...g)-Math.min(...g)<40);
					if(!ok) document.title=JSON.stringify({w:a.width,iw:innerWidth,g}); return ok})()`)
			}
			check(`['np-lyrics','np-radio','np-speed','np-sleep','np-queue','np-pp'].every(id=>{
 const el=document.getElementById(id),r=el.getBoundingClientRect();
 return (el.getAttribute('aria-label')||el.textContent.trim()) && r.width>=32 && r.height>=32 && el.contains(document.elementFromPoint(r.x+r.width/2,r.y+r.height/2))
})`)
			run(`tap('#np-queue')`)
			check(`rect('#np-panel').height>80 && rect('#np-queue').right<=innerWidth`)
			if len(p.Errors) > 0 {
				t.Fatal(p.Errors)
			}
		})
	}
}
