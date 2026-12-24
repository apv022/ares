package node

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/apv022/ares/internal/listener"
	"github.com/apv022/ares/internal/media"
	"github.com/apv022/sol/sdk/go/sol"
	"github.com/apv022/sol/sdk/go/sol/memsol"
)

// Simulated paired devices use the production proxy, cookie entry and host
// request handler. The SDK's in-memory transport replaces only Sol dialing.
func TestTwoListenersOneLibrary(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	person := memsol.New().AddPerson("Test")
	host := person.Devices[0]
	person.Install(Manifest("0.1.0"), http.NotFoundHandler())
	drive := t.TempDir()
	t.Setenv("SOL_FILES", drive)
	n, err := Open(Options{Dir: t.TempDir(), Sol: host.Client("ares")})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Stop()
	enableOperatorImports(t, n)
	person.OnDial("ares", func(conn net.Conn, c sol.Caller, path string) {
		if !c.Self || path != listener.Path {
			conn.Close()
			return
		}
		n.serveListenerStream(conn)
	})
	data, err := os.ReadFile("../../fixtures/audio/low-tide.flac")
	if err != nil {
		t.Fatal(err)
	}
	data, err = media.WithFLACComments(data, "LYRICS=[00:00.50]A quiet tide\n[00:03.00]Returns")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "tone.flac")
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	origin := mediaOrigin(t, path)
	defer origin.Close()
	key, tracks := fixtureCatalog(t, n, origin.URL, map[string]string{"Test track": path})
	id := tracks["Test track"].ID
	play := "/api/play/" + key.ID() + "/" + id
	connect := func(name string) func(string, string, string, int) []byte {
		device := person.AddDevice(name, false)
		login, stop, err := listener.Connect(ctx, device.Client("ares"), host.ID)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(stop)
		jar, _ := cookiejar.New(nil)
		client := http.Client{Jar: jar, Timeout: 5 * time.Second}
		resp, err := client.Get(login)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatal(resp.Status)
		}
		base := strings.Split(login, "/login")[0]
		return func(path, body, seek string, status int) []byte {
			method := "GET"
			if body != "" {
				method = "POST"
			}
			req, _ := http.NewRequest(method, base+path, strings.NewReader(body))
			req.Header.Set("X-Ares", "1")
			if seek != "" {
				req.Header.Set("Range", seek)
			}
			res, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			b, err := io.ReadAll(res.Body)
			if err != nil || res.StatusCode != status {
				t.Fatalf("%s: %v %v %.180s", path, err, res.Status, b)
			}
			return b
		}
	}
	phone, laptop := connect("phone"), connect("laptop")
	for _, p := range []string{"download", "set", "library_folder", "track_edit", "publish", "torrent_control", "source_search"} {
		phone("/api/action/ares."+p, `{"mode":"creator"}`, "", 403)
	}
	phone("/api/upload", "music", "", 403)
	phone("/api/draft/foo", "", "", 403)
	state := phone("/api/state", "", "", 200)
	if bytes.Contains(state, []byte("creator")) || bytes.Contains(state, []byte(n.dir)) {
		t.Fatal(string(state))
	}
	if !bytes.Equal(phone(play, "", "", 200), data) {
		t.Fatal("wrong audio")
	}
	waitFor(t, "verified audio", func() bool { return n.keptPath(tracks["Test track"].Media.Hash) != "" })
	origin.Close()
	if !bytes.Equal(laptop(play, "", "bytes=100-199", 206), data[100:200]) || !bytes.Equal(phone(play, "", "", 200), data) {
		t.Fatal("seek or replay failed")
	}
	var list []LibraryView
	raw := laptop("/api/action/ares.library", "{}", "", 200)
	if json.Unmarshal(raw, &list) != nil || len(list) != 1 || list[0].Quality.Codec != "FLAC" || list[0].KeptPath != "" {
		t.Fatal(string(raw))
	}
	ref := fmt.Sprintf(`{"artist":%q,"track":%q}`, key.ID(), id)
	if !bytes.Contains(phone("/api/action/ares.lyrics", ref, "", 200), []byte("synced")) {
		t.Fatal("missing lyrics")
	}
	phone("/api/action/ares.set", `{"keep_played":false}`, "", 200)
	if n.Config().KeepPlayed {
		t.Fatal("opt out ignored")
	}
	phone("/api/action/ares.private_session", `{"on":true}`, "", 200)
	if !bytes.Contains(laptop("/api/action/ares.listening", "{}", "", 200), []byte(`"private_until"`)) {
		t.Fatal("private session not shared")
	}
	files, _ := filepath.Glob(filepath.Join(drive, "Ares", "Music", "Tide Band", "Singles", "*"))
	if len(files) != 1 {
		t.Fatal(files)
	}
	t.Log("phone + laptop, offline repeat, range 100-199, synced lyrics, private mode, one verified FLAC")
}

func TestRejectVideoAndEscapes(t *testing.T) {
	n := openTestNode(t)
	enableOperatorImports(t, n)
	b, err := os.ReadFile("../../fixtures/video-rejected.mp4")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = n.UploadAudio(context.Background(), bytes.NewReader(b), "fake.m4a"); err == nil {
		t.Fatal("video reached Studio")
	}
	if _, err = n.ImportUpload(context.Background(), bytes.NewReader(b), "fake.m4a"); err == nil {
		t.Fatal("video reached Library")
	}
	if len(n.Library()) != 0 || len(n.CreatorState().Tracks) != 0 {
		t.Fatal("video survived")
	}
	root, out := t.TempDir(), t.TempDir()
	if os.Symlink(out, filepath.Join(root, "link")) != nil {
		t.Skip("no symlink support")
	}
	drive := t.TempDir()
	t.Setenv("SOL_FILES", drive)
	if err := os.Symlink(out, filepath.Join(drive, "Ares")); err != nil {
		t.Fatal(err)
	}
	if _, err := placeFile(filepath.Join(drive, "Ares", "Music"), "file", "../../fixtures/audio/beep.wav", false); err == nil {
		t.Fatal("escaped SolDrive")
	}
	for _, rel := range []string{"../file", "link/file"} {
		if _, err := placeFile(root, rel, "../../fixtures/audio/beep.wav", false); err == nil {
			t.Fatal("escaped root")
		}
	}
	for _, dir := range []string{out, root} {
		if entries, _ := os.ReadDir(dir); len(entries) > 0 && entries[0].Name() != "link" {
			t.Fatal(entries)
		}
	}
	req := httptest.NewRequest("GET", listener.Path, nil)
	req.Header.Set("Upgrade", "sol-stream")
	w := httptest.NewRecorder()
	n.PrivateHandler(PrivateOptions{Sol: true}).ServeHTTP(w, req)
	if w.Code != 403 {
		t.Fatal(w.Code)
	}
}

// A search index cannot make an unlisted catalog public. A direct follower
// keeps signed metadata when disconnected, including with Discover disabled.
func TestSearchTrustAndIdentity(t *testing.T) {
	n := openTestNode(t)
	k, tracks := fixtureCatalog(t, n, "https://example.org", map[string]string{"Blue": "../../fixtures/audio/low-tide.flac"})
	if hits := n.localMatches("Blue", map[string]map[string]bool{k.ID(): {"untrusted": true}}); len(hits) != 0 {
		t.Fatal("index exposed unlisted track")
	}
	n.mu.Lock()
	n.follows[k.ID()] = &Follow{Artist: k.ID()}
	n.cfg.Discovery = false
	n.mu.Unlock()
	res, err := n.Search(context.Background(), "Blue")
	if err != nil || len(res.Hits) != 1 || res.Hits[0].Track.ID != tracks["Blue"].ID {
		t.Fatalf("offline follow missing: %v %v", res, err)
	}
	hit := res.Hits[0]
	other := hit
	other.Artist = "different publisher"
	res.Hits = append(res.Hits, hit, other)
	n.mergeLibrary(res)
	if len(res.Hits) != 2 {
		t.Fatal("mirror or identity collision")
	}
}

// Android refuses hard links to apps. Saving falls back to claiming the name and renaming
// over the claim, still never replacing a file that is already there.
func TestPlaceFileWithoutHardLinks(t *testing.T) {
	old := linkFile
	linkFile = func(*os.Root, string, string) error { return &os.LinkError{Op: "link", Err: syscall.EACCES} }
	noHardLinks.Store(false)
	defer func() { linkFile = old; noHardLinks.Store(false) }()
	root := t.TempDir()
	src := filepath.Join(t.TempDir(), "a.wav")
	b, _ := os.ReadFile("../../fixtures/audio/beep.wav")
	if err := os.WriteFile(src, b, 0o600); err != nil {
		t.Fatal(err)
	}
	first, err := placeFile(root, "Artist/Album/song.wav", src, false)
	if err != nil || first != "Artist/Album/song.wav" {
		t.Fatal(first, err)
	}
	if err := os.WriteFile(filepath.Join(root, "Artist/Album/song (2).wav"), []byte("someone else's"), 0o600); err != nil {
		t.Fatal(err)
	}
	third, err := placeFile(root, "Artist/Album/song.wav", src, true)
	if err != nil || third != "Artist/Album/song (3).wav" {
		t.Fatal(third, err)
	}
	for name, want := range map[string]string{"song.wav": string(b), "song (2).wav": "someone else's", "song (3).wav": string(b)} {
		if got, _ := os.ReadFile(filepath.Join(root, "Artist/Album", name)); string(got) != want {
			t.Fatalf("%s changed", name)
		}
	}
	if left, _ := filepath.Glob(filepath.Join(root, "Artist/Album", ".ares-*")); len(left) != 0 {
		t.Fatal(left)
	}
	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Fatal("moved source still there")
	}
}

// A YouTube-style download (fragmented DASH m4a, with its info file) imports on a device
// that refuses hard links, and saving the same audio again plays the saved song.
func TestYouTubeStyleImportWithoutHardLinks(t *testing.T) {
	old := linkFile
	linkFile = func(*os.Root, string, string) error { return &os.LinkError{Op: "link", Err: syscall.EACCES} }
	noHardLinks.Store(false)
	defer func() { linkFile = old; noHardLinks.Store(false) }()
	t.Setenv("SOL_FILES", t.TempDir())
	n := openTestNode(t)
	song, err := os.ReadFile("../../fixtures/audio/youtube-style.m4a")
	if err != nil {
		t.Fatal(err)
	}
	put := func() string {
		dir := t.TempDir()
		sub := filepath.Join(dir, "NA - NA")
		_ = os.MkdirAll(sub, 0o700)
		_ = os.WriteFile(filepath.Join(sub, "NA fixtureAAAA.m4a"), song, 0o600)
		_ = os.WriteFile(filepath.Join(sub, "NA fixtureAAAA.info.json"), []byte(`{"id":"fixtureAAAA","title":"fixtureAAAA","ext":"m4a"}`), 0o600)
		fillLabels(dir, "Fixture Song", "Fixture Artist")
		return dir
	}
	first, err := n.importDownloaded(context.Background(), put(), "youtube:fixtureAAAA", "")
	if err != nil {
		t.Fatal(err)
	}
	l := n.Locals()
	if len(l) != 1 || l[0].Title != "Fixture Song" || l[0].Artist != "Fixture Artist" || l[0].Type != "audio/mp4" || l[0].Size != int64(len(song)) {
		t.Fatalf("%+v", l)
	}
	again, err := n.importDownloaded(context.Background(), put(), "youtube:fixtureBBBB", "")
	if err != nil || again != first {
		t.Fatal(again, first, err)
	}
}

// Sol 0.3.31 and later let an app dial only the same app on my other devices. Ares before
// 0.1.47 connected the phone as "ares-mobile": Sol refuses it, and the phone asks again.
func TestOldPhoneIDIsRefusedAndNamed(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	person := memsol.New().AddPerson("Test")
	host := person.Devices[0]
	person.Install(Manifest("0.1.0"), http.NotFoundHandler())
	person.Install(&sol.Manifest{ID: "ares-mobile", Scopes: []string{"people", "dial"}}, http.NotFoundHandler())
	phone := person.AddDevice("Phone", false)
	_, _, err := listener.Connect(ctx, phone.Client("ares-mobile"), host.ID)
	if state, _ := listener.AnchorProblem(err); err == nil || state != "reconnect" {
		t.Fatalf("old id: %v (%s)", err, state)
	}
}
