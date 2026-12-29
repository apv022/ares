package node

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/apv022/ares/internal/browsertest"
)

// sol3 is a laptop, a phone ("This device", its own copy of the folder) and an Anchor.
// Each has its own copy of Sol Drive/Ares; mirror stands in for Sol's file sync, which
// copies files between them whenever it gets to it (here: when the test says so).
type sol3 struct {
	t                     *testing.T
	laptop, phone, anchor *Node
	roots                 map[*Node]string
}

func newSol3(t *testing.T) *sol3 {
	s := &sol3{t: t, roots: map[*Node]string{}}
	for i, place := range []string{"Laptop", "Pixel", "Anchor"} {
		dir := t.TempDir()
		n, err := Open(Options{Dir: filepath.Join(dir, "node"), Logf: t.Logf, Place: place})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(n.Stop)
		n.ytmURL = "http://127.0.0.1:9/"
		lib := filepath.Join(dir, "Sol Drive", "Ares", "Music")
		if err := os.MkdirAll(lib, 0o700); err != nil {
			t.Fatal(err)
		}
		if _, err := n.SetLocalPaths(&lib, nil); err != nil {
			t.Fatal(err)
		}
		s.roots[n] = filepath.Dir(lib)
		switch i {
		case 0:
			s.laptop = n
		case 1:
			s.phone = n
		default:
			s.anchor = n
		}
	}
	return s
}

// mirror copies what from has (songs and the .ares folder) to to, file by file, the way
// Sol Drive does: a newer or missing file is copied, nothing is deleted.
func (s *sol3) mirror(from, to *Node) {
	src, dst := s.roots[from], s.roots[to]
	_ = filepath.Walk(src, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(src, p)
		target := filepath.Join(dst, rel)
		if old, err := os.Stat(target); err == nil && !info.ModTime().After(old.ModTime()) {
			return nil
		}
		_ = os.MkdirAll(filepath.Dir(target), 0o700)
		in, err := os.Open(p)
		if err != nil {
			return nil
		}
		defer in.Close()
		out, err := os.Create(target)
		if err != nil {
			return nil
		}
		_, _ = io.Copy(out, in)
		out.Close()
		_ = os.Chtimes(target, info.ModTime(), info.ModTime())
		return nil
	})
}

// everywhere mirrors every device to every other, then lets each read the others' changes.
func (s *sol3) everywhere() {
	all := []*Node{s.laptop, s.phone, s.anchor}
	time.Sleep(50 * time.Millisecond) // shares are written on their own goroutines
	for _, a := range all {
		for _, b := range all {
			if a != b {
				s.mirror(a, b)
			}
		}
	}
	for _, n := range all {
		if _, err := n.SyncLibrary(context.Background()); err != nil {
			s.t.Fatal(err)
		}
	}
}

func (s *sol3) upload(n *Node, fixture, name string) LocalTrack {
	s.t.Helper()
	f, err := os.Open("../../fixtures/audio/" + fixture)
	if err != nil {
		s.t.Fatal(err)
	}
	defer f.Close()
	r, err := n.ImportUpload(context.Background(), f, name)
	if err != nil || len(r.Imported) != 1 {
		s.t.Fatal(r, err)
	}
	return r.Imported[0]
}

func localIDOf(t *testing.T, n *Node, hash string) string {
	t.Helper()
	for _, l := range n.Locals() {
		if l.Hash == hash {
			return l.ID
		}
	}
	t.Fatalf("%s has no song %s", n.where(context.Background()), hash)
	return ""
}

func historyTitles(n *Node) []string {
	var out []string
	for _, v := range n.History(0)["tracks"].([]TrackView) {
		out = append(out, v.Title)
	}
	return out
}

func plays(n *Node, hash string) int {
	l := n.loadPlays()
	for _, t := range l.Totals {
		if lt := n.localByID(t.Track); lt != nil && lt.Hash == hash && t.Draft == hash {
			return t.Plays
		}
	}
	return 0
}

// The laptop, the phone and the Anchor end up with the same history, Listen again, stats,
// likes and player, whichever device each change was made on, offline or not.
func TestSameListeningAcrossDevices(t *testing.T) {
	s := newSol3(t)
	ctx := context.Background()
	// Before sharing listening: the phone already had a song, a like, history and a listen.
	tide := s.upload(s.phone, "low-tide.flac", "Low Tide.flac")
	// The app names a saved song by the device's key, its ID there and its audio hash.
	ref := func(n *Node, hash string) QueueRef {
		return QueueRef{Artist: n.ArtistID(), Track: localIDOf(t, n, hash), Draft: hash}
	}
	if _, err := s.phone.Like(s.phone.ArtistID(), tide.ID, true, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.phone.AddHistory(ref(s.phone, tide.Hash), false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.phone.LogPlay(ref(s.phone, tide.Hash), 95, false); err != nil {
		t.Fatal(err)
	}
	// The laptop saves and plays another song, stopping 42 seconds in.
	bell := s.upload(s.laptop, "vbr.mp3", "Harbor Bell.mp3")
	if _, err := s.laptop.AddHistory(ref(s.laptop, bell.Hash), false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.laptop.LogPlay(ref(s.laptop, bell.Hash), 60, false); err != nil {
		t.Fatal(err)
	}
	lb := ref(s.laptop, bell.Hash)
	if _, err := s.laptop.SaveSession(Session{Current: &lb, PositionMS: 42000, Queue: []QueueRef{}, Played: []QueueRef{}}, false); err != nil {
		t.Fatal(err)
	}
	s.everywhere()
	s.everywhere() // the second round carries what each device first wrote while syncing (the phone's earlier likes and plays)
	for _, n := range []*Node{s.laptop, s.phone, s.anchor} {
		name := n.where(ctx)
		if got := historyTitles(n); len(got) != 2 {
			t.Fatalf("%s history %v, want both songs", name, got)
		}
		if plays(n, tide.Hash) != 1 || plays(n, bell.Hash) != 1 {
			t.Fatalf("%s plays: tide %d bell %d", name, plays(n, tide.Hash), plays(n, bell.Hash))
		}
		if l := n.localByHash(tide.Hash); l == nil || !l.Liked {
			t.Fatalf("%s lost the phone's like", name)
		}
	}
	// Opening Ares on the Anchor carries on with the laptop's song, 42 seconds in.
	sess := s.anchor.Listening()["session"].(map[string]any)
	cur, _ := sess["current"].(*TrackView)
	if cur == nil || cur.Title != bell.Title || sess["position_ms"] != int64(42000) || sess["from"] != "Laptop" {
		t.Fatalf("Anchor's player: %+v %+v (want %q)", sess, cur, bell.Title)
	}
	// Syncing again, and restarting, counts nothing twice.
	s.everywhere()
	again, err := Open(Options{Dir: s.anchor.dir, Logf: t.Logf, Place: "Anchor"})
	if err != nil {
		t.Fatal(err)
	}
	defer again.Stop()
	if _, err := again.SyncLibrary(ctx); err != nil {
		t.Fatal(err)
	}
	if plays(again, tide.Hash) != 1 || plays(again, bell.Hash) != 1 {
		t.Fatal("a listen counted twice after a restart")
	}
	// Offline: the phone plays the laptop's song while not syncing, and the laptop unlikes
	// the phone's song later. Both reach everyone once they sync; the later change wins.
	time.Sleep(10 * time.Millisecond)
	if _, err := s.phone.AddHistory(ref(s.phone, bell.Hash), false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.phone.LogPlay(ref(s.phone, bell.Hash), 120, false); err != nil {
		t.Fatal(err)
	}
	time.Sleep(10 * time.Millisecond)
	if _, err := s.laptop.Like(s.laptop.ArtistID(), localIDOf(t, s.laptop, tide.Hash), false, false); err != nil {
		t.Fatal(err)
	}
	s.everywhere()
	for _, n := range []*Node{s.laptop, s.phone, s.anchor} {
		name := n.where(ctx)
		if got := historyTitles(n); len(got) != 2 || got[0] != bell.Title {
			t.Fatalf("%s history %v, want Harbor Bell newest", name, got)
		}
		if plays(n, bell.Hash) != 2 {
			t.Fatalf("%s: Harbor Bell %d plays, want 2", name, plays(n, bell.Hash))
		}
		if l := n.localByHash(tide.Hash); l == nil || l.Liked {
			t.Fatalf("%s still likes Low Tide", name)
		}
	}
	// A private session started on the laptop holds on the others.
	if _, err := s.laptop.SetPrivate(true, false); err != nil {
		t.Fatal(err)
	}
	s.everywhere()
	if s.phone.privateUntil().IsZero() || s.anchor.privateUntil().IsZero() {
		t.Fatal("private session didn't reach the other devices")
	}
	if r, _ := s.phone.AddHistory(ref(s.phone, tide.Hash), false); r["recorded"] == true {
		t.Fatal("the phone recorded a play during the laptop's private session")
	}
	if _, err := s.anchor.SetPrivate(false, false); err != nil {
		t.Fatal(err)
	}
	s.everywhere()
	if !s.laptop.privateUntil().IsZero() {
		t.Fatal("ending the private session on the Anchor didn't end it on the laptop")
	}
	// Erasing history on the Anchor erases it everywhere, stats too, and the phone's old
	// plays don't come back from its log.
	if _, err := s.anchor.SetHistory(true, true, false); err != nil {
		t.Fatal(err)
	}
	s.everywhere()
	s.everywhere()
	for _, n := range []*Node{s.laptop, s.phone, s.anchor} {
		if got := historyTitles(n); len(got) != 0 || plays(n, bell.Hash) != 0 {
			t.Fatalf("%s kept history %v / %d plays after the erase", n.where(ctx), got, plays(n, bell.Hash))
		}
	}
	// Plays after the erase are kept.
	if _, err := s.phone.AddHistory(ref(s.phone, tide.Hash), false); err != nil {
		t.Fatal(err)
	}
	s.everywhere()
	if got := historyTitles(s.laptop); len(got) != 1 {
		t.Fatalf("laptop history after the erase: %v", got)
	}
	// Settings: each device is listed with when it last changed something.
	st := s.laptop.SyncStatus(ctx)
	devs := st["devices"].([]SyncDevice)
	if st["shared"] != true || len(devs) != 3 || !devs[0].This || devs[0].Name != "Laptop" {
		t.Fatalf("status: %+v", st)
	}
	for _, d := range devs {
		if d.LastChange == nil || d.Version == "" {
			t.Fatalf("device %+v has no last change or version", d)
		}
	}
}

// A song played on one device whose file hasn't reached another yet joins that device's
// history and stats once the file arrives (slow file sync), and an older Ares that only
// knows likes and playlists reads the newer logs without harm.
func TestListeningWaitsForSlowSongs(t *testing.T) {
	s := newSol3(t)
	ctx := context.Background()
	bell := s.upload(s.laptop, "vbr.mp3", "Harbor Bell.mp3")
	id := localIDOf(t, s.laptop, bell.Hash)
	if _, err := s.laptop.AddHistory(QueueRef{Artist: s.laptop.ArtistID(), Track: id, Draft: bell.Hash}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.laptop.LogPlay(QueueRef{Artist: s.laptop.ArtistID(), Track: id, Draft: bell.Hash}, 70, false); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	// Only the .ares folder reaches the phone at first.
	src := filepath.Join(s.roots[s.laptop], ".ares")
	dst := filepath.Join(s.roots[s.phone], ".ares")
	_ = filepath.Walk(src, func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			rel, _ := filepath.Rel(src, p)
			b, _ := os.ReadFile(p)
			_ = os.MkdirAll(filepath.Dir(filepath.Join(dst, rel)), 0o700)
			_ = os.WriteFile(filepath.Join(dst, rel), b, 0o600)
		}
		return nil
	})
	if _, err := s.phone.SyncLibrary(ctx); err != nil {
		t.Fatal(err)
	}
	if len(historyTitles(s.phone)) != 0 {
		t.Fatal("history named a song the phone doesn't have")
	}
	s.mirror(s.laptop, s.phone)
	if _, err := s.phone.SyncLibrary(ctx); err != nil {
		t.Fatal(err)
	}
	if got := historyTitles(s.phone); len(got) != 1 || plays(s.phone, bell.Hash) != 1 {
		t.Fatalf("after the song arrived: history %v, plays %d", got, plays(s.phone, bell.Hash))
	}
	// An older Ares reading the laptop's log: every line still parses as the old event,
	// and none of the new ones looks like a like or a playlist to it.
	logs, _ := filepath.Glob(filepath.Join(src, "devices", "*.jsonl"))
	for _, p := range logs {
		for _, e := range readLog(p) {
			type oldEvent struct {
				Op       string        `json:"op"`
				Hash     string        `json:"hash,omitempty"`
				Playlist *syncPlaylist `json:"playlist,omitempty"`
			}
			if e.Op != "like" && e.Op != "playlist" && e.Op != "playlist_delete" && (e.Hash != "" || e.Playlist != nil) {
				t.Fatalf("new event an older Ares would take for a like or playlist: %+v", e)
			}
			_ = oldEvent{}
		}
	}
	if !strings.Contains(s.laptop.SyncStatus(ctx)["folder"].(string), "Sol Drive") {
		t.Fatal("status doesn't name the shared folder")
	}
}

// Settings on a computer whose library Sol Drive shares: "Where your music lives" first,
// with This device in use, and every device with its last change.
func TestWhereYourMusicLivesInBrowser(t *testing.T) {
	exe := browsertest.Executable()
	if exe == "" || testing.Short() {
		t.Skip("set ARES_CHROMIUM")
	}
	s := newSol3(t)
	bell := s.upload(s.phone, "vbr.mp3", "Harbor Bell.mp3")
	if _, err := s.phone.AddHistory(QueueRef{Artist: s.phone.ArtistID(), Track: bell.ID, Draft: bell.Hash}, false); err != nil {
		t.Fatal(err)
	}
	s.everywhere()
	s.everywhere()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	srv := httptest.NewServer(s.laptop.PrivateHandler(PrivateOptions{Token: "test"}))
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
			_ = p.Eval(ctx, `document.querySelector('#s-home')?.innerText`, &dump)
			t.Fatal(err, dump, p.Errors)
		}
	}
	check(`document.querySelectorAll('#s-sync .dev').length > 0`)
	if err := p.Eval(ctx, `document.getElementById('settings').showModal()`, nil); err != nil {
		t.Fatal(err)
	}
	check(`document.querySelector('#s-home') === document.querySelector('#settings .sheet-body > section')`)
	check(`document.querySelector('#s-home-device').getAttribute('aria-pressed')==='true' && document.querySelector('#s-home-device-line').textContent.includes('this computer')`)
	check(`document.querySelectorAll('#s-sync .dev').length===3 && document.querySelector('#s-sync .dev .d1').textContent==='Laptop (this device)' && [...document.querySelectorAll('#s-sync .d2')].every(x=>/Changed|Seen/.test(x.textContent)) && [...document.querySelectorAll('#s-sync .d1')].map(x=>x.textContent).join()==='Laptop (this device),Anchor,Pixel'`)
	check(`/shared through/.test(document.querySelector('#s-sync-note').textContent)`)
	// Without Sol on this computer there is no Anchor to play from, and Settings says so.
	check(`document.querySelector('#s-home-anchor').disabled && !document.querySelector('#s-home-note').hidden`)
	// ARES_SHOTS=dir saves the screen, phone-sized and desktop-sized, for review.
	if dir := os.Getenv("ARES_SHOTS"); dir != "" {
		time.Sleep(500 * time.Millisecond)
		_ = p.Screenshot(ctx, filepath.Join(dir, "settings-phone.png"))
		d, err := b.NewPage(ctx, 1280, 860, false)
		if err == nil && d.Go(ctx, srv.URL+"/login?token=test") == nil {
			_ = d.WaitFor(ctx, `document.querySelectorAll('#s-sync .dev').length===3`, 10*time.Second)
			_ = d.Eval(ctx, `document.getElementById('settings').showModal()`, nil)
			time.Sleep(500 * time.Millisecond)
			_ = d.Screenshot(ctx, filepath.Join(dir, "settings-desktop.png"))
		}
	}
}

// A saved file changed in place (retagged or replaced in another app, or on another device)
// is the song now: it gets its new hash, keeps its ID and like, and the like reaches the
// other devices for the new content.
func TestChangedFileKeepsItsPlace(t *testing.T) {
	s := newSol3(t)
	ctx := context.Background()
	tide := s.upload(s.laptop, "low-tide.flac", "Low Tide.flac")
	if _, err := s.laptop.Like(s.laptop.ArtistID(), tide.ID, true, false); err != nil {
		t.Fatal(err)
	}
	s.everywhere()
	path := filepath.Join(s.laptop.LibraryDir(), tide.Path)
	if _, err := s.laptop.SyncLibrary(ctx); err != nil { // notes the file's time
		t.Fatal(err)
	}
	other, err := os.ReadFile("../../fixtures/audio/vbr.mp3")
	if err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(2 * time.Second)
	if err := os.WriteFile(path, other, 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(path, later, later)
	if _, err := s.laptop.SyncLibrary(ctx); err != nil {
		t.Fatal(err)
	}
	l := s.laptop.localByID(tide.ID)
	if l == nil || l.Hash == tide.Hash || l.Hash != sha256Hex(other) || !l.Liked || l.Type != "audio/mpeg" {
		t.Fatalf("after the change: %+v", l)
	}
	if len(s.laptop.Locals()) != 1 {
		t.Fatalf("the changed file was added again: %d songs", len(s.laptop.Locals()))
	}
	s.everywhere()
	if a := s.anchor.localByHash(l.Hash); a == nil || !a.Liked {
		t.Fatalf("the Anchor's copy of the changed song: %+v", a)
	}
}

func sha256Hex(b []byte) string {
	h := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(h[:])
}

// The same YouTube song saved on two devices as two different files shows once on every
// device after they sync.
func TestSameSongSavedTwiceShowsOnce(t *testing.T) {
	s := newSol3(t)
	ctx := context.Background()
	save := func(n *Node, fixture string) {
		t.Helper()
		dir := t.TempDir()
		b, err := os.ReadFile("../../fixtures/audio/" + fixture)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(dir, "x"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "x", "Harbor Drift"+filepath.Ext(fixture)), b, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := n.importDownloaded(ctx, dir, "youtube:dQw4w9WgXcQ", ""); err != nil {
			t.Fatal(err)
		}
	}
	save(s.laptop, "low-tide.flac")
	save(s.anchor, "vbr.mp3")
	s.everywhere()
	s.everywhere()
	for _, n := range []*Node{s.laptop, s.phone, s.anchor} {
		count := 0
		for _, l := range n.Locals() {
			if l.Source == "youtube:dQw4w9WgXcQ" {
				count++
			}
		}
		if count != 1 || len(n.Locals()) != 1 {
			t.Fatalf("%s lists the song %d times (%d songs)", n.where(ctx), count, len(n.Locals()))
		}
	}
}

func TestRadioQueueSyncOrder(t *testing.T) {
	s := newSol3(t)
	seed := s.upload(s.anchor, "low-tide.flac", "Seed.flac")
	stale := s.upload(s.anchor, "vbr.mp3", "Stale.mp3")
	fresh := s.upload(s.anchor, "first-light.ogg", "New.ogg")
	s.everywhere()
	ref := func(l LocalTrack) QueueRef { return QueueRef{Artist: s.anchor.ArtistID(), Track: l.ID, Draft: l.Hash} }
	current := ref(seed)
	first, err := s.anchor.SaveSession(Session{Current: &current, Queue: []QueueRef{ref(stale)}, QueueEpoch: 1}, false)
	if err != nil {
		t.Fatal(err)
	}
	station, err := s.anchor.SaveSession(Session{Current: &current, Queue: []QueueRef{ref(fresh)}, Radio: true, Automatic: []bool{true}, QueueEpoch: 2}, false)
	if err != nil {
		t.Fatal(err)
	}
	// An old page closes and its background writer finishes last.
	if _, err := s.anchor.SaveSession(first, false); err == nil {
		t.Fatal("stale autosave accepted")
	}
	legacy := first
	legacy.QueueEpoch = 0
	if _, err := s.anchor.SaveSession(legacy, false); err == nil {
		t.Fatal("pre-upgrade page replaced a radio queue")
	}
	s.anchor.shareSession(station)
	s.anchor.shareSession(first)
	s.everywhere()
	// The phone's pre-radio queue was still open in another window. Its
	// next position update arrives after the station on all three peers.
	late, err := s.phone.SaveSession(s.phone.localSession(s.anchor.portableSession(first)), false)
	if err != nil {
		t.Fatal(err)
	}
	s.phone.shareSession(late)
	if answer, err := s.anchor.TakeHandoff(s.phone.portableSession(late)); err != nil || answer["taken"] != false {
		t.Fatalf("stale handoff: %v %v", answer, err)
	}
	s.everywhere()
	for _, node := range []*Node{s.anchor, s.phone, s.laptop} {
		state := node.Listening()["session"].(map[string]any)
		q := state["queue"].([]TrackView)
		if len(q) != 1 || q[0].Draft != fresh.Hash || state["radio"] != true || len(state["automatic"].([]bool)) != 1 || !state["automatic"].([]bool)[0] {
			t.Fatalf("wrong station: %+v", state)
		}
	}
}
