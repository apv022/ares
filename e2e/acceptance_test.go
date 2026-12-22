// Package e2e runs the acceptance scenario against real `ares` processes on loopback: two
// artist hosts, two independent index nodes and a listener, all driven through the CLI (--json),
// the public HTTP listeners and the private UI's HTTP API. Real Tor is not used: nodes run with
// allow_local so loopback addresses stand in for onion addresses.
package e2e

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/apv022/ares/internal/browsertest"
	"github.com/apv022/ares/internal/record"
)

var bin string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "ares-e2e-bin")
	if err != nil {
		panic(err)
	}
	bin = filepath.Join(dir, "ares")
	out, err := exec.Command("go", "build", "-ldflags", "-X main.fixtureMode=test", "-o", bin, "../cmd/ares").CombinedOutput()
	if err != nil {
		fmt.Fprintf(os.Stderr, "build: %v\n%s", err, out)
		os.Exit(1)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}

type proc struct {
	t     *testing.T
	name  string
	dir   string
	ui    string
	media string
	index string
	env   []string
	cmd   *exec.Cmd
	log   *bytes.Buffer
}

func newProc(t *testing.T, name string, env ...string) *proc {
	p := &proc{t: t, name: name, dir: filepath.Join(t.TempDir(), name), ui: freeAddr(t), media: freeAddr(t), index: freeAddr(t), env: env}
	p.start()
	t.Cleanup(p.stop)
	return p
}

func (p *proc) start() {
	p.t.Helper()
	p.log = &bytes.Buffer{}
	p.cmd = exec.Command(bin, "serve", "--dir", p.dir, "--ui", p.ui)
	p.cmd.Env = append(os.Environ(), p.env...)
	p.cmd.Stdout, p.cmd.Stderr = p.log, p.log
	if err := p.cmd.Start(); err != nil {
		p.t.Fatal(err)
	}
	waitFor(p.t, p.name+" admin socket", func() bool {
		_, err := p.try("status")
		return err == nil
	})
}

func (p *proc) stop() {
	if p.cmd == nil || p.cmd.Process == nil {
		return
	}
	_ = p.cmd.Process.Signal(syscall.SIGTERM)
	done := make(chan struct{})
	go func() { _ = p.cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		_ = p.cmd.Process.Kill()
		<-done
	}
	if p.t.Failed() {
		p.t.Logf("--- %s log ---\n%s", p.name, p.log.String())
	}
	p.cmd = nil
}

type cliErr struct{ Code, Message string }

func (e *cliErr) Error() string { return e.Code + ": " + e.Message }

// try runs the CLI with --json and returns the decoded result or the CLI's error.
func (p *proc) try(args ...string) (any, error) {
	cmd := exec.Command(bin, append([]string{"--dir", p.dir, "--json"}, args...)...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	runErr := cmd.Run()
	var v any
	if len(bytes.TrimSpace(out.Bytes())) > 0 {
		if err := json.Unmarshal(out.Bytes(), &v); err != nil {
			return nil, fmt.Errorf("ares %v: bad JSON %q (stderr %q)", args, out.String(), errb.String())
		}
	}
	if m, ok := v.(map[string]any); ok {
		if e, ok := m["error"].(map[string]any); ok {
			return nil, &cliErr{Code: fmt.Sprint(e["code"]), Message: fmt.Sprint(e["message"])}
		}
	}
	if runErr != nil {
		return nil, fmt.Errorf("ares %v: %v: %s%s", args, runErr, out.String(), errb.String())
	}
	return v, nil
}

func (p *proc) run(args ...string) map[string]any {
	p.t.Helper()
	v, err := p.try(args...)
	if err != nil {
		p.t.Fatalf("%s: ares %s: %v", p.name, strings.Join(args, " "), err)
	}
	m, _ := v.(map[string]any)
	return m
}

func (p *proc) list(args ...string) []any {
	p.t.Helper()
	v, err := p.try(args...)
	if err != nil {
		p.t.Fatalf("%s: ares %s: %v", p.name, strings.Join(args, " "), err)
	}
	l, _ := v.([]any)
	return l
}

func (p *proc) wantErr(code string, args ...string) {
	p.t.Helper()
	_, err := p.try(args...)
	ce, ok := err.(*cliErr)
	if !ok || ce.Code != code {
		p.t.Fatalf("%s: ares %s: want error %s, got %v", p.name, strings.Join(args, " "), code, err)
	}
}

func waitFor(t *testing.T, what string, f func() bool) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if f() {
			return
		}
		time.Sleep(150 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func get(t *testing.T, url string, hdr ...string) (int, http.Header, []byte) {
	t.Helper()
	req, _ := http.NewRequest("GET", url, nil)
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, nil, nil
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, b
}

func post(t *testing.T, url string, body []byte) int {
	t.Helper()
	resp, err := http.Post(url, "application/json", bytes.NewReader(body))
	if err != nil {
		return 0
	}
	resp.Body.Close()
	return resp.StatusCode
}

func indexSearch(t *testing.T, base, q string) []any {
	code, _, b := get(t, base+"/ares/v1/index/search?q="+q)
	if code != 200 {
		return nil
	}
	var r struct{ Hits []any }
	_ = json.Unmarshal(b, &r)
	return r.Hits
}

func hitsFor(res map[string]any, artist string) []map[string]any {
	var out []map[string]any
	hits, _ := res["hits"].([]any)
	for _, h := range hits {
		m := h.(map[string]any)
		if m["artist"] == artist {
			out = append(out, m)
		}
	}
	return out
}

func sha(b []byte) string { s := sha256.Sum256(b); return "sha256:" + hex.EncodeToString(s[:]) }

func fixture(name string) string {
	p, _ := filepath.Abs(filepath.Join("..", "fixtures", name))
	return p
}

// creator sets a node up as an artist host with a published, discoverable catalog.
func creator(t *testing.T, p *proc, name string, indexes []string, draftLast bool, files ...string) (artist string, tracks []map[string]any) {
	t.Helper()
	p.run("set", "--mode", "creator", "--allow-local=true", "--media-addr", p.media)
	media := "http://" + p.media
	waitFor(t, p.name+" media listener", func() bool { c, _, _ := get(t, media+"/ares/v1/catalog"); return c != 0 })
	for _, ix := range indexes {
		p.run("index", "add", ix)
	}
	p.run("profile", "--name", name, "--endpoint", media, "--discoverable=true", "--artwork", fixture("art/cover.png"))
	for i, f := range files {
		args := []string{"upload", fixture("audio/" + f), "--credit", name + ":performer", "--rights", "CC0 1.0"}
		if !draftLast || i < len(files)-1 {
			args = append(args, "--publish")
		}
		p.run(args...)
	}
	pub := p.run("publish")
	artist = pub["artist"].(string)
	for _, tr := range p.list("tracks") {
		tracks = append(tracks, tr.(map[string]any))
	}
	return artist, tracks
}

func TestOperatorDraftAndListenerSeparation(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns real processes")
	}
	artist := newProc(t, "operator")
	identity, tracks := creator(t, artist, "Operator Fixture", nil, false, "first-light.ogg")
	pub := tracks[0]
	listener := newProc(t, "listener")
	listener.run("set", "--allow-local=true")
	fixture, err := filepath.Abs("../fixtures/audio/beep.wav")
	if err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(t.TempDir(), "authorized-fixture")
	if err = os.WriteFile(runner, []byte("#!/bin/sh\ncp "+strconv.Quote(fixture)+" sample.wav\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	artist.run("downloader", "set", runner)
	artist.run("download", "https://example.org/authorized.wav")
	var draft string
	waitFor(t, "operator-only draft", func() bool {
		jobs, err := artist.try("downloads")
		if err != nil {
			return false
		}
		for _, j := range jobs.([]any) {
			job := j.(map[string]any)
			if job["state"] != "done" {
				continue
			}
			for _, raw := range job["result"].(map[string]any)["imported"].([]any) {
				tr := raw.(map[string]any)
				if tr["visibility"] != "draft" {
					t.Fatal("automatically published the import")
				}
				draft = record.HashHex(tr["media"].(map[string]any)["hash"].(string))
				return true
			}
		}
		return false
	})
	if _, err := listener.try("downloads"); err == nil {
		t.Fatal("ordinary listener could inspect acquisition jobs")
	}
	endpoint := "http://" + artist.media
	code, _, b := get(t, endpoint+"/ares/v1/catalog")
	v, err := record.ParseVerify(b, time.Now())
	if code != 200 || err != nil || len(v.Catalog.Tracks) != 1 || v.Catalog.Tracks[0].ID != pub["id"] {
		t.Fatalf("signed catalog was changed by import: %d %v", code, err)
	}
	if code, _, _ := get(t, endpoint+"/ares/v1/media/"+draft, "Range", "bytes=0-16"); code != 404 {
		t.Fatalf("unsigned draft exposed via range: %d", code)
	}
	if code := post(t, endpoint+"/api/action/ares.download_batch", []byte("{}")); code != 405 {
		t.Fatalf("public media handler accepted operator route: %d", code)
	}
	listener.run("follow", endpoint)
	saved := filepath.Join(t.TempDir(), "received.ogg")
	listener.run("fetch", identity, pub["id"].(string), "--out", saved)
	received, err := os.ReadFile(saved)
	if err != nil || sha(received) != pub["media"].(map[string]any)["hash"] {
		t.Fatalf("signed artist bytes did not play on listener: %v", err)
	}
}

func TestAcceptance(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns real processes")
	}
	// Two independent index nodes; B pulls from A only because B's operator chose A as a peer.
	ixA := newProc(t, "index-a")
	ixA.run("set", "--mode", "index", "--allow-local=true", "--index-addr", ixA.index)
	ixB := newProc(t, "index-b")
	ixB.run("set", "--mode", "index", "--allow-local=true", "--index-addr", ixB.index)
	A, B := "http://"+ixA.index, "http://"+ixB.index
	waitFor(t, "index listeners", func() bool {
		c1, _, _ := get(t, A+"/ares/v1/index")
		c2, _, _ := get(t, B+"/ares/v1/index")
		return c1 == 200 && c2 == 200
	})
	ixB.run("node", "peer", "add", A)

	// Artist 1 submits to index A only. Its last upload stays a draft.
	art1 := newProc(t, "artist-1")
	a1, tracks1 := creator(t, art1, "Harbor Lights", []string{A}, true, "first-light.ogg", "low-tide.flac")
	var pub1, draft1 map[string]any
	for _, tr := range tracks1 {
		if tr["visibility"] == "published" {
			pub1 = tr
		} else {
			draft1 = tr
		}
	}
	if pub1 == nil || draft1 == nil {
		t.Fatalf("want one published and one draft track: %v", tracks1)
	}
	media1 := "http://" + art1.media

	t.Run("submit to A, find on B", func(t *testing.T) {
		waitFor(t, "index B to sync artist 1 from A", func() bool { return len(indexSearch(t, B, "harbor")) == 1 })
		if len(indexSearch(t, A, "harbor")) != 1 {
			t.Fatal("index A lost the artist")
		}
	})

	// The public read path, from a separate client with no login, cookie or Sol contact.
	var catalogV1 []byte
	t.Run("no-auth public read, ranges and private routes", func(t *testing.T) {
		code, hdr, body := get(t, media1+"/ares/v1/catalog")
		if code != 200 || hdr.Get("Access-Control-Allow-Origin") != "*" {
			t.Fatalf("catalog: %d", code)
		}
		catalogV1 = body
		v, err := record.ParseVerify(body, time.Now())
		if err != nil || v.Artist != a1 || len(v.Catalog.Tracks) != 1 {
			t.Fatalf("catalog does not verify or lists drafts: %v", err)
		}
		mt := v.Catalog.Tracks[0].Media
		code, _, full := get(t, media1+"/ares/v1/media/"+record.HashHex(mt.Hash))
		if code != 200 || sha(full) != mt.Hash {
			t.Fatalf("media: %d, hash match %v", code, sha(full) == mt.Hash)
		}
		code, hdr, part := get(t, media1+"/ares/v1/media/"+record.HashHex(mt.Hash), "Range", "bytes=100-199")
		if code != 206 || len(part) != 100 || !bytes.Equal(part, full[100:200]) || !strings.HasPrefix(hdr.Get("Content-Range"), "bytes 100-199/") {
			t.Fatalf("range: %d %q len %d", code, hdr.Get("Content-Range"), len(part))
		}
		code, _, page := get(t, media1+"/t/"+v.Catalog.Tracks[0].ID)
		if code != 200 || !bytes.Contains(page, []byte("<audio")) || !bytes.Contains(page, []byte(a1)) {
			t.Fatalf("track page: %d", code)
		}
		if bytes.Contains(bytes.ToLower(page), []byte("<script")) {
			t.Fatal("public track page must work without page scripts")
		}
		t.Run("public browser playback and seek", func(t *testing.T) {
			exe := os.Getenv("ARES_CHROMIUM")
			if exe == "" {
				t.Skip("set ARES_CHROMIUM to test an anonymous browser")
			}
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			browser, err := browsertest.Launch(ctx, exe)
			if err != nil {
				t.Fatal(err)
			}
			defer browser.Close()
			p, err := browser.NewPage(ctx, 360, 732, true)
			if err != nil {
				t.Fatal(err)
			}
			if err = p.Go(ctx, media1+"/t/"+v.Catalog.Tracks[0].ID); err != nil {
				t.Fatal(err)
			}
			// The test driver operates the native HTML audio element. No login,
			// pairing or application JavaScript runs on the public page.
			if err = p.Eval(ctx, `window.a=document.querySelector("audio[controls]"); a.play()`, nil); err != nil {
				t.Fatal(err)
			}
			if err = p.WaitFor(ctx, `!document.cookie && !a.paused && a.currentTime>0 && a.duration>5`, 8*time.Second); err != nil {
				t.Fatal(err)
			}
			if err = p.Eval(ctx, `a.currentTime=4`, nil); err != nil {
				t.Fatal(err)
			}
			if err = p.WaitFor(ctx, `!a.seeking && !a.paused && a.currentTime>4.1 && !a.error`, 5*time.Second); err != nil {
				t.Fatal(err)
			}
		})
		// Unpublished media and every private route stay off the public listener.
		draftHash := record.HashHex(draft1["media"].(map[string]any)["hash"].(string))
		for _, path := range []string{"/ares/v1/media/" + draftHash, "/api/state", "/api/draft/" + draftHash, "/kit/kit.css",
			"/login?token=x", "/api/play/" + a1 + "/" + draft1["id"].(string), "/admin", "/ares/v1/index/search?q=harbor"} {
			if c, _, _ := get(t, media1+path); c >= 200 && c < 300 {
				t.Errorf("public listener serves %s (%d)", path, c)
			}
		}
		for _, path := range []string{"/ares/v1/catalog", "/api/action/ares.status", "/api/upload?name=x.ogg", "/ares/v1/index/submit"} {
			if c := post(t, media1+path, []byte("{}")); c >= 200 && c < 300 {
				t.Errorf("public listener accepts POST %s (%d)", path, c)
			}
		}
		// The private UI needs its session even on loopback, and refuses other Host names.
		if c, _, _ := get(t, "http://"+art1.ui+"/api/state"); c != 401 && c != 403 {
			t.Errorf("private UI without session: %d", c)
		}
		if c, _, _ := get(t, "http://"+art1.ui+"/login?token=wrong"); c >= 200 && c < 300 {
			t.Errorf("private UI accepted a wrong token: %d", c)
		}
	})

	// A listener whose only index is a default from the shipped list (here: A, via the env var).
	ln := newProc(t, "listener", "ARES_DEFAULT_INDEXES="+A)
	ln.run("set", "--allow-local=true")
	t.Run("defaults, dedupe, then custom index only", func(t *testing.T) {
		cfg := ln.run("config")
		ixs, _ := cfg["indexes"].([]any)
		if len(ixs) != 1 || ixs[0].(map[string]any)["default"] != true {
			t.Fatalf("default index not seeded: %v", cfg["indexes"])
		}
		if h := hitsFor(ln.run("search", "harbor"), a1); len(h) != 1 {
			t.Fatalf("search via default index: %v", h)
		}
		ln.run("index", "add", B)
		h := hitsFor(ln.run("search", "harbor"), a1)
		if len(h) != 1 || len(h[0]["sources"].([]any)) != 2 {
			t.Fatalf("one artist from two indexes must be one result with two sources: %v", h)
		}
		ln.run("index", "remove", "all")
		if ixs, _ := ln.run("config")["indexes"].([]any); len(ixs) != 0 {
			t.Fatalf("indexes left after remove all: %v", ixs)
		}
		ln.run("index", "add", B)
		h = hitsFor(ln.run("search", "lights"), a1)
		if len(h) != 1 || fmt.Sprint(h[0]["sources"]) != "["+B+"]" {
			t.Fatalf("search through the custom index only: %v", h)
		}
	})

	t.Run("A goes down: B still finds it and the origin still plays", func(t *testing.T) {
		ixA.stop()
		if len(indexSearch(t, B, "harbor")) != 1 {
			t.Fatal("index B lost the artist when A went down")
		}
		res := ln.run("search", "harbor")
		if len(hitsFor(res, a1)) != 1 {
			t.Fatalf("listener search after A down: %v", res)
		}
		out := filepath.Join(t.TempDir(), "track.ogg")
		ln.run("fetch", a1, pub1["id"].(string), "--out", out)
		b, _ := os.ReadFile(out)
		if sha(b) != pub1["media"].(map[string]any)["hash"] {
			t.Fatal("fetched audio does not match the signed hash")
		}
	})

	t.Run("seek through the private UI", func(t *testing.T) {
		var ui struct{ Addr, Token string }
		b, _ := os.ReadFile(filepath.Join(ln.dir, "ui.json"))
		_ = json.Unmarshal(b, &ui)
		jar, _ := cookiejar.New(nil)
		cl := &http.Client{Jar: jar}
		resp, err := cl.Get("http://" + ln.ui + "/login?token=" + ui.Token)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		req, _ := http.NewRequest("GET", "http://"+ln.ui+"/api/play/"+a1+"/"+pub1["id"].(string), nil)
		req.Header.Set("Range", "bytes=1000-1999")
		resp, err = cl.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 206 || len(body) != 1000 {
			t.Fatalf("seek: %d, %d bytes", resp.StatusCode, len(body))
		}
		// Secrets never go to a browser.
		req, _ = http.NewRequest("POST", "http://"+ln.ui+"/api/action/ares.key_export", strings.NewReader("{}"))
		req.Header.Set("X-Ares", "1")
		req.Header.Set("Origin", "http://"+ln.ui)
		resp, err = cl.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 403 {
			t.Fatalf("key export over the UI: %d", resp.StatusCode)
		}
	})

	t.Run("replay and bad signatures are refused", func(t *testing.T) {
		art1.run("edit", pub1["id"].(string), "--title", "First Light (2026 mix)")
		pub := art1.run("publish")
		raw, _ := json.Marshal(pub["record"])
		tampered := bytes.Replace(raw, []byte("2026 mix"), []byte("2099 mix"), 1)
		if c := post(t, B+"/ares/v1/index/submit", tampered); c != 400 {
			t.Fatalf("tampered catalog: %d", c)
		}
		if c := post(t, B+"/ares/v1/index/submit", raw); c != 200 {
			t.Fatalf("fresh catalog: %d", c)
		}
		if c := post(t, B+"/ares/v1/index/submit", catalogV1); c != 409 {
			t.Fatalf("replayed older catalog: %d", c)
		}
		// The listener refuses the replay too, and keeps the newer record.
		if v := ln.run("open", a1); !strings.Contains(fmt.Sprint(v["catalog"]), "2026 mix") {
			t.Fatalf("listener record after replay: %v", v["catalog"])
		}
		waitFor(t, "new title on B", func() bool { return len(indexSearch(t, B, "2026")) == 1 })
	})

	t.Run("discovery off still opens direct links", func(t *testing.T) {
		ln.run("set", "--discovery=false")
		ln.run("search", "harbor")
		v := ln.run("open", media1+"/t/"+pub1["id"].(string))
		if v["artist"] != a1 || v["catalog"] == nil {
			t.Fatalf("open with discovery off: %v", v)
		}
		ln.run("set", "--discovery=true")
	})

	// Artist 2 is followed by key from a shared link, then moves its endpoint.
	art2 := newProc(t, "artist-2")
	a2, tracks2 := creator(t, art2, "Night Ferry", []string{B}, false, "harbor-drift.mp3", "beep.wav")
	_ = tracks2
	t.Run("follow without login, then move the endpoint", func(t *testing.T) {
		f := ln.run("follow", "http://"+art2.media+"/")
		if f["artist"] != a2 {
			t.Fatalf("follow: %v", f)
		}
		old := f["seq"].(float64)
		newMedia := freeAddr(t)
		art2.run("set", "--media-addr", newMedia)
		art2.media = newMedia
		waitFor(t, "artist 2 on its new address", func() bool { c, _, _ := get(t, "http://"+newMedia+"/ares/v1/catalog"); return c == 200 })
		art2.run("profile", "--name", "Night Ferry", "--endpoint", "http://"+newMedia)
		time.Sleep(1100 * time.Millisecond) // seq is at least the signing second
		art2.run("publish")
		ln.run("refresh", a2)
		var got map[string]any
		for _, x := range ln.list("follows") {
			if m := x.(map[string]any); m["artist"] == a2 {
				got = m
			}
		}
		if got == nil || got["seq"].(float64) <= old || fmt.Sprint(got["endpoints"]) != "[http://"+newMedia+"]" {
			t.Fatalf("follow after the move: %v", got)
		}
	})

	t.Run("origin offline", func(t *testing.T) {
		v := ln.run("open", a2)
		tr := v["catalog"].(map[string]any)["tracks"].([]any)
		if len(tr) < 2 {
			t.Fatalf("artist 2 tracks: %v", tr)
		}
		first := tr[0].(map[string]any)["id"].(string)
		second := tr[1].(map[string]any)["id"].(string)
		ln.run("save", a2, first, "--offline")
		art2.stop()
		// Require a persistent cache and catalog, independent of in-memory state.
		ln.stop()
		ln.start()
		out := filepath.Join(t.TempDir(), "x")
		ln.run("fetch", a2, first, "--out", out) // saved offline: still plays
		ln.wantErr("origin_offline", "fetch", a2, second, "--out", out)
		found := false
		for _, x := range ln.list("follows") {
			if m := x.(map[string]any); m["artist"] == a2 && m["catalog"] != nil {
				found = true
			}
		}
		if !found {
			t.Fatal("follow lost while the artist is offline")
		}
	})

	t.Run("opt out of discovery, then withdraw", func(t *testing.T) {
		art1.run("index", "add", B)
		art1.run("withdraw", "--scope", "discovery")
		waitFor(t, "B to delist artist 1", func() bool { return len(indexSearch(t, B, "lights")) == 0 })
		if h := hitsFor(ln.run("search", "lights"), a1); len(h) != 0 {
			t.Fatalf("listener still shows an artist who opted out: %v", h)
		}
		// Opting out of Discover does not unpublish: the link still plays.
		if v := ln.run("open", media1+"/"); v["catalog"] == nil {
			t.Fatal("opt-out removed the catalog")
		}
		art1.run("withdraw", "--scope", "all")
		// The listener keeps serving the signed withdrawal so followers learn of it.
		code, _, body := get(t, media1+"/ares/v1/catalog")
		if v, err := record.ParseVerify(body, time.Now()); code != 200 || err != nil || v.Withdrawal == nil {
			t.Fatalf("withdrawn catalog: %d %v", code, err)
		}
		if c, _, _ := get(t, media1+"/ares/v1/media/"+record.HashHex(pub1["media"].(map[string]any)["hash"].(string))); c != 410 && c != 404 {
			t.Fatalf("withdrawn media: %d", c)
		}
		if v := ln.run("open", media1+"/"); v["catalog"] != nil {
			t.Fatalf("listener still shows a withdrawn catalog: %v", v)
		}
	})
}
