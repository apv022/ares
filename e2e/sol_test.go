//go:build linux

package e2e

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	mobile "github.com/apv022/ares/internal/listener"
	sdk "github.com/apv022/sol/sdk/go/sol"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/apv022/ares/internal/node"
)

// TestPairedSol runs real Sol children with separate homes and no Tor transport.
// Linux Sol authenticates the app HTTP client using its loopback socket owner.
func TestPairedSol(t *testing.T) {
	sol := os.Getenv("ARES_TEST_SOL")
	if sol == "" {
		t.Skip("set ARES_TEST_SOL to the Sol executable and install ffmpeg")
	}
	root, err := os.MkdirTemp("", "ares-sol-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	bundle := filepath.Dir(bin)
	if prepared := os.Getenv("ARES_TEST_BUNDLE"); prepared != "" {
		bundle = prepared
	} else {
		for _, file := range []string{"app.json", "icon.svg"} {
			data, err := os.ReadFile(filepath.Join("..", file))
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(bundle, file), data, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	cmd := func(who string, args ...string) *exec.Cmd {
		dir := filepath.Join(root, who)
		// The test context is canceled before Cleanup. Let Sol receive SIGTERM
		// in stop so that it can reap its Ares child before removing the home.
		c := exec.Command(sol, append(args, "--dir", dir)...)
		c.Env = []string{"HOME=" + dir, "PATH=" + filepath.Join(root, "empty-path"), "SOL_NOTIFY=off"}
		return c
	}
	run := func(who string, args ...string) string {
		t.Helper()
		out, err := cmd(who, args...).Output()
		if err != nil {
			t.Fatalf("%s sol %s: %v", who, args[0], err)
		}
		return strings.TrimSpace(string(out))
	}
	start := func(who string) func() {
		c := cmd(who, "run")
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		done := make(chan struct{})
		go func() {
			_ = c.Wait()
			close(done)
		}()
		stop := func() {
			select {
			case <-done:
				return
			default:
			}
			_ = c.Process.Signal(syscall.SIGTERM)
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				_ = c.Process.Kill()
				<-done
				t.Errorf("%s failed to stop", who)
			}
		}
		t.Cleanup(stop)
		waitFor(t, who+" admin socket", func() bool { return cmd(who, "status", "--json").Run() == nil })
		return stop
	}
	const artist, listener = "Signal", "Listener"
	initNode := func(who string) func() {
		run(who, "init", "--name", who, "--device", who, "--files", filepath.Join(root, who, "drive"), "--ui", freeAddr(t), "--listen", "127.0.0.1:0", "--transport", "clearnet")
		return start(who)
	}
	stopArtist, stopListener := initNode(artist), initNode(listener)
	run(listener, "pair", run(artist, "invite"))
	action := func(who, name, args string) string {
		t.Helper()
		return run(who, "do", "ares."+name, "--args", args, "--json")
	}
	// Keep the real app Host and Origin while forcing all dials onto loopback.
	client := http.Client{Timeout: 15 * time.Second, Transport: &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil || host != "ares.localhost" {
				return nil, fmt.Errorf("unexpected host %s", host)
			}
			return (&net.Dialer{}).DialContext(ctx, "tcp", "127.0.0.1:"+port)
		},
	}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	request := func(base, path string, body []byte, hdr http.Header, want int) []byte {
		t.Helper()
		method := "GET"
		if body != nil {
			method = "POST"
		}
		req, err := http.NewRequest(method, base+path, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		for k, v := range hdr {
			req.Header[k] = v
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != want {
			t.Fatalf("%s: HTTP %d, want %d, read error %v", path, res.StatusCode, want, err)
		}
		return data
	}
	open := func(who string) string {
		waitFor(t, who+" Ares child", func() bool { return cmd(who, "do", "ares.status", "--json").Run() == nil })
		base := strings.TrimSuffix(run(who, "open", "--print", "ares"), "/")
		if !bytes.Contains(request(base, "/", nil, nil, 200), []byte("<title>Areēs")) {
			t.Fatal("missing Ares UI")
		}
		var status struct{ Sol bool }
		if json.Unmarshal([]byte(action(who, "status", "{}")), &status) != nil || !status.Sol {
			t.Fatal("expected Sol-backed app")
		}
		return base
	}
	for who, other := range map[string]string{artist: listener, listener: artist} {
		if !strings.Contains(run(who, "people", "--json"), other) {
			t.Fatal("pair missing")
		}
		run(who, "app", "install", bundle)
	}
	src := open(artist)
	open(listener)
	media := freeAddr(t)
	action(artist, "set", fmt.Sprintf(`{"mode":"creator","allow_local":true,"discovery":false,"media_addr":%q}`, media))
	action(listener, "set", `{"allow_local":true,"discovery":false}`)
	request(src, "/api/action/ares.status", []byte("{}"), http.Header{"Origin": {"http://other.localhost"}, "X-Ares": {"1"}}, 403)
	// Exercise the approval boundary without ever enabling onion hosting.
	var approval struct{ Approval string }
	if json.Unmarshal([]byte(action(artist, "onion", `{"listener":"media"}`)), &approval) != nil || approval.Approval == "" {
		t.Fatal("expected pending approval")
	}
	var inbox []struct {
		ID, App, Kind string
		Action        struct{ Action string }
	}
	if json.Unmarshal([]byte(run(artist, "inbox", "--json")), &inbox) != nil || len(inbox) != 1 ||
		inbox[0].ID != approval.Approval || inbox[0].Kind != "approval" || inbox[0].App != "ares" || inbox[0].Action.Action != "sol.onions.host" {
		t.Fatal("missing Ares media approval in Sol Inbox")
	}
	run(artist, "inbox", "deny", approval.Approval)
	t.Log("paired and launched both apps, foreign origin rejected, media onion request denied")
	if runtime.GOARCH == "amd64" {
		origin := httptest.NewServer(http.FileServer(http.Dir("../fixtures/audio")))
		defer origin.Close()
		headers := http.Header{"Origin": {src}, "X-Ares": {"1"}, "Content-Type": {"application/json"}}
		request(src, "/api/action/ares.download", []byte(fmt.Sprintf(`{"url":%q}`, origin.URL+"/vbr.mp3")), headers, 200)
		waitFor(t, "bundled link import", func() bool {
			var jobs []node.DownloadJob
			if json.Unmarshal(request(src, "/api/action/ares.downloads", []byte("{}"), headers, 200), &jobs) != nil || len(jobs) == 0 {
				return false
			}
			j := jobs[0]
			if j.State == "failed" {
				t.Fatal(j.Error)
			}
			if j.State != "done" {
				return false
			}
			if j.Result == nil || len(j.Result.Imported) != 1 || j.Result.Imported[0].Visibility != "draft" || j.Result.Imported[0].Quality.Codec != "MPEG Layer III" {
				t.Fatal("bad draft")
			}
			return true
		})
		t.Log("fresh managed install with empty PATH imported VBR MP3 as a private draft")
	}
	endpoint := "http://" + media
	action(artist, "profile", fmt.Sprintf(`{"name":"Signal","endpoints":[%q],"discoverable":false}`, endpoint))
	file := filepath.Join(root, "tone.flac")
	_, err = exec.Command("ffmpeg", "-loglevel", "error", "-f", "lavfi", "-i", "sine=frequency=310:duration=12",
		"-metadata", "artist=Signal", "-metadata", "title=Pulse", "-metadata", "album=Waves", "-metadata", "track=3", "-f", "flac", file).Output()
	if err != nil {
		t.Fatal(err)
	}
	audio, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var draft node.Track
	raw := request(src, "/api/upload?name=tone.flac", audio, http.Header{"Origin": {src}, "X-Ares": {"1"}, "Content-Type": {"application/octet-stream"}}, 200)
	if err := json.Unmarshal(raw, &draft); err != nil {
		t.Fatal(err)
	}
	if draft.Quality.Hz != 44100 || draft.Quality.Channels != 1 || draft.Quality.Duration != 12000 {
		t.Fatalf("quality: %+v", draft.Quality)
	}
	tags := draft.TagSuggestions
	if tags == nil || tags.Title != "Pulse" || tags.Artist != artist || tags.Album != "Waves" || tags.TrackNumber != 3 {
		t.Fatal("unexpected FLAC metadata")
	}
	action(artist, "track_edit", fmt.Sprintf(`{"id":%q,"title":"Pulse","visibility":"published","credits":[{"name":"Signal","role":"performer"}],"rights":"Original tone"}`, draft.ID))
	action(artist, "publish", "{}")
	action(listener, "follow", fmt.Sprintf(`{"link":%q}`, endpoint))
	var follows []struct{ Artist string }
	if json.Unmarshal([]byte(action(listener, "follows", "{}")), &follows) != nil || len(follows) != 1 {
		t.Fatal("missing follow")
	}
	key := follows[0].Artist
	ref := fmt.Sprintf(`"artist":%q,"track":%q`, key, draft.ID)
	action(listener, "save", "{"+ref+`}`)
	action(listener, "library_edit", "{"+ref+`,"album":"Waves","track_number":3}`)
	action(listener, "save", "{"+ref+`,"offline":true}`)
	stopArtist()
	stopListener()
	if conn, err := net.DialTimeout("tcp", media, time.Second); err == nil {
		conn.Close()
		t.Fatal("origin still listening")
	}
	start(listener)
	dst := open(listener)
	var items []node.LibraryView
	if json.Unmarshal([]byte(action(listener, "library", "{}")), &items) != nil || len(items) != 1 {
		t.Fatal("library did not persist")
	}
	it := items[0]
	if !it.VerifiedOnHost || it.Artist != key || it.Name != artist || it.Title != "Pulse" || it.Album != "Waves" || it.TrackNumber != 3 ||
		it.Track == nil || it.Track.Rights != "Original tone" || len(it.Track.Credits) != 1 || it.Track.Credits[0].Name != artist {
		t.Fatal("offline copy or metadata missing")
	}
	path := "/api/play/" + key + "/" + draft.ID
	if !bytes.Equal(request(dst, path, nil, nil, 200), audio) ||
		!bytes.Equal(request(dst, path, nil, http.Header{"Range": {"bytes=0-3"}}, 206), []byte("fLaC")) {
		t.Fatal("offline audio mismatch")
	}
	kept := filepath.Join(root, listener, "drive", "Areēs", "Music", "Signal", "Waves", "03 Pulse.flac")
	waitFor(t, "one SolDrive copy", func() bool { b, e := os.ReadFile(kept); return e == nil && bytes.Equal(b, audio) })
	t.Log("verified SolDrive/Areēs/Music/Signal/Waves/03 Pulse.flac")
	// Register only a thin external client on a joined sibling, with no host installation.
	const phone = "Phone"
	run(phone, "init", "--join", "--files-mode", "open", "--device", phone, "--files", filepath.Join(root, phone, "drive"), "--ui", freeAddr(t), "--listen", "127.0.0.1:0", "--transport", "clearnet")
	start(phone)
	run(phone, "pair", run(listener, "invite", "--join"))
	reg := cmd(phone, "app", "connect")
	reg.Stdin = strings.NewReader(`{"manifest":{"id":"ares-mobile","name":"Areēs","scopes":["people","dial"]}}`)
	var grant struct{ API, Token string }
	reply, e := reg.Output()
	if e != nil || json.Unmarshal(reply, &grant) != nil {
		t.Fatal("Sol external app registration failed", e)
	}
	api, e := sdk.New(grant.API, grant.Token)
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var selected string
	waitFor(t, "paired host online", func() bool {
		devices, err := api.Devices(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range devices {
			if d.Online && d.Name == listener {
				selected = d.ID
				return true
			}
		}
		return false
	})
	login, stop, e := mobile.Connect(ctx, api, selected)
	if e != nil {
		t.Fatal(e)
	}
	defer stop()
	jar, _ := cookiejar.New(nil)
	phoneClient := http.Client{Jar: jar, Timeout: 12 * time.Second}
	res, e := phoneClient.Get(login)
	if e != nil {
		t.Fatal("phone login failed")
	}
	res.Body.Close()
	base := strings.Split(login, "/login")[0]
	req, _ := http.NewRequest("GET", base+path, nil)
	req.Header.Set("Range", "bytes=100-399")
	res, e = phoneClient.Do(req)
	if e != nil {
		t.Fatal(e)
	}
	excerpt, e := io.ReadAll(res.Body)
	res.Body.Close()
	if e != nil || res.StatusCode != 206 || !bytes.Equal(excerpt, audio[100:400]) {
		t.Fatal("joined phone seek failed", res.Status)
	}
	t.Log("joined Sol sibling streamed from selected host over the production listener bridge")
	t.Logf("origin stopped, listener restarted, verified metadata, full FLAC and range, SHA-256 %x", sha256.Sum256(audio))
}
