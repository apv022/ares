package node

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestIntegratedDelayedHistory(t *testing.T) {
	if testing.Short() || os.Getenv("ARES_CHROMIUM") == "" {
		t.Skip("set ARES_CHROMIUM")
	}
	for _, paired := range []bool{false, true} {
		t.Run(fmt.Sprintf("Anchor=%v", paired), func(t *testing.T) {
			src := filepath.Join(t.TempDir(), "progress.m4a")
			encodeProbe(t, probePCM(22), src)
			fixture, _ := streamFixtureFile(t, false, "8", src)
			n := fixture
			var login string
			width := 1440
			if paired {
				_, hostNode, person, host := anchorPair(t)
				n = hostNode
				n.bundled, n.ytmURL, n.lrclibURL = fixture.bundled, fixture.ytmURL, fixture.lrclibURL
				login = meteredAnchor(t, n, person, host, func(w http.ResponseWriter, r *http.Request, h http.Handler) { h.ServeHTTP(w, r) })
				width = 412
			} else {
				srv := httptest.NewServer(n.PrivateHandler(PrivateOptions{Token: "test"}))
				t.Cleanup(srv.Close)
				login = srv.URL + "/login?token=test"
			}
			n.mbIndex().base = "http://127.0.0.1:9"
			no := false
			if _, err := n.SetSettings(SettingsInput{Autoplay: &no}); err != nil {
				t.Fatal(err)
			}
			b := importFixture(t, n, "Saved B.wav", toneWAV(24))
			c := importFixture(t, n, "Unheard C.wav", toneWAV(25))
			gate := filepath.Join(t.TempDir(), "release")
			release := func() {
				if err := os.WriteFile(gate, []byte("ok"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			script := strings.Replace(string(mustRead(t, n.bundled)), "sleep 8", fmt.Sprintf("for i in $(seq 1 600); do test -e %q && break; sleep 0.1; done", gate), 1)
			if !strings.Contains(script, gate) {
				t.Fatal("missing gate")
			}
			if err := os.WriteFile(n.bundled, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(release)
			u := browserPlayer(t, meterURL(t, login), width, 864, paired)
			u.watchAudio()
			const titles = `[...document.querySelectorAll('#library-list .trow .t1')].map(x=>x.textContent).join('|')`
			u.click("[data-tab=library]")
			u.wait(`document.querySelector('#history-on') && ` + titles + `===""`)
			u.click("[data-lib=saved]")
			u.wait(`document.querySelectorAll('#library-list .trow').length===2`)
			u.js(`document.querySelector('[data-tab=search]').click();document.querySelector('#q').value='Stream';document.querySelector('#search-form').requestSubmit()`)
			u.wait(`document.querySelector('#results .trow.result[data-source=yt] .trow-main')`)
			u.js(`begin(); document.querySelector('#results .trow.result[data-source=yt] .trow-main').click()`)
			u.wait(`marks.pcm>0 && document.querySelector('#audio').currentTime>.65 && document.querySelector('#audio').src.includes('/api/partial/')`)
			u.audioTiming("A progressive")
			if len(n.Locals()) != 2 {
				t.Fatal("A imported before B")
			}
			u.click("#p-expand")
			u.wait(`document.querySelector('#now-playing').open && [...document.querySelectorAll('.np-tools button')].sort((a,b)=>a.getBoundingClientRect().left-b.getBoundingClientRect().left).map(b=>b.id).join(',')==="np-speed,np-sleep,np-radio,np-lyrics,np-queue"`)
			u.click("#np-close")
			u.click("[data-tab=library]")
			u.click("[data-lib=saved]")
			u.wait(`document.querySelector('#library-list [aria-label^="Play Saved B by"]')`)
			u.js(`begin();document.querySelector('#library-list [aria-label^="Play Saved B by"]').click()`)
			u.wait(`marks.pcm>0 && document.querySelector('#now-title').textContent==='Saved B' && document.querySelector('#audio').currentTime>.55`)
			u.audioTiming("B saved")
			u.click("[data-tab=library]")
			u.wait(`document.querySelector('#history-on') && ` + titles + `==="Saved B"`)
			if len(n.Locals()) != 2 {
				t.Fatal("unexpected early A save")
			}
			release()
			u.wait(titles + `==="Saved B|Low Tide"`)
			h := n.History(0)["tracks"].([]TrackView)
			if len(h) != 2 || h[0].Track != b.ID || h[1].Track == c.ID || !h[0].Played.After(*h[1].Played) {
				t.Fatal(h)
			}
			t.Logf("B then A after release, no C: %s, %s", h[0].Played, h[1].Played)
			starts := n.StartTimes()
			if len(starts) != 2 || !starts[0].Saved || starts[0].Download != nil || starts[1].Saved || starts[1].Download == nil || starts[1].Download.Imported <= 0 || starts[1].Download.Bytes <= 0 || starts[1].Sound <= 0 || paired != (starts[1].Through == "anchor") {
				t.Fatal(starts)
			}
			t.Logf("A startup %dms, download %+v", starts[1].Sound, *starts[1].Download)
			u.js(`aresNativeControl("pause")`)
			time.Sleep(200 * time.Millisecond)
			u.js(`begin();document.querySelector('#library-list [aria-label^="Play Low Tide by"]').click()`)
			u.wait(`marks.pcm>0 && ` + titles + `==="Low Tide|Saved B"`)
			u.audioTiming("A replay")
			if ss := n.StartTimes(); len(ss) != 3 || !ss[0].Saved || ss[0].Download != nil {
				t.Fatal(ss)
			}
			u.js(`aresNativeControl("pause")`)
			time.Sleep(300 * time.Millisecond)
			u.js(`location.reload()`)
			time.Sleep(500 * time.Millisecond)
			u.wait(`document.querySelector('#history-on') && ` + titles + `==="Low Tide|Saved B"`)
			if len(n.Locals()) != 3 {
				t.Fatal(n.Locals())
			}
			reopened, err := Open(Options{Dir: n.dir, Logf: t.Logf})
			if err != nil {
				t.Fatal(err)
			}
			after := reopened.loadHistory().Entries
			if len(after) != 2 || after[1].Track != h[1].Track || after[0].Track != b.ID {
				t.Fatal(after)
			}
			t.Log("browser and disk reopen A then B, no C; Up next far right")
		})
	}
}
