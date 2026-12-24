package node

import (
	"context"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/apv022/ares/internal/browsertest"
)

// solCopy stands in for Sol Drive between two devices' folders: it copies what one device
// has and the other lacks, logs first, then (when files is true) the music files, as Sol
// does with a small log and a large song.
func solCopy(t *testing.T, from, to string, files bool) {
	t.Helper()
	_ = filepath.Walk(from, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(from, p)
		if !strings.Contains(rel, ".ares") && !files {
			return nil
		}
		dst := filepath.Join(to, rel)
		// The newer copy wins, as in Sol Drive; the same bytes aren't copied again.
		if d, err := os.Stat(dst); err == nil {
			if !info.ModTime().After(d.ModTime()) {
				return nil
			}
			if a, b := mustReadQuiet(p), mustReadQuiet(dst); string(a) == string(b) {
				return nil
			}
		}
		_ = os.MkdirAll(filepath.Dir(dst), 0o700)
		in, err := os.Open(p)
		if err != nil {
			return nil
		}
		defer in.Close()
		out, err := os.Create(dst)
		if err != nil {
			return nil
		}
		_, _ = io.Copy(out, in)
		out.Close()
		_ = os.Chtimes(dst, info.ModTime(), info.ModTime())
		return nil
	})
}

func mustReadQuiet(p string) []byte { b, _ := os.ReadFile(p); return b }

// A like made on one device whose log reaches another device before the song's file does
// (APV, Dec 24: three devices, three different Homes). The like must show once the file is
// there, without restarting Ares.
func TestLikeArrivingBeforeTheSong(t *testing.T) {
	ctx := context.Background()
	roots := map[string]string{}
	nodes := map[string]*Node{}
	for _, who := range []string{"homelab", "laptop"} {
		root := filepath.Join(t.TempDir(), who)
		lib := filepath.Join(root, "Ares", "Music")
		_ = os.MkdirAll(lib, 0o700)
		n := openTestNode(t)
		if _, err := n.SetLocalPaths(&lib, nil); err != nil {
			t.Fatal(err)
		}
		roots[who], nodes[who] = root, n
	}
	hl, lp := nodes["homelab"], nodes["laptop"]
	f, _ := os.Open("../../fixtures/audio/low-tide.flac")
	r, err := hl.ImportUpload(ctx, f, "Low Tide.flac")
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	song := r.Imported[0]
	if _, err := hl.Like(hl.ArtistID(), song.ID, true, false); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond) // the like is written on its own goroutine
	solCopy(t, roots["homelab"], roots["laptop"], false)
	_, _ = lp.SyncLibrary(ctx) // the log is here, the song isn't yet
	solCopy(t, roots["homelab"], roots["laptop"], true)
	_, _ = lp.SyncLibrary(ctx)
	for _, l := range lp.Locals() {
		if l.Hash == song.Hash {
			if !l.Liked {
				t.Fatal("the homelab's like never reached the laptop's copy of the song")
			}
			return
		}
	}
	t.Fatal("the song didn't reach the laptop")
}

// Three devices (APV's homelab, laptop and phone, Dec 24): what each did apart ends up on all
// three, the same, after their notes and songs cross in any order; a song whose file is
// rewritten (labels, cover) keeps its history, plays and place in the player; the Home rows
// and the player state match.
func TestThreeDevicesConverge(t *testing.T) {
	ctx := context.Background()
	t.Setenv("ARES_DEVICE_NAME", "")
	names := []string{"homelab", "laptop", "phone"}
	roots := map[string]string{}
	nodes := map[string]*Node{}
	for _, who := range names {
		root := filepath.Join(t.TempDir(), who)
		lib := filepath.Join(root, "Ares", "Music")
		_ = os.MkdirAll(lib, 0o700)
		n := openTestNode(t)
		if _, err := n.SetLocalPaths(&lib, nil); err != nil {
			t.Fatal(err)
		}
		roots[who], nodes[who] = root, n
	}
	// Sol Drive among the three: notes first, songs after.
	syncAll := func(files bool) {
		time.Sleep(60 * time.Millisecond) // shares run on their own goroutines
		for _, a := range names {
			for _, b := range names {
				if a != b {
					solCopy(t, roots[a], roots[b], files)
				}
			}
		}
		for _, who := range names {
			_, _ = nodes[who].SyncLibrary(ctx)
		}
	}
	add := func(who, fixture, name string) LocalTrack {
		f, err := os.Open("../../fixtures/audio/" + fixture)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		r, err := nodes[who].ImportUpload(ctx, f, name)
		if err != nil || len(r.Imported) != 1 {
			t.Fatal(r, err)
		}
		return r.Imported[0]
	}
	tide := add("homelab", "low-tide.flac", "Low Tide.flac")
	bell := add("laptop", "vbr.mp3", "Harbor Bell.mp3")
	hl, lp, ph := nodes["homelab"], nodes["laptop"], nodes["phone"]
	ref := func(n *Node, lt LocalTrack) QueueRef {
		return QueueRef{Artist: n.ArtistID(), Track: lt.ID, Draft: lt.Hash}
	}
	// Apart: the homelab likes and plays its song; the laptop likes its own.
	if _, err := hl.Like(hl.ArtistID(), tide.ID, true, false); err != nil {
		t.Fatal(err)
	}
	if _, err := hl.AddHistory(ref(hl, tide), false); err != nil {
		t.Fatal(err)
	}
	if _, err := lp.Like(lp.ArtistID(), bell.ID, true, false); err != nil {
		t.Fatal(err)
	}
	// An index artist opened on the laptop only.
	m := lp.mbIndex()
	m.mu.Lock()
	a := &IndexArtist{ID: "f98711e5-06f7-43ed-8239-da0f61a9c460", Name: "Made Up Group", Used: lp.now().UTC()}
	m.data.Artists[a.ID] = a
	lp.shareIndexUsed(a, nil)
	m.mu.Unlock()
	syncAll(false) // the notes arrive before the songs
	syncAll(true)
	syncAll(true)
	byTitle := func(n *Node, title string) *LocalTrack {
		for _, l := range n.Locals() {
			if l.Title == title {
				return &l
			}
		}
		return nil
	}
	for _, who := range names {
		n := nodes[who]
		for _, title := range []string{"Low Tide", "Harbor Bell"} {
			if l := byTitle(n, title); l == nil || !l.Liked {
				t.Fatalf("%s: %s missing or not liked: %+v", who, title, l)
			}
		}
		if ix := n.IndexHome(); len(ix.Artists) != 1 || ix.Artists[0].Name != "Made Up Group" {
			t.Fatalf("%s: Home's Artists row: %+v", who, ix.Artists)
		}
	}
	// A song the homelab saved and played, paused at 0:42; then its file is rewritten (a
	// rename writes the labels into it, as 0.1.44's labels and 0.1.48's covers did): a new
	// hash for the same song on every device.
	song := add("homelab", "youtube-style.m4a", "Night Song.m4a")
	if _, err := hl.AddHistory(ref(hl, song), false); err != nil {
		t.Fatal(err)
	}
	if _, err := hl.SaveSession(Session{Current: &QueueRef{Artist: hl.ArtistID(), Track: song.ID, Draft: song.Hash}, Queue: []QueueRef{ref(hl, tide)}, PositionMS: 42000}, false); err != nil {
		t.Fatal(err)
	}
	syncAll(true)
	syncAll(true)
	if _, err := hl.RenameSong(ctx, song.ID, "Night Song (Remastered)", "Made Up Band"); err != nil {
		t.Fatal(err)
	}
	if now := hl.localByID(song.ID); now == nil || now.Hash == song.Hash {
		t.Fatal("the rename didn't rewrite the file")
	}
	syncAll(true)
	syncAll(true)
	for _, who := range names {
		n := nodes[who]
		l := byTitle(n, "Night Song (Remastered)")
		if l == nil {
			t.Fatalf("%s: the renamed song isn't there", who)
		}
		h := n.History(10)
		found := false
		for _, v := range h["tracks"].([]TrackView) {
			if v.Title == "Night Song (Remastered)" && v.Available && v.Draft == l.Hash {
				found = true
			}
		}
		if !found {
			t.Fatalf("%s: Listen again lost the song after its file changed: %+v", who, h["tracks"])
		}
		st, err := n.Stats(ctx, "month", 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, tt := range st["top_tracks"].([]StatTrack) {
			if tt.Title == "Unknown track" {
				t.Fatalf("%s: a top track has no name", who)
			}
		}
		sess := n.Listening()["session"].(map[string]any)
		cur, _ := sess["current"].(*TrackView)
		if cur == nil || !cur.Available || cur.Title != "Night Song (Remastered)" || sess["position_ms"].(int64) != 42000 {
			t.Fatalf("%s: the player: %+v at %v", who, cur, sess["position_ms"])
		}
	}
	// Switching: the laptop (This device) plays Harbor Bell and pauses at 0:10, newer than the
	// homelab's player. The homelab (what My Anchor shows) and the phone carry on there.
	time.Sleep(20 * time.Millisecond)
	if _, err := lp.SaveSession(Session{Current: &QueueRef{Artist: lp.ArtistID(), Track: byTitle(lp, "Harbor Bell").ID, Draft: byTitle(lp, "Harbor Bell").Hash}, PositionMS: 10000}, false); err != nil {
		t.Fatal(err)
	}
	syncAll(false)
	for _, n := range []*Node{hl, ph} {
		sess := n.Listening()["session"].(map[string]any)
		cur, _ := sess["current"].(*TrackView)
		if cur == nil || cur.Title != "Harbor Bell" || sess["position_ms"].(int64) != 10000 {
			t.Fatalf("after the laptop's pause: %+v at %v", cur, sess["position_ms"])
		}
	}
	// The others list the phone by its own name, not "this phone".
	t.Setenv("ARES_DEVICE_NAME", "Pixel 9a")
	ph.shareDeviceMeta(ctx)
	syncAll(false)
	st := hl.SyncStatus(ctx)
	found := false
	for _, d := range st["devices"].([]SyncDevice) {
		found = found || d.Name == "Pixel 9a"
	}
	if !found {
		t.Fatalf("the homelab lists: %+v", st["devices"])
	}
	// ARES_SHOTS=dir: Home on each of the three, for side-by-side pictures.
	if dir, exe := os.Getenv("ARES_SHOTS"), browsertest.Executable(); dir != "" && exe != "" {
		for _, who := range names {
			srv := httptest.NewServer(nodes[who].PrivateHandler(PrivateOptions{Token: "test"}))
			w, h, mobile := 1280, 800, false
			if who == "phone" {
				w, h, mobile = 412, 915, true
			}
			c, cancel := context.WithTimeout(ctx, 60*time.Second)
			b, err := browsertest.Launch(c, exe)
			if err != nil {
				t.Fatal(err)
			}
			p, _ := b.NewPage(c, w, h, mobile)
			_ = p.Go(c, srv.URL+"/login?token=test")
			if err := p.WaitFor(c, `document.querySelector('#home-shelves .shelf, #home-shelves section')`, 15*time.Second); err != nil {
				t.Fatal(who, err, p.Errors)
			}
			time.Sleep(800 * time.Millisecond)
			_ = p.Screenshot(c, filepath.Join(dir, "home-"+who+".png"))
			b.Close()
			cancel()
			srv.Close()
		}
	}
}
