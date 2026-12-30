package node

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/apv022/ares/internal/browsertest"
)

// Project each 20 ms of rendered output onto two distinct test frequencies.
// An integral number of cycles in a block keeps the two amplitudes independent.
func toneLevel(samples []int, hz int) float64 {
	var x, y float64
	for i, v := range samples {
		s, c := math.Sincos(2 * math.Pi * float64(i*hz) / signalRate)
		x += float64(v) * s
		y += float64(v) * c
	}
	return 2 * math.Hypot(x, y) / float64(len(samples)) / 28000
}

func TestRenderedCrossfade(t *testing.T) {
	if browsertest.Executable() == "" || testing.Short() {
		t.Skip("set ARES_CHROMIUM")
	}
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg required")
	}
	const duration = 8
	for _, mode := range []string{"normal", "single-fetch", "late"} {
		t.Run(mode, func(t *testing.T) {
			cf := 3
			if mode == "single-fetch" {
				cf = 1
			}
			t.Setenv("SOL_FILES", t.TempDir())
			n := openTestNode(t)
			no := false
			if _, err := n.SetSettings(SettingsInput{Autoplay: &no, Normalize: &no, CrossfadeS: &cf}); err != nil {
				t.Fatal(err)
			}
			root := filepath.Join(n.LibraryDir(), "Signal", "Overlap")
			if err := os.MkdirAll(root, 0700); err != nil {
				t.Fatal(err)
			}
			var refs []PlaylistTrack
			for i, hz := range []int{400, 1100} {
				wave := make([]int16, duration*signalRate)
				for k := range wave {
					wave[k] = int16(28000 * math.Sin(2*math.Pi*float64(k*hz)/signalRate))
				}
				encodeProbe(t, wave, filepath.Join(root, fmt.Sprintf("Tone %d.flac", i+1)))
				if got, err := n.AdoptLibraryFolder(t.Context()); got != 1 || err != nil {
					t.Fatal(got, err)
				}
				refs = append(refs, PlaylistTrack{n.ArtistID(), n.Locals()[i].ID})
			}
			if _, err := n.SavePlaylist("Overlap", refs, false); err != nil {
				t.Fatal(err)
			}
			var requests atomic.Int32
			first := strings.TrimPrefix(n.Locals()[0].Hash, "sha256:")
			release := make(chan struct{})
			real := n.PrivateHandler(PrivateOptions{Listener: true, Token: "test"})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasPrefix(r.URL.Path, "/api/owned/") {
					w.Header().Set("Cache-Control", "no-store")
					if strings.HasSuffix(r.URL.Path, first) {
						if requests.Add(1) > 1 && mode == "single-fetch" {
							http.Error(w, "the old source is gone", 503)
							return
						}
					} else if mode == "late" {
						select {
						case <-release:
						case <-r.Context().Done():
							return
						}
					}
				}
				real.ServeHTTP(w, r)
			}))
			defer srv.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 38*time.Second)
			defer cancel()
			b, err := browsertest.Launch(ctx, browsertest.Executable())
			if err != nil {
				t.Fatal(err)
			}
			defer b.Close()
			p, err := b.NewPage(ctx, 412, 864, true)
			if err != nil {
				t.Fatal(err)
			}
			if err = p.Go(ctx, meterURL(t, srv.URL+"/login?token=test")); err != nil {
				t.Fatal(err)
			}
			u := &playerPage{t, ctx, p, mode}
			u.wait(`document.querySelector('[aria-label="Play playlist Overlap"]')`)
			// Include the second element, even if it is outside the DOM.
			u.js(strings.Replace(recordPCM, "ctx.createMediaElementSource(media).connect(tap);", `
   const attached=new WeakSet(), play=HTMLMediaElement.prototype.play;
   HTMLMediaElement.prototype.play=function(){
    if(!attached.has(this)){ctx.createMediaElementSource(this).connect(tap);attached.add(this)}
    return play.call(this);
   };`, 1))
			u.js(`window.promoted=-1; window.headAt=-1; const title=document.querySelector('#np-title');
     new MutationObserver(()=>{if(promoted<0&&title.textContent==='Tone 2'){
      promoted=framesCaptured()/48000; headAt=document.querySelector('#audio').currentTime;
     }}).observe(title,{childList:true,subtree:true});`)
			u.click(`[aria-label="Play playlist Overlap"]`)
			if err := p.WaitFor(ctx, `framesCaptured()>396000`, 16*time.Second); err != nil {
				t.Fatal(err)
			}
			close(release)
			u.wait(`promoted>=0 && !document.querySelector('#audio').paused && document.querySelector('#audio').currentTime>.2`)
			var mark []float64
			if err = p.Eval(ctx, `[promoted,headAt,document.querySelector('#audio').currentTime,framesCaptured()/48000]`, &mark); err != nil {
				t.Fatal(err)
			}
			var pcm []int
			if err = p.Eval(ctx, "pcm().slice(0,396000)", &pcm); err != nil {
				t.Fatal(err)
			}
			width := signalRate / 50
			overlap, weak, peak := 0, 0, 0
			for _, s := range pcm {
				peak = max(peak, s, -s)
			}
			for i := width; i < (duration*signalRate)-width; i += width {
				a, b := toneLevel(pcm[i:i+width], 400), toneLevel(pcm[i:i+width], 1100)
				if i%signalRate == signalRate/2 && i >= 4*signalRate {
					t.Logf("%.1fs levels %.3f %.3f", float64(i)/signalRate, a, b)
				}
				if a > .04 && b > .04 {
					overlap++
				}
				if a+b < .78 {
					weak++
				}
			}
			t.Logf("fade %ds, first source requested %d times, overlap above 4%% %.2fs, low level %.2fs, peak %d, switch %.3fs at %.3fs, playhead %.3fs after %.3fs", cf, requests.Load(), float64(overlap)/50, float64(weak)/50, peak, mark[0], mark[1], mark[2], mark[3])
			if weak > 1 || peak > 29000 || requests.Load() != 1 {
				t.Error("missing or clipped audio, or refetched outgoing source")
			}
			if mode == "late" {
				if overlap != 0 || mark[0] < 7.85 {
					t.Error("left outgoing source early")
				}
				return
			}
			if math.Abs(float64(overlap)/50-.92*float64(cf)) > .21 || math.Abs(mark[0]-float64(duration-cf)) > .21 || math.Abs(mark[3]-mark[2]-float64(duration-cf)) > .23 {
				t.Error("wrong overlap or playhead")
			}
		})
	}
}
