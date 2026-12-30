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
	srv := httptest.NewServer(n.PrivateHandler(PrivateOptions{Token: "test"}))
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
	t.Logf("held after %d/%d bytes; starts %+v", opening, len(tone), n.StartTimes())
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
	count := requests.Load()
	u.js(`aresNativeControl("pause")`)
	u.wait(`document.querySelector('#audio').paused`)
	u.js("new Promise(resolve=>setTimeout(resolve,150))")
	u.js(`begin(); document.querySelector('` + row + `').click()`)
	u.wait(`marks.pcm>0 && document.querySelector('#audio').currentTime>.1 && document.querySelector('#audio').src.includes('/api/draft/')`)
	u.audioTiming("saved")
	if requests.Load() != count || len(n.Locals()) != 1 {
		t.Fatal("replay downloaded again")
	}
	rows := n.StartTimes()
	if len(rows) != 2 || !rows[0].Saved || rows[0].YTDLP != 0 || rows[1].Saved || rows[1].Through != "" {
		t.Fatalf("wrong diagnostics %+v", rows)
	}
	if n.Locals()[0].Source != "youtube:fixtureAAAA" {
		t.Fatal("wrong source")
	}
}
