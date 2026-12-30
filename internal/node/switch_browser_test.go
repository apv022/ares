package node

import (
	"context"
	"fmt"
	"image/png"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/apv022/ares/internal/browsertest"
)

// switchFixture is a host whose yt-dlp stand-in finds five songs and downloads each in two
// halves a few seconds apart, the way a phone fetches a song: the first half arrives at once
// (enough to start playing), the rest after `delay` seconds. Radio for any song is the
// other songs. Song Five takes `slow` seconds before anything arrives.
func switchFixture(t *testing.T, delay, slow int) *Node {
	t.Helper()
	ff, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("no ffmpeg to make songs")
	}
	t.Setenv("SOL_FILES", t.TempDir())
	n := openTestNode(t)
	n.mbIndex().base = "http://127.0.0.1:9"
	n.thumbFake = func(string) ([]byte, error) { return nil, os.ErrNotExist }
	dir := t.TempDir()
	names := []string{"One", "Two", "Three", "Four", "Five"}
	var entries, cases []string
	for i, name := range names {
		id := fmt.Sprintf("switchsong%d", i+1)
		f := filepath.Join(dir, id+".m4a")
		if out, err := exec.Command(ff, "-loglevel", "error", "-f", "lavfi", "-i", fmt.Sprintf("sine=frequency=%d:duration=60", 300+80*i),
			"-c:a", "aac", "-b:a", "128k", "-movflags", "frag_keyframe+empty_moov+default_base_moof", f).CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		}
		size, _ := os.Stat(f)
		entries = append(entries, fmt.Sprintf(`{"id":"%s","title":"Song %s","artist":"Switcher","duration":60}`, id, name))
		wait := 0
		if name == "Five" {
			wait = slow
		}
		failOnce := ""
		if name == "Four" {
			// Song Four's first download fails, as a dropped connection does; the next works.
			failOnce = fmt.Sprintf(`if [ ! -e '%s' ]; then : > '%s'; exit 1; fi; `, filepath.Join(dir, "failed-once"), filepath.Join(dir, "failed-once"))
		}
		cases = append(cases, fmt.Sprintf(` 'https://music.youtube.com/watch?v=%[1]s')
   %[11]ssleep %[6]d
   mkdir -p 'Switcher - Mix'; f='Switcher - Mix/0%[2]d Song %[3]s.m4a'
   echo '{"id":"%[1]s","title":"Song %[3]s","track":"Song %[3]s","artist":"Switcher","album":"Mix","ext":"m4a","filesize":%[4]d}' > 'Switcher - Mix/0%[2]d Song %[3]s.info.json'
   [ -z "$lookup" ] || exit 0  # a lookup ahead downloads nothing (prepare.go)
   head -c %[5]d '%[7]s' > "$f.part"
   sleep %[8]d
   tail -c +%[9]d '%[7]s' >> "$f.part"; mv "$f.part" "$f"; echo %[1]s ;;
 'https://music.youtube.com/watch?v=%[1]s&list=RDAMVM%[1]s') echo '{"entries":[%[10]s]}' ;;
`, id, i+1, name, size.Size(), size.Size()/2, wait, f, delay, size.Size()/2+1, "RADIO", failOnce))
	}
	all := strings.Join(entries, ",")
	script := "#!/bin/sh\nset -eu\nlookup=''; for a; do [ \"$a\" = --write-info-json ] && lookup=$lookup.; [ \"$a\" = --skip-download ] && lookup=$lookup.; done; [ \"$lookup\" = .. ] || lookup=''\nfor last; do :; done\ninfo=''; prev=''; for a; do [ \"$prev\" = --load-info-json ] && info=$a; prev=$a; done\nif [ -n \"$info\" ]; then last=\"https://music.youtube.com/watch?v=$(sed -n 's/.*\"id\":\"\\([^\"]*\\)\".*/\\1/p' \"$info\")\"; fi\ncase \"$last\" in\n 'https://music.youtube.com/search?q=Switch#songs') echo '{\"entries\":[" + all + "]}' ;;\n" +
		strings.ReplaceAll(strings.Join(cases, ""), "RADIO", all) + " *) exit 2 ;;\nesac\n"
	n.bundled = filepath.Join(t.TempDir(), "fixture")
	if err := os.WriteFile(n.bundled, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return n
}

// Changing songs in the middle of one: the new song is heard soon, from its start, whether
// it is picked in search while radio is fetching the next song, skipped to, reached by the
// last one ending, or saved; and a reload brings back the song playing where it was.
func TestSwitchSongsMidPlayback(t *testing.T) {
	exe := browsertest.Executable()
	if exe == "" || testing.Short() {
		t.Skip("set ARES_CHROMIUM")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 240*time.Second)
	defer cancel()
	n := switchFixture(t, 8, 30)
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
	if err = p.Go(ctx, srv.URL+"/login?token=test"); err != nil {
		t.Fatal(err)
	}
	state := func() string {
		var s string
		_ = p.Eval(ctx, `JSON.stringify({title:document.querySelector('#now-title').textContent, sub:document.querySelector('#now-sub').textContent,
			src:document.querySelector('#audio').getAttribute('src'), t:+document.querySelector('#audio').currentTime.toFixed(1),
			paused:document.querySelector('#audio').paused, rs:document.querySelector('#audio').readyState,
			queue:[...document.querySelectorAll('#np-panel .qrow .t1')].map(x=>x.textContent), toast:[...document.querySelectorAll('.toast,#toast')].map(x=>x.textContent).join('|')})`, &s)
		return s
	}
	check := func(what, q string, d time.Duration) {
		t.Helper()
		if err := p.WaitFor(ctx, q, d); err != nil {
			t.Fatalf("%s: %v\n%s\n%v", what, err, state(), p.Errors)
		}
	}
	run := func(q string) {
		t.Helper()
		if err := p.Eval(ctx, q, nil); err != nil {
			t.Fatal(err)
		}
	}
	audio := `document.querySelector('#audio')`
	// Streaming exposes its media clock. Scheduled files report position
	// through the same player controls as the notification and mini player.
	position := `(document.querySelector('#audio').hasAttribute('src') ? document.querySelector('#audio').currentTime : document.querySelector('#t-cur').textContent.split(':').reduce((n,d)=>n*60+Number(d),0))`
	duration := `(document.querySelector('#audio').hasAttribute('src') ? document.querySelector('#audio').duration : document.querySelector('#t-dur').textContent.split(':').reduce((n,d)=>n*60+Number(d),0))`
	advancing := `document.body.classList.contains('is-playing') && document.querySelector('#player').getAttribute('aria-busy')!=='true' && ` + position + `>0.3`
	heard := func(title string, under float64) string {
		return fmt.Sprintf(`document.querySelector('#now-title').textContent==='Song %s' && %s && %s<%g`, title, advancing, position, under)
	}
	seek := func(to float64) {
		t.Helper()
		run(fmt.Sprintf(`aresNativeControl("seek:%d")`, int(to*1000)))
		check("seeked", fmt.Sprintf(`%s>=%g && document.querySelector('#player').getAttribute('aria-busy')!=='true'`, position, to), 15*time.Second)
	}
	row := func(title string) string {
		return `[...document.querySelectorAll('#results .trow.result')].find(r=>r.querySelector('.t1')?.textContent==='Song ` + title + `')`
	}
	check("app", `document.querySelector('#bottom-nav [data-tab=search]')`, 10*time.Second)
	run(`document.querySelector('#bottom-nav [data-tab=search]').click();document.querySelector('#q').value='Switch';document.querySelector('#search-form').requestSubmit()`)
	check("results", row("Five"), 15*time.Second)

	// 1. Search: Song One plays while it downloads; radio fills Up next and the next song
	// starts downloading ahead.
	run(row("One") + `.querySelector('.trow-main').click()`)
	check("first song", heard("One", 30), 6*time.Second)
	seek(20)
	// 2. Mid-song, pick Song Two in search while Song One and the song after are still
	// downloading: Song Two is heard within a few seconds, from its start.
	start := time.Now()
	run(row("Two") + `.querySelector('.trow-main').click()`)
	check("search tap mid-song", heard("Two", 6), 3*time.Second)
	t.Logf("Song Two heard %.1fs after the tap", time.Since(start).Seconds())
	// 3. Next: the next song in Up next, from its start.
	run(`document.getElementById('p-expand').click(); document.getElementById('np-queue').click()`)
	check("radio queue", `document.querySelector('#np-panel .qrow')`, 15*time.Second)
	// Read the visible queue before the player unmounts its panel.
	var nextTitle string
	if err := p.Eval(ctx, `document.querySelector('#np-panel .qrow .t1').textContent.replace('Song ','')`, &nextTitle); err != nil || nextTitle == "" {
		t.Fatalf("next track: %q %v", nextTitle, err)
	}
	run(`document.getElementById('now-playing').close()`)
	seek(20)
	run(`document.querySelector('#p-next').click()`)
	check("next", heard(nextTitle, 8), 8*time.Second)
	// 4. Previous goes back to Song Two, from its start.
	check("early in the song", position+`<2.5`, 3*time.Second)
	run(`document.querySelector('#p-prev').click()`)
	check("previous", heard("Two", 8), 10*time.Second)
	// 5. The song ending moves on to the next, from its start.
	check("Song Two saved", `(`+audio+`.getAttribute('src')||'').startsWith('/api/owned/') || document.querySelector('#p-like').dataset.like && !document.querySelector('#p-like').dataset.like.startsWith('yt')`, 30*time.Second)
	check("length known", `isFinite(`+duration+`) && `+duration+`>50`, 20*time.Second)
	run(`aresNativeControl('seek:'+Math.round((` + duration + `-1.5)*1000))`)
	check("auto advance", `document.querySelector('#now-title').textContent!=='Song Two' && `+advancing+` && `+position+`<8`, 15*time.Second)
	// 6. Saved to downloading and back: Song Three (not saved) from a saved song mid-way,
	// then the saved Song One from the Library.
	seek(25)
	run(row("Three") + `.querySelector('.trow-main').click()`)
	check("saved to downloading", heard("Three", 6), 6*time.Second)
	seek(30)
	run(`document.querySelector('#bottom-nav [data-tab=library]').click()`)
	check("library", `[...document.querySelectorAll('#library-list .trow')].some(r=>r.textContent.includes('Song One'))`, 20*time.Second)
	run(`[...document.querySelectorAll('#library-list .trow')].find(r=>r.textContent.includes('Song One')).querySelector('.trow-main').click()`)
	check("downloading to saved", heard("One", 6), 6*time.Second)
	// 7. A song that takes long to start: while it is being found, nothing else plays and
	// the position shown is its own start, not where the last song was.
	seek(35)
	run(`document.querySelector('#bottom-nav [data-tab=search]').click()`)
	check("results again", row("Five"), 5*time.Second)
	run(row("Five") + `.querySelector('.trow-main').click()`)
	check("finding", `document.querySelector('#now-title').textContent==='Song Five' && `+audio+`.paused`, 3*time.Second)
	time.Sleep(1500 * time.Millisecond)
	check("finding shows its own start", audio+`.currentTime<1 && document.querySelector('#t-cur').textContent==='0:00'`, 2*time.Second)
	run(`document.querySelector('#pp').click()`)
	check("paused while finding", `document.querySelector('#pp').getAttribute('aria-label')==='Play'`, 2*time.Second)
	run(`document.querySelector('#pp').click()`) // play while finding: the last song must not come back
	time.Sleep(700 * time.Millisecond)
	check("nothing else plays while finding", `document.querySelector('#now-title').textContent==='Song Five' && !(`+audio+`.getAttribute('src')||'').includes('switchsong1')`, 2*time.Second)
	// When it finally arrives, it starts by itself from its own start: no going back and
	// forward to make it play.
	check("slow song starts by itself from 0:00", heard("Five", 10), 45*time.Second)
	// 8. Restart: back on Song One mid-way, a reload brings it back paused at that point.
	run(`document.querySelector('#bottom-nav [data-tab=library]').click()`)
	run(`[...document.querySelectorAll('#library-list .trow')].find(r=>r.textContent.includes('Song One')).querySelector('.trow-main').click()`)
	check("Song One again", heard("One", 6), 8*time.Second)
	seek(33)
	run(`document.querySelector('#pp').click()`)
	time.Sleep(1200 * time.Millisecond)
	if err = p.Go(ctx, srv.URL+"/"); err != nil {
		t.Fatal(err)
	}
	check("restored where it was", `document.querySelector('#now-title')?.textContent==='Song One' && `+audio+`.currentTime>32 && `+audio+`.currentTime<35`, 15*time.Second)
	// 9. From that restored position, several quick taps on songs: only the last plays, from
	// its start, and the earlier downloads never take over the player.
	run(`document.querySelector('#bottom-nav [data-tab=search]').click();document.querySelector('#q').value='Switch';document.querySelector('#search-form').requestSubmit()`)
	check("results after restart", row("Three"), 15*time.Second)
	run(`{const r=(t)=>[...document.querySelectorAll('#results .trow.result')].find(x=>x.querySelector('.t1')?.textContent==='Song '+t).querySelector('.trow-main');
		r('Three').click(); setTimeout(()=>r('Five').click(),150); setTimeout(()=>r('Two').click(),300)}`)
	check("last of quick taps", heard("Two", 6), 6*time.Second)
	time.Sleep(3 * time.Second)
	check("earlier taps never take over", `document.querySelector('#now-title').textContent==='Song Two' && !/switchsong[35]/.test(`+audio+`.getAttribute('src')||'') && `+position+`<9`, 2*time.Second)
	// 10. A download that fails: the song says so, and trying it again plays it from 0:00.
	seek(25)
	run(row("Four") + `.querySelector('.trow-main').click()`)
	check("failed download is not the old song", `document.querySelector('#now-title').textContent==='Song Four' && !(`+audio+`.getAttribute('src')||'').includes('switchsong2') && document.querySelector('#t-cur').textContent==='0:00'`, 10*time.Second)
	time.Sleep(4 * time.Second)
	run(row("Four") + `.querySelector('.trow-main').click()`)
	check("retry plays from the start", heard("Four", 8), 15*time.Second)
}

// TestPlayerShot saves the full player at a Pixel 9a's size (ARES_SHOTS=dir).
func TestPlayerShot(t *testing.T) {
	exe, dir := browsertest.Executable(), os.Getenv("ARES_SHOTS")
	if exe == "" || dir == "" {
		t.Skip("set ARES_CHROMIUM and ARES_SHOTS")
	}
	n := switchFixture(t, 1, 0)
	srv := httptest.NewServer(n.PrivateHandler(PrivateOptions{Listener: true, Token: "test"}))
	defer srv.Close()
	for _, size := range []struct {
		name   string
		w, h   int
		mobile bool
	}{{"phone", 412, 923, true}, {"desktop-1642", 1642, 970, false}, {"desktop-1280", 1280, 720, false}, {"desktop-1920", 1920, 1080, false}, {"tablet-1024", 1024, 768, false}} {
		func() {
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			b, err := browsertest.Launch(ctx, exe)
			if err != nil {
				t.Fatal(err)
			}
			defer b.Close()
			p, err := b.NewPage(ctx, size.w, size.h, size.mobile)
			if err != nil {
				t.Fatal(err)
			}
			if err = p.Go(ctx, srv.URL+"/login?token=test"); err != nil {
				t.Fatal(err)
			}
			wait := func(q string) {
				t.Helper()
				if err := p.WaitFor(ctx, q, 20*time.Second); err != nil {
					t.Fatal(err)
				}
			}
			wait(`document.querySelector('[data-tab=search]')`)
			_ = p.Eval(ctx, `[...document.querySelectorAll('[data-tab=search]')].find(b=>b.offsetParent).click();document.querySelector('#q').value='Switch';document.querySelector('#search-form').requestSubmit()`, nil)
			wait(`document.querySelector('#results .trow.result .trow-main')`)
			_ = p.Eval(ctx, `document.querySelector('#results .trow.result .trow-main').click()`, nil)
			wait(`!document.querySelector('#audio').paused`)
			_ = p.Eval(ctx, `document.getElementById('p-expand').click()`, nil)
			time.Sleep(1200 * time.Millisecond)
			// Repeat one, as in APV's screenshot.
			_ = p.Eval(ctx, `(()=>{const r=document.querySelector('#np-repeat,[data-np=repeat],.np-controls [aria-label*=epeat]');if(r){r.click();r.click();}})()`, nil)
			time.Sleep(500 * time.Millisecond)
			var layout string
			_ = p.Eval(ctx, `(()=>{const q=s=>document.querySelector(s);const r=s=>{const e=q(s);if(!e)return null;const b=e.getBoundingClientRect();return [Math.round(b.left),Math.round(b.top),Math.round(b.width),Math.round(b.height),e.offsetParent?1:0]};
				return JSON.stringify({art:r('.np-art'),controls:r('.np-controls'),tools:r('.np-tools'),seek:r('.np-seek'),vol:r('.np-volume,#np-volume,.np-vol'),repeat:r('.np-controls [aria-label*=epeat]'),one:r('.np-controls .rep-one,.np-controls [class*=one]')})})()`, &layout)
			t.Logf("%s: %s", size.name, layout)
			if err := p.Screenshot(ctx, filepath.Join(dir, "player-"+size.name+".png")); err != nil {
				t.Fatal(err)
			}
		}()
	}
}

// A toast shows above the full player and Settings, which are modal dialogs: before 0.1.42
// a dialog covered every toast, so errors there (My Anchor in Settings) showed nothing.
func TestToastAboveDialogs(t *testing.T) {
	exe := browsertest.Executable()
	if exe == "" {
		t.Skip("set ARES_CHROMIUM")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	n := switchFixture(t, 1, 0)
	srv := httptest.NewServer(n.PrivateHandler(PrivateOptions{Listener: true, Token: "test"}))
	defer srv.Close()
	b, err := browsertest.Launch(ctx, exe)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	p, err := b.NewPage(ctx, 1280, 800, false)
	if err != nil {
		t.Fatal(err)
	}
	if err = p.Go(ctx, srv.URL+"/login?token=test"); err != nil {
		t.Fatal(err)
	}
	wait := func(q string) {
		t.Helper()
		if err := p.WaitFor(ctx, q, 20*time.Second); err != nil {
			t.Fatal(err)
		}
	}
	wait(`document.querySelector('[data-tab=search]')`)
	_ = p.Eval(ctx, `[...document.querySelectorAll('[data-tab=search]')].find(b=>b.offsetParent).click();document.querySelector('#q').value='Switch';document.querySelector('#search-form').requestSubmit()`, nil)
	wait(`document.querySelector('#results .trow.result .trow-main')`)
	_ = p.Eval(ctx, `document.querySelector('#results .trow.result .trow-main').click()`, nil)
	wait(`!document.querySelector('#audio').paused`)
	_ = p.Eval(ctx, `document.getElementById('p-expand').click()`, nil)
	wait(`document.querySelector('dialog[open]')`)
	time.Sleep(600 * time.Millisecond)
	_ = p.Eval(ctx, `document.getElementById('np-repeat').click()`, nil) // toasts "Repeat all"
	wait(`document.getElementById('toast').classList.contains('show')`)
	time.Sleep(300 * time.Millisecond)
	// What is painted where the toast is: its own dark background, not the player's art.
	// (Hit-testing can't tell: a modal dialog makes everything outside it inert.)
	var box []float64
	_ = p.Eval(ctx, `(()=>{const r=document.getElementById('toast').getBoundingClientRect();return [r.left+12,r.top+r.height/2]})()`, &box)
	shot := filepath.Join(t.TempDir(), "toast.png")
	if err := p.Screenshot(ctx, shot); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(shot)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(f)
	f.Close()
	if err != nil || len(box) != 2 {
		t.Fatal(err, box)
	}
	r, g, bl, _ := img.At(int(box[0]), int(box[1])).RGBA()
	if d := func(a, b uint32) int { x := int(a>>8) - int(b); return max(x, -x) }; d(r, 0x2a) > 12 || d(g, 0x2a) > 12 || d(bl, 0x33) > 12 {
		t.Fatalf("the full player covers the toast: pixel %d %d %d at %v", r>>8, g>>8, bl>>8, box)
	}
}

// The full player's Radio button (APV, Dec 23: "the radio button doesn't play radio"): a song
// playing from Liked tracks with repeat one on and nothing up next gets a radio mix up next,
// repeat turns off and Next works. Before, Radio asked only Ares catalogs, found nothing and
// said so in a toast the full player hid.
func TestRadioButton(t *testing.T) {
	exe := browsertest.Executable()
	if exe == "" {
		t.Skip("set ARES_CHROMIUM")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	n := switchFixture(t, 0, 0)
	srv := httptest.NewServer(n.PrivateHandler(PrivateOptions{Listener: true, Token: "test"}))
	defer srv.Close()
	b, err := browsertest.Launch(ctx, exe)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	p, err := b.NewPage(ctx, 1280, 800, false)
	if err != nil {
		t.Fatal(err)
	}
	if err = p.Go(ctx, srv.URL+"/login?token=test"); err != nil {
		t.Fatal(err)
	}
	state := func() string {
		var s string
		_ = p.Eval(ctx, `JSON.stringify({from:document.querySelector('#np-from').textContent, repeat:document.querySelector('#np-repeat').dataset.mode,
			next:document.querySelector('#np-next').disabled, queue:[...document.querySelectorAll('#np-panel .qrow .t1')].map(x=>x.textContent),
			toast:document.querySelector('#toast').textContent, lib:[...document.querySelectorAll('#library-list .trow')].length})`, &s)
		return s
	}
	wait := func(what, q string) {
		t.Helper()
		if err := p.WaitFor(ctx, q, 25*time.Second); err != nil {
			t.Fatalf("%s: %v\n%s\n%v", what, err, state(), p.Errors)
		}
	}
	run := func(js string) { _ = p.Eval(ctx, js, nil) }
	wait("page", `document.querySelector('[data-tab=search]')`)
	run(`[...document.querySelectorAll('[data-tab=search]')].find(b=>b.offsetParent).click();document.querySelector('#q').value='Switch';document.querySelector('#search-form').requestSubmit()`)
	wait("results", `document.querySelector('#results .trow.result .trow-main')`)
	run(`document.querySelector('#results .trow.result .trow-main').click()`)
	wait("playing", `!document.querySelector('#audio').paused`)
	run(`document.getElementById('p-expand').click()`)
	wait("full player", `document.querySelector('dialog[open] #np-like')`)
	wait("saved", `document.querySelector('#audio').getAttribute('src')?.includes('/api/')`)
	time.Sleep(2 * time.Second)
	run(`document.getElementById('np-like').click()`)
	wait("liked", `document.getElementById('np-like').getAttribute('aria-pressed')==='true'`)
	run(`document.querySelector('dialog[open]').close()`)
	// Play it from Liked tracks: nothing up next.
	run(`[...document.querySelectorAll('[data-tab=library]')].find(b=>b.offsetParent).click()`)
	run(`document.querySelector('[data-lib=saved]').click()`)
	wait("liked shelf", `document.querySelector('.collection[data-shortcut=liked]')`)
	run(`document.querySelector('.collection[data-shortcut=liked]').click()`)
	wait("liked list", `document.querySelector('#library-list .row-actions button')`)
	run(`document.querySelector('#library-list .row-actions button').click()`)
	wait("from liked", `document.querySelector('#np-from').textContent.includes('Liked')||document.querySelector('#now-sub')`)
	run(`document.getElementById('p-expand').click()`)
	wait("full player again", `document.querySelector('dialog[open] #np-radio')`)
	run(`document.getElementById('np-queue').click()`)
	for i := 0; i < 3 && !strings.Contains(state(), `"repeat":"one"`); i++ {
		run(`document.getElementById('np-repeat').click()`)
		time.Sleep(200 * time.Millisecond)
	}
	before := state()
	if !strings.Contains(before, `"repeat":"one"`) {
		t.Fatalf("repeat one not set: %s", before)
	}
	run(`document.getElementById('np-radio').click()`)
	wait("radio mix up next", `document.querySelectorAll('#np-panel .qrow').length >= 2`)
	after := state()
	t.Logf("before Radio: %s\nafter Radio: %s", before, after)
	if !strings.Contains(after, `"repeat":"off"`) || strings.Contains(after, `"next":true`) || !strings.Contains(after, "Radio") {
		t.Fatalf("after Radio: %s", after)
	}
}
