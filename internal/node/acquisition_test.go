package node

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/apv022/ares/internal/record"
	"github.com/apv022/sol/sdk/go/sol"
)

func TestOperatorDraftAcquisitionBoundary(t *testing.T) {
	n := openTestNode(t)
	ctx := context.Background()
	fixture, _ := filepath.Abs("../../fixtures/audio/beep.wav")
	prog := writeScript(t, `while [ "$#" -gt 0 ]; do case "$1" in
 --dump-single-json) echo '{"entries":[{"title":"Test","url":"https://example.org/song.wav"}]}'; exit;;
 *) shift;;
 esac;done
 cp "`+fixture+`" "sample.wav"`)
	if _, e := n.SetLocalPaths(nil, &prog); e != nil {
		t.Fatal(e)
	}
	if _, e := n.Call(ctx, "ares.download", json.RawMessage(`{"url":"https://example.org/song.wav"}`), false); e == nil {
		t.Fatal("listener allowed to acquire")
	}
	enableOperatorImports(t, n)
	action, _ := ActionByName("ares.download")
	for _, caller := range []sol.Caller{{Self: false, Device: "foreign"}, {Self: true, Agent: "operator-agent"}} {
		if _, e := action.Fn(ctx, n, sol.Call{Caller: caller, Args: json.RawMessage(`{"url":"https://example.org/song.wav"}`)}); e == nil {
			t.Fatal("nonhuman or foreign operator was accepted")
		}
	}
	preview, e := n.PreviewDownload(ctx, "https://example.org/album")
	if e != nil || len(preview) != 1 || len(n.CreatorState().Tracks) != 0 {
		t.Fatalf("preview %+v %v", preview, e)
	}
	jobs, e := n.DownloadBatch([]string{preview[0].URL, preview[0].URL})
	if e != nil || len(jobs) != 1 {
		t.Fatalf("queue %+v %v", jobs, e)
	}
	waitFor(t, "private draft", func() bool { return len(n.CreatorState().Tracks) == 1 })
	tr := n.CreatorState().Tracks[0]
	if tr.Visibility != Draft || tr.Acquired != "link" {
		t.Fatalf("unexpected visibility %+v", tr)
	}
	v := Published
	if _, e = n.UpdateTrack(TrackInput{ID: tr.ID, Visibility: &v}); e == nil {
		t.Fatal("marked acquired draft public without recording rights")
	}
	if len(n.Locals()) != 0 {
		t.Fatal("operator material entered listener Library")
	}
	h := n.PrivateHandler(PrivateOptions{Sol: true})
	req := httptest.NewRequest(http.MethodPost, "https://ares.localhost/api/action/ares.download", strings.NewReader(`{"url":"https://example.org/song.wav"}`))
	req.Header.Set("X-Ares", "1")
	req.Header.Set("Sol-Self", "1")
	req.Header.Set("Sol-Agent", "a")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("owner agent HTTP action status %d", w.Code)
	}
}

func TestDownloadCancelQueueAndLosslessPolicy(t *testing.T) {
	n := openTestNode(t)
	enableOperatorImports(t, n)
	prog := writeScript(t, `echo 'ares-progress: 25%'
exec sleep 20`)
	if _, e := n.SetLocalPaths(nil, &prog); e != nil {
		t.Fatal(e)
	}
	jobs, e := n.DownloadBatch([]string{"https://example.org/a", "https://example.org/b", "https://example.org/c"})
	if e != nil || len(jobs) != 3 || jobs[2].State != "queued" {
		t.Fatalf("%+v %v", jobs, e)
	}
	for _, j := range jobs {
		if _, e := n.ControlDownload(j.ID, "cancel"); e != nil {
			t.Fatal(e)
		}
	}
	waitFor(t, "cancelled jobs", func() bool {
		for _, j := range n.Jobs() {
			if j.State != "cancelled" {
				return false
			}
		}
		return true
	})
	if _, e := n.ControlDownload(jobs[2].ID, "retry"); e != nil {
		t.Fatal(e)
	}
	for _, bad := range []string{"file:///etc/passwd", "http://user:pwd@example.org", "http://localhost/x", "http://100.100.100.200/x", "http://[::1]"} {
		if _, e = normalizeDownloadURL(bad, false); e == nil {
			t.Errorf("accepted non-public destination %s", bad)
		}
	}
	args := strings.Join(downloaderArgs(KeepLossless, "/tmp/example", "https://example.org/song"), " ")
	if !strings.Contains(args, "[ext=flac]") || strings.Contains(args, "--audio-format") || strings.Contains(args, " -x ") {
		t.Fatal(args)
	}
}

func TestTransmissionControlsDoNotStartOrSeedImplicitly(t *testing.T) {
	n := openTestNode(t)
	enableOperatorImports(t, n)
	hash := "0123456789abcdef0123456789abcdef01234567"
	var mu sync.Mutex
	var dir string
	var done float64
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		var req struct {
			Method    string
			Arguments map[string]any
		}
		if e := json.NewDecoder(r.Body).Decode(&req); e != nil {
			t.Error(e)
			return
		}
		calls = append(calls, req.Method)
		w.Header().Set("Content-Type", "application/json")
		var args map[string]any
		switch req.Method {
		case "torrent-add":
			if req.Arguments["paused"] != true {
				t.Error("implicit start")
			}
			dir, _ = req.Arguments["download-dir"].(string)
			args = map[string]any{"torrent-added": map[string]any{"hashString": hash, "name": "Demo"}}
		case "torrent-get":
			args = map[string]any{"torrents": []map[string]any{{"hashString": hash, "downloadDir": dir, "percentDone": done}}}
		case "torrent-set":
			mode := float64(1)
			if done == 1 {
				mode = 2
			}
			if req.Arguments["seedRatioMode"] != mode {
				t.Errorf("unexpected seed mode: %v", req.Arguments)
			}
		case "torrent-remove":
			if req.Arguments["delete-local-data"] != false {
				t.Error("forget deletes data")
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"result": "success", "arguments": args})
	}))
	defer srv.Close()
	addr := srv.URL
	if _, e := n.SetSettings(SettingsInput{TorrentRPC: &addr}); e != nil {
		t.Fatal(e)
	}
	if _, e := n.AddTorrents(context.Background(), []string{"magnet:?xt=urn:btih:" + hash}, nil); e != nil {
		t.Fatal(e)
	}
	if _, e := n.ControlTorrent(context.Background(), hash, "seed"); e == nil {
		t.Fatal("started incomplete seed")
	}
	if _, e := n.ControlTorrent(context.Background(), hash, "start"); e != nil {
		t.Fatal(e)
	}
	mu.Lock()
	done = 1
	mu.Unlock()
	if _, e := n.ControlTorrent(context.Background(), hash, "start"); e == nil {
		t.Fatal("generic start seeded complete torrent")
	}
	for _, action := range []string{"seed", "pause", "forget"} {
		if _, e := n.ControlTorrent(context.Background(), hash, action); e != nil {
			t.Fatal(e)
		}
	}
	mu.Lock()
	got := strings.Join(calls, ",")
	mu.Unlock()
	if got != "torrent-add,torrent-get,torrent-get,torrent-set,torrent-start,torrent-get,torrent-get,torrent-set,torrent-start,torrent-get,torrent-stop,torrent-get,torrent-remove" {
		t.Fatal(got)
	}
}

func TestTorrentInputBounds(t *testing.T) {
	good := "d4:infod6:lengthi1e4:name8:demo.wavee"
	if e := checkTorrentMetainfo([]byte(good)); e != nil {
		t.Fatal(e)
	}
	for _, bad := range []string{"d4:infod6:lengthi1e4:name3:../ee", "d4:infod6:lengthi1e4:name8:demo.wav12:symlink pathl2:foeeee", "d4:infod5:filesld4:pathl2:..eee4:name4:testee", strings.Repeat("l", 50)} {
		if checkTorrentMetainfo([]byte(bad)) == nil {
			t.Fatalf("accepted unsafe metadata %q", bad)
		}
	}
}

func TestCompletedOperatorDraftNeverMovesTorrentFile(t *testing.T) {
	n := openTestNode(t)
	enableOperatorImports(t, n)
	dir := t.TempDir()
	f, _ := os.Open("../../fixtures/audio/beep.wav")
	defer f.Close()
	out, e := os.Create(filepath.Join(dir, "beep.wav"))
	if e != nil {
		t.Fatal(e)
	}
	_, e = io.Copy(out, f)
	_ = out.Close()
	if e != nil {
		t.Fatal(e)
	}
	if v, e := n.importDrafts(context.Background(), dir, "torrent"); e != nil || len(v.Imported) != 1 {
		t.Fatalf("%+v %v", v, e)
	}
	if v, e := n.importDrafts(context.Background(), dir, "torrent"); e != nil || len(v.Imported) != 0 || len(v.Skipped) != 1 {
		t.Fatalf("duplicate %+v %v", v, e)
	}
	if _, e := os.Stat(filepath.Join(dir, "beep.wav")); e != nil {
		t.Fatal(e)
	}
}

func TestOperatorAndListenerOverLoopback(t *testing.T) {
	ctx := context.Background()
	artist := openTestNode(t)
	enableOperatorImports(t, artist)
	mediaServer := httptest.NewServer(artist.MediaHandler())
	defer mediaServer.Close()
	name := "Artist-owned fixture"
	if _, e := artist.SetProfile(ProfileInput{Name: &name, Endpoints: []string{mediaServer.URL}}); e != nil {
		t.Fatal(e)
	}
	sound, e := os.Open("../../fixtures/audio/first-light.ogg")
	if e != nil {
		t.Fatal(e)
	}
	published, e := artist.UploadAudio(ctx, sound, "mine.ogg")
	_ = sound.Close()
	if e != nil {
		t.Fatal(e)
	}
	v := Published
	if _, e = artist.UpdateTrack(TrackInput{ID: published.ID, Visibility: &v}); e != nil {
		t.Fatal(e)
	}
	if _, e = artist.Publish(ctx, false); e != nil {
		t.Fatal(e)
	}

	listener := openTestNode(t)
	local := true
	if _, e = listener.SetSettings(SettingsInput{AllowLocal: &local}); e != nil {
		t.Fatal(e)
	}
	listenerUI := httptest.NewServer(listener.PrivateHandler(PrivateOptions{Token: "listener-test-token"}))
	defer listenerUI.Close()
	operatorUI := httptest.NewServer(artist.PrivateHandler(PrivateOptions{Token: "operator-test-token"}))
	defer operatorUI.Close()
	fixture, _ := filepath.Abs("../../fixtures/audio/beep.wav")
	program := writeScript(t, `cp "`+fixture+`" private.wav`)
	if _, e = artist.SetLocalPaths(nil, &program); e != nil {
		t.Fatal(e)
	}

	req, _ := http.NewRequest(http.MethodPost, operatorUI.URL+"/api/action/ares.download", strings.NewReader(`{"url":"https://example.org/authorized.wav"}`))
	req.Header.Set("X-Ares", "1")
	req.AddCookie(&http.Cookie{Name: "ares_session", Value: "operator-test-token"})
	resp, e := http.DefaultClient.Do(req)
	if e != nil {
		t.Fatal(e)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("operator action status %d", resp.StatusCode)
	}
	waitFor(t, "an operator draft", func() bool { return len(artist.CreatorState().Tracks) == 2 })
	served := artist.Served()
	if served == nil || len(served.Catalog.Tracks) != 1 || served.Catalog.Tracks[0].ID != published.ID {
		t.Fatal("operator draft changed signed catalog")
	}
	draft := artist.CreatorState().Tracks[1]
	if draft.Visibility != Draft {
		t.Fatal("draft is public")
	}

	req, _ = http.NewRequest(http.MethodGet, mediaServer.URL+"/ares/v1/media/"+record.HashHex(draft.Media.Hash), nil)
	req.Header.Set("Range", "bytes=0-15")
	resp, e = http.DefaultClient.Do(req)
	if e != nil {
		t.Fatal(e)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 404 {
		t.Fatalf("public draft range status %d", resp.StatusCode)
	}

	req, _ = http.NewRequest(http.MethodPost, listenerUI.URL+"/api/action/ares.downloads", strings.NewReader("{}"))
	req.Header.Set("X-Ares", "1")
	req.AddCookie(&http.Cookie{Name: "ares_session", Value: "listener-test-token"})
	resp, e = http.DefaultClient.Do(req)
	if e != nil {
		t.Fatal(e)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 400 && resp.StatusCode != 403 {
		t.Fatalf("listener jobs action status %d", resp.StatusCode)
	}
	if _, e = listener.Call(ctx, "ares.follow", json.RawMessage(`{"link":"`+mediaServer.URL+`"}`), false); e != nil {
		t.Fatal(e)
	}
	req, _ = http.NewRequest(http.MethodGet, listenerUI.URL+"/api/play/"+artist.ArtistID()+"/"+published.ID, nil)
	req.Header.Set("Range", "bytes=0-15")
	req.AddCookie(&http.Cookie{Name: "ares_session", Value: "listener-test-token"})
	resp, e = http.DefaultClient.Do(req)
	if e != nil {
		t.Fatal(e)
	}
	b, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 206 || len(b) != 16 {
		t.Fatalf("signed artist range status %d length %d", resp.StatusCode, len(b))
	}
}

// Set ARES_YTDLP to the absolute executable path to test stock yt-dlp against
// self-hosted original Ares fixtures (no third-party media or real tracker).
func TestAuthorizedLocalYTDLP(t *testing.T) {
	tool := os.Getenv("ARES_YTDLP")
	bundled := os.Getenv("ARES_REQUIRE_PAYLOAD") == "1"
	if !bundled && tool == "" {
		t.Skip("set ARES_YTDLP for the upstream executable smoke test")
	}
	n := openTestNode(t)
	enableOperatorImports(t, n)
	ffmpeg, _ := exec.LookPath("ffmpeg")
	if bundled {
		var err error
		n.bundled, err = filepath.Abs("../../cmd/ares/audio/runtime/python")
		if err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", "")
	} else if _, e := n.SetLocalPaths(nil, &tool); e != nil {
		t.Fatal(e)
	}
	dir := t.TempDir()
	if e := os.CopyFS(dir, os.DirFS("../../fixtures/audio")); e != nil {
		t.Fatal(e)
	}
	s := httptest.NewServer(http.FileServer(http.Dir(dir)))
	defer s.Close()
	run := func(link, typ string) {
		before := len(n.CreatorState().Tracks)
		j, e := n.Download(s.URL + "/" + link)
		if e != nil {
			t.Fatal(e)
		}
		var done DownloadJob
		waitFor(t, "yt-dlp "+link, func() bool {
			for _, v := range n.Jobs() {
				if v.ID == j.ID && v.State != "running" && v.State != "queued" {
					done = v
					return true
				}
			}
			return false
		})
		if typ == "" {
			if done.State != "failed" || done.Error == "" || len(n.CreatorState().Tracks) != before {
				t.Fatalf("video entered Studio: %+v", done)
			}
			t.Log("rejected combined video and audio without creating a draft")
			return
		}
		if done.State != "done" || done.Result == nil || len(done.Result.Imported) != 1 || done.Result.Imported[0].Media.Type != typ {
			t.Fatalf("yt-dlp %s: %+v\n%s", link, done, done.Log)
		}
		source, err := os.ReadFile(filepath.Join(dir, link))
		if err != nil || done.Result.Imported[0].Media.Hash != record.HashBytes(sum(source)) {
			t.Fatal("source changed", err)
		}
		t.Logf("%s retained unchanged", typ)
	}
	video, err := os.ReadFile("../../fixtures/video-rejected.mp4")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "video.mp4"), video, 0600); err != nil {
		t.Fatal(err)
	}
	run("video.mp4", "")
	run("harbor-drift.mp3", "audio/mpeg")
	if ffmpeg != "" {
		cmd := exec.Command(ffmpeg, "-nostdin", "-loglevel", "error", "-i", filepath.Join(dir, "beep.wav"), "-c:a", "aac", filepath.Join(dir, "fixture.m4a"))
		if b, e := cmd.CombinedOutput(); e != nil {
			t.Fatalf("make owned M4A fixture: %v %s", e, b)
		}
		run("fixture.m4a", "audio/mp4")
	}
	format := KeepLossless
	if _, e := n.SetSettings(SettingsInput{KeepFormat: &format}); e != nil {
		t.Fatal(e)
	}
	run("low-tide.flac", "audio/flac")
}
