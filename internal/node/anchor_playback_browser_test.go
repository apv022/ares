package node

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/apv022/ares/internal/browsertest"
	"github.com/apv022/ares/internal/listener"
	"github.com/apv022/sol/sdk/go/sol"
	"github.com/apv022/sol/sdk/go/sol/memsol"
)

// Use the real authenticated loopback bridge and listener handler. Only the
// test network can hold back part of a response or count requests.
func meteredAnchor(t *testing.T, n *Node, person *memsol.Person, host *memsol.Device, observe func(http.ResponseWriter, *http.Request, http.Handler)) string {
	t.Helper()
	h := n.PrivateHandler(PrivateOptions{Listener: true})
	person.OnDial("ares", func(conn net.Conn, c sol.Caller, path string) {
		if !c.Self || path != listener.Path {
			conn.Close()
			return
		}
		srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { observe(w, r, h) }), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: listenerIdle}
		_ = srv.Serve(&singleStream{Conn: conn})
	})
	login, stop, err := listener.Connect(t.Context(), person.AddDevice("phone", false).Client("ares"), host.ID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	return login
}

type holdAfter struct {
	http.ResponseWriter
	ctx     context.Context
	sent    *atomic.Int64
	limit   int
	release <-chan struct{}
	profile string
}

func (w *holdAfter) Write(p []byte) (int, error) {
	n := 0
	if w.limit > 0 {
		var err error
		n, err = w.ResponseWriter.Write(p[:min(len(p), w.limit)])
		w.sent.Add(int64(n))
		w.limit -= n
		if err != nil || n == len(p) {
			return n, err
		}
	}
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
	select {
	case <-w.release:
	case <-w.ctx.Done():
		return n, w.ctx.Err()
	}
	// Terminate once data really reached the player. For the paced
	// transport, allow a little more than the encoded bit rate.
	switch w.profile {
	case "cut":
		return n, io.ErrUnexpectedEOF
	case "paced":
		select {
		case <-time.After(650 * time.Millisecond):
		case <-w.ctx.Done():
			return n, w.ctx.Err()
		}
	}
	k, err := w.ResponseWriter.Write(p[n:])
	w.sent.Add(int64(k))
	return n + k, err
}

// Use the same AudioWorklet recorder as the continuity tests. All timestamps
// are relative to the UI action, including request and response-start from
// resource timing (available after the held response is released).
const tapMarks = `
 window.begin=()=>{window.marks={tap:performance.now()};performance.clearResourceTimings()};
 const el=document.querySelector('#audio');
 for(const name of ['loadstart','loadeddata','playing']) el.addEventListener(name,()=>{if(window.marks)marks[name]??=performance.now()-marks.tap});
 window.timing=()=>{
  const resources=performance.getEntriesByType('resource').filter(r=>r.startTime>=marks.tap && /\/api\/(owned|partial|draft)\//.test(r.name));
  const r=resources[0];
  return JSON.stringify({...marks,tap:undefined,request:r?.requestStart-marks.tap,response:r?.responseStart-marks.tap,
    routes:resources.length},(_,v)=>typeof v==='number'?Math.round(v):v);
 };
`

func (u *playerPage) watchAudio() {
	u.js(strings.Replace(recordPCM, "if (blocks.length ||", "if (window.marks && !marks.pcm && e.data.some(x=>x!==0)) marks.pcm=performance.now()-marks.tap; if (blocks.length ||", 1))
	u.js(tapMarks)
}
func (u *playerPage) audioTiming(label string) {
	u.t.Helper()
	var out string
	if err := u.page.Eval(u.ctx, "timing()", &out); err != nil {
		u.t.Fatal(err)
	}
	u.t.Logf("%s ms from tap %s", label, out)
}

func TestSavedAnchorStreaming(t *testing.T) {
	if browsertest.Executable() == "" || testing.Short() {
		t.Skip("set ARES_CHROMIUM")
	}
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg required")
	}
	for _, profile := range []string{"m4a", "flac", "paced", "cut", "decode"} {
		t.Run(profile, func(t *testing.T) {
			format := "m4a"
			if profile == "flac" {
				format = profile
			}
			phone, n, person, host := anchorPair(t)
			no := false
			if _, err := n.SetSettings(SettingsInput{Autoplay: &no}); err != nil {
				t.Fatal(err)
			}
			n.lrclibURL = "http://127.0.0.1:9/"
			n.ytmURL = n.lrclibURL
			n.mbIndex().base = "http://127.0.0.1:9"
			dir := filepath.Join(n.LibraryDir(), "Signal", "Stream")
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			var refs []PlaylistTrack
			for i := 0; i < 2; i++ {
				seconds := 60 + i
				if profile == "paced" && i == 0 {
					seconds = 180
				} else if format == "flac" {
					seconds = 8 + i
				}
				encodeProbe(t, probePCM(seconds), filepath.Join(dir, fmt.Sprintf("Side %d.%s", i+1, format)))
				if got, err := n.AdoptLibraryFolder(t.Context()); got != 1 || err != nil {
					t.Fatal(got, err)
				}
				refs = append(refs, PlaylistTrack{n.ArtistID(), n.Locals()[i].ID})
			}
			if profile == "cut" {
				refs = refs[:1] // single track uses native media and byte ranges
			}
			if _, err := n.SavePlaylist("Night Waves", refs, false); err != nil {
				t.Fatal(err)
			}
			first := n.Locals()[0]
			path := "/api/owned/" + strings.TrimPrefix(first.Hash, "sha256:")
			var calls, acquire atomic.Int32
			var sent atomic.Int64
			var ranged atomic.Bool
			var release sync.Once
			free := make(chan struct{})
			resume := func() { release.Do(func() { close(free) }) }
			defer resume()
			login := meteredAnchor(t, n, person, host, func(w http.ResponseWriter, r *http.Request, h http.Handler) {
				if strings.HasPrefix(r.URL.Path, "/api/action/ares.song_") {
					acquire.Add(1)
				}
				if r.URL.Path == path {
					rg := r.Header.Get("Range")
					if rg != "" && !strings.HasPrefix(rg, "bytes=0-") {
						ranged.Store(true)
					} else {
						// Keep zero-based reads gated even when a seek hands
						// off to the native decoder for MP4 header parsing.
						// Otherwise a fast loopback can supply the whole file
						// before the decoder needs a nonzero range.
						if calls.Add(1) == 1 || profile == "m4a" {
							if profile == "paced" {
								time.Sleep(725 * time.Millisecond)
							}
							w = &holdAfter{w, r.Context(), &sent, 96 * 1024, free, profile}
						}
					}
				}
				h.ServeHTTP(w, r)
			})
			u := openPlayerPage(t, meterURL(t, login), 412, 864, true)
			u.watchAudio()
			if profile == "decode" {
				// A fast connection and slow full decode must not discard a
				// playable prefix or make a second network request. Keep the
				// full PCM unavailable past the normal 1.6 s network deadline.
				resume()
				u.js(`(()=>{
					const ctx=new AudioContext(), decode=ctx.decodeAudioData.bind(ctx);
					const gate=new Promise(resolve=>window.finishDecode=resolve);
					ctx.decodeAudioData=async data=>{
						const full=data.byteLength>1000000;
						const pcm=await decode(data);
						if(full){window.fullWaiting=true;await gate}
						return pcm
					};
				})()`)
			}
			u.js(`begin();document.querySelector('[aria-label="Play playlist Night Waves"]').click()`)
			u.wait("marks.pcm>0")
			t.Logf("first rendered audio with %d/%d bytes sent via %d initial requests", sent.Load(), first.Size, calls.Load())
			if profile == "decode" {
				u.wait("window.fullWaiting && framesCaptured()>90000")
				if calls.Load() != 1 || acquire.Load() != 0 || sent.Load() != first.Size {
					t.Fatal("unexpected retry while waiting for the full decode")
				}
				u.js("finishDecode()")
				u.wait("framesCaptured()>120000")
				u.wait("!document.querySelector('#audio').hasAttribute('src') && document.body.classList.contains('is-playing')")
				return
			}
			if sent.Load() >= first.Size || calls.Load() != 1 || acquire.Load() != 0 {
				t.Error("saved tap fetched file twice, waited for transfer, or initiated acquisition")
			}
			if profile == "cut" || profile == "paced" {
				u.wait("framesCaptured()>48000")
				resume()
				u.wait("framesCaptured()>258000")
				var samples []int
				if err := u.page.Eval(u.ctx, "pcm().slice(0,258000)", &samples); err != nil {
					t.Fatal(err)
				}
				ref := probePCM(6)
				shift := probeOffset(t, samples, ref, 5*signalRate) - probeOffset(t, samples, ref, signalRate/2)
				silence := longestSilence(samples[signalRate/2 : 5*signalRate])
				t.Logf("%s: shift %d samples, longest silence %d samples, %d of %d bytes on first request, range=%t", profile, shift, silence, sent.Load(), first.Size, ranged.Load())
				if shift != 0 || silence > 3 || sent.Load() >= first.Size || calls.Load() != 1 || ranged.Load() != (profile == "cut") ||
					len(phone.Locals()) != 0 || acquire.Load() != 0 {
					t.Fatal("saved stream discontinuity, duplicate or wrong request")
				}
				return
			}
			if format == "m4a" {
				u.js("aresNativeControl('seek:47000')")
				u.wait("document.querySelector('#audio').currentTime>47 && !document.querySelector('#audio').seeking && !document.querySelector('#audio').paused")
				t.Logf("seek to 47s with %d of %d bytes sent from the start, nonzero range=%t", sent.Load(), first.Size, ranged.Load())
				if !ranged.Load() || sent.Load() >= first.Size {
					t.Error("expected range seek before full transfer")
				}
			}
			resume()
			u.wait(`performance.getEntriesByType('resource').some(r=>r.name.includes('/api/owned/'))`)
			u.audioTiming("cold " + format)
			if format == "flac" {
				// Include the handoff from the throttled opening block to
				// the remaining decoded frames in the sample comparison.
				u.wait("framesCaptured()>100000")
				var samples []int
				if err := u.page.Eval(u.ctx, "pcm().slice(0,100000)", &samples); err != nil {
					t.Fatal(err)
				}
				ref := probePCM(2)
				delta := probeOffset(t, samples, ref, signalRate/4)
				for i := signalRate / 3; i < signalRate*19/10; i++ {
					if d := samples[delta+i] - int(ref[i]); d < -1 || d > 1 {
						t.Fatalf("remote clip discontinuity at %d", i)
					}
				}
			}
			u.js("aresNativeControl('next')")
			u.wait(`document.querySelector('#np-title').textContent==='Side 2'&&document.body.classList.contains('is-playing')`)
			if len(phone.Locals()) != 0 || len(n.Locals()) != 2 || acquire.Load() != 0 {
				t.Error("client copy or acquisition on skip")
			}
			if len(u.page.Errors) > 0 {
				t.Error(u.page.Errors)
			}
		})
	}
}

// First play travels through the same listener as a replay of the original
// Search row. The extractor stand-in writes half a generated M4A, then waits.
func TestAnchorFirstAndReplay(t *testing.T) {
	if browsertest.Executable() == "" || testing.Short() {
		t.Skip("set ARES_CHROMIUM")
	}
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg required")
	}
	src := filepath.Join(t.TempDir(), "staged.m4a")
	encodeProbe(t, probePCM(12), src)
	fixture, _ := streamFixtureFile(t, false, "2", src)
	phone, n, person, host := anchorPair(t)
	n.bundled = fixture.bundled
	n.ytmURL, n.lrclibURL = fixture.ytmURL, fixture.lrclibURL
	n.mbIndex().base = "http://127.0.0.1:9"
	no := false
	if _, err := n.SetSettings(SettingsInput{Autoplay: &no}); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "runs")
	code := strings.Replace(string(mustRead(t, n.bundled)), "mkdir -p", "echo audio >> '"+log+"'; mkdir -p", 1)
	if err := os.WriteFile(n.bundled, []byte(code), 0700); err != nil {
		t.Fatal(err)
	}
	var save, check, owned, partial, repeatLookups atomic.Int32
	var replay atomic.Bool
	login := meteredAnchor(t, n, person, host, func(w http.ResponseWriter, r *http.Request, h http.Handler) {
		p := r.URL.Path
		switch {
		case p == "/api/action/ares.song_save":
			save.Add(1)
		case p == "/api/action/ares.song_stream":
			check.Add(1)
		case strings.HasPrefix(p, "/api/owned/"):
			owned.Add(1)
		case strings.HasPrefix(p, "/api/partial/"):
			partial.Add(1)
		}
		if replay.Load() && (p == "/api/action/ares.song_save" || p == "/api/action/ares.song_stream" || p == "/api/action/ares.song_prepare" || p == "/api/action/ares.index_find" || p == "/api/action/ares.library") {
			repeatLookups.Add(1)
			// A slow metadata/control path must never delay the saved media path.
			select {
			case <-time.After(600 * time.Millisecond):
			case <-r.Context().Done():
				return
			}
		}
		h.ServeHTTP(w, r)
	})
	u := browserPlayer(t, meterURL(t, login), 412, 864, true)
	u.watchAudio()
	u.js(`document.querySelector('#bottom-nav [data-tab=search]').click();document.querySelector('#q').value='Stream';document.querySelector('#search-form').requestSubmit()`)
	const row = `#results .trow.result[data-source=yt] .trow-main`
	u.wait(`document.querySelector('` + row + `')`)
	u.js(`begin(); document.querySelector('` + row + `').click()`)
	u.wait(`marks.pcm>0 && document.querySelector('#audio').currentTime>0.1`)
	if len(n.Locals()) != 0 || partial.Load() != 1 {
		t.Fatal("first sound did not precede save", len(n.Locals()), partial.Load())
	}
	u.wait(`document.querySelector('#audio').currentTime>2.5 && !document.querySelector('#p-like').dataset.like.startsWith("yt")`)
	u.audioTiming("first acquisition")
	if len(n.Locals()) != 1 || len(phone.Locals()) != 0 {
		t.Fatal("wrong store after first play")
	}
	u.click("#bottom-nav [data-tab=library]")
	u.wait(`document.querySelector('#history-on') && document.querySelectorAll('#library-list .trow').length===1`)
	u.click("#bottom-nav [data-tab=search]")
	if starts := n.StartTimes(); len(starts) != 1 || starts[0].YTDLP == 0 || starts[0].Download == nil || starts[0].Download.Imported == 0 {
		t.Fatal("first start lacks completed transfer timings", starts)
	}
	replay.Store(true)
	for i := 1; i <= 3; i++ {
		u.js(`aresNativeControl("pause")`)
		u.wait(`document.querySelector('#audio').paused`)
		// Drain the previous play's final worklet messages before arming.
		u.js("new Promise(resolve=>setTimeout(resolve,150))")
		u.js(`begin(); document.querySelector('` + row + `').click()`)
		u.wait(`marks.pcm>0 && document.querySelector('#audio').src.includes('/api/owned/') && document.querySelector('#audio').currentTime>.25 && !document.querySelector('#audio').paused`)
		u.audioTiming(fmt.Sprint("saved replay ", i))
	}
	t.Logf("saves=%d readiness=%d partial=%d owned=%d replay control/catalog requests=%d", save.Load(), check.Load(), partial.Load(), owned.Load(), repeatLookups.Load())
	if save.Load() != 1 || check.Load() != 1 || owned.Load() < 1 || repeatLookups.Load() != 0 {
		t.Error("replay entered acquisition, metadata or preparation path")
	}
	if string(mustRead(t, log)) != "audio\n" || len(n.Locals()) != 1 || len(phone.Locals()) != 0 {
		t.Error("extractor or file duplicated")
	}
	if entries, err := os.ReadDir(phone.LibraryDir()); err != nil || len(entries) != 0 {
		t.Error("phone library changed", err)
	}
	starts := n.StartTimes()
	if len(starts) < 4 || starts[len(starts)-1].Saved {
		t.Fatal("first acquisition timings missing", starts)
	}
	for _, s := range starts[:3] {
		if !s.Saved || s.Through != "anchor" || s.YTDLP != 0 || s.Warm || s.Download != nil {
			t.Error("wrong saved-file diagnostics", s)
		}
	}
	if len(u.page.Errors) > 0 {
		t.Error(u.page.Errors)
	}
}
