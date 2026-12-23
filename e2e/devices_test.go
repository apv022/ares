//go:build linux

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
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// solDevice is one real Sol daemon of mine (its own home, data and Sol Drive folder) with
// the Ares under test installed in it.
type solDevice struct {
	t    *testing.T
	who  string
	root string
	bin  string
	proc *exec.Cmd
	done chan struct{}
	base string
}

func (d *solDevice) dir() string   { return filepath.Join(d.root, d.who) }
func (d *solDevice) drive() string { return filepath.Join(d.dir(), "drive") }

func (d *solDevice) cmd(args ...string) *exec.Cmd {
	c := exec.Command(d.bin, append(args, "--dir", d.dir())...)
	c.Env = []string{"HOME=" + d.dir(), "PATH=" + filepath.Join(d.root, "empty-path"), "SOL_NOTIFY=off"}
	return c
}

func (d *solDevice) run(args ...string) string {
	d.t.Helper()
	var stderr bytes.Buffer
	c := d.cmd(args...)
	c.Stderr = &stderr
	out, err := c.Output()
	if err != nil {
		d.t.Fatalf("%s: sol %s: %v\n%s%s", d.who, strings.Join(args, " "), err, out, stderr.String())
	}
	return strings.TrimSpace(string(out))
}

func (d *solDevice) start() {
	d.t.Helper()
	d.proc = d.cmd("run")
	d.proc.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	logf, _ := os.OpenFile(filepath.Join(d.root, d.who+".log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	d.proc.Stdout, d.proc.Stderr = logf, logf
	if err := d.proc.Start(); err != nil {
		d.t.Fatal(err)
	}
	d.done = make(chan struct{})
	go func(c *exec.Cmd, done chan struct{}) { _ = c.Wait(); logf.Close(); close(done) }(d.proc, d.done)
	waitLong(d.t, d.who+" Sol", 30*time.Second, func() bool { return d.cmd("status", "--json").Run() == nil })
}

// launch starts Sol without waiting for it to come up.
func (d *solDevice) launch() {
	d.proc = d.cmd("run")
	d.proc.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	logf, _ := os.OpenFile(filepath.Join(d.root, d.who+".log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	d.proc.Stdout, d.proc.Stderr = logf, logf
	if err := d.proc.Start(); err != nil {
		d.t.Fatal(err)
	}
	d.done = make(chan struct{})
	go func(c *exec.Cmd, done chan struct{}) { _ = c.Wait(); logf.Close(); close(done) }(d.proc, d.done)
}

// stop takes the device off the network, as when a laptop closes.
func (d *solDevice) stop() {
	if d.proc == nil {
		return
	}
	select {
	case <-d.done:
	default:
		_ = d.proc.Process.Signal(syscall.SIGTERM)
		select {
		case <-d.done:
		case <-time.After(15 * time.Second):
			_ = d.proc.Process.Kill()
			<-d.done
		}
	}
	d.proc = nil
}

// kill stops the device at once, as when its power goes.
func (d *solDevice) kill() {
	if d.proc != nil {
		_ = syscall.Kill(-d.proc.Process.Pid, syscall.SIGKILL)
		<-d.done
		d.proc = nil
	}
}

func (d *solDevice) do(action string, args any) []byte {
	d.t.Helper()
	out, err := d.try(action, args)
	if err != nil {
		d.t.Fatalf("%s: ares.%s: %v", d.who, action, err)
	}
	return out
}

func (d *solDevice) try(action string, args any) ([]byte, error) {
	raw, _ := json.Marshal(args)
	var stderr bytes.Buffer
	c := d.cmd("do", "ares."+action, "--args", string(raw), "--json")
	c.Stderr = &stderr
	out, err := c.Output()
	if err != nil {
		return out, fmt.Errorf("%v: %s%s", err, out, stderr.String())
	}
	return out, nil
}

func (d *solDevice) decode(action string, args, v any) {
	d.t.Helper()
	out := d.do(action, args)
	if err := json.Unmarshal(out, v); err != nil {
		d.t.Fatalf("%s: ares.%s: %v in %.300s", d.who, action, err, out)
	}
}

// openAres waits for the managed Ares child and learns its UI address.
func (d *solDevice) openAres() {
	d.t.Helper()
	waitLong(d.t, d.who+" Ares", 60*time.Second, func() bool { return d.cmd("do", "ares.status", "--json").Run() == nil })
	d.base = strings.TrimSuffix(d.run("open", "--print", "ares"), "/")
}

func (d *solDevice) http(method, path string, body []byte, hdr http.Header) (int, []byte) {
	d.t.Helper()
	client := http.Client{Timeout: 60 * time.Second, Transport: &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			_, port, _ := net.SplitHostPort(addr)
			return net.Dial("tcp", "127.0.0.1:"+port)
		},
	}}
	req, err := http.NewRequest(method, d.base+path, bytes.NewReader(body))
	if err != nil {
		d.t.Fatal(err)
	}
	req.Header.Set("Origin", d.base)
	req.Header.Set("X-Ares", "1")
	for k, v := range hdr {
		req.Header[k] = v
	}
	res, err := client.Do(req)
	if err != nil {
		d.t.Fatalf("%s %s: %v", d.who, path, err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	return res.StatusCode, data
}

func waitLong(t *testing.T, what string, limit time.Duration, ok func() bool) {
	t.Helper()
	end := time.Now().Add(limit)
	for !ok() {
		if time.Now().After(end) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(300 * time.Millisecond)
	}
}

func sum(b []byte) string { h := sha256.Sum256(b); return "sha256:" + hex.EncodeToString(h[:]) }

func tone(t *testing.T, dir, name, title string, hz, secs int) []byte {
	return audioFile(t, dir, name, title, fmt.Sprintf("sine=frequency=%d:duration=%d", hz, secs))
}

// noise is a song that compresses badly, so it is big and takes a while to copy.
func noise(t *testing.T, dir, name, title string, secs int) []byte {
	return audioFile(t, dir, name, title, fmt.Sprintf("anoisesrc=d=%d:c=white:a=0.6:r=48000", secs))
}

func audioFile(t *testing.T, dir, name, title, src string) []byte {
	t.Helper()
	file := filepath.Join(dir, name)
	out, err := exec.Command("ffmpeg", "-loglevel", "error", "-y", "-f", "lavfi", "-i", src,
		"-metadata", "artist=Tide Pool", "-metadata", "title="+title, "-metadata", "album=Shore", "-f", "flac", file).CombinedOutput()
	if err != nil {
		t.Fatalf("ffmpeg: %v %s", err, out)
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

type libItem struct {
	Artist, Track, Title string
	Liked                bool
	Elsewhere            bool
	Available            bool
	KeptPath             string `json:"kept_path"`
}

func (d *solDevice) library() map[string]libItem {
	d.t.Helper()
	var items []libItem
	d.decode("library", map[string]any{}, &items)
	out := map[string]libItem{}
	for _, it := range items {
		out[it.Title] = it
	}
	return out
}

// synced asks Ares for its sync status, which also picks up what the other devices wrote.
func (d *solDevice) synced() map[string]any {
	d.t.Helper()
	var st map[string]any
	d.decode("sync_status", map[string]any{}, &st)
	return st
}

// TestSolDevices runs Ares on two (and for the old-Sol checks, three) real Sol daemons of
// one person, joined as devices, with Sol Drive syncing between them for real. Set
// ARES_TEST_SOL to a Sol built with offloading; ARES_TEST_OLD_SOL to a Sol from before it.
func TestSolDevices(t *testing.T) {
	solBin := os.Getenv("ARES_TEST_SOL")
	if solBin == "" {
		t.Skip("set ARES_TEST_SOL to a Sol executable with offloading")
	}
	root, err := os.MkdirTemp("", "ares-devices-")
	if err != nil {
		t.Fatal(err)
	}
	devs := []*solDevice{}
	t.Cleanup(func() {
		for _, d := range devs {
			d.stop()
		}
		if t.Failed() {
			t.Logf("kept %s for the Sol logs", root)
			return
		}
		os.RemoveAll(root)
	})
	bundle := prepareBundle(t)
	device := func(who, sol string) *solDevice {
		d := &solDevice{t: t, who: who, root: root, bin: sol}
		devs = append(devs, d)
		return d
	}
	laptop, anchor := device("Laptop", solBin), device("Anchor", solBin)
	laptop.run("init", "--name", "Me", "--device", "Laptop", "--files", laptop.drive(), "--ui", freeAddr(t), "--listen", "127.0.0.1:0", "--transport", "clearnet")
	laptop.start()
	anchor.run("init", "--join", "--device", "Anchor", "--files", anchor.drive(), "--ui", freeAddr(t), "--listen", "127.0.0.1:0", "--transport", "clearnet")
	anchor.start()
	anchor.run("pair", laptop.run("invite", "--join"))
	makeAnchor(t, laptop, "Anchor")
	for _, d := range []*solDevice{laptop, anchor} {
		d.run("app", "install", bundle)
		d.openAres()
		if st := d.synced(); st["shared"] != true {
			t.Fatalf("%s: library not in Sol Drive: %v", d.who, st)
		}
	}
	t.Log("two joined Sol devices, Anchor marked, Ares running in each with its library in Sol Drive")

	// --- Same library, likes, playlists, history and player on both devices ---
	work := filepath.Join(root, "work")
	os.MkdirAll(work, 0700)
	songs := map[string][]byte{
		"Low Tide":    tone(t, work, "low-tide.flac", "Low Tide", 220, 8),
		"Harbor Bell": tone(t, work, "harbor-bell.flac", "Harbor Bell", 440, 9),
	}
	type imported struct {
		Imported []struct{ ID, Hash, Title, Artist string }
	}
	ids := map[string]string{} // title -> Laptop's local ID
	me := ""
	for title, audio := range songs {
		code, raw := laptop.http("POST", "/api/upload?kind=import&name="+strings.ReplaceAll(title, " ", "%20")+".flac", audio, http.Header{"Content-Type": {"application/octet-stream"}})
		var res imported
		if code != 200 || json.Unmarshal(raw, &res) != nil || len(res.Imported) != 1 || res.Imported[0].Hash != sum(audio) {
			t.Fatalf("import %s: %d %.300s", title, code, raw)
		}
		ids[title] = res.Imported[0].ID
	}
	lib := laptop.library()
	me = lib["Low Tide"].Artist
	ref := func(title string) map[string]any {
		return map[string]any{"artist": me, "track": ids[title], "draft": sum(songs[title])}
	}
	laptop.do("like", map[string]any{"artist": me, "track": ids["Low Tide"], "liked": true})
	laptop.do("playlist_save", map[string]any{"name": "Night drive", "tracks": []any{
		map[string]any{"artist": me, "track": ids["Harbor Bell"]}, map[string]any{"artist": me, "track": ids["Low Tide"]}}})
	laptop.do("history_add", ref("Low Tide"))
	laptop.do("play_log", map[string]any{"artist": me, "track": ids["Low Tide"], "draft": sum(songs["Low Tide"]), "seconds": 8})
	laptop.do("history_add", ref("Harbor Bell"))
	laptop.do("session_save", map[string]any{"current": ref("Harbor Bell"), "position_ms": 4200, "queue": []any{ref("Low Tide")}, "played": []any{}})

	type listening struct {
		Session struct {
			Current *struct{ Title string }
			Queue   []struct{ Title string }
			Pos     int64 `json:"position_ms"`
			From    string
		}
	}
	type history struct {
		Tracks []struct{ Title string }
	}
	type playlist struct {
		Name   string
		Tracks []struct{ Artist, Track string }
	}
	sameOn := func(d *solDevice, what string, ok func() bool) {
		t.Helper()
		waitLong(t, what+" on "+d.who, 3*time.Minute, func() bool { d.synced(); return ok() })
	}
	sameOn(anchor, "the songs, the like and the playlist", func() bool {
		lib := anchor.library()
		var pls []playlist
		anchor.decode("playlists", map[string]any{}, &pls)
		return lib["Low Tide"].Liked && lib["Harbor Bell"].Title != "" && !lib["Harbor Bell"].Liked &&
			len(pls) == 1 && pls[0].Name == "Night drive" && len(pls[0].Tracks) == 2
	})
	sameOn(anchor, "history and the player", func() bool {
		var h history
		anchor.decode("history", map[string]any{"limit": 10}, &h)
		var l listening
		anchor.decode("listening", map[string]any{}, &l)
		return len(h.Tracks) == 2 && h.Tracks[0].Title == "Harbor Bell" && l.Session.Current != nil && l.Session.Current.Title == "Harbor Bell" &&
			l.Session.Pos == 4200 && len(l.Session.Queue) == 1 && l.Session.Queue[0].Title == "Low Tide" && l.Session.From == "Laptop"
	})
	for title, audio := range songs {
		kept := filepath.Join(anchor.drive(), "Ares", "Music", anchor.library()[title].KeptPath)
		if b, err := os.ReadFile(kept); err != nil || sum(b) != sum(audio) {
			t.Fatalf("Anchor's copy of %s: %v", title, err)
		}
	}
	t.Log("songs, like, playlist, history, listen and player reached the Anchor through Sol Drive")

	// The Anchor goes offline; both devices change things; it comes back and both changes land.
	anchor.stop()
	laptop.do("like", map[string]any{"artist": me, "track": ids["Low Tide"], "liked": false})
	laptop.do("history_add", ref("Low Tide"))
	anchor.start()
	anchor.openAres()
	aLib := anchor.library()
	anchor.do("like", map[string]any{"artist": aLib["Harbor Bell"].Artist, "track": aLib["Harbor Bell"].Track, "liked": true})
	sameOn(anchor, "the Laptop's unlike and play made while it was offline", func() bool {
		var h history
		anchor.decode("history", map[string]any{"limit": 10}, &h)
		return !anchor.library()["Low Tide"].Liked && len(h.Tracks) == 2 && h.Tracks[0].Title == "Low Tide"
	})
	sameOn(laptop, "the Anchor's like", func() bool { return laptop.library()["Harbor Bell"].Liked })
	t.Log("Anchor offline and back: the Laptop's changes and the Anchor's own both landed on each")

	runOffloadChecks(t, laptop, anchor, songs, ids, root, solBin, device)
}

// prepareBundle puts the Ares built for these tests next to its manifest and icon.
func prepareBundle(t *testing.T) string {
	t.Helper()
	dir := filepath.Dir(bin)
	for _, file := range []string{"app.json", "icon.svg"} {
		data, err := os.ReadFile(filepath.Join("..", file))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, file), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// makeAnchor marks a device as my Anchor from the admin device, as the person does in Sol's settings.
func makeAnchor(t *testing.T, d *solDevice, name string) {
	t.Helper()
	api, err := os.ReadFile(filepath.Join(d.dir(), "api.url"))
	if err != nil {
		t.Fatal(err)
	}
	token, err := os.ReadFile(filepath.Join(d.dir(), "admin.token"))
	if err != nil {
		t.Fatal(err)
	}
	addr := strings.TrimSpace(string(api))
	client := http.Client{Timeout: 10 * time.Second}
	base := addr
	if sock, ok := strings.CutPrefix(addr, "unix://"); ok {
		client.Transport = &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", sock)
		}}
		base = "http://sol"
	}
	call := func(method, path string, body any) []byte {
		raw, _ := json.Marshal(body)
		req, _ := http.NewRequest(method, base+path, bytes.NewReader(raw))
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
		req.Header.Set("Content-Type", "application/json")
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		out, _ := io.ReadAll(res.Body)
		if res.StatusCode != 200 {
			t.Fatalf("Sol admin %s %s: %d %s", method, path, res.StatusCode, out)
		}
		return out
	}
	var list struct {
		Devices []struct {
			ID, Name string
		}
	}
	raw := call("GET", "/admin/v1/devices", nil)
	if json.Unmarshal(raw, &list) != nil || len(list.Devices) == 0 {
		_ = json.Unmarshal(raw, &list.Devices)
	}
	for _, dev := range list.Devices {
		if dev.Name == name {
			call("PATCH", "/admin/v1/devices/"+dev.ID, map[string]any{"anchor": true})
			return
		}
	}
	t.Fatalf("no device %s in %s", name, raw)
}

type offloadItem struct{ Title, State, Reason, Message string }

type offloadJob struct {
	ID       string
	State    string
	Rev      uint64
	Finished bool
	Done     int
	Kept     int
	Message  string
	Items    []offloadItem
}

func (j offloadJob) item(title string) offloadItem {
	for _, it := range j.Items {
		if it.Title == title {
			return it
		}
	}
	return offloadItem{}
}

// follow waits for an offload or download job to change until ok says it is where the test
// wants it.
func (d *solDevice) follow(j offloadJob, limit time.Duration, ok func(offloadJob) bool) offloadJob {
	d.t.Helper()
	end := time.Now().Add(limit)
	for !ok(j) {
		if time.Now().After(end) {
			d.t.Fatalf("%s: job stuck: %+v", d.who, j)
		}
		d.decode("offload_job", map[string]any{"id": j.ID, "after": j.Rev}, &j)
	}
	return j
}

func (d *solDevice) songFile(title string) string {
	return filepath.Join(d.drive(), "Ares", "Music", d.library()[title].KeptPath)
}

// play fetches a saved song the way the player does (a song file is named by its hash).
func (d *solDevice) play(audio []byte, hdr http.Header) (int, []byte) {
	d.t.Helper()
	return d.http("GET", "/api/draft/"+strings.TrimPrefix(sum(audio), "sha256:"), nil, hdr)
}

func runOffloadChecks(t *testing.T, laptop, anchor *solDevice, songs map[string][]byte, ids map[string]string, root, solBin string, device func(who, sol string) *solDevice) {
	type target struct {
		ID, Name, Reason, Message string
		Anchor, Online, OK        bool
	}
	var targets struct {
		Available bool
		Reason    string
		Devices   []target
	}
	laptop.decode("offload_targets", map[string]any{}, &targets)
	if !targets.Available || len(targets.Devices) == 0 || targets.Devices[0].Name != "Anchor" || !targets.Devices[0].Anchor || !targets.Devices[0].OK {
		t.Fatalf("offload targets: %+v", targets)
	}
	anchorID := targets.Devices[0].ID

	// --- Offload both songs to the Anchor, play from there, download back ---
	var j offloadJob
	laptop.decode("offload", map[string]any{"device": anchorID, "ids": []string{ids["Low Tide"], ids["Harbor Bell"]}}, &j)
	j = laptop.follow(j, 2*time.Minute, func(j offloadJob) bool { return j.Finished })
	if j.Done != 2 || j.Kept != 0 {
		t.Fatalf("offload: %+v", j)
	}
	for title, audio := range songs {
		if _, err := os.Stat(laptop.songFile(title)); !os.IsNotExist(err) {
			t.Fatalf("%s still on the Laptop after offload: %v", title, err)
		}
		it := laptop.library()[title]
		if !it.Elsewhere {
			t.Fatalf("%s not marked online only: %+v", title, it)
		}
		if code, got := laptop.play(audio, nil); code != 200 || sum(got) != sum(audio) {
			t.Fatalf("playing offloaded %s: %d, %.200s", title, code, got)
		}
		if b, err := os.ReadFile(anchor.songFile(title)); err != nil || sum(b) != sum(audio) {
			t.Fatalf("Anchor's copy of %s after offload: %v", title, err)
		}
	}
	// Seeking into an online-only song works too.
	if code, got := laptop.play(songs["Low Tide"], http.Header{"Range": {"bytes=100-399"}}); code != 206 || !bytes.Equal(got, songs["Low Tide"][100:400]) {
		t.Fatalf("range on online-only song: %d", code)
	}
	t.Log("offloaded both songs to the Anchor: gone from the Laptop's disk, online only, played and seeked from the Anchor")

	laptop.decode("bring_back", map[string]any{"ids": []string{ids["Low Tide"]}}, &j)
	j = laptop.follow(j, 2*time.Minute, func(j offloadJob) bool { return j.Finished })
	if j.Done != 1 || j.Kept != 0 {
		t.Fatalf("download: %+v", j)
	}
	if b, err := os.ReadFile(laptop.songFile("Low Tide")); err != nil || sum(b) != sum(songs["Low Tide"]) {
		t.Fatalf("Low Tide back on the Laptop: %v", err)
	}
	if laptop.library()["Low Tide"].Elsewhere {
		t.Fatal("downloaded song still online only")
	}
	t.Log("Download brought Low Tide back byte for byte")

	// --- The Anchor offline: nothing leaves ---
	anchor.stop()
	laptop.decode("offload", map[string]any{"device": anchorID, "ids": []string{ids["Low Tide"]}}, &j)
	j = laptop.follow(j, 2*time.Minute, func(j offloadJob) bool {
		return j.Finished || j.item("Low Tide").Reason != "" || j.Message != ""
	})
	if b, err := os.ReadFile(laptop.songFile("Low Tide")); err != nil || sum(b) != sum(songs["Low Tide"]) {
		t.Fatalf("Low Tide left while the Anchor was offline: %v", err)
	}
	t.Logf("Anchor offline: Low Tide stays; job says %q / %q (%s)", j.Message, j.item("Low Tide").Message, j.item("Low Tide").Reason)
	laptop.do("offload_cancel", map[string]any{"ids": []string{ids["Low Tide"]}})
	j = laptop.follow(j, time.Minute, func(j offloadJob) bool { return j.Finished })
	if b, err := os.ReadFile(laptop.songFile("Low Tide")); err != nil || sum(b) != sum(songs["Low Tide"]) {
		t.Fatalf("Low Tide lost after cancel: %v", err)
	}
	anchor.start()
	anchor.openAres()

	// --- A song changed while its offload waits: the changed file stays ---
	work := filepath.Join(root, "work")
	anchor.stop()
	laptop.decode("offload", map[string]any{"device": anchorID, "ids": []string{ids["Harbor Bell"]}}, &j)
	_ = j
	laptop.decode("bring_back", map[string]any{"ids": []string{ids["Harbor Bell"]}}, &j)
	anchor.start()
	anchor.openAres()
	j = laptop.follow(j, 2*time.Minute, func(j offloadJob) bool { return j.Finished })
	bellPath := laptop.songFile("Harbor Bell")
	if b, err := os.ReadFile(bellPath); err != nil || sum(b) != sum(songs["Harbor Bell"]) {
		t.Fatalf("Harbor Bell not back before the edit check: %v", err)
	}
	anchor.stop()
	laptop.decode("offload", map[string]any{"device": anchorID, "ids": []string{ids["Harbor Bell"]}}, &j)
	edited := tone(t, work, "harbor-bell-edit.flac", "Harbor Bell", 445, 9)
	if err := os.WriteFile(bellPath+".tmp", edited, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(bellPath+".tmp", bellPath); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Second)
	anchor.start()
	anchor.openAres()
	j = laptop.follow(j, 2*time.Minute, func(j offloadJob) bool { return j.Finished })
	if b, err := os.ReadFile(bellPath); err != nil || sum(b) != sum(edited) {
		t.Fatalf("the edited Harbor Bell didn't stay on the Laptop: %v (job %+v)", err, j)
	}
	t.Logf("song edited during an offload: the edited file stays; job: done %d kept %d %+v", j.Done, j.Kept, j.Items)
	// Ares takes the edited file as the song now, like and all, on both devices.
	for _, d := range []*solDevice{laptop, anchor} {
		waitLong(t, "the edited Harbor Bell in "+d.who+"'s Ares", 3*time.Minute, func() bool {
			d.synced()
			code, got := d.play(edited, nil)
			return code == 200 && sum(got) == sum(edited) && d.library()["Harbor Bell"].Liked
		})
	}
	songs["Harbor Bell"] = edited
	t.Log("the edited Harbor Bell plays as itself on both devices and keeps its like")

	// --- Stopped partway: the Anchor loses power in the middle of big transfers ---
	// The Anchor is off while the songs are added, so it has to fetch them during the offload.
	bigs := map[string][]byte{}
	var bigIDs []string
	anchor.stop()
	for i := 1; i <= 4; i++ {
		title := fmt.Sprintf("Static %d", i)
		bigs[title] = noise(t, work, fmt.Sprintf("static-%d.flac", i), title, 600)
		addSong(t, laptop, title, bigs[title], ids)
		bigIDs = append(bigIDs, ids[title])
	}
	laptop.decode("offload", map[string]any{"device": anchorID, "ids": bigIDs}, &j)
	anchor.start()
	j = laptop.follow(j, 2*time.Minute, func(j offloadJob) bool {
		for _, it := range j.Items {
			if it.State == "copying" || it.State == "checking" {
				return true
			}
		}
		return j.Done >= 1 || j.Finished
	})
	anchor.kill()
	stoppedAt := j.Done
	time.Sleep(3 * time.Second)
	check := func(when string) (here int) {
		t.Helper()
		lib := laptop.library()
		for title, audio := range bigs {
			rel := filepath.Join("Ares", "Music", lib[title].KeptPath)
			b, err := os.ReadFile(filepath.Join(laptop.drive(), rel))
			if err == nil {
				if sum(b) != sum(audio) {
					t.Fatalf("%s: %s on the Laptop is damaged", when, title)
				}
				here++
				continue
			}
			// Gone from the Laptop: only allowed once the Anchor kept it whole.
			ab, aerr := os.ReadFile(filepath.Join(anchor.drive(), rel))
			if aerr != nil || sum(ab) != sum(audio) {
				t.Fatalf("%s: %s is on neither device (%v / %v)", when, title, err, aerr)
			}
		}
		return here
	}
	here := check("Anchor lost power")
	t.Logf("Anchor lost power after %d of 4 big songs: %d still on the Laptop, the rest whole on the Anchor", stoppedAt, here)
	anchor.start()
	anchor.openAres()
	j = laptop.follow(j, 5*time.Minute, func(j offloadJob) bool { return j.Finished })
	check("after the Anchor came back")
	for title, audio := range bigs {
		if code, got := laptop.play(audio, http.Header{"Range": {"bytes=0-3"}}); code != 206 || string(got) != "fLaC" {
			t.Fatalf("%s doesn't play after the interrupted offload: %d", title, code)
		}
	}
	t.Logf("after the Anchor came back the offload finished: done %d kept %d; every song plays", j.Done, j.Kept)

	// --- More ways an offload stops: the Anchor shut down, this device's Sol stopped, a
	// person cancelling, and Sol cut off while it starts. Each round uses new songs the
	// Anchor doesn't have yet, so the stop lands while it is copying them.
	round := 0
	fresh := func(count, secs int) (map[string][]byte, map[string]string, []string) {
		t.Helper()
		round++
		set, rel := map[string][]byte{}, map[string]string{}
		var roundIDs []string
		anchor.stop()
		for i := 1; i <= count; i++ {
			title := fmt.Sprintf("Round %d Song %d", round, i)
			set[title] = noise(t, work, fmt.Sprintf("r%d-%d.flac", round, i), title, secs)
			addSong(t, laptop, title, set[title], ids)
			roundIDs = append(roundIDs, ids[title])
		}
		lib := laptop.library()
		for title := range set {
			rel[title] = filepath.Join("Ares", "Music", lib[title].KeptPath)
		}
		return set, rel, roundIDs
	}
	copying := func(j offloadJob) bool {
		for _, it := range j.Items {
			if it.State == "copying" || it.State == "checking" {
				return true
			}
		}
		return j.Done >= 1 || j.Finished
	}
	// whole says every song is complete on the Laptop or, once it left, on the Anchor.
	whole := func(when string, set map[string][]byte, rel map[string]string) (here int) {
		t.Helper()
		for title, audio := range set {
			if b, err := os.ReadFile(filepath.Join(laptop.drive(), rel[title])); err == nil {
				if sum(b) != sum(audio) {
					t.Fatalf("%s: %s on the Laptop is damaged", when, title)
				}
				here++
				continue
			}
			if b, err := os.ReadFile(filepath.Join(anchor.drive(), rel[title])); err != nil || sum(b) != sum(audio) {
				t.Fatalf("%s: %s is on neither device", when, title)
			}
		}
		return here
	}
	noneGivenUp := func(when string, j offloadJob) {
		t.Helper()
		for _, it := range j.Items {
			if it.State == "kept" || it.Reason == "cancelled" || it.Reason == "failed" {
				t.Fatalf("%s: %s given up (%s: %s) though nobody cancelled", when, it.Title, it.Reason, it.Message)
			}
		}
		if j.Finished {
			t.Fatalf("%s: the job ended: %+v", when, j)
		}
	}

	// The Anchor shuts down in the middle: the job waits, nothing is given up.
	set, rel, roundIDs := fresh(4, 600)
	laptop.decode("offload", map[string]any{"device": anchorID, "ids": roundIDs}, &j)
	anchor.start()
	j = laptop.follow(j, 2*time.Minute, copying)
	anchor.stop()
	j = laptop.follow(j, 2*time.Minute, func(j offloadJob) bool { return j.State == "paused" || j.Finished })
	noneGivenUp("Anchor shut down", j)
	here = whole("Anchor shut down", set, rel)
	t.Logf("Anchor shut down mid-offload: job waits (%q), %d of 4 still on the Laptop", j.Message, here)
	anchor.start()
	j = laptop.follow(j, 5*time.Minute, func(j offloadJob) bool { return j.Finished })
	whole("Anchor back", set, rel)
	if j.Done != 4 || j.Kept != 0 {
		t.Fatalf("after the Anchor came back: %+v", j)
	}
	t.Log("the Anchor came back and the offload finished by itself: 4 of 4")

	// This device's Sol stops in the middle: after a restart the same job goes on.
	set, rel, roundIDs = fresh(4, 600)
	laptop.decode("offload", map[string]any{"device": anchorID, "ids": roundIDs}, &j)
	anchor.start()
	j = laptop.follow(j, 2*time.Minute, copying)
	laptop.stop()
	here = whole("Laptop's Sol stopped", set, rel)
	laptop.start()
	laptop.openAres()
	j = laptop.follow(offloadJob{ID: j.ID}, 5*time.Minute, func(j offloadJob) bool { return j.Finished })
	whole("Laptop's Sol back", set, rel)
	if j.Done != 4 || j.Kept != 0 {
		t.Fatalf("after the Laptop's Sol restarted: %+v", j)
	}
	for title, audio := range set {
		if code, got := laptop.play(audio, http.Header{"Range": {"bytes=0-3"}}); code != 206 || string(got) != "fLaC" {
			t.Fatalf("%s doesn't play after the restart: %d", title, code)
		}
	}
	t.Logf("Laptop's Sol stopped mid-offload (%d of 4 still there): after the restart the same job finished, 4 of 4, all play", here)

	// The person cancels in the middle: what left is safe on the Anchor, the rest stays.
	set, rel, roundIDs = fresh(4, 600)
	laptop.decode("offload", map[string]any{"device": anchorID, "ids": roundIDs}, &j)
	anchor.start()
	j = laptop.follow(j, 2*time.Minute, copying)
	laptop.do("offload_cancel", map[string]any{"ids": roundIDs})
	j = laptop.follow(j, time.Minute, func(j offloadJob) bool { return j.Finished })
	here = whole("cancelled", set, rel)
	if j.State != "cancelled" || j.Done+j.Kept != 4 || here != j.Kept {
		t.Fatalf("cancel: %+v (%d on the Laptop)", j, here)
	}
	for _, it := range j.Items {
		if it.State == "kept" && it.Reason != "cancelled" {
			t.Fatalf("cancel: %s kept for %s", it.Title, it.Reason)
		}
		// What the job says stayed must be on this device.
		if _, err := os.Stat(filepath.Join(laptop.drive(), rel[it.Title])); it.State == "kept" && err != nil {
			t.Errorf("cancel: Sol says %s stayed on the Laptop, but it left (it is whole on the Anchor): %+v", it.Title, j)
		}
	}
	t.Logf("cancelled mid-offload: %d offloaded, %d stayed as cancelled, every song whole", j.Done, j.Kept)

	// Sol is cut off while it starts, again and again: the Ares folder stays as it was, on
	// both devices.
	snapshot := func(d *solDevice) map[string]string {
		out := map[string]string{}
		base := filepath.Join(d.drive(), "Ares")
		_ = filepath.Walk(base, func(p string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() {
				return nil
			}
			b, _ := os.ReadFile(p)
			rel, _ := filepath.Rel(base, p)
			out[rel] = sum(b)
			return nil
		})
		return out
	}
	laptop.synced()
	time.Sleep(3 * time.Second)
	before, anchorBefore := snapshot(laptop), snapshot(anchor)
	laptop.stop()
	for _, d := range []time.Duration{50, 200, 400, 700, 1000, 1500, 2500} {
		laptop.launch()
		time.Sleep(d * time.Millisecond)
		laptop.kill()
		if after := snapshot(laptop); len(after) < len(before) {
			t.Fatalf("Laptop's Ares folder lost files after a start cut off at %d ms: %d of %d", d, len(after), len(before))
		}
	}
	laptop.start()
	laptop.openAres()
	laptop.synced()
	time.Sleep(5 * time.Second)
	anchor.synced()
	musicOf := func(m map[string]string) map[string]string {
		out := map[string]string{}
		for k, v := range m {
			if strings.HasPrefix(k, "Music"+string(filepath.Separator)) {
				out[k] = v
			}
		}
		return out
	}
	for k, v := range musicOf(before) {
		if got := snapshot(laptop)[k]; got != v {
			t.Fatalf("after the cut-off starts, the Laptop's %s is %q, was %q", k, got, v)
		}
	}
	for k, v := range musicOf(anchorBefore) {
		if got := snapshot(anchor)[k]; got != v {
			t.Fatalf("after the Laptop's cut-off starts, the Anchor's %s is %q, was %q", k, got, v)
		}
	}
	if n := len(laptop.library()); n < len(ids) {
		t.Fatalf("Ares lists %d songs after the cut-off starts, want %d", n, len(ids))
	}
	t.Logf("Sol cut off 7 times while starting: the Ares folder on both devices kept all %d song files", len(musicOf(before)))

	// --- An older Sol: as a target, and running Ares itself ---
	oldBin := os.Getenv("ARES_TEST_OLD_SOL")
	if oldBin == "" {
		t.Log("ARES_TEST_OLD_SOL not set: skipped the older-Sol checks")
		return
	}
	old := device("Old", oldBin)
	old.run("init", "--join", "--device", "Old", "--files", old.drive(), "--ui", freeAddr(t), "--listen", "127.0.0.1:0", "--transport", "clearnet")
	old.start()
	old.run("pair", laptop.run("invite", "--join"))
	old.run("app", "install", prepareBundle(t))
	old.openAres()
	waitLong(t, "the library on the old-Sol device", 3*time.Minute, func() bool {
		old.synced()
		lib := old.library()
		return lib["Low Tide"].Title != "" && lib["Static 4"].Title != "" && lib["Harbor Bell"].Liked
	})
	var oldTargets struct {
		Available bool
		Reason    string
	}
	old.decode("offload_targets", map[string]any{}, &oldTargets)
	if oldTargets.Available || !strings.Contains(oldTargets.Reason, "newer Sol") {
		t.Fatalf("Ares on an old Sol: %+v", oldTargets)
	}
	if _, err := old.try("offload", map[string]any{"ids": []string{}}); err == nil || !strings.Contains(err.Error(), "newer Sol") {
		t.Fatalf("offload on an old Sol: %v", err)
	}
	t.Log("Ares on an older Sol: offload says it needs a newer Sol; library and likes still sync there")
	laptop.decode("offload_targets", map[string]any{}, &targets)
	var oldT target
	for _, d := range targets.Devices {
		if d.Name == "Old" {
			oldT = d
		}
	}
	if oldT.ID == "" || oldT.OK {
		t.Fatalf("old Sol as a target: %+v", targets)
	}
	_, err := laptop.try("offload", map[string]any{"device": oldT.ID, "ids": []string{ids["Low Tide"]}})
	if err == nil || !strings.Contains(err.Error(), "update Sol") {
		t.Fatalf("offload to a device with an old Sol: %v", err)
	}
	if b, err := os.ReadFile(laptop.songFile("Low Tide")); err != nil || sum(b) != sum(songs["Low Tide"]) {
		t.Fatalf("Low Tide left for a device with an old Sol: %v", err)
	}
	t.Logf("old Sol as a target: listed as unable (%s: %q), offload refused with %q, Low Tide stays", oldT.Reason, oldT.Message, err)
}

// addSong imports a song into a device's Ares.
func addSong(t *testing.T, d *solDevice, title string, audio []byte, ids map[string]string) {
	t.Helper()
	code, raw := d.http("POST", "/api/upload?kind=import&name="+strings.ReplaceAll(title, " ", "%20")+".flac", audio, http.Header{"Content-Type": {"application/octet-stream"}})
	var res struct {
		Imported []struct{ ID, Hash string }
	}
	if code != 200 || json.Unmarshal(raw, &res) != nil || len(res.Imported) != 1 || res.Imported[0].Hash != sum(audio) {
		t.Fatalf("import %s: %d %.300s", title, code, raw)
	}
	ids[title] = res.Imported[0].ID
}

// TestSolOffloadCancel cancels offloads at different moments, restarts this device's Sol
// after a cancel, and checks each time that what the job reports matches the folder: songs
// it says stayed are on this device, songs it says left are whole on the Anchor.
func TestSolOffloadCancel(t *testing.T) {
	solBin := os.Getenv("ARES_TEST_SOL")
	if solBin == "" {
		t.Skip("set ARES_TEST_SOL to a Sol executable with offloading")
	}
	root, err := os.MkdirTemp("", "ares-cancel-")
	if err != nil {
		t.Fatal(err)
	}
	laptop := &solDevice{t: t, who: "Laptop", root: root, bin: solBin}
	anchor := &solDevice{t: t, who: "Anchor", root: root, bin: solBin}
	t.Cleanup(func() {
		laptop.stop()
		anchor.stop()
		if t.Failed() {
			t.Logf("kept %s for the Sol logs", root)
			return
		}
		os.RemoveAll(root)
	})
	laptop.run("init", "--name", "Me", "--device", "Laptop", "--files", laptop.drive(), "--ui", freeAddr(t), "--listen", "127.0.0.1:0", "--transport", "clearnet")
	laptop.start()
	anchor.run("init", "--join", "--device", "Anchor", "--files", anchor.drive(), "--ui", freeAddr(t), "--listen", "127.0.0.1:0", "--transport", "clearnet")
	anchor.start()
	anchor.run("pair", laptop.run("invite", "--join"))
	makeAnchor(t, laptop, "Anchor")
	bundle := prepareBundle(t)
	for _, d := range []*solDevice{laptop, anchor} {
		d.run("app", "install", bundle)
		d.openAres()
	}
	var targets struct{ Devices []struct{ ID, Name string } }
	laptop.decode("offload_targets", map[string]any{}, &targets)
	anchorID := targets.Devices[0].ID
	work := filepath.Join(root, "work")
	os.MkdirAll(work, 0700)
	ids := map[string]string{}

	type moment struct {
		name string
		at   func(offloadJob) bool
	}
	moments := []moment{
		{"before any copying", func(offloadJob) bool { return true }},
		{"while the first song copies", func(j offloadJob) bool {
			for _, it := range j.Items {
				if it.State == "copying" {
					return true
				}
			}
			return j.Done >= 1 || j.Finished
		}},
		{"while a song is checked", func(j offloadJob) bool {
			for _, it := range j.Items {
				if it.State == "checking" {
					return true
				}
			}
			return j.Done >= 1 || j.Finished
		}},
		{"after one song left", func(j offloadJob) bool { return j.Done >= 1 || j.Finished }},
		{"after two songs left", func(j offloadJob) bool { return j.Done >= 2 || j.Finished }},
	}
	for round, m := range moments {
		set, rel := map[string][]byte{}, map[string]string{}
		var roundIDs []string
		anchor.stop()
		for i := 1; i <= 4; i++ {
			title := fmt.Sprintf("Cancel %d Song %d", round+1, i)
			set[title] = noise(t, work, fmt.Sprintf("c%d-%d.flac", round, i), title, 600)
			addSong(t, laptop, title, set[title], ids)
			roundIDs = append(roundIDs, ids[title])
		}
		lib := laptop.library()
		for title := range set {
			rel[title] = filepath.Join("Ares", "Music", lib[title].KeptPath)
		}
		var j offloadJob
		laptop.decode("offload", map[string]any{"device": anchorID, "ids": roundIDs}, &j)
		anchor.start()
		j = laptop.follow(j, 2*time.Minute, m.at)
		start := time.Now()
		laptop.do("offload_cancel", map[string]any{"ids": roundIDs})
		took := time.Since(start)
		j = laptop.follow(j, time.Minute, func(j offloadJob) bool { return j.Finished })
		matches := func(when string, j offloadJob) {
			t.Helper()
			stayed := map[string]bool{}
			for _, it := range j.Items {
				if it.State == "kept" {
					stayed[it.Title] = true
				}
			}
			here := 0
			for title, audio := range set {
				b, err := os.ReadFile(filepath.Join(laptop.drive(), rel[title]))
				switch {
				case err == nil:
					here++
					if sum(b) != sum(audio) {
						t.Errorf("%s: %s damaged on the Laptop", when, title)
					}
					if !stayed[title] {
						t.Errorf("%s: %s is on the Laptop but the job doesn't say it stayed", when, title)
					}
				default:
					if stayed[title] {
						t.Errorf("%s: the job says %s stayed, but it left the Laptop", when, title)
					}
					if ab, aerr := os.ReadFile(filepath.Join(anchor.drive(), rel[title])); aerr != nil || sum(ab) != sum(audio) {
						t.Errorf("%s: %s is on neither device", when, title)
					}
				}
			}
			if j.State != "cancelled" || j.Done+j.Kept != 4 || here != j.Kept || 4-here != j.Done {
				t.Errorf("%s: job says done %d kept %d (%s), folder has %d of 4", when, j.Done, j.Kept, j.State, here)
			}
		}
		matches("cancel "+m.name, j)
		t.Logf("cancel %s (answered in %s): %d left, %d stayed; the report matches both folders", m.name, took.Round(10*time.Millisecond), j.Done, j.Kept)
		if round == 1 || round == 3 {
			// A restart after the cancel changes nothing.
			id := j.ID
			laptop.stop()
			laptop.start()
			laptop.openAres()
			time.Sleep(3 * time.Second)
			var again offloadJob
			laptop.decode("offload_job", map[string]any{"id": id}, &again)
			matches("Sol restarted after the cancel "+m.name, again)
			t.Logf("Sol restarted after that cancel: still %d left, %d stayed, folder unchanged", again.Done, again.Kept)
		}
	}
}

// TestUpgradeFromOldAres puts three of one person's Sol devices on an older Ares (set
// ARES_TEST_OLD_ARES to a bundle folder of v0.1.39), each with its own songs, likes,
// playlists and history, one with its library outside Sol Drive and two holding the same
// file, then updates all three to this Ares and expects one library everywhere: every song
// once, every like, playlist and play, with no step in Settings.
func TestUpgradeFromOldAres(t *testing.T) {
	solBin, oldBundle := os.Getenv("ARES_TEST_SOL"), os.Getenv("ARES_TEST_OLD_ARES")
	if solBin == "" || oldBundle == "" {
		t.Skip("set ARES_TEST_SOL and ARES_TEST_OLD_ARES")
	}
	root, err := os.MkdirTemp("", "ares-upgrade-")
	if err != nil {
		t.Fatal(err)
	}
	var devs []*solDevice
	t.Cleanup(func() {
		for _, d := range devs {
			d.stop()
		}
		if t.Failed() {
			t.Logf("kept %s for the Sol logs", root)
			return
		}
		os.RemoveAll(root)
	})
	mk := func(who string) *solDevice {
		d := &solDevice{t: t, who: who, root: root, bin: solBin}
		devs = append(devs, d)
		return d
	}
	laptop, anchor, desk := mk("Laptop"), mk("Anchor"), mk("Desk")
	laptop.run("init", "--name", "Me", "--device", "Laptop", "--files", laptop.drive(), "--ui", freeAddr(t), "--listen", "127.0.0.1:0", "--transport", "clearnet")
	laptop.start()
	for _, d := range []*solDevice{anchor, desk} {
		d.run("init", "--join", "--device", d.who, "--files", d.drive(), "--ui", freeAddr(t), "--listen", "127.0.0.1:0", "--transport", "clearnet")
		d.start()
		d.run("pair", laptop.run("invite", "--join"))
	}
	makeAnchor(t, laptop, "Anchor")
	// The Desk's Ares keeps its library in its own folder, as installs from before Sol Drive did.
	if err := os.MkdirAll(filepath.Join(desk.dir(), "appdata", "ares", "library"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, d := range devs {
		d.run("app", "install", oldBundle)
		d.openAres()
	}
	work := filepath.Join(root, "work")
	os.MkdirAll(work, 0700)
	common := tone(t, work, "common.flac", "Common Ground", 520, 6)
	songs := map[string][]byte{"Common Ground": common}
	plan := map[*solDevice][]string{laptop: {"Laptop Song", "Common Ground"}, anchor: {"Anchor Song", "Common Ground"}, desk: {"Desk Song"}}
	hz := 600
	for d, titles := range plan {
		ids := map[string]string{}
		for _, title := range titles {
			audio := songs[title]
			if audio == nil {
				hz += 40
				audio = tone(t, work, strings.ReplaceAll(title, " ", "-")+".flac", title, hz, 6)
				songs[title] = audio
			}
			addSong(t, d, title, audio, ids)
		}
		own := titles[0]
		me := d.library()[own].Artist
		d.do("like", map[string]any{"artist": me, "track": ids[own], "liked": true})
		d.do("history_add", map[string]any{"artist": me, "track": ids[own], "draft": sum(songs[own])})
		if d != anchor {
			d.do("playlist_save", map[string]any{"name": d.who + " mix", "tracks": []any{map[string]any{"artist": me, "track": ids[own]}}})
		}
	}
	t.Log("three devices on the old Ares, each with its own songs, like, play and (two of them) a playlist; the Desk's library outside Sol Drive")

	// Update all three, the way Sol installs a new version of the app.
	newBundle := filepath.Join(root, "new-bundle")
	os.MkdirAll(newBundle, 0o700)
	src := prepareBundle(t)
	for _, f := range []string{"ares", "icon.svg"} {
		b, _ := os.ReadFile(filepath.Join(src, f))
		os.WriteFile(filepath.Join(newBundle, f), b, 0o700)
	}
	var manifest map[string]any
	raw, _ := os.ReadFile(filepath.Join(src, "app.json"))
	_ = json.Unmarshal(raw, &manifest)
	manifest["version"] = "0.1.41"
	raw, _ = json.Marshal(manifest)
	os.WriteFile(filepath.Join(newBundle, "app.json"), raw, 0o600)
	for _, d := range devs {
		d.run("app", "install", newBundle)
		waitLong(t, d.who+" on the new Ares", 60*time.Second, func() bool { return d.cmd("do", "ares.sync_status", "--json").Run() == nil })
		d.openAres()
	}
	type history struct{ Tracks []struct{ Title string } }
	type playlist struct{ Name string }
	// 0.1.41: one folder, Sol Drive/Ares/Music, on every device (APV, Dec 23: old libraries
	// outside it don't matter, nothing is merged or rescued). The Desk's old folder is left
	// alone, so its own song is not in the shared library; everything in Sol Drive is.
	want := []string{"Laptop Song", "Anchor Song", "Common Ground"}
	check := func(d *solDevice, extra func(lib map[string]libItem, heard map[string]bool) bool) string {
		var last string
		waitLong(t, "one library on "+d.who, 4*time.Minute, func() bool {
			d.synced()
			var items []libItem
			d.decode("library", map[string]any{}, &items)
			count := map[string]int{}
			for _, it := range items {
				if it.Title != "Desk Song" { // the Desk still lists its own old song; nobody else does
					count[it.Title]++
				}
			}
			lib := d.library()
			var h history
			d.decode("history", map[string]any{"limit": 20}, &h)
			heard := map[string]bool{}
			for _, x := range h.Tracks {
				heard[x.Title] = true
			}
			var pls []playlist
			d.decode("playlists", map[string]any{}, &pls)
			names := map[string]bool{}
			for _, p := range pls {
				names[p.Name] = true
			}
			now := fmt.Sprintf("songs %v, history %v, playlists %v, liked CG %v", count, heard, names, lib["Common Ground"].Liked)
			if now != last {
				t.Logf("%s now: %s", d.who, now)
			}
			last = now
			if len(count) != len(want) {
				return false
			}
			for _, w := range want {
				if count[w] != 1 {
					return false
				}
			}
			return lib["Laptop Song"].Liked && lib["Anchor Song"].Liked &&
				heard["Laptop Song"] && heard["Anchor Song"] && names["Laptop mix"] && names["Desk mix"] && len(pls) == 2 &&
				(extra == nil || extra(lib, heard))
		})
		return last
	}
	for _, d := range devs {
		if d.library()["Laptop Song"].KeptPath != "" {
			t.Logf("%s keeps songs in Sol Drive/Ares/Music", d.who)
		}
		t.Logf("%s after the update: %s", d.who, check(d, nil))
	}
	// A like and a play on the Desk (the device that had its own folder) show on the others.
	cg := desk.library()["Common Ground"]
	desk.do("like", map[string]any{"artist": cg.Artist, "track": cg.Track, "liked": true})
	desk.do("history_add", map[string]any{"artist": cg.Artist, "track": cg.Track, "draft": sum(songs["Common Ground"])})
	for _, d := range []*solDevice{laptop, anchor} {
		t.Logf("%s after the Desk's like and play: %s", d.who, check(d, func(lib map[string]libItem, heard map[string]bool) bool {
			return lib["Common Ground"].Liked && heard["Common Ground"]
		}))
	}
	// The Desk's old folder still has its song: Ares deleted nothing.
	if _, err := os.Stat(filepath.Join(desk.dir(), "appdata", "ares", "library")); err != nil {
		t.Fatalf("the Desk's old folder is gone: %v", err)
	}
	t.Log("after updating, all three use Sol Drive/Ares/Music: the same 3 songs once each, likes, plays and 2 playlists; a like and play on the Desk show on the others; the Desk's old folder was left alone")
}
