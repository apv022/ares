package node

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/apv022/ares/internal/browsertest"
)

// streamFixture is a node whose yt-dlp stand-in writes a song slowly, the way a phone on a
// slow connection receives it: the info file first, then the audio in pieces, renamed from
// .part at the end. With fail set, it stops halfway and exits with an error.
func streamFixture(t *testing.T, fail bool) (*Node, []byte) {
	src, _ := filepath.Abs("../../fixtures/audio/low-tide.flac")
	return streamFixtureFile(t, fail, "1.5", src)
}

func streamFixtureFile(t *testing.T, fail bool, delay, src string) (*Node, []byte) {
	t.Helper()
	t.Setenv("SOL_FILES", t.TempDir())
	n := openTestNode(t)
	n.mbIndex().base = "http://127.0.0.1:9"
	audio, err := os.ReadFile(src)
	ext := filepath.Ext(src)
	if err != nil {
		t.Fatal(err)
	}
	half := len(audio) / 2
	tail := "cat \"$src\" | tail -c +$((half + 1)) >> \"$f.part\"; mv \"$f.part\" \"$f\"; echo streamaaaaa"
	if fail {
		tail = "echo 'ERROR: [youtube] streamaaaaa: connection reset' >&2; exit 1"
	}
	n.bundled = filepath.Join(t.TempDir(), "fixture")
	script := fmt.Sprintf(`#!/bin/sh
set -eu
for last; do :; done
src='%[1]s'; half=%[2]d
case "$last" in
 'https://music.youtube.com/search?q=Stream#songs')
   echo '{"entries":[{"id":"streamaaaaa","title":"Low Tide","artist":"Ares fixture"}]}' ;;
 'https://music.youtube.com/watch?v=streamaaaaa')
   mkdir -p 'Ares fixture - Fixture Album'; f='Ares fixture - Fixture Album/03 Low Tide%[6]s'
   echo '{"id":"streamaaaaa","title":"Low Tide","track":"Low Tide","artist":"Ares fixture","album":"Fixture Album","ext":"%[7]s","filesize":%[3]d}' > 'Ares fixture - Fixture Album/03 Low Tide.info.json'
   head -c "$half" "$src" > "$f.part"
   sleep %[4]s
   %[5]s ;;
 *) exit 2 ;;
esac
`, src, half, len(audio), delay, tail, ext, strings.TrimPrefix(ext, "."))
	if err := os.WriteFile(n.bundled, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := n.searchSongs(context.Background(), "Stream"); err != nil {
		t.Fatal(err)
	}
	return n, audio
}

func partialGet(t *testing.T, h http.Handler, rng string) (*http.Response, []byte, error) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	req, _ := http.NewRequest("GET", srv.URL+"/api/partial/streamaaaaa", nil)
	if rng != "" {
		req.Header.Set("Range", rng)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	return resp, body, err
}

func TestSongPlaysWhileItDownloads(t *testing.T) {
	n, audio := streamFixture(t, false)
	ctx := context.Background()
	began := time.Now()
	got, err := n.StreamSong(ctx, "streamaaaaa")
	if err != nil || got["url"] != "/api/partial/streamaaaaa" {
		t.Fatal(got, err)
	}
	if time.Since(began) > 1400*time.Millisecond {
		t.Fatal("waited for the whole download")
	}
	// Mid-download, nothing is in the library yet.
	if len(n.Locals()) != 0 {
		t.Fatal("song listed before the download finished")
	}
	h := http.HandlerFunc(n.servePartial)
	// While downloading, the whole file comes from the start, without ranges, and the
	// response waits for the bytes still on their way.
	resp, body, err := partialGet(t, h, "bytes=1000-")
	if err != nil || resp.StatusCode != 200 || resp.Header.Get("Accept-Ranges") != "none" || !bytes.Equal(body, audio) {
		t.Fatalf("while downloading: %v %d %q %d bytes", err, resp.StatusCode, resp.Header.Get("Accept-Ranges"), len(body))
	}
	saved, err := n.saveSong(ctx, "streamaaaaa")
	if err != nil {
		t.Fatal(err)
	}
	if l := n.Locals(); len(l) != 1 || l[0].ID != saved["track"] || l[0].Size != int64(len(audio)) {
		t.Fatalf("library after download: %+v", l)
	}
	// After the save the stream still serves the same whole file, start to end.
	resp, body, err = partialGet(t, h, "")
	if err != nil || resp.StatusCode != 200 || !bytes.Equal(body, audio) {
		t.Fatalf("whole: %v %d %d bytes", err, resp.StatusCode, len(body))
	}
	// and ranges work, for a player that seeks.
	from := len(audio) - 1000
	resp, body, err = partialGet(t, h, fmt.Sprintf("bytes=%d-", from))
	if err != nil || resp.StatusCode != http.StatusPartialContent || !bytes.Equal(body, audio[from:]) ||
		resp.Header.Get("Content-Range") != fmt.Sprintf("bytes %d-%d/%d", from, len(audio)-1, len(audio)) {
		t.Fatalf("range: %v %d %d bytes %q", err, resp.StatusCode, len(body), resp.Header.Get("Content-Range"))
	}
	// The temporary download folder is gone.
	if left, _ := filepath.Glob(filepath.Join(n.dir, ".song-*")); len(left) != 0 {
		t.Fatal(left)
	}
	// Asking again plays the saved copy: no second download.
	if again, err := n.StreamSong(ctx, "streamaaaaa"); err != nil || again["url"] != "" {
		t.Fatal(again, err)
	}
}

func TestCutOffDownloadLeavesNothing(t *testing.T) {
	n, audio := streamFixture(t, true)
	ctx := context.Background()
	got, err := n.StreamSong(ctx, "streamaaaaa")
	if err != nil || got["url"] == "" {
		t.Fatal(got, err)
	}
	n.AddStartTime(StartTime{}, "streamaaaaa")
	resp, body, err := partialGet(t, http.HandlerFunc(n.servePartial), "")
	if err == nil && len(body) == len(audio) {
		t.Fatal("a cut-off download was served as complete")
	}
	if resp.StatusCode != 200 || len(body) > len(audio)/2 {
		t.Fatalf("%d, %d bytes", resp.StatusCode, len(body))
	}
	if _, err := n.saveSong(ctx, "streamaaaaa"); err == nil || !strings.Contains(err.Error(), "connection reset") {
		t.Fatal(err)
	}
	if len(n.Locals()) != 0 {
		t.Fatal("a cut-off song reached the library")
	}
	if d := n.StartTimes()[0].Download; d == nil || !d.Failed || d.Bytes == 0 || d.Complete != 0 || d.Imported != 0 {
		t.Errorf("interrupted timing %+v", d)
	}
	if left, _ := filepath.Glob(filepath.Join(n.dir, ".song-*")); len(left) != 0 {
		t.Fatal(left)
	}
	// The failed download is forgotten, so playing again tries again.
	resp, _, _ = partialGet(t, http.HandlerFunc(n.servePartial), "")
	if resp.StatusCode != http.StatusNotFound {
		t.Fatal(resp.StatusCode)
	}
}

// In the app: the song starts from its download, plays past what had arrived when it
// started (waiting for the rest), and becomes the saved song without the sound restarting.
func TestStreamingInBrowser(t *testing.T) {
	exe := browsertest.Executable()
	if exe == "" || testing.Short() {
		t.Skip("set ARES_CHROMIUM")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	// A song as YouTube sends it: AAC in fragmented MP4 (.m4a), a minute long.
	ff, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("no ffmpeg to make an m4a")
	}
	song := filepath.Join(t.TempDir(), "song.m4a")
	if out, err := exec.Command(ff, "-loglevel", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=60", "-c:a", "aac", "-b:a", "128k",
		"-movflags", "frag_keyframe+empty_moov+default_base_moof", song).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	n, _ := streamFixtureFile(t, false, "6", song)
	srv := httptest.NewServer(n.PrivateHandler(PrivateOptions{Listener: true, Token: "test"}))
	defer srv.Close()
	b, err := browsertest.Launch(ctx, exe)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	p, err := b.NewPage(ctx, 360, 732, true)
	if err != nil {
		t.Fatal(err)
	}
	if err = p.Go(ctx, srv.URL+"/login?token=test"); err != nil {
		t.Fatal(err)
	}
	check := func(q string, d time.Duration) {
		t.Helper()
		if err := p.WaitFor(ctx, q, d); err != nil {
			t.Fatal(err, p.Errors)
		}
	}
	run := func(q string) {
		t.Helper()
		if err := p.Eval(ctx, q, nil); err != nil {
			t.Fatal(err)
		}
	}
	check(`document.querySelector('#bottom-nav [data-tab=search]')`, 10*time.Second)
	run(`document.querySelector('#bottom-nav [data-tab=search]').click();document.querySelector('#q').value='Stream';document.querySelector('#search-form').requestSubmit()`)
	check(`document.querySelector('#results .trow.result[data-source=yt]')`, 10*time.Second)
	run(`window.srcs=new Set();document.querySelector('#audio').addEventListener('loadstart',e=>srcs.add(e.target.getAttribute('src')));document.querySelector('#results .trow.result[data-source=yt] .trow-main').click()`)
	// Playing from the download before it has finished.
	if err := p.WaitFor(ctx, `(document.querySelector('#audio').getAttribute('src')||'').startsWith('/api/partial/') && document.querySelector('#audio').currentTime>0.3`, 4*time.Second); err != nil {
		var st string
		_ = p.Eval(ctx, `JSON.stringify({src:document.querySelector('#audio').getAttribute('src'),t:document.querySelector('#audio').currentTime,paused:document.querySelector('#audio').paused,rs:document.querySelector('#audio').readyState,err:document.querySelector('#audio').error&&document.querySelector('#audio').error.message,sub:document.querySelector('#now-sub').textContent,toast:[...document.querySelectorAll('.toast,#toast')].map(x=>x.textContent).join('|')})`, &st)
		t.Fatal(err, st, p.Errors)
	}
	if len(n.Locals()) != 0 {
		t.Fatal("saved before the download finished")
	}
	run(`document.querySelector('#bottom-nav [data-tab=library]').click()`)
	check(`document.querySelector('#history-on') && !document.querySelector('#library-list .trow')`, 3*time.Second)
	// Past the half that had arrived, still the same source, and the entry is the saved song.
	// A jump past what has arrived waits for the saved copy, then plays from there.
	run(`const s=document.querySelector('#seek');s.value='750';s.dispatchEvent(new Event('change'))`)
	check(`[...document.querySelectorAll('.toast,#toast')].some(x=>/as soon as the song has downloaded/.test(x.textContent))`, 3*time.Second)
	// The download finishes: the entry becomes the saved song, and the jump plays it from 0:45.
	check(`!document.querySelector('#p-like').dataset.like.startsWith('yt') && (document.querySelector('#audio').getAttribute('src')||'').startsWith('/api/owned/') && document.querySelector('#audio').currentTime>45.5 && !document.querySelector('#audio').paused`, 20*time.Second)
	if l := n.Locals(); len(l) != 1 {
		t.Fatalf("library: %+v", l)
	}
	check(`document.querySelectorAll('#library-list .trow').length===1`, 3*time.Second)
}

// YouTube refusing the link partway through the first try: the stream of that try ends,
// never continuing with the bytes of the next try, and the song still saves whole.
func TestStreamOfARefusedTryEndsCleanly(t *testing.T) {
	t.Setenv("SOL_FILES", t.TempDir())
	n := openTestNode(t)
	n.mbIndex().base = "http://127.0.0.1:9"
	src, _ := filepath.Abs("../../fixtures/audio/low-tide.flac")
	audio, _ := os.ReadFile(src)
	tries := filepath.Join(t.TempDir(), "tries")
	n.bundled = filepath.Join(t.TempDir(), "fixture")
	script := fmt.Sprintf(`#!/bin/sh
set -eu
for last; do :; done
src='%[1]s'; half=%[2]d
case "$last" in
 'https://music.youtube.com/search?q=Refuse#songs') echo '{"entries":[{"id":"refuseAAAAA","title":"Low Tide","artist":"Ares fixture"}]}' ;;
 'https://music.youtube.com/watch?v=refuseAAAAA')
   echo try >> '%[3]s'
   f='03 Low Tide.flac'
   echo '{"id":"refuseAAAAA","title":"Low Tide","track":"Low Tide","artist":"Ares fixture","ext":"flac","filesize":%[4]d}' > '03 Low Tide.info.json'
   if [ "$(wc -l < '%[3]s')" -eq 1 ]; then
     head -c "$half" "$src" > "$f.part"; sleep 1
     echo 'ERROR: [download] Got error: HTTP Error 403: Forbidden' >&2; exit 1
   fi
   tail -c +$((half / 2 + 1)) "$src" > "$f.part"; sleep 0.5; mv "$f.part" "$f"; cp "$src" "$f"; echo refuseAAAAA ;;
 *) exit 2 ;;
esac
`, src, len(audio)/2, tries, len(audio))
	if err := os.WriteFile(n.bundled, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := n.searchSongs(ctx, "Refuse"); err != nil {
		t.Fatal(err)
	}
	got, err := n.StreamSong(ctx, "refuseAAAAA")
	if err != nil || got["url"] == "" {
		t.Fatal(got, err)
	}
	before := n.AddStartTime(StartTime{}, "refuseAAAAA")
	srv := httptest.NewServer(http.HandlerFunc(n.servePartial))
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/api/partial/refuseAAAAA")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if len(body) >= len(audio) || !bytes.Equal(body, audio[:len(body)]) {
		t.Fatalf("the first try's stream: %d bytes, a clean start of the song: %v", len(body), bytes.Equal(body, audio[:min(len(body), len(audio))]))
	}
	if _, err := n.saveSong(ctx, "refuseAAAAA"); err != nil {
		t.Fatal(err)
	}
	after := n.StartTimes()[0]
	if before.Download == nil || before.Download.Attempt != 1 || before.Download.Complete != 0 ||
		after.Download == nil || after.Download.Attempt != 2 || after.Download.Imported == 0 || after.Download.Failed {
		t.Fatalf("wrong attempt timings before %+v after %+v", before.Download, after.Download)
	}
	if l := n.Locals(); len(l) != 1 || l[0].Size != int64(len(audio)) {
		t.Fatalf("%+v", l)
	}
}

// Exercise the actual partial response, saved-file route, player and native
// controls with an incomplete download. No real remote media is involved.
func TestStagedTransport(t *testing.T) {
	if browsertest.Executable() == "" || testing.Short() {
		t.Skip("set ARES_CHROMIUM")
	}
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg required")
	}
	src := filepath.Join(t.TempDir(), "join.m4a")
	pcm := probePCM(12)
	encodeProbe(t, pcm, src)
	for _, mode := range []string{"pause-seek", "interrupt", "buffering", "cold-start"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("SOL_FILES", t.TempDir())
			delay := "4"
			if mode == "buffering" {
				delay = "8"
			}
			n, data := streamFixtureFile(t, false, delay, src)
			if mode == "cold-start" {
				// A cold phone can take longer than a stream request to
				// produce its first bytes. Delay only the fake extractor.
				script := strings.Replace(string(mustRead(t, n.bundled)), "mkdir -p 'Ares fixture", "sleep 28; mkdir -p 'Ares fixture", 1)
				if err := os.WriteFile(n.bundled, []byte(script), 0700); err != nil {
					t.Fatal(err)
				}
			}
			real := n.PrivateHandler(PrivateOptions{Listener: true, Token: "test"})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if mode == "interrupt" && strings.HasPrefix(r.URL.Path, "/api/partial/") {
					// Break the browser's connection without interrupting the host save.
					w.Header().Set("Content-Type", "audio/mp4")
					w.Header().Set("Accept-Ranges", "none")
					_, _ = w.Write(data[:len(data)/2])
					w.(http.Flusher).Flush()
					select {
					case <-r.Context().Done():
						return
					case <-time.After(1200 * time.Millisecond):
					}
					panic(http.ErrAbortHandler)
				}
				real.ServeHTTP(w, r)
			}))
			defer srv.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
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
			if err = p.InitScript(ctx, `window.updates=[];window.AresNative={update:s=>updates.push(JSON.parse(s)),stop:()=>{}}`); err != nil {
				t.Fatal(err)
			}
			login := srv.URL + "/login?token=test"
			if mode == "interrupt" {
				login = meterURL(t, login)
			}
			if err = p.Go(ctx, login); err != nil {
				t.Fatal(err)
			}
			u := &playerPage{t, ctx, p, mode}
			u.wait(`document.querySelector('#bottom-nav [data-tab=search]')`)
			u.js(`document.querySelector('#bottom-nav [data-tab=search]').click();document.querySelector('#q').value='Stream';document.querySelector('#search-form').requestSubmit()`)
			u.wait(`document.querySelector('#results .trow.result[data-source=yt]')`)
			if mode == "interrupt" {
				u.js(recordPCM)
			}
			u.js(`window.a=document.querySelector('#audio');window.restarted=false; window.wasWaiting=false;window.events=[];
    for(const ev of ['play','loadedmetadata','playing','pause','error','stalled','waiting','seeked','ended'])a.addEventListener(ev,()=>events.push([ev,Math.round(a.currentTime*1000),a.error?.code,a.src.includes('/api/owned/')?'saved':'partial']));
    a.addEventListener('waiting',()=>{if(a.currentTime>2)wasWaiting=true});
    a.addEventListener('playing',()=>{if(a.src.includes('/api/owned/')&&a.currentTime<0.5)restarted=true});
    document.querySelector('#results .trow.result[data-source=yt] .trow-main').click()`)
			if mode == "cold-start" {
				if err := p.WaitFor(ctx, `a.currentTime>0.25&&!a.paused`, 45*time.Second); err != nil {
					t.Fatal(err)
				}
				var partial bool
				if err := p.Eval(ctx, `a.src.includes('/api/partial/')`, &partial); err != nil || !partial || len(n.Locals()) != 0 {
					t.Fatal("missed progressive start", partial, len(n.Locals()), err)
				}
			} else {
				u.wait(`a.src.includes('/api/partial/') && a.currentTime>0.25 && !a.paused`)
			}
			u.wait(`updates.some(s=>s.playing&&!s.buffering&&s.position_ms>0&&s.title==='Low Tide')`)
			defer func() {
				var events string
				_ = p.Eval(ctx, `JSON.stringify([events,a.currentTime,a.paused,a.error?.code,a.networkState,a.readyState,wasWaiting])`, &events)
				t.Log(events)
			}()
			switch mode {
			case "cold-start":
				u.wait(`a.currentTime>5 && !a.paused && a.src.includes('/api/partial/')`)
				u.wait(`performance.getEntriesByType('resource').filter(r=>r.name.endsWith('/api/action/ares.song_stream')).length===2 &&
					performance.getEntriesByType('resource').filter(r=>r.name.endsWith('/api/action/ares.song_save')).length===1`)
			case "pause-seek":
				u.js(`aresNativeControl('pause');aresNativeControl('seek:8200');aresNativeControl('seek:9700')`)
				u.wait(`a.src.includes('/api/owned/') && Math.abs(a.currentTime-9.7)<0.15 && !a.seeking`)
				u.wait(`a.paused && !restarted && !updates.at(-1).playing && Math.abs(updates.at(-1).position_ms-9700)<150`)
				u.js(`aresNativeControl('play')`)
				u.wait(`a.currentTime>10.2 && !a.paused`)
			case "interrupt":
				u.wait(`a.src.includes('/api/owned/') && a.currentTime>5.7 && !a.paused && !restarted`)
				u.wait(`a.currentTime>7.4 && !a.paused`)
				// The host already has the complete song. The interruption
				// must not cost another fixed buffering delay or replay audio.
				var samples []int
				if err := p.Eval(ctx, "pcm()", &samples); err != nil {
					t.Fatal(err)
				}
				before := probeOffset(t, samples, pcm, signalRate*4)
				after := probeOffset(t, samples, pcm, signalRate*6)
				later := probeOffset(t, samples, pcm, signalRate*7)
				gap := after - before
				silent := longestSilence(samples[signalRate*4+before : signalRate*6+after])
				t.Logf("forced disconnect: shift %.3f ms, silence %.3f ms, drift after recovery %d samples", float64(gap)/48, float64(silent)/48, later-after)
				if gap > signalRate/2 || gap < -1024 || silent > signalRate/2 || later != after {
					t.Fatal("saved audio recovery delayed or out of position")
				}
			case "buffering":
				u.wait(`wasWaiting && document.querySelector('#player').getAttribute('aria-busy')==='true' && updates.at(-1).buffering`)
				u.wait(`a.currentTime>7.2 && !a.paused && document.querySelector('#player').getAttribute('aria-busy')!=='true' && !updates.at(-1).buffering`)
			}
			if got := n.Locals(); len(got) != 1 {
				t.Fatalf("got %d saved files", len(got))
			}
		})
	}
}

func TestStreamDoesNotReportEmptyPart(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "signal.m4a.part")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	j := &songJob{ready: make(chan struct{})}
	stop := make(chan bool)
	stopped := make(chan struct{})
	go func() { defer close(stopped); j.watch(dir, stop, nil) }()
	defer func() { close(stop); <-stopped; j.close() }()
	select {
	case <-j.ready:
		t.Fatal("an empty file was announced as audio")
	case <-time.After(180 * time.Millisecond):
	}
	if err := os.WriteFile(file, []byte("first bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	select {
	case <-j.ready:
	case <-time.After(2 * time.Second):
		t.Fatal("missed first bytes")
	}
}
