package node

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/apv022/ares/internal/listener"
	"github.com/apv022/sol/sdk/go/sol"
	"github.com/apv022/sol/sdk/go/sol/memsol"
)

func anchorPair(t *testing.T) (dev, anchor *Node, person *memsol.Person, anchorDev *memsol.Device) {
	t.Helper()
	// Each device keeps its own library folder here; under a real Sol each has its own
	// Sol Drive (one process can't give two nodes two SOL_FILES).
	t.Setenv("SOL_FILES", "")
	person = memsol.New().AddPerson("Test")
	person.Install(Manifest("0.1.0"), http.NotFoundHandler())
	anchorDev = person.AddDevice("anchor", true)
	open := func(d *memsol.Device) *Node {
		n, err := Open(Options{Dir: t.TempDir(), Sol: d.Client("ares"), Logf: t.Logf})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(n.Stop)
		lib := t.TempDir()
		if _, err := n.SetLocalPaths(&lib, nil); err != nil {
			t.Fatal(err)
		}
		return n
	}
	dev, anchor = open(person.Devices[0]), open(anchorDev)
	person.OnDial("ares", func(conn net.Conn, c sol.Caller, path string) {
		if !c.Self || path != listener.Path {
			conn.Close()
			return
		}
		anchor.serveListenerStream(conn)
	})
	return dev, anchor, person, anchorDev
}

func importFixture(t *testing.T, n *Node, name string, data []byte) LocalTrack {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := n.ImportFolder(context.Background(), dir, "test")
	if err != nil || len(r.Imported) != 1 {
		t.Fatal(r, err)
	}
	return r.Imported[0]
}

// The Anchor's Ares says which songs it holds, checked against its own files by hash.
func TestAnchorConfirmsSongsByHash(t *testing.T) {
	dev, anchor, _, _ := anchorPair(t)
	ctx := context.Background()
	tide, _ := os.ReadFile("../../fixtures/audio/low-tide.flac")
	beep, _ := os.ReadFile("../../fixtures/audio/beep.wav")
	importFixture(t, dev, "tide.flac", tide)
	importFixture(t, dev, "beep.wav", beep)
	onAnchor := importFixture(t, anchor, "tide.flac", tide)
	got, err := dev.AnchorCheck(ctx)
	if err != nil || got["songs"] != 2 || got["on_anchor"] != 1 || got["anchor"] != "anchor" {
		t.Fatal(got, err)
	}
	// A copy that changed on the Anchor doesn't count.
	if err := os.WriteFile(filepath.Join(anchor.LibraryDir(), onAnchor.Path), bytes.Repeat([]byte{0}, len(tide)), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := dev.AnchorCheck(ctx); err != nil || got["on_anchor"] != 0 {
		t.Fatal(got, err)
	}
	// The Anchor itself is told it keeps everything.
	if _, err := anchor.AnchorCheck(ctx); err == nil || !strings.Contains(err.Error(), "is your Anchor") {
		t.Fatal(err)
	}
}

func TestAnchorCheckSaysWhyNot(t *testing.T) {
	dev, _, person, _ := anchorPair(t)
	ctx := context.Background()
	beep, _ := os.ReadFile("../../fixtures/audio/beep.wav")
	importFixture(t, dev, "beep.wav", beep)
	// An older Ares on the Anchor refuses an action it doesn't know.
	person.OnDial("ares", func(conn net.Conn, c sol.Caller, path string) {
		srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "Listener only", 403) })}
		_ = srv.Serve(&singleStream{Conn: conn})
	})
	if _, err := dev.AnchorCheck(ctx); err == nil || !strings.Contains(err.Error(), "older Ares") {
		t.Fatal(err)
	}
	// An Anchor that doesn't answer.
	person.OnDial("ares", func(conn net.Conn, c sol.Caller, path string) { conn.Close() })
	if _, err := dev.AnchorCheck(ctx); err == nil || !strings.Contains(err.Error(), "offline") {
		t.Fatal(err)
	}
	// No Anchor at all.
	lone := memsol.New().AddPerson("Lone")
	lone.Install(Manifest("0.1.0"), http.NotFoundHandler())
	n, err := Open(Options{Dir: t.TempDir(), Sol: lone.Devices[0].Client("ares")})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Stop()
	if _, err := n.AnchorCheck(ctx); err == nil || !strings.Contains(err.Error(), "no Anchor") {
		t.Fatal(err)
	}
}

// offlineSol is Sol on a device whose other devices are all offline.
type offlineSol struct{ sol.API }

func (offlineSol) GetBlob(context.Context, string, sol.BlobOptions) (io.ReadCloser, error) {
	return nil, sol.Errorf("unavailable", "the holder is offline")
}

// A library song whose file isn't on this device plays from the Anchor through Sol, with
// ranges, and says plainly why when no device can send it.
func TestSongPlaysFromTheAnchor(t *testing.T) {
	dev, _, _, anchorDev := anchorPair(t)
	tide, _ := os.ReadFile("../../fixtures/audio/low-tide.flac")
	lt := importFixture(t, dev, "tide.flac", tide)
	if _, err := anchorDev.Client("ares").PutBlob(context.Background(), bytes.NewReader(tide), "tide.flac"); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dev.LibraryDir(), lt.Path)); err != nil {
		t.Fatal(err)
	}
	var row *LibraryView
	for _, it := range dev.Library() {
		if it.Track != nil && it.Track.Media.Hash == lt.Hash {
			row = &it
		}
	}
	if row == nil || !row.Available || !row.Elsewhere {
		t.Fatalf("library row: %+v", row)
	}
	srv := httptest.NewServer(dev.PrivateHandler(PrivateOptions{Token: "test"}))
	defer srv.Close()
	cookies, _ := cookiejar.New(nil)
	jar := &http.Client{Jar: cookies}
	if res, err := jar.Get(srv.URL + "/login?token=test"); err != nil {
		t.Fatal(err)
	} else {
		res.Body.Close()
	}
	get := func(rng string) (*http.Response, []byte) {
		req, _ := http.NewRequest("GET", srv.URL+"/api/draft/"+strings.TrimPrefix(lt.Hash, "sha256:"), nil)
		req.Header.Set("X-Ares", "1")
		if rng != "" {
			req.Header.Set("Range", rng)
		}
		res, err := jar.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res, b
	}
	res, body := get("")
	if res.StatusCode != 200 || !bytes.Equal(body, tide) {
		t.Fatalf("whole: %d, %d bytes: %s", res.StatusCode, len(body), body[:min(len(body), 200)])
	}
	res, body = get("bytes=100-199")
	if res.StatusCode != 206 || !bytes.Equal(body, tide[100:200]) {
		t.Fatalf("range: %d, %d bytes", res.StatusCode, len(body))
	}
	real := dev.sol
	dev.sol = offlineSol{real}
	res, body = get("")
	if res.StatusCode == 200 || !strings.Contains(string(body), "none of them is online") {
		t.Fatalf("offline: %d %s", res.StatusCode, body)
	}
	dev.sol = real
}

// Under Sol, an Ares names itself by its Sol device.
func TestAboutUsesSolDeviceName(t *testing.T) {
	_, anchor, _, _ := anchorPair(t)
	if w := anchor.About(context.Background())["where"]; w != "anchor" {
		t.Fatalf("where = %q, want the Sol device name", w)
	}
}
