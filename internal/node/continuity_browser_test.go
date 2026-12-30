package node

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/apv022/ares/internal/browsertest"
	"github.com/apv022/ares/internal/listener"
)

const signalRate = 48000

// A continuous deterministic probe with no deliberate silence. Distinctive
// sample windows let us detect duplication as well as dropped audio at a join.
func probePCM(seconds int) []int16 {
	out := make([]int16, seconds*signalRate)
	var seed uint32 = 42
	var y float64
	for i := range out {
		seed = 1664525*seed + 1013904223
		y = 0.84*y + float64(int32(seed))/1e6
		out[i] = int16(y)
	}
	return out
}

func encodeProbe(t *testing.T, pcm []int16, path string) {
	t.Helper()
	var raw bytes.Buffer
	if err := binary.Write(&raw, binary.LittleEndian, pcm); err != nil {
		t.Fatal(err)
	}
	args := []string{"-loglevel", "error", "-f", "s16le", "-ar", "48000", "-ac", "1", "-i", "-"}
	if strings.Contains(path, "Side %d.m4a") {
		// Segment one AAC encode on a packet boundary. Separately encoding
		// two raw fragments adds an extra encoder delay with no edit list.
		args = append(args, "-c:a", "aac", "-b:a", "192k", "-f", "segment", "-segment_times", "2", "-segment_start_number", "1", "-segment_format", "ipod", "-segment_format_options", "movflags=frag_keyframe+empty_moov+default_base_moof", "-reset_timestamps", "1")
	} else if strings.HasSuffix(path, ".m4a") && strings.HasPrefix(filepath.Base(path), "Side ") {
		args = append(args, "-c:a", "aac", "-b:a", "192k", "-movflags", "+faststart")
	} else if filepath.Ext(path) == ".m4a" {
		args = append(args, "-c:a", "aac", "-b:a", "192k", "-movflags", "frag_keyframe+empty_moov+default_base_moof")
	}
	cmd := exec.Command("ffmpeg", append(args, path)...)
	cmd.Stdin = &raw
	if info, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(err, string(info))
	}
}

// Supply a same-origin audio meter only to the test browser. The app and
// media requests still go through the real local or paired HTTP handler.
func meterURL(t *testing.T, login string) string {
	dest, err := url.Parse(login)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(&url.URL{Scheme: dest.Scheme, Host: dest.Host})
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Origin") == "http://"+r.Host {
			r.Header.Set("Origin", dest.Scheme+"://"+dest.Host)
		}
		r.Host = dest.Host
		proxy.ServeHTTP(w, r)
	})
	mux.HandleFunc("/meter.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/javascript")
		_, _ = w.Write([]byte(`registerProcessor('meter', class extends AudioWorkletProcessor {
    process(inputs,outputs) {
      const out=outputs[0][0];
      if (inputs[0]?.[0]) out.set(inputs[0][0]);
      this.port.postMessage(out);
      return true;
    }
  });`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL + dest.RequestURI()
}

// Record rendered PCM on the audio thread, before Chromium's muted sink.
// Meter the native media element and the scheduled buffers on the same clock.
const recordPCM = `(async () => {
 const ctx = new AudioContext({sampleRate:48000});
 await ctx.audioWorklet.addModule('/meter.js');
 const tap = new AudioWorkletNode(ctx,'meter');
 const blocks = [];
 // Count only from the first audible block. A slow lookup can
 // take longer than the offset search window, independently of the join.
 tap.port.onmessage = e => {
   if (blocks.length || e.data.some(x=>x!==0)) blocks.push(e.data);
 };
 tap.connect(ctx.destination);
 // Tee scheduled buffer nodes into the same recorder as native media.
 window.AudioContext = function() {return ctx};
 const connect=AudioNode.prototype.connect;
 AudioNode.prototype.connect=function(dest,...args) {
   return connect.call(this,dest===ctx.destination ? tap : dest,...args);
 };
 const media = document.querySelector('#audio');
 for (const deck of document.querySelectorAll('audio')) ctx.createMediaElementSource(deck).connect(tap);
 // In the app, suspending an idle buffer context does not stop the
 // HTML player. Keep the test's shared meter alive on that path too.
 const suspend = ctx.suspend.bind(ctx);
 ctx.suspend = () => media.hasAttribute('src') ? Promise.resolve() : suspend();
 window.framesCaptured=()=>blocks.length*128;
 window.pcm=()=>blocks.flatMap(b=>Array.from(b, x=>Math.round(32768*x)));
 return ctx.resume();
})()`

// Find one marker by normalized correlation, even on a lossy AAC decode.
func probeOffset(t *testing.T, samples []int, ref []int16, at int) int {
	t.Helper()
	const width = 256
	var want float64
	for _, v := range ref[at : at+width] {
		want += float64(v) * float64(v)
	}
	best, offset := 0.0, -1
	for i := max(0, at-signalRate/2); i < min(len(samples)-width, at+2*signalRate); i++ {
		var dot, got float64
		for j, v := range ref[at : at+width] {
			x := float64(samples[i+j])
			got += x * x
			dot += float64(v) * x
		}
		if dot > 0 && dot*dot > best*got*want {
			best = dot * dot / (got * want)
			offset = i
		}
	}
	if best < 0.6 {
		t.Fatalf("marker %d not heard, correlation %.3f, captured %d frames", at, math.Sqrt(best), len(samples))
	}
	return offset - at
}

func TestRenderedContinuity(t *testing.T) {
	if browsertest.Executable() == "" || testing.Short() {
		t.Skip("set ARES_CHROMIUM")
	}
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg required")
	}
	for _, mode := range []string{"desktop", "paired", "m4a", "fragmented", "paired-m4a", "paired-fragmented", "staged"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
			defer cancel()
			t.Setenv("SOL_FILES", t.TempDir())
			pcm := probePCM(4)
			var n *Node
			var login string
			if mode == "staged" {
				src := filepath.Join(t.TempDir(), "staged.m4a")
				encodeProbe(t, pcm, src)
				n, _ = streamFixtureFile(t, false, "1.2", src)
			} else {
				format := strings.TrimPrefix(mode, "paired-")
				if strings.HasPrefix(mode, "paired") {
					_, anchor, person, host := anchorPair(t)
					n = anchor
					n.lrclibURL = "http://127.0.0.1:9/"
					url, stop, err := listener.Connect(ctx, person.AddDevice("phone", false).Client("ares"), host.ID)
					if err != nil {
						t.Fatal(err)
					}
					defer stop()
					login = url
				} else {
					n = openTestNode(t)
				}
				root := filepath.Join(n.LibraryDir(), "Test signals", "One take")
				if err := os.MkdirAll(root, 0700); err != nil {
					t.Fatal(err)
				}
				parts := t.TempDir()
				if format == "fragmented" {
					encodeProbe(t, pcm, filepath.Join(parts, "Side %d.m4a"))
				}
				var refs []PlaylistTrack
				for i, part := range [][]int16{pcm[:len(pcm)/2], pcm[len(pcm)/2:]} {
					switch format {
					case "fragmented":
						name := fmt.Sprintf("Side %d.m4a", i+1)
						if err := os.WriteFile(filepath.Join(root, name), mustRead(t, filepath.Join(parts, name)), 0600); err != nil {
							t.Fatal(err)
						}
					case "m4a":
						encodeProbe(t, part, filepath.Join(root, fmt.Sprintf("Side %d.m4a", i+1)))
					default:
						encodeProbe(t, part, filepath.Join(root, fmt.Sprintf("Side %d.flac", i+1)))
					}
					if got, err := n.AdoptLibraryFolder(ctx); err != nil || got != 1 {
						t.Fatal(got, err)
					}
					refs = append(refs, PlaylistTrack{n.ArtistID(), n.Locals()[i].ID})
				}
				if _, err := n.SavePlaylist("Join probe", refs, false); err != nil {
					t.Fatal(err)
				}
			}
			no := false
			if _, err := n.SetSettings(SettingsInput{Autoplay: &no}); err != nil {
				t.Fatal(err)
			}
			if login == "" {
				srv := httptest.NewServer(n.PrivateHandler(PrivateOptions{Listener: mode == "staged", Token: "test"}))
				defer srv.Close()
				login = srv.URL + "/login?token=test"
			}
			b, err := browsertest.Launch(ctx, browsertest.Executable())
			if err != nil {
				t.Fatal(err)
			}
			defer b.Close()
			p, err := b.NewPage(ctx, 1280, 840, false)
			if err != nil {
				t.Fatal(err)
			}
			if err = p.Go(ctx, meterURL(t, login)); err != nil {
				t.Fatal(err)
			}
			wait := func(expr string) {
				t.Helper()
				if err := p.WaitFor(ctx, expr, 8*time.Second); err != nil {
					var status string
					_ = p.Eval(ctx, `[document.querySelector('#np-title')?.textContent,document.querySelector('#np-cur')?.textContent,
						document.querySelector('#np-state')?.textContent,document.querySelector('#audio')?.readyState,window.framesCaptured?.()].join(' ')`, &status)
					t.Fatal(err, status, p.Errors)
				}
			}
			run := func(expr string, out any) {
				t.Helper()
				if err := p.Eval(ctx, expr, out); err != nil {
					t.Fatal(err)
				}
			}
			wait(`document.querySelector('#bottom-nav [data-tab=search]')`)
			run(recordPCM, nil)
			if mode == "staged" {
				run(`document.querySelector('#bottom-nav [data-tab=search]').click();document.querySelector('#q').value='Stream';document.querySelector('#search-form').requestSubmit()`, nil)
				wait(`document.querySelector('#results .trow.result[data-source=yt]')`)
				run(`document.querySelector('#results .trow.result[data-source=yt] .trow-main').click()`, nil)
				wait(`document.querySelector('#audio').src.includes('/api/partial/') && document.querySelector('#audio').currentTime>0.1`)
				if len(n.Locals()) != 0 {
					t.Fatal("did not start while downloading")
				}
				wait(`document.querySelector('#audio').currentTime>3.5`)
				if len(n.Locals()) != 1 {
					t.Fatal("download not saved")
				}
			} else {
				wait(`document.querySelector('[aria-label="Play playlist Join probe"]')`)
				run(`document.querySelector('[aria-label="Play playlist Join probe"]').click()`, nil)
				wait(`document.querySelector('#np-title').textContent==='Side 2' && framesCaptured()>165000`)
			}
			var data []int
			run("pcm()", &data)
			before := probeOffset(t, data, pcm, signalRate)
			after := probeOffset(t, data, pcm, signalRate*5/2)
			gap := after - before
			longest := longestSilence(data[signalRate+before : signalRate*5/2+after])
			t.Logf("48000 Hz, shift %+d samples (%+.3f ms), longest silence %d samples (%.3f ms)", gap, float64(gap)/48, longest, float64(longest)/48)
			if mode == "desktop" || mode == "paired" {
				// Include the join itself so a short dropout, fade or
				// overlap cannot pass just because the two markers align.
				for i := signalRate*2 - 512; i < signalRate*2+512; i++ {
					if delta := data[i+before] - int(pcm[i]); delta < -1 || delta > 1 {
						t.Errorf("sample %d at join: %d vs %d", i, data[i+before], pcm[i])
						break
					}
				}
			}
			if gap != 0 || longest > 3 {
				t.Error("discontinuous render")
			}
		})
	}
}

func longestSilence(samples []int) int {
	longest, zeros := 0, 0
	for _, v := range samples {
		if v == 0 {
			zeros++
			longest = max(zeros, longest)
		} else {
			zeros = 0
		}
	}
	return longest
}
