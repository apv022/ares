package node

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/apv022/ares/internal/browsertest"
)

// A held media response may not appear in Chromium's Resource Timing
// entries. Observe the first successful body write at the actual route.
type partialTimingWriter struct {
	http.ResponseWriter
	tap   time.Time
	first *atomic.Int64
}

func (w *partialTimingWriter) Write(p []byte) (int, error) {
	n, err := w.ResponseWriter.Write(p)
	if n > 0 {
		w.first.CompareAndSwap(0, time.Since(w.tap).Microseconds())
	}
	return n, err
}

func (w *partialTimingWriter) Flush() { _ = http.NewResponseController(w.ResponseWriter).Flush() }

// Same helper, local node and player as a Linux This device start. The
// synthetic search never reaches an outside service. The server cannot
// finish sending the CC0 fragmented AAC tone until Chromium renders it.
func TestLocalProgressiveStartInBrowser(t *testing.T) {
	if browsertest.Executable() == "" || testing.Short() {
		t.Skip("set ARES_CHROMIUM")
	}
	helper, err := filepath.Abs("../../cmd/ares/audio/runtime/python")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(helper); os.IsNotExist(err) {
		t.Skip("stage the bundled Linux helper")
	}
	t.Setenv("SOL_FILES", t.TempDir())
	n := openTestNode(t)
	n.mbIndex().base = "http://127.0.0.1:9"
	no := false
	if _, err = n.SetSettings(SettingsInput{Autoplay: &no}); err != nil {
		t.Fatal(err)
	}
	tone := mustRead(t, "../../fixtures/audio/youtube-style.m4a")
	const opening = 64 << 10
	var requests, finished atomic.Int32
	gate := make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	var tap time.Time
	tapped := make(chan struct{})
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/media/fixtureAAAA.m4a" {
			http.NotFound(w, r)
			return
		}
		<-tapped
		requests.Add(1)
		t.Log("origin request", time.Since(tap))
		w.Header().Set("Content-Type", "audio/mp4")
		w.Header().Set("Content-Length", fmt.Sprint(len(tone)))
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		select {
		case <-time.After(300 * time.Millisecond):
		case <-r.Context().Done():
			return
		}
		if _, err := w.Write(tone[:opening]); err != nil {
			return
		}
		w.(http.Flusher).Flush()
		t.Log("origin sent opening", time.Since(tap))
		select {
		case <-gate:
		case <-r.Context().Done():
			return
		}
		if _, err := w.Write(tone[opening:]); err == nil {
			finished.Add(1)
		}
	}))
	t.Cleanup(origin.Close)

	fixtureMediaURL = origin.URL + "/media/"
	t.Cleanup(func() { fixtureMediaURL = "" })
	n.bundled = filepath.Join(t.TempDir(), "local-only")
	n.jsRuntime = filepath.Join(filepath.Dir(helper), "qjs")
	script := `#!/bin/sh
set -eu
for last; do :; done
case "$last" in
 'https://music.youtube.com/search?q=Signal#songs') echo '{"entries":[{"id":"fixtureAAAA","title":"Opening signal","artist":"Test Lab"}]}' ;;
 '` + fixtureMediaURL + `fixtureAAAA.m4a') exec '` + helper + `' "$@" ;;
 *) exit 2 ;;
esac
`
	if err = os.WriteFile(n.bundled, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	var request, first atomic.Int64
	handler := n.PrivateHandler(PrivateOptions{Token: "test"})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/partial/fixtureAAAA" {
			<-tapped
			request.CompareAndSwap(0, time.Since(tap).Microseconds())
			w = &partialTimingWriter{w, tap, &first}
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	u := browserPlayer(t, meterURL(t, srv.URL+"/login?token=test"), 412, 864, true)
	u.watchAudio()
	defer release()
	u.js(`document.querySelector('#bottom-nav [data-tab=search]').click();document.querySelector('#q').value='Signal';document.querySelector('#search-form').requestSubmit()`)
	const row = `#results .trow.result[data-source=yt] .trow-main`
	u.wait(`document.querySelector('` + row + `')`)
	tap = time.Now()
	close(tapped)
	u.js(`begin(); document.querySelector('` + row + `').click()`)
	if err := u.page.WaitFor(u.ctx, `marks.pcm>0 && document.querySelector('#audio').currentTime>.1 && document.querySelector('#audio').src.includes('/api/partial/')`, 60*time.Second); err != nil {
		t.Fatal(err, n.Lookups())
	}
	if len(n.Locals()) != 0 || finished.Load() != 0 {
		t.Fatal("save preceded rendered audio")
	}
	u.audioTiming("in progress")
	if request.Load() == 0 || first.Load() < request.Load() {
		t.Fatal("missing local stream request or first body write")
	}
	// The Go clock starts before dispatch to Chromium. Use the route's
	// own clock for its latency and the browser clock for tap to PCM.
	t.Logf("partial GET to first body write %v", time.Duration(first.Load()-request.Load())*time.Microsecond)
	early := n.StartTimes()
	if len(early) != 1 || early[0].Saved || early[0].Download == nil {
		t.Fatalf("missing live timings %+v", early)
	}
	d := early[0].Download
	t.Logf("held after %d/%d bytes, tap to ready %d ms, playing %d ms, helper %+v", opening, len(tone), early[0].Ready, early[0].Sound, *d)
	if d.Attempt != 1 || d.Reused || d.Spawn <= 0 || d.Helper < d.Spawn || d.Format < d.Helper ||
		d.Transfer < d.Format || d.Bytes < d.Transfer || d.Complete != 0 || d.Imported != 0 || d.Failed {
		t.Fatalf("inconsistent helper timings %+v", d)
	}
	select {
	case <-time.After(600 * time.Millisecond):
	case <-t.Context().Done():
		t.Fatal("cancelled")
	}
	release()
	if err := u.page.WaitFor(u.ctx, `document.querySelector('#p-like').dataset.like.startsWith(`+jsq(n.ArtistID()+"/")+`) && document.querySelector('#audio').currentTime>.85`, 20*time.Second); err != nil {
		var state string
		_ = u.page.Eval(u.ctx, `JSON.stringify([document.querySelector('#p-like').dataset.like,document.querySelector('#audio').currentTime,document.querySelector('#now-sub').textContent])`, &state)
		t.Fatalf("waiting for save: %v, library=%d, player=%s, lookups=%v", err, len(n.Locals()), state, n.Lookups())
	}
	if len(n.Locals()) != 1 || finished.Load() == 0 {
		t.Fatal("no complete track")
	}
	t.Logf("saved at %v after %d origin requests", time.Since(tap), requests.Load())
	done := n.StartTimes()[0].Download
	if done == nil || done.Bytes != d.Bytes || done.Complete < done.Bytes || done.Imported < done.Complete || done.Failed || d.Imported != 0 {
		t.Fatalf("inconsistent saved timing %+v, earlier %+v", done, d)
	}
	t.Logf("completed helper %+v", *done)
	count := requests.Load()
	u.js(`aresNativeControl("pause")`)
	u.wait(`document.querySelector('#audio').paused`)
	u.click("#open-settings-top")
	u.wait(`document.querySelector('#settings').open`)
	u.click("#s-starts > summary")
	u.wait(`document.querySelector('#s-start-list details')?.textContent.includes('Library saved')`)
	u.click("#s-start-list summary")
	u.js(`document.querySelector('#s-starts').scrollIntoView({block:'end'})`)
	u.wait(`document.querySelector('#settings').scrollWidth <= document.querySelector('#settings').clientWidth`)
	u.shot("local-start")
	u.js(`Object.defineProperty(navigator, "clipboard", {configurable:true,value:{writeText:async text=>window.copied=text}})`)
	u.click("#s-start-latest")
	u.wait(`window.copied?.includes('This device') && copied.includes('Player started') && copied.includes('First file bytes') &&
		copied.includes('Library saved') && !/fixtureAAAA|Opening signal|Test Lab|https?:|127\.0\.0\.1|\.m4a|\[debug\]/i.test(copied)`)
	u.click("#settings .sheet-head button")
	u.wait(`!document.querySelector('#settings').open`)
	u.js(`begin(); document.querySelector('` + row + `').click()`)
	u.wait(`marks.pcm>0 && document.querySelector('#audio').currentTime>.1 && document.querySelector('#audio').src.includes('/api/draft/')`)
	u.audioTiming("saved")
	if requests.Load() != count || len(n.Locals()) != 1 {
		t.Fatal("replay downloaded again")
	}
	rows := n.StartTimes()
	if len(rows) != 2 || !rows[0].Saved || rows[0].YTDLP != 0 || rows[0].Download != nil || rows[1].Saved || rows[1].Through != "" {
		t.Fatalf("wrong diagnostics %+v", rows)
	}
	if n.Locals()[0].Source != "youtube:fixtureAAAA" {
		t.Fatal("wrong source")
	}
}
