package node

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/apv022/ares/internal/browsertest"
	"github.com/apv022/ares/internal/listener"
	"github.com/apv022/sol/sdk/go/sol"
)

// Where the seconds go between a tap and the first sound, with My Anchor reached through Sol
// (APV, Dec 25: 8 to 9 seconds from search). YouTube can't be reached from the machines that
// test Ares, so a stand-in for yt-dlp takes the time the real one takes, and a stand-in for
// Sol adds a phone network's delay to every byte each way and a round trip to open each
// stream. The times are set below and can be changed with ARES_TAP_* to try other links.
//
// The test reports each step (the host starting the download, the first audio bytes on the
// host, the first sound) and fails only when a song takes far longer than the stand-ins
// alone explain.

type slowLink struct{ oneWay time.Duration }

// pipe is one Sol stream: what one end writes reaches the other oneWay later, in order.
func (l slowLink) pipe() (net.Conn, net.Conn) {
	a1, a2 := net.Pipe()
	b1, b2 := net.Pipe()
	c1, c2 := net.Pipe()
	d1, d2 := net.Pipe()
	go l.carry(a2, b1) // phone -> anchor
	go l.carry(c2, d1) // anchor -> phone
	return &joined{r: d2, w: a1, c: []net.Conn{a1, d2}}, &joined{r: b2, w: c1, c: []net.Conn{c1, b2}}
}

func (l slowLink) carry(from, to net.Conn) {
	type chunk struct {
		at time.Time
		b  []byte
	}
	q := make(chan chunk, 1024)
	go func() {
		for c := range q {
			if d := time.Until(c.at); d > 0 {
				time.Sleep(d)
			}
			if _, err := to.Write(c.b); err != nil {
				break
			}
		}
		to.Close()
	}()
	buf := make([]byte, 32<<10)
	for {
		k, err := from.Read(buf)
		if k > 0 {
			q <- chunk{time.Now().Add(l.oneWay), append([]byte(nil), buf[:k]...)}
		}
		if err != nil {
			close(q)
			return
		}
	}
}

type joined struct {
	r, w net.Conn
	c    []net.Conn
	once sync.Once
}

func (j *joined) Read(p []byte) (int, error)  { return j.r.Read(p) }
func (j *joined) Write(p []byte) (int, error) { return j.w.Write(p) }
func (j *joined) Close() error {
	j.once.Do(func() {
		for _, c := range j.c {
			c.Close()
		}
	})
	return nil
}
func (j *joined) LocalAddr() net.Addr  { return j.r.LocalAddr() }
func (j *joined) RemoteAddr() net.Addr { return j.r.RemoteAddr() }
func (j *joined) SetDeadline(t time.Time) error {
	_ = j.w.SetDeadline(t)
	return j.r.SetDeadline(t)
}
func (j *joined) SetReadDeadline(t time.Time) error  { return j.r.SetReadDeadline(t) }
func (j *joined) SetWriteDeadline(t time.Time) error { return j.w.SetWriteDeadline(t) }

// slowSol is the phone's Sol: each stream to the Anchor takes a round trip to open, as Sol's
// /p/dial does over its session, and then carries bytes with the link's delay.
type slowSol struct {
	sol.API
	n     *Node
	link  slowLink
	dials int
	mu    sync.Mutex
}

func (s *slowSol) WhoAmI(ctx context.Context) (sol.WhoAmI, error) {
	var w sol.WhoAmI
	w.Person.ID, w.Device.ID = "me", "phone"
	return w, nil
}

func (s *slowSol) Dial(ctx context.Context, req sol.DialRequest) (net.Conn, error) {
	s.mu.Lock()
	s.dials++
	s.mu.Unlock()
	time.Sleep(2 * s.link.oneWay)
	phone, anchor := s.link.pipe()
	go s.n.serveListenerStream(anchor)
	return phone, nil
}

func tapEnv(name string, def time.Duration) time.Duration {
	if v, err := strconv.Atoi(os.Getenv("ARES_TAP_" + name + "_MS")); err == nil {
		return time.Duration(v) * time.Millisecond
	}
	return def
}

func TestTapToSoundThroughMyAnchor(t *testing.T) {
	exe := browsertest.Executable()
	if exe == "" || testing.Short() {
		t.Skip("set ARES_CHROMIUM")
	}
	oneWay := tapEnv("ONEWAY", 150*time.Millisecond) // Sol's link, each way
	pyStart := tapEnv("START", 500*time.Millisecond) // yt-dlp's interpreter starting
	extract := tapEnv("EXTRACT", 3000*time.Millisecond)
	thumb := tapEnv("THUMB", 250*time.Millisecond)
	firstByte := tapEnv("FIRSTBYTE", 300*time.Millisecond) // YouTube's first audio bytes
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()
	t.Setenv("SOL_FILES", t.TempDir())
	n := openTestNode(t)
	mb := httptest.NewServer(http.NotFoundHandler()) // a music index that knows nothing
	defer mb.Close()
	n.mbIndex().base = mb.URL
	prepareAllowLocal = true
	defer func() { prepareAllowLocal = false }()
	media, _ := filepath.Abs("../../fixtures/audio/harbor-drift.mp3")
	// The stand-in's "YouTube": the audio, served with ranges, for anything Ares fetches
	// itself from a resolved address.
	yt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(firstByte)
		http.ServeFile(w, r, media)
	}))
	defer yt.Close()
	sec := func(d time.Duration) string { return fmt.Sprintf("%.3f", d.Seconds()) }
	n.bundled = filepath.Join(t.TempDir(), "yt-dlp")
	callLog := filepath.Join(t.TempDir(), "calls")
	// With ARES_TAP_ONECORE=1 the lookup is work for the processor, not a wait: every
	// stand-in yt-dlp does it on the same one core, so two at once take twice as long, as
	// on APV's one-core Anchor.
	burn := "sleep " + sec(extract)
	if os.Getenv("ARES_TAP_ONECORE") == "1" {
		burn = fmt.Sprintf(`taskset -c 0 python3 -c 'n=0
while n < %d: n+=1'`, int(extract.Seconds()*8e6))
	}
	script := `#!/bin/sh
set -eu
log=` + callLog + `
sleep ` + sec(pyStart) + `
info=""; skip=""; prev=""
for a; do
 case "$prev" in --load-info-json) info="$a" ;; esac
 case "$a" in --skip-download) skip=1 ;; esac
 prev="$a"
done
for last; do :; done
case "$last" in
 https://music.youtube.com/search*) echo '{"entries":[{"id":"ttttttttttt","title":"Tidewater","artist":"Fixture Band","duration":240},{"id":"sssssssssss","title":"Second Song","artist":"Fixture Band","duration":200}]}'; exit 0 ;;
esac
id=ttttttttttt; title=Tidewater
case "$last$info" in *sssssssssss*|*Second*) id=sssssssssss; title='Second Song' ;; esac
if [ -z "$info" ]; then
 echo "extract $id" >> "$log"
 ` + burn + `
fi
mkdir -p 'Fixture Band - NA'
printf '{"id":"%s","title":"%s","artist":"Fixture Band","ext":"mp3","url":"` + yt.URL + `/a.mp3","http_headers":{}}' "$id" "$title" > "Fixture Band - NA/NA $title.info.json"
sleep ` + sec(thumb) + `
if [ -n "$skip" ]; then echo "prepared $id" >> "$log"; exit 0; fi
echo "download $id" >> "$log"
sleep ` + sec(firstByte) + `
out="Fixture Band - NA/NA $title.mp3.part"
: > "$out"
size=$(wc -c < ` + media + `)
off=0
while [ $off -lt $size ]; do
 dd if=` + media + ` bs=8192 skip=$((off/8192)) count=1 2>/dev/null >> "$out"
 off=$((off+8192))
 sleep 0.03
done
mv "$out" "Fixture Band - NA/NA $title.mp3"
echo $id
`
	if err := os.WriteFile(n.bundled, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	s := &slowSol{n: n, link: slowLink{oneWay}}
	origin, stop, err := listener.Connect(ctx, s, "anchor")
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	b, err := browsertest.Launch(ctx, exe)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	p, err := b.NewPage(ctx, 390, 844, true)
	if err != nil {
		t.Fatal(err)
	}
	if err = p.Go(ctx, strings.Replace(origin, "/login?", "/login?", 1)+"#search"); err != nil {
		t.Fatal(err)
	}
	check := func(q string, wait time.Duration) {
		t.Helper()
		if err := p.WaitFor(ctx, q, wait); err != nil {
			var dump string
			_ = p.Eval(ctx, `location.hash+' | '+document.querySelector('#now-sub')?.textContent+' | '+document.querySelector('#toast')?.textContent+' | '+(document.querySelector('.view:not([hidden])')?.innerText||'').slice(0,300)`, &dump)
			t.Fatal(q, err, p.Errors, dump)
		}
	}
	run := func(q string) {
		t.Helper()
		if err := p.Eval(ctx, q, nil); err != nil {
			t.Fatal(err)
		}
	}
	check(`!document.querySelector('#search').hidden`, 20*time.Second)
	run(`document.querySelector('#q').value='fixture band tidewater';document.querySelector('#search-form').requestSubmit()`)
	tapTitle := "Tidewater"
	if os.Getenv("ARES_TAP_ROW") == "2" {
		tapTitle = "Second Song" // the second result: looked up after the first, ahead
	}
	row := `[...document.querySelectorAll('#results .trow.result')].find(r=>r.dataset.source==='yt' && r.querySelector('.t1').textContent==='` + tapTitle + `')`
	check(row, 30*time.Second)
	settle := tapEnv("SETTLE", 4000*time.Millisecond) // a person reading the results before tapping
	time.Sleep(settle)
	s.mu.Lock()
	before := s.dials
	s.mu.Unlock()
	tapped := time.Now()
	run(row + `.querySelector('.trow-main').click()`)
	check(`!document.querySelector('#audio').paused && document.querySelector('#audio').currentTime>0`, 40*time.Second)
	sound := time.Since(tapped)
	s.mu.Lock()
	dials := s.dials - before
	s.mu.Unlock()
	var st StartTime
	for i := 0; i < 50; i++ {
		if l := n.StartTimes(); len(l) > 0 {
			st = l[0]
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	calls, _ := os.ReadFile(callLog)
	t.Logf("link %v each way; yt-dlp start %v, YouTube lookup %v (one core: %v), thumbnail %v, first bytes %v; tapped %s %v after the results",
		oneWay, pyStart, extract, os.Getenv("ARES_TAP_ONECORE") == "1", thumb, firstByte, tapTitle, settle)
	t.Logf("tap to sound %.1fs (page: host ready %.1fs, sound %.1fs, ready ahead %v, nudged %v; host: yt-dlp to first bytes %.1fs); %d Sol streams opened after the tap; yt-dlp calls: %s",
		sound.Seconds(), float64(st.Ready)/1000, float64(st.Sound)/1000, st.Ahead, st.Nudged, float64(st.YTDLP)/1000, dials, strings.ReplaceAll(strings.TrimSpace(string(calls)), "\n", ", "))
	if dir := os.Getenv("ARES_SHOTS"); dir != "" {
		_ = p.Screenshot(ctx, filepath.Join(dir, "tap-to-sound.png"))
	}
	if limit := pyStart + extract + thumb + firstByte + 20*oneWay + 3*time.Second; sound > limit {
		t.Fatalf("tap to sound %v, more than %v", sound, limit)
	}
}

// A tapped song that something other than the person pauses before it starts (APV, Dec 25:
// a song sat loaded at 0:00 until the player bar was tapped) starts anyway, and its start
// time says so.
func TestTappedSongStartsWhenPausedBeforeItPlays(t *testing.T) {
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
		if err := p.WaitFor(ctx, q, 20*time.Second); err != nil {
			t.Fatal(q, err, p.Errors)
		}
	}
	run := func(q string) {
		t.Helper()
		if err := p.Eval(ctx, q, nil); err != nil {
			t.Fatal(err)
		}
	}
	check(`!document.querySelector('#search').hidden`)
	run(`document.querySelector('#q').value='drake';document.querySelector('#search-form').requestSubmit()`)
	row := `[...document.querySelectorAll('#results .trow.result')].find(r=>r.querySelector('.t1').textContent==='Hotline Bling' && r.dataset.source==='yt')`
	check(row)
	// The first time the song is told to play, something pauses it at once, as Android did.
	run(`(()=>{const a=document.querySelector('#audio'); a.addEventListener('play', ()=>setTimeout(()=>a.pause(),0), {once:true})})()`)
	run(row + `.querySelector('.trow-main').click()`)
	check(`!document.querySelector('#audio').paused && document.querySelector('#audio').currentTime>0`)
	var st StartTime
	for i := 0; i < 50 && !st.Nudged; i++ {
		if l := n.StartTimes(); len(l) > 0 {
			st = l[0]
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !st.Nudged {
		t.Fatalf("the start isn't marked as started by the page: %+v", st)
	}
	// A pause the person makes stays.
	run(`document.querySelector('#pp').click()`)
	time.Sleep(1500 * time.Millisecond)
	var paused bool
	_ = p.Eval(ctx, `document.querySelector('#audio').paused`, &paused)
	if !paused {
		t.Fatal("the person's pause didn't hold")
	}
}

// A pause from the platform can precede canplay. Completing the save
// between canplay and the player's retry replaces the pending entry but
// leaves the very same media element and playback attempt on screen.
func TestLocalStartRecoversAcrossSave(t *testing.T) {
	if browsertest.Executable() == "" || testing.Short() {
		t.Skip("set ARES_CHROMIUM")
	}
	tone, _ := filepath.Abs("../../fixtures/audio/youtube-style.m4a")
	n, _ := streamFixtureFile(t, false, "0.26", tone)
	srv := httptest.NewServer(n.PrivateHandler(PrivateOptions{Token: "test"}))
	t.Cleanup(srv.Close)
	u := browserPlayer(t, srv.URL+"/login?token=test", 390, 844, true)
	u.js(`document.querySelector('#bottom-nav [data-tab=search]').click(); document.querySelector('#q').value='Stream'; document.querySelector('#search-form').requestSubmit()`)
	const row = "#results .trow.result[data-source=yt] .trow-main"
	u.wait(`document.querySelector('` + row + `')`)
	// Delay only the UI's receipt of the save result. Do not hold back
	// any audio, or manufacture media readiness events.
	u.js(`(()=>{
	  const a = document.querySelector('#audio'), fetch = window.fetch;
	  const ready = new Promise(resolve => a.addEventListener('canplay', () => setTimeout(resolve, 80), {once:true}));
	  window.fetch = async (path, ...args) => {
	    const res = await fetch(path, ...args);
	    if (path === '/api/action/ares.song_save') await ready;
	    return res;
	  };
	  a.addEventListener('play', () => a.pause(), {once:true});
	})()`)
	u.click(row)
	u.wait(`document.querySelector('#p-like').dataset.like.startsWith(` + jsq(n.ArtistID()+"/") + `)`)
	u.wait(`document.querySelector('#audio').src.includes('/api/partial/') && document.querySelector('#audio').currentTime > 0.2 && !document.querySelector('#audio').paused`)
	if rows := n.StartTimes(); len(rows) != 1 || !rows[0].Nudged || rows[0].Saved || rows[0].Through != "" {
		t.Fatalf("missing recovery of the original local tap %+v", rows)
	}
}
