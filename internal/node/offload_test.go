package node

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/apv022/ares/internal/browsertest"
	"github.com/apv022/sol/sdk/go/sol"
)

// filesFake stands in for Sol's Files app: it records what Ares asks to offload and answers
// with a job where one song was kept with a reason.
type filesFake struct {
	sol.API
	old   bool
	calls []sol.ActionCall
	// paused has the first status answer be a job waiting for its device, for a moment.
	paused bool
}

func (f *filesFake) CallAction(ctx context.Context, req sol.ActionCall) (sol.ActionResult, error) {
	f.calls = append(f.calls, req)
	if f.old {
		return sol.ActionResult{}, sol.ErrNotFound
	}
	var out any
	switch req.Action {
	case "files.offload_devices":
		out = map[string]any{"devices": []sol.OffloadDevice{{ID: "anchor1", Name: "Home server", Anchor: true, Online: true, OK: true, Free: 5e11},
			{ID: "pixel", Name: "Pixel", Online: true, Reason: "refused", Message: "Phones don't keep songs for other devices."}}}
	case "files.offload", "files.bring_back":
		var in struct{ Paths []string }
		_ = json.Unmarshal(req.Args, &in)
		out = sol.OffloadJob{ID: "job1", Kind: strings.TrimPrefix(req.Action, "files."), DeviceName: "Home server", State: sol.JobRunning, Rev: 1,
			Files: len(in.Paths), Items: []sol.FileOffload{{Path: in.Paths[0], State: sol.OffloadCopying, Size: 100, Have: 50}}}
	case "files.offload_status":
		var in struct{ After uint64 }
		_ = json.Unmarshal(req.Args, &in)
		if f.paused && in.After < 2 {
			out = sol.OffloadJob{ID: "job1", Kind: "offload", DeviceName: "Home server", State: sol.JobPaused, Rev: 2, Files: 2,
				Message: "Home server is not connected; this goes on when it is"}
			break
		}
		if f.paused {
			time.Sleep(1500 * time.Millisecond)
		}
		out = sol.OffloadJob{ID: "job1", Kind: "offload", DeviceName: "Home server", State: sol.JobDone, Rev: 2, Files: 2, Done: 1, Kept: 1, Freed: 4096,
			Items: []sol.FileOffload{{Path: "Ares/Music/Ares fixture/Edited.flac", State: sol.OffloadKept, Reason: sol.OffloadChanged, Message: "It changed since you asked."}}}
	case "files.offload_cancel":
		out = map[string]any{}
	}
	raw, _ := json.Marshal(out)
	return sol.ActionResult{Output: raw}, nil
}

// Offloading sends the songs' paths in Sol Drive to the chosen device and shows per song
// why one stayed; an older Sol hides the feature with a plain reason; a library outside Sol
// Drive is told how to share it first.
func TestOffloadSongs(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	t.Setenv("SOL_FILES", root)
	n := openTestNode(t)
	fake := &filesFake{}
	n.sol = fake
	lib := filepath.Join(root, "Ares", "Music")
	if err := os.MkdirAll(lib, 0o700); err != nil {
		t.Fatal(err)
	}
	// Outside Sol Drive first.
	private := filepath.Join(t.TempDir(), "Music")
	if _, err := n.SetLocalPaths(&private, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := n.Offload(ctx, "", nil); err == nil || !strings.Contains(err.Error(), "Share this library through Sol Drive") {
		t.Fatal(err)
	}
	if _, err := n.SetLocalPaths(&lib, nil); err != nil {
		t.Fatal(err)
	}
	f, _ := os.Open("../../fixtures/audio/low-tide.flac")
	r, err := n.ImportUpload(ctx, f, "Low Tide.flac")
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	song := r.Imported[0]
	targets, err := n.OffloadTargets(ctx)
	if err != nil || targets["available"] != true || len(targets["devices"].([]sol.OffloadDevice)) != 2 {
		t.Fatal(targets, err)
	}
	job, err := n.Offload(ctx, "anchor1", []string{song.ID})
	if err != nil {
		t.Fatal(err)
	}
	var args struct {
		Device string
		Paths  []string
	}
	last := fake.calls[len(fake.calls)-1]
	_ = json.Unmarshal(last.Args, &args)
	if last.Action != "files.offload" || args.Device != "anchor1" || len(args.Paths) != 1 || args.Paths[0] != "Ares/Music/"+filepath.ToSlash(song.Path) {
		t.Fatalf("asked Sol for %s %+v", last.Action, args)
	}
	if job["device"] != "Home server" || job["finished"] != false {
		t.Fatal(job)
	}
	done, err := n.OffloadJob(ctx, "job1", 1)
	if err != nil {
		t.Fatal(err)
	}
	items := done["items"]
	b, _ := json.Marshal(items)
	if done["finished"] != true || done["kept"] != 1 || !strings.Contains(string(b), "It changed since you asked") || !strings.Contains(string(b), `"title":"Edited"`) {
		t.Fatalf("job view: %+v", done)
	}
	// Bringing a song back asks Sol for the same path.
	if _, err := n.BringBack(ctx, []string{song.ID}); err != nil || fake.calls[len(fake.calls)-1].Action != "files.bring_back" {
		t.Fatal(err)
	}
	// An offloaded song (its file gone from this device) stays in the library, online only.
	if err := os.Rename(filepath.Join(lib, song.Path), filepath.Join(t.TempDir(), "away")); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, v := range n.Library() {
		if v.Track != nil && v.Track.Media.Hash == song.Hash {
			found = v.Elsewhere && v.Available
		}
	}
	if !found {
		t.Fatal("the offloaded song isn't listed as online only")
	}
	// A Sol without offload: the feature is hidden, with a reason.
	fake.old = true
	targets, err = n.OffloadTargets(ctx)
	if err != nil || targets["available"] != false || !strings.Contains(targets["reason"].(string), "newer Sol") {
		t.Fatal(targets, err)
	}
	if _, err := n.Offload(ctx, "", nil); err == nil || !strings.Contains(err.Error(), "newer Sol") {
		t.Fatal(err)
	}
}

func (f *filesFake) WhoAmI(ctx context.Context) (sol.WhoAmI, error) {
	var w sol.WhoAmI
	w.Device.Name = "Laptop"
	return w, nil
}

func (f *filesFake) Devices(ctx context.Context) ([]sol.Device, error) {
	return []sol.Device{{ID: "anchor1", Name: "Home server", Anchor: true, Online: true}}, nil
}

// In the app: Settings offers "Free up space", the sheet lists the devices (a phone that
// keeps nothing for others can't be picked, and says why), and the finished job says what
// was freed and which song stayed, and why.
func TestOffloadInBrowser(t *testing.T) {
	exe := browsertest.Executable()
	if exe == "" || testing.Short() {
		t.Skip("set ARES_CHROMIUM")
	}
	root := t.TempDir()
	t.Setenv("SOL_FILES", root)
	n := openTestNode(t)
	n.sol = &filesFake{paused: true}
	n.place = "Laptop"
	lib := filepath.Join(root, "Ares", "Music")
	_ = os.MkdirAll(lib, 0o700)
	if _, err := n.SetLocalPaths(&lib, nil); err != nil {
		t.Fatal(err)
	}
	f, _ := os.Open("../../fixtures/audio/low-tide.flac")
	if _, err := n.ImportUpload(context.Background(), f, "Low Tide.flac"); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if _, err := n.SyncLibrary(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	srv := httptest.NewServer(n.PrivateHandler(PrivateOptions{Token: "test"}))
	defer srv.Close()
	b, err := browsertest.Launch(ctx, exe)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	p, err := b.NewPage(ctx, 390, 844, true)
	if err != nil {
		t.Fatal(err)
	}
	if err = p.Go(ctx, srv.URL+"/login?token=test"); err != nil {
		t.Fatal(err)
	}
	check := func(q string) {
		t.Helper()
		if err := p.WaitFor(ctx, q, 10*time.Second); err != nil {
			var dump string
			_ = p.Eval(ctx, `(document.querySelector('#offload[open]')||document.querySelector('#s-home')).innerText`, &dump)
			t.Fatal(err, dump, p.Errors)
		}
	}
	run := func(q string) {
		t.Helper()
		if err := p.Eval(ctx, q, nil); err != nil {
			t.Fatal(err)
		}
	}
	check(`!document.querySelector('#s-offload').hidden`)
	run(`document.getElementById('settings').showModal(); document.getElementById('s-offload').click()`)
	check(`document.querySelectorAll('#off-devices .choice').length===2`)
	check(`document.querySelector('#off-devices .choice').getAttribute('aria-pressed')==='true' && document.querySelectorAll('#off-devices .choice')[1].disabled && /Phones don/.test(document.querySelectorAll('#off-devices .choice')[1].textContent)`)
	if dir := os.Getenv("ARES_SHOTS"); dir != "" {
		_ = p.Screenshot(ctx, filepath.Join(dir, "offload-pick.png"))
	}
	run(`document.getElementById('off-start').click()`)
	// A job waiting for its device reads as waiting, with Sol's reason, and no song as failed.
	check(`/^Waiting for Home server/.test(document.getElementById('off-state').textContent) && /goes on when it is/.test(document.getElementById('off-msg').textContent) && document.getElementById('off-kept-head').hidden`)
	check(`/Offloaded 1 of 2 songs, 0 MB freed|Offloaded 1 of 2 songs/.test(document.getElementById('off-state').textContent) && /It changed since you asked/.test(document.getElementById('off-kept').textContent) && document.getElementById('off-cancel').hidden`)
	if dir := os.Getenv("ARES_SHOTS"); dir != "" {
		_ = p.Screenshot(ctx, filepath.Join(dir, "offload-done.png"))
	}
}
