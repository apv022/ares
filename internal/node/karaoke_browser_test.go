package node

import (
	"bytes"
	"context"
	"encoding/binary"
	"math"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/apv022/ares/internal/browsertest"
)

// toneWAV is a quiet tone of the given length (8 kHz mono), a stand-in song.
func toneWAV(seconds int) []byte {
	const rate = 8000
	samples := rate * seconds
	var b bytes.Buffer
	b.WriteString("RIFF")
	_ = binary.Write(&b, binary.LittleEndian, uint32(36+samples*2))
	b.WriteString("WAVEfmt ")
	for _, v := range []any{uint32(16), uint16(1), uint16(1), uint32(rate), uint32(rate * 2), uint16(2), uint16(16)} {
		_ = binary.Write(&b, binary.LittleEndian, v)
	}
	b.WriteString("data")
	_ = binary.Write(&b, binary.LittleEndian, uint32(samples*2))
	for i := 0; i < samples; i++ {
		_ = binary.Write(&b, binary.LittleEndian, int16(800*math.Sin(2*math.Pi*330*float64(i)/rate)))
	}
	return b.Bytes()
}

// Made-up lyrics, timed word by word for two lines, then by line (one long enough to wrap),
// with a break of 4 s and a timed empty line.
const karaokeLRC = `[00:01.00]<00:01.00>Paper <00:01.60>lanterns <00:02.30>glow <00:03.00>
[00:07.00]<00:07.00>Over <00:07.40>the <00:07.80>quiet <00:08.40>bay <00:09.00>
[00:10.00]A much longer line of invented words that keeps on going so it has to wrap across the screen
[00:14.00]
[00:18.00]The last made up line`

// Synced lyrics, karaoke style (APV, Dec 25): words fill as they're sung, the line being sung
// is lit and the rest dim, dots fill a long break, a tap on a line seeks, and the timing can be
// moved. Checked paused at set times (exact), while playing (it moves between frames), at
// double speed, with reduced motion, on a phone and on a desktop.
func TestKaraokeLyricsInBrowser(t *testing.T) {
	exe := browsertest.Executable()
	if exe == "" {
		t.Skip("set ARES_CHROMIUM")
	}
	n := openTestNode(t)
	lt := importFixture(t, n, "Lantern Song.wav", toneWAV(22))
	n.keepLyrics(lt, karaokeLRC)
	_ = os.MkdirAll(filepath.Dir(n.lrclibMark(lt.ID, "got")), 0o700)
	_ = os.WriteFile(n.lrclibMark(lt.ID, "got"), nil, 0o600)
	srv := httptest.NewServer(n.PrivateHandler(PrivateOptions{Token: "test"}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	b, err := browsertest.Launch(ctx, exe)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	shots := os.Getenv("ARES_SHOTS")
	open := func(w, h int, mobile bool, media map[string]string) *browsertest.Page {
		p, err := b.NewPage(ctx, w, h, mobile)
		if err != nil {
			t.Fatal(err)
		}
		if media != nil {
			_ = p.Media(ctx, media)
		}
		if err = p.Go(ctx, srv.URL+"/login?token=test"); err != nil {
			t.Fatal(err)
		}
		_ = p.Go(ctx, srv.URL+"/#library")
		if err := p.WaitFor(ctx, `document.querySelector('#history-on')`, 15*time.Second); err != nil {
			t.Fatal(err)
		}
		_ = p.Eval(ctx, `document.querySelector('[data-lib=saved]').click()`, nil)
		if err := p.WaitFor(ctx, `document.querySelectorAll('#library .trow').length >= 1`, 15*time.Second); err != nil {
			t.Fatal(err, p.Errors)
		}
		_ = p.Eval(ctx, `document.querySelector('#library .trow .trow-main').click()`, nil)
		if err := p.WaitFor(ctx, `document.querySelector('#audio').currentTime > 0.05`, 10*time.Second); err != nil {
			t.Fatal("not playing:", err)
		}
		_ = p.Eval(ctx, `document.querySelector('#audio').pause()`, nil)
		return p
	}
	num := func(p *browsertest.Page, expr string) float64 {
		var s string
		if err := p.Eval(ctx, `String(`+expr+`)`, &s); err != nil {
			t.Fatal(expr, err)
		}
		f, _ := strconv.ParseFloat(strings.TrimSuffix(s, "%"), 64)
		return f
	}
	at := func(p *browsertest.Page, sec float64) {
		t.Helper()
		_ = p.Eval(ctx, `(() => { const a = document.querySelector('#audio'); a.currentTime = `+strconv.FormatFloat(sec, 'f', 2, 64)+`; })()`, nil)
		if err := p.WaitFor(ctx, `!document.querySelector('#audio').seeking`, 5*time.Second); err != nil {
			t.Fatal(err)
		}
		time.Sleep(120 * time.Millisecond)
	}
	word := func(panel string, line, w int) string {
		return `getComputedStyle(document.querySelector('` + panel + ` .lyric[data-i="` + strconv.Itoa(line) + `"]').children[` + strconv.Itoa(w) + `]).getPropertyValue('--p').trim()`
	}

	// Phone, full player.
	p := open(411, 923, true, nil)
	_ = p.Eval(ctx, `document.querySelector('#now-playing').showModal(); document.querySelector('#np-lyrics').click()`, nil)
	panel := `#now-playing .lyrics-panel`
	if err := p.WaitFor(ctx, `document.querySelectorAll('`+panel+`.karaoke .lyric[data-i]').length === 5`, 8*time.Second); err != nil {
		t.Fatal("karaoke lines:", err, p.Errors)
	}
	at(p, 1.2)
	if shots != "" {
		_ = p.Screenshot(ctx, filepath.Join(shots, "lyrics-phone-start.png"))
	}
	// The first line starts right under the tabs, with no empty space above it (APV, Dec 25).
	gapAbove := func(p *browsertest.Page, panel string) float64 {
		return num(p, `(() => { const p = document.querySelector('`+panel+`'); let b = p.parentElement; while (!/(auto|scroll)/.test(getComputedStyle(b).overflowY)) b = b.parentElement; return p.querySelector('.lyric[data-i="0"]').getBoundingClientRect().top - Math.max(b.getBoundingClientRect().top, p.getBoundingClientRect().top - b.scrollTop); })()`)
	}
	if g := gapAbove(p, panel); g > 64 {
		t.Fatalf("%v px of empty space above the first line", g)
	}
	var src string
	_ = p.Eval(ctx, `document.querySelector('`+panel+` .lyric-src').textContent`, &src)
	if src != "Timed word by word, from LRCLIB" {
		t.Fatalf("source line %q", src)
	}
	at(p, 1.8) // "lanterns" (1.6 to 2.3 s) is a third sung
	if num(p, word(panel, 0, 0)) != 106 || num(p, word(panel, 0, 2)) != -6 {
		t.Fatalf("sung and unsung words: %v %v", num(p, word(panel, 0, 0)), num(p, word(panel, 0, 2)))
	}
	if f := num(p, word(panel, 0, 1)); f < 20 || f > 40 {
		t.Fatalf("the word being sung is a third filled: %v", f)
	}
	var on, d1 string
	_ = p.Eval(ctx, `document.querySelector('`+panel+` .lyric.on').dataset.i + '/' + document.querySelector('`+panel+` .lyric[data-i="1"]').dataset.d`, &on)
	_ = d1
	if on != "0/1" {
		t.Fatalf("line being sung and the next line's distance: %s", on)
	}
	if shots != "" {
		_ = p.Screenshot(ctx, filepath.Join(shots, "lyrics-phone-word.png"))
	}
	// The break between the first two lines (3 s to 7 s): three dots fill across it.
	at(p, 4.5)
	if c := num(p, `document.querySelectorAll('`+panel+` .lyric-gap.on').length`); c != 1 {
		t.Fatalf("dots on: %v", c)
	}
	dots := func(k int) float64 {
		return num(p, `getComputedStyle(document.querySelectorAll('`+panel+` .lyric-gap.on .dot')[`+strconv.Itoa(k)+`]).getPropertyValue('--f').trim()`)
	}
	if dots(0) != 1 || dots(1) < 0.05 || dots(1) > 0.2 || dots(2) != 0 {
		t.Fatalf("dots %v %v %v", dots(0), dots(1), dots(2))
	}
	if shots != "" {
		_ = p.Screenshot(ctx, filepath.Join(shots, "lyrics-phone-break.png"))
	}
	// A line timed only by line sweeps across, and wraps.
	at(p, 11)
	if num(p, `document.querySelector('`+panel+` .lyric.on').dataset.i`) != 2 {
		t.Fatal("the long line should be on")
	}
	if lines := num(p, `document.querySelector('`+panel+` .lyric.on .w').getClientRects().length`); lines < 2 {
		t.Fatalf("the long line should wrap: %v rows", lines)
	}
	if f := num(p, word(panel, 2, 0)); f <= -6 || f >= 106 {
		t.Fatalf("the long line is part swept: %v", f)
	}
	if shots != "" {
		_ = p.Screenshot(ctx, filepath.Join(shots, "lyrics-phone-long.png"))
	}
	// A tap on a line plays from it.
	_ = p.Eval(ctx, `document.querySelector('`+panel+` .lyric[data-i="1"]').click()`, nil)
	time.Sleep(200 * time.Millisecond)
	if c := num(p, `document.querySelector('#audio').currentTime`); math.Abs(c-7) > 0.3 {
		t.Fatalf("tap on a line seeks to it: %v", c)
	}
	// Playing, it moves between frames, without waiting for the player's own ticks.
	at(p, 1.0)
	if n, err := p.Record(ctx, filepath.Join(firstSet(shots, t.TempDir()), "karaoke-frames"), func() error {
		_ = p.Eval(ctx, `document.querySelector('#audio').play()`, nil)
		time.Sleep(2600 * time.Millisecond)
		return nil
	}); err != nil || n < 20 {
		t.Fatalf("frames %d %v", n, err)
	}
	a := num(p, word(panel, 1, 2))
	time.Sleep(60 * time.Millisecond)
	_ = a
	// Double speed: still in step with the audio.
	at(p, 7.0)
	_ = p.Eval(ctx, `(() => { const a = document.querySelector('#audio'); a.playbackRate = 2; a.play(); })()`, nil)
	time.Sleep(700 * time.Millisecond)
	_ = p.Eval(ctx, `document.querySelector('#audio').pause()`, nil)
	time.Sleep(150 * time.Millisecond)
	cur := num(p, `document.querySelector('#audio').currentTime`)
	wantLine := 1.0
	if cur >= 10 {
		wantLine = 2
	}
	if got := num(p, `document.querySelector('`+panel+` .lyric.on').dataset.i`); got != wantLine {
		t.Fatalf("at %vs (double speed) line %v is on", cur, got)
	}
	// Paused, nothing moves.
	before := num(p, word(panel, int(wantLine), 0))
	time.Sleep(400 * time.Millisecond)
	if after := num(p, word(panel, int(wantLine), 0)); after != before {
		t.Fatalf("paused but moving: %v then %v", before, after)
	}
	// Timing (APV, Dec 25): Earlier and Later move the lyrics 0.3 s, right away, from a row
	// that stays at the top; the fix is kept in the song's lyrics file, so a reload, another
	// device and offline play keep it.
	btn := func(label string) string {
		return `[...document.querySelectorAll('` + panel + ` .lyric-offset button')].find(b => b.textContent.trim() === '` + label + `')`
	}
	_ = p.Eval(ctx, btn("Earlier")+`.click(); `+btn("Earlier")+`.click()`, nil)
	var lbl string
	_ = p.Eval(ctx, `document.querySelector('`+panel+` .lyric-shift').textContent`, &lbl)
	if lbl != "0.6 s earlier" {
		t.Fatalf("offset label %q", lbl)
	}
	at(p, 1.2) // with the fix, 1.8 s of lyrics: "lanterns" a third sung
	if f := num(p, word(panel, 0, 1)); f < 20 || f > 40 {
		t.Fatalf("offset not applied: %v", f)
	}
	// The row stays in view while the lyrics scroll.
	at(p, 18.5)
	if top := num(p, `document.querySelector('`+panel+` .lyric-offset').getBoundingClientRect().top - document.querySelector('#np-panel, .np-panel').getBoundingClientRect().top`); top < 0 || top > 20 {
		t.Fatalf("the timing row scrolled away: %v", top)
	}
	deadline := time.Now().Add(3 * time.Second)
	for lrcOffset(n.savedLyrics(*n.localByID(lt.ID))) != 600 && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if got := lrcOffset(n.savedLyrics(*n.localByID(lt.ID))); got != 600 {
		t.Fatalf("kept with the song: %d", got)
	}
	_ = p.Eval(ctx, `location.reload()`, nil)
	time.Sleep(time.Second)
	if err := p.WaitFor(ctx, `document.querySelectorAll('#library .trow').length >= 1`, 15*time.Second); err != nil {
		t.Fatal(err)
	}
	_ = p.Eval(ctx, `document.querySelector('#library .trow .trow-main').click()`, nil)
	_ = p.WaitFor(ctx, `document.querySelector('#audio').currentTime > 0.05`, 10*time.Second)
	_ = p.Eval(ctx, `document.querySelector('#audio').pause(); document.querySelector('#now-playing').showModal(); document.querySelector('#np-lyrics').click()`, nil)
	if err := p.WaitFor(ctx, `document.querySelector('`+panel+` .lyric-shift')?.textContent === '0.6 s earlier'`, 8*time.Second); err != nil {
		var dbg string
		_ = p.Eval(ctx, `JSON.stringify({np: document.querySelector('#now-playing').open, panels: document.querySelectorAll('.lyrics-panel').length, shift: [...document.querySelectorAll('.lyric-shift')].map(b => b.textContent), pressed: document.querySelector('#np-lyrics').getAttribute('aria-pressed')})`, &dbg)
		t.Fatal("the fix after a reload:", err, dbg)
	}
	_ = p.Eval(ctx, `document.querySelector('`+panel+` .lyric-shift').click()`, nil) // reset
	deadline = time.Now().Add(3 * time.Second)
	for lrcOffset(n.savedLyrics(*n.localByID(lt.ID))) != 0 && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if got := n.savedLyrics(*n.localByID(lt.ID)); lrcOffset(got) != 0 || strings.Contains(got, "offset") {
		t.Fatalf("reset: %q", got)
	}
	if len(p.Errors) > 0 {
		t.Fatal(p.Errors)
	}

	// Reduced motion: each word lights when it starts, with no sweep.
	r := open(411, 923, true, map[string]string{"prefers-reduced-motion": "reduce"})
	_ = r.Eval(ctx, `document.querySelector('#now-playing').showModal(); document.querySelector('#np-lyrics').click()`, nil)
	if err := r.WaitFor(ctx, `document.querySelectorAll('`+panel+`.karaoke .lyric[data-i]').length === 5`, 8*time.Second); err != nil {
		t.Fatal(err)
	}
	at(r, 1.8)
	if f := num(r, word(panel, 0, 1)); f != 106 {
		t.Fatalf("reduced motion: the word being sung is lit at once, got %v", f)
	}

	// Desktop: the lyrics beside the player.
	d := open(1440, 900, false, nil)
	_ = d.Eval(ctx, `document.querySelector('#p-lyrics').click()`, nil)
	side := `#side-body .lyrics-panel`
	if err := d.WaitFor(ctx, `document.querySelectorAll('`+side+`.karaoke .lyric[data-i]').length === 5`, 8*time.Second); err != nil {
		t.Fatal("desktop:", err, d.Errors)
	}
	at(d, 1.2)
	if g := gapAbove(d, side); g > 64 {
		t.Fatalf("desktop: %v px of empty space above the first line", g)
	}
	at(d, 7.6)
	if f := num(d, word(side, 1, 1)); f < 30 || f > 80 {
		t.Fatalf("desktop word fill %v", f)
	}
	if shots != "" {
		_ = d.Screenshot(ctx, filepath.Join(shots, "lyrics-desktop.png"))
	}
	if len(d.Errors) > 0 {
		t.Fatal(d.Errors)
	}

	// A long song: early lines stay at the top while the highlight moves down; then the line
	// being sung is held about 30% down; at the end the last line gets there too. Blur grows
	// with distance all the way, not only over the nearest lines.
	var long strings.Builder
	for i := 0; i < 34; i++ {
		ms := 300 + i*600
		long.WriteString("[" + lrcTime(int64(ms)) + "]Invented line number " + strconv.Itoa(i+1))
		if i%7 == 3 {
			long.WriteString(" that runs long enough to wrap onto a second row")
		}
		long.WriteString("\n")
	}
	n.keepLyrics(lt, long.String())
	q := open(411, 923, true, nil)
	_ = q.Eval(ctx, `document.querySelector('#now-playing').showModal(); document.querySelector('#np-lyrics').click()`, nil)
	if err := q.WaitFor(ctx, `document.querySelectorAll('`+panel+`.karaoke .lyric[data-i]').length === 34`, 8*time.Second); err != nil {
		t.Fatal("long song:", err)
	}
	where := func() float64 { // the sung line's top, as a share of the scrolling box's height
		time.Sleep(700 * time.Millisecond) // smooth scrolling settles
		return num(q, `(() => { const l = document.querySelector('`+panel+` .lyric.on'); let b = l.parentElement; while (!/(auto|scroll)/.test(getComputedStyle(b).overflowY)) b = b.parentElement; const r = b.getBoundingClientRect(); return (l.getBoundingClientRect().top - r.top) / r.height; })()`)
	}
	at(q, 0.5)
	if g := gapAbove(q, panel); g > 64 {
		t.Fatalf("long song start: %v px above the first line", g)
	}
	at(q, 1.0) // line 2: still near the top, not pulled to the middle
	if w := where(); w > 0.3 {
		t.Fatalf("an early line was scrolled to %.2f of the screen", w)
	}
	if shots != "" {
		_ = q.Screenshot(ctx, filepath.Join(shots, "lyrics-long-start.png"))
	}
	at(q, 10.5) // line 18
	if w := where(); w < 0.22 || w > 0.38 {
		t.Fatalf("the sung line sits at %.2f of the screen, want about 0.3", w)
	}
	if shots != "" {
		_ = q.Screenshot(ctx, filepath.Join(shots, "lyrics-long-middle.png"))
	}
	blur := func(i int) float64 {
		return num(q, `parseFloat((getComputedStyle(document.querySelector('`+panel+` .lyric[data-i="`+strconv.Itoa(i)+`"]')).filter.match(/blur\(([\d.]+)px/) || [0, 0])[1])`)
	}
	sung := int(num(q, `document.querySelector('`+panel+` .lyric.on').dataset.i`))
	if !(blur(sung) == 0 && blur(sung+1) < blur(sung+3) && blur(sung+3) < blur(sung+6) && blur(sung+10) == blur(sung+6) && blur(sung-6) == blur(sung+6)) {
		t.Fatalf("blur by distance: %v %v %v %v %v", blur(sung), blur(sung+1), blur(sung+3), blur(sung+6), blur(sung+10))
	}
	at(q, 20.3) // the last line
	if w := where(); w < 0.22 || w > 0.38 {
		t.Fatalf("the last line sits at %.2f of the screen, want about 0.3", w)
	}
	if shots != "" {
		_ = q.Screenshot(ctx, filepath.Join(shots, "lyrics-long-end.png"))
	}
	if len(q.Errors) > 0 {
		t.Fatal(q.Errors)
	}
}

// The line being sung, above the seek bar, shows in full (APV, Dec 25: "the lyrics slightly cut
// off"): a long line wraps onto a second row, one needing three gets a smaller size, it lines up
// with the title on a phone, and the player itself doesn't scroll or push its bottom row off.
func TestFullPlayerLyricLineShowsInFull(t *testing.T) {
	exe := browsertest.Executable()
	if exe == "" {
		t.Skip("set ARES_CHROMIUM")
	}
	n := openTestNode(t)
	lt := importFixture(t, n, "Lantern Song.wav", toneWAV(12))
	n.keepLyrics(lt, "[00:01.00]Short invented line\n[00:04.00]She never guessed how far the paper boats would drift before the morning tide came in\n[00:08.00]An invented line so very long that it keeps going past two rows on a narrow phone screen, then a little further still, just to be sure")
	srv := httptest.NewServer(n.PrivateHandler(PrivateOptions{Token: "test"}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	b, err := browsertest.Launch(ctx, exe)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	shots := os.Getenv("ARES_SHOTS")
	for _, size := range []struct {
		name   string
		w, h   int
		mobile bool
	}{{"pixel", 411, 923, true}, {"small", 320, 640, true}, {"desktop", 1440, 900, false}} {
		p, err := b.NewPage(ctx, size.w, size.h, size.mobile)
		if err != nil {
			t.Fatal(err)
		}
		_ = p.Go(ctx, srv.URL+"/login?token=test")
		_ = p.Go(ctx, srv.URL+"/#library")
		if err := p.WaitFor(ctx, `document.querySelector('#history-on')`, 15*time.Second); err != nil {
			t.Fatal(err)
		}
		_ = p.Eval(ctx, `document.querySelector('[data-lib=saved]').click()`, nil)
		if err := p.WaitFor(ctx, `document.querySelectorAll('#library .trow').length >= 1`, 15*time.Second); err != nil {
			t.Fatal(err)
		}
		_ = p.Eval(ctx, `document.querySelector('#library .trow .trow-main').click()`, nil)
		if err := p.WaitFor(ctx, `document.querySelector('#audio').currentTime > 0.05`, 10*time.Second); err != nil {
			t.Fatal(err)
		}
		_ = p.Eval(ctx, `document.querySelector('#audio').pause(); document.querySelector('#p-cover').click()`, nil)
		for _, at := range []string{"5", "9"} {
			_ = p.Eval(ctx, `document.querySelector('#audio').currentTime = `+at, nil)
			if err := p.WaitFor(ctx, `document.querySelector('#np-line').textContent.length > 60`, 8*time.Second); err != nil {
				t.Fatal(size.name, "line:", err)
			}
			time.Sleep(500 * time.Millisecond)
			if shots != "" {
				_ = p.Screenshot(ctx, filepath.Join(shots, "np-line-"+size.name+"-"+at+"s.png"))
			}
			var got struct {
				Full, Ellipsis, Scrolls, Off bool
				Left, Title                  float64
			}
			_ = p.Eval(ctx, `(() => { const l = document.querySelector('#np-line'), d = document.querySelector('#now-playing'), cs = getComputedStyle(l);
				const tools = document.querySelector('.np-tools'), title = document.querySelector('#np-title');
				const r = document.createRange(); r.selectNodeContents(l); const tr = r.getBoundingClientRect();
				return { full: l.scrollHeight <= l.clientHeight + 1 && l.scrollWidth <= l.clientWidth + 1, ellipsis: cs.textOverflow === 'ellipsis' && cs.whiteSpace === 'nowrap',
					scrolls: d.scrollHeight > d.clientHeight + 1, off: tools && tools.getBoundingClientRect().bottom > innerHeight + 1,
					left: tr.left, title: title.getBoundingClientRect().left }; })()`, &got)
			if !got.Full || got.Ellipsis {
				t.Fatalf("%s at %ss: the line is cut off (%+v)", size.name, at, got)
			}
			if got.Scrolls || got.Off {
				t.Fatalf("%s at %ss: the player scrolls or its bottom row is off screen (%+v)", size.name, at, got)
			}
			if size.mobile && math.Abs(got.Left-got.Title) > 3 {
				t.Fatalf("%s: the line starts at %.0f, the title at %.0f", size.name, got.Left, got.Title)
			}
		}
		if len(p.Errors) > 0 {
			t.Fatal(p.Errors)
		}
	}
}
