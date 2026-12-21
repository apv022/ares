package node

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/apv022/ares/internal/record"
)

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func fixtureCatalog(t *testing.T, n *Node, endpoint string, files map[string]string) (*record.Key, map[string]record.Track) {
	t.Helper()
	k, err := record.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]record.Track{}
	var tracks []record.Track
	for title, path := range files {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		typ := "audio/flac"
		if strings.HasSuffix(path, ".ogg") {
			typ = "audio/ogg"
		}
		tr := record.Track{ID: record.NewTrackID(), Title: title, Media: record.Media{Hash: record.HashBytes(sum(b)), Type: typ, Size: int64(len(b))}}
		tracks = append(tracks, tr)
		out[title] = tr
	}
	c := &record.Catalog{Type: record.TypeCatalog, V: 1, Artist: k.ID(), Catalog: record.NewCatalogID(), Seq: 2,
		Time: time.Now().Unix(), Name: "Tide Band", Endpoints: []string{endpoint}, Tracks: tracks}
	env, err := record.Sign(k, c)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := n.ingest(env.Marshal(), "fixture"); err != nil {
		t.Fatal(err)
	}
	return k, out
}

func mediaOrigin(t *testing.T, paths ...string) *httptest.Server {
	t.Helper()
	byHash := map[string][]byte{}
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		byHash[record.HashHex(record.HashBytes(sum(b)))] = b
	}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, ok := byHash[strings.TrimPrefix(r.URL.Path, "/ares/v1/media/")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(b)
	}))
}

// Playing a track keeps a verified copy in Artist/Album/Title form; the copy keeps playing
// after the origin and the cache are gone. With FLAC only, lossy tracks are not kept.
func TestKeepWhatYouPlay(t *testing.T) {
	flac, ogg := "../../fixtures/audio/low-tide.flac", "../../fixtures/audio/first-light.ogg"
	origin := mediaOrigin(t, flac, ogg)
	defer origin.Close()
	n := openTestNode(t)
	yes := true
	if _, err := n.SetSettings(SettingsInput{AllowLocal: &yes}); err != nil {
		t.Fatal(err)
	}
	if !n.Config().KeepPlayed {
		t.Fatal("keep what you play is not on by default")
	}
	k, tr := fixtureCatalog(t, n, origin.URL, map[string]string{"Low Tide": flac, "First Light": ogg})
	lossless := KeepLossless
	if _, err := n.SetSettings(SettingsInput{KeepFormat: &lossless}); err != nil {
		t.Fatal(err)
	}
	if _, err := n.Keep(context.Background(), k.ID(), tr["First Light"].ID, true); err == nil || !strings.Contains(err.Error(), "lossless") {
		t.Fatalf("Ogg kept with FLAC only: %v", err)
	}
	r := httptest.NewRecorder()
	n.ServePlay(r, httptest.NewRequest(http.MethodGet, "/api/play", nil), k.ID(), tr["Low Tide"].ID)
	if r.Code != http.StatusOK {
		t.Fatalf("play: %d %s", r.Code, r.Body.String())
	}
	var item LibraryView
	waitFor(t, "kept copy", func() bool {
		for _, it := range n.Library() {
			if it.Track != nil && it.Track.ID == tr["Low Tide"].ID && it.KeptPath != "" {
				item = it
				return true
			}
		}
		return false
	})
	if want := filepath.Join("Tide Band", "Singles", "Low Tide.flac"); item.KeptPath != want {
		t.Fatalf("kept at %q, want %q", item.KeptPath, want)
	}
	full := filepath.Join(n.LibraryDir(), item.KeptPath)
	b, err := os.ReadFile(full)
	if err != nil || record.HashHex(record.HashBytes(sum(b))) != record.HashHex(tr["Low Tide"].Media.Hash) {
		t.Fatalf("kept copy missing or wrong: %v", err)
	}
	if _, err := os.Stat(filepath.Join(n.LibraryDir(), "Tide Band", "Singles", "First Light.ogg")); err == nil {
		t.Fatal("lossy track kept")
	}
	waitFor(t, "background fetch", func() bool { n.mu.Lock(); defer n.mu.Unlock(); return len(n.fetching) == 0 })
	origin.Close()
	if err := os.RemoveAll(filepath.Join(n.dir, "cache", "media")); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(Options{Dir: n.dir, Logf: t.Logf})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/play", nil)
	req.Header.Set("Range", "bytes=0-3")
	r = httptest.NewRecorder()
	reopened.ServePlay(r, req, k.ID(), tr["Low Tide"].ID)
	if r.Code != http.StatusPartialContent || r.Body.String() != "fLaC" {
		t.Fatalf("kept copy did not play offline: %d %q", r.Code, r.Body.String())
	}
	// A changed file on disk is not served as the signed track.
	if err := os.WriteFile(full, append([]byte("fLaC"), make([]byte, 64)...), 0o644); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(full, later, later)
	r = httptest.NewRecorder()
	reopened.ServePlay(r, httptest.NewRequest(http.MethodGet, "/api/play", nil), k.ID(), tr["Low Tide"].ID)
	if r.Code == http.StatusOK && r.Body.Len() == 68 {
		t.Fatal("served a kept file that no longer matches its signed hash")
	}
}

func TestImportFolderOrganisesFiles(t *testing.T) {
	n := openTestNode(t)
	in := filepath.Join(n.LibraryDir(), incomingName)
	put := func(rel, src string) {
		b, err := os.ReadFile(src)
		if err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(in, rel)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put("Sea Choir - Night Swim/03 Drift.mp3", "../../fixtures/audio/harbor-drift.mp3")
	put("NA - NA/NA Beep.wav", "../../fixtures/audio/beep.wav")
	put("dup.wav", "../../fixtures/audio/beep.wav")
	put("notes.txt", "../../fixtures/audio/README.md")
	res, err := n.ImportIncoming(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]LocalTrack{}
	for _, lt := range res.Imported {
		got[lt.Title] = lt
	}
	if len(res.Imported) != 2 || len(res.Skipped) < 2 {
		t.Fatalf("imported %+v skipped %v", res.Imported, res.Skipped)
	}
	d := got["Drift"]
	if d.Artist != "Sea Choir" || d.Album != "Night Swim" || d.TrackNumber != 3 || d.Path != filepath.Join("Sea Choir", "Night Swim", "03 Drift.mp3") {
		t.Fatalf("labelled %+v", d)
	}
	if b := got["Beep"]; b.Artist != "Unknown artist" || b.Album != "" || b.Path != filepath.Join("Unknown artist", "Singles", "Beep.wav") {
		t.Fatalf("NA placeholders not dropped: %+v", b)
	}
	if _, err := os.Stat(filepath.Join(in, "Sea Choir - Night Swim", "03 Drift.mp3")); err == nil {
		t.Fatal("imported file left in the incoming folder")
	}
	found := 0
	for _, it := range n.Library() {
		if it.LocalImport {
			found++
		}
	}
	if found != 2 {
		t.Fatalf("Library lists %d imported tracks", found)
	}
	pl, err := n.SavePlaylist("Mix", []PlaylistTrack{{n.ArtistID(), got["Beep"].ID}}, false)
	if err != nil {
		t.Fatalf("imported track not allowed in a playlist: %v", err)
	}
	if _, err := n.AppendPlaylistTrack(pl.ID, pl.Revision, PlaylistTrack{n.ArtistID(), d.ID}, false); err != nil {
		t.Fatalf("imported track not addable to a playlist: %v", err)
	}
}

func writeScript(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "tool.sh")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func enableOperatorImports(t *testing.T, n *Node) {
	t.Helper()
	creator, local := ModeCreator, true
	if _, err := n.SetSettings(SettingsInput{Mode: &creator, AllowLocal: &local}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(n.stopDownloads)
}

func TestDownloaderUsesYtDlpSyntaxAndIsAdminOnly(t *testing.T) {
	n := openTestNode(t)
	enableOperatorImports(t, n)
	beep, _ := filepath.Abs("../../fixtures/audio/beep.wav")
	script := writeScript(t, `out=""; fmt=""; link=""
while [ $# -gt 0 ]; do case "$1" in -o) out="$2"; shift 2;; --audio-format) fmt="$2"; shift 2;; --) link="$2"; break;; *) shift;; esac; done
p=$(printf '%s' "$out" | sed -e 's/%(artist,uploader)s/Test Band/' -e 's/%(album,playlist_title)s/NA/' -e 's/%(track_number)02d/NA/' -e 's/%(title)s/Song One/' -e 's/%(ext)s/wav/')
mkdir -p "$(dirname "$p")" && cp "`+beep+`" "$p"
echo "format=$fmt link=$link"
`)
	if _, err := n.Download("https://example.org/x"); err == nil || !strings.Contains(err.Error(), "ares downloader set") {
		t.Fatalf("download without a downloader: %v", err)
	}
	if _, err := n.Call(context.Background(), "ares.set", json.RawMessage(`{"downloader":"`+script+`"}`), false); err == nil && n.Config().Downloader != "" {
		t.Fatal("ares.set set a downloader")
	}
	rel := "tool.sh"
	if _, err := n.SetLocalPaths(nil, &rel); err == nil {
		t.Fatal("accepted a relative downloader path")
	}
	if _, err := n.SetLocalPaths(nil, &script); err != nil {
		t.Fatal(err)
	}
	if _, err := n.Download("file:///etc/passwd"); err == nil {
		t.Fatal("accepted a file link")
	}
	job, err := n.Download("https://example.org/song?id=1")
	if err != nil {
		t.Fatal(err)
	}
	var done DownloadJob
	waitFor(t, "download job", func() bool {
		for _, j := range n.Jobs() {
			if j.ID == job.ID && j.State != "running" {
				done = j
				return true
			}
		}
		return false
	})
	if done.State != "done" || done.Result == nil || len(done.Result.Imported) != 1 {
		t.Fatalf("job %+v", done)
	}
	if !strings.Contains(done.Log, "format=best link=https://example.org/song?id=1") {
		t.Fatalf("downloader args: %q", done.Log)
	}
	lt := done.Result.Imported[0]
	if lt.Visibility != Draft || lt.Title != "NA Song One" || lt.Acquired != "link" {
		t.Fatalf("downloaded track %+v", lt)
	}
	exp, err := n.Call(context.Background(), "ares.config_export", nil, false)
	if err == nil {
		b, _ := json.Marshal(exp)
		if strings.Contains(string(b), script) {
			t.Fatal("config export includes the downloader path")
		}
	}
}

func TestSearchSourceYtDlpSyntax(t *testing.T) {
	n := openTestNode(t)
	script := writeScript(t, `[ "$1" = "--flat-playlist" ] && [ "$2" = "--dump-json" ] && [ "$4" = "--" ] || { echo "bad args: $*" >&2; exit 2; }
case "$5" in "music3:low tide") ;; *) echo "bad query: $5" >&2; exit 2;; esac
echo '{"title":"Song One","uploader":"Band","duration":61.4,"webpage_url":"https://example.org/a","thumbnail":"https://example.org/t.jpg"}'
echo 'not json'
echo '{"title":"Song Two","artist":"NA","channel":"Chan","url":"https://example.org/b"}'
echo '{"title":"Dup","webpage_url":"https://example.org/a"}'
echo '{"title":"Bad","url":"file:///etc/passwd"}'
`)
	if _, err := n.SourceSearch(context.Background(), "x", 3); err == nil {
		t.Fatal("searched with no source set")
	}
	bad := "Music!"
	if _, err := n.SetSearchSource(&script, &bad); err == nil {
		t.Fatal("accepted a bad search key")
	}
	key := "music"
	if _, err := n.SetSearchSource(&script, &key); err != nil {
		t.Fatal(err)
	}
	res, err := n.SourceSearch(context.Background(), "  low   tide ", 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 2 || res[0].Title != "Song One" || res[0].Artist != "Band" || res[0].Duration != 61 || res[0].URL != "https://example.org/a" ||
		res[1].Artist != "Chan" || res[1].URL != "https://example.org/b" {
		t.Fatalf("results %+v", res)
	}
	if _, err := n.SourceSearch(context.Background(), "other", 3); err == nil || !strings.Contains(err.Error(), "bad query") {
		t.Fatalf("source failure not reported: %v", err)
	}
	// JSON from yt-dlp -J (one object with entries) also works.
	got := parseSourceResults([]byte(`{"entries":[{"title":"A","url":"https://x.org/1"},{"title":"B","url":"https://x.org/2"}]}`), 1)
	if len(got) != 1 || got[0].Title != "A" {
		t.Fatalf("entries: %+v", got)
	}
}

// A fake Transmission: session-id handshake, torrent-add, then a finished torrent whose files
// are imported.
func TestTorrentListThroughTransmission(t *testing.T) {
	n := openTestNode(t)
	enableOperatorImports(t, n)
	beep, err := os.ReadFile("../../fixtures/audio/beep.wav")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var dir string
	var adds int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Transmission-Session-Id") != "s1" {
			w.Header().Set("X-Transmission-Session-Id", "s1")
			w.WriteHeader(http.StatusConflict)
			return
		}
		if u, p, _ := r.BasicAuth(); u != "me" || p != "pw" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var req struct {
			Method    string
			Arguments map[string]any
		}
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &req)
		mu.Lock()
		defer mu.Unlock()
		switch req.Method {
		case "torrent-add":
			adds++
			if paused, _ := req.Arguments["paused"].(bool); !paused {
				t.Error("a torrent add must be paused")
			}
			dir, _ = req.Arguments["download-dir"].(string)
			_ = os.MkdirAll(filepath.Join(dir, "Wave Club - Free Album"), 0o755)
			_ = os.WriteFile(filepath.Join(dir, "Wave Club - Free Album", "01 Opening.wav"), beep, 0o644)
			_, _ = w.Write([]byte(`{"result":"success","arguments":{"torrent-added":{"hashString":"0123456789abcdef0123456789abcdef01234567","name":"Free Album"}}}`))
		case "torrent-get":
			_, _ = w.Write([]byte(fmt.Sprintf(`{"result":"success","arguments":{"torrents":[{"hashString":"0123456789abcdef0123456789abcdef01234567","name":"Free Album","percentDone":1,"downloadDir":%q}]}}`, dir)))
		default:
			_, _ = w.Write([]byte(`{"result":"unknown method"}`))
		}
	}))
	defer srv.Close()
	if _, err := n.AddTorrents(context.Background(), []string{"magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567"}, nil); err == nil {
		t.Fatal("torrents worked while off")
	}
	remote := "http://example.org:9091/transmission/rpc"
	if _, err := n.SetSettings(SettingsInput{TorrentRPC: &remote}); err == nil {
		t.Fatal("accepted a non-loopback Transmission address")
	}
	rpc, user, pass := srv.URL+"/transmission/rpc", "me", "pw"
	if _, err := n.SetSettings(SettingsInput{TorrentRPC: &rpc, TorrentUser: &user, TorrentPass: &pass}); err != nil {
		t.Fatal(err)
	}
	if n.Config().TorrentPass != "" {
		t.Fatal("Config shows the Transmission password")
	}
	ok, bad := ParseTorrentList("# my list\nmagnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567&dn=Free+Album\n\nhttps://example.org/x\n")
	if len(ok) != 1 || len(bad) != 1 {
		t.Fatalf("parsed %v %v", ok, bad)
	}
	out, err := n.AddTorrents(context.Background(), ok, nil)
	if err != nil || adds != 1 || len(out["added"].([]TorrentEntry)) != 1 {
		t.Fatalf("add: %v %v", out, err)
	}
	if !strings.HasPrefix(dir, filepath.Join(n.LibraryDir(), incomingName, "torrents")) {
		t.Fatalf("torrent downloads to %q", dir)
	}
	st, err := n.Torrents(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	list := st["torrents"].([]TorrentEntry)
	if len(list) != 1 || !list[0].Done || list[0].Imported != 1 {
		t.Fatalf("torrents %+v", st)
	}
	if _, err := os.Stat(filepath.Join(dir, "Wave Club - Free Album", "01 Opening.wav")); err != nil {
		t.Fatalf("torrent should retain its file: %v", err)
	}
	if v := n.CreatorState().Tracks; len(v) != 1 || v[0].Visibility != Draft || v[0].Acquired != "torrent" {
		t.Fatalf("wanted one private torrent draft: %+v", v)
	}
}

// The sample downloader in the setup guide must work with Ares as written.
func TestGuideSampleDownloaderWorks(t *testing.T) {
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("curl not installed")
	}
	html, err := os.ReadFile("../web/static/app.html")
	if err != nil {
		t.Fatal(err)
	}
	start := strings.Index(string(html), "#!/bin/sh\n# my-downloader")
	end := strings.Index(string(html[start:]), "</pre>")
	if start < 0 || end < 0 {
		t.Fatal("sample script not found in the guide")
	}
	script := strings.NewReplacer("&amp;", "&", "&lt;", "<", "&gt;", ">").Replace(string(html[start : start+end]))
	doc, _ := os.ReadFile("../../docs/downloader.md")
	if !strings.Contains(string(doc), script) {
		t.Fatal("docs/downloader.md and the in-app guide show different sample scripts")
	}
	beep, _ := os.ReadFile("../../fixtures/audio/beep.wav")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(beep) }))
	defer srv.Close()
	p := filepath.Join(t.TempDir(), "my-downloader")
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	n := openTestNode(t)
	enableOperatorImports(t, n)
	if _, err := n.SetLocalPaths(nil, &p); err != nil {
		t.Fatal(err)
	}
	job, err := n.Download(srv.URL + "/Morning-Bell.wav")
	if err != nil {
		t.Fatal(err)
	}
	var done DownloadJob
	waitFor(t, "sample download", func() bool {
		for _, j := range n.Jobs() {
			if j.ID == job.ID && j.State != "running" {
				done = j
				return true
			}
		}
		return false
	})
	if done.State != "done" || len(done.Result.Imported) != 1 || done.Result.Imported[0].Title != "Morning-Bell" ||
		done.Result.Imported[0].Visibility != Draft {
		t.Fatalf("sample downloader: %+v %s", done, done.Log)
	}
}
