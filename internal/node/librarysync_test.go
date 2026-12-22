package node

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Two devices whose library folder Sol Drive keeps the same: songs saved on one show up
// on the other, and likes and playlists follow, newest change winning. Nothing either
// device had before is lost.
func TestOneLibraryAcrossDevices(t *testing.T) {
	ctx := context.Background()
	shared := filepath.Join(t.TempDir(), "Ares", "Music")
	if err := os.MkdirAll(shared, 0o700); err != nil {
		t.Fatal(err)
	}
	a, b := openTestNode(t), openTestNode(t)
	for _, n := range []*Node{a, b} {
		if _, err := n.SetLocalPaths(&shared, nil); err != nil {
			t.Fatal(err)
		}
	}
	upload := func(n *Node, fixture, name string) LocalTrack {
		t.Helper()
		f, err := os.Open("../../fixtures/audio/" + fixture)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		r, err := n.ImportUpload(ctx, f, name)
		if err != nil || len(r.Imported) != 1 {
			t.Fatal(r, err)
		}
		return r.Imported[0]
	}
	onB := upload(b, "vbr.mp3", "Harbor Bell.mp3") // B's own song from before
	onA := upload(a, "low-tide.flac", "Low Tide.flac")
	if got, err := b.SyncLibrary(ctx); err != nil || got != 1 {
		t.Fatalf("B adopted %d (%v), want A's song", got, err)
	}
	if got, _ := a.SyncLibrary(ctx); got != 1 {
		t.Fatalf("A adopted %d, want B's song", got)
	}
	find := func(n *Node, hash string) LocalTrack {
		for _, l := range n.Locals() {
			if l.Hash == hash {
				return l
			}
		}
		t.Fatalf("missing %s", hash)
		return LocalTrack{}
	}
	if len(a.Locals()) != 2 || len(b.Locals()) != 2 || find(b, onA.Hash).Title != "Low Tide" {
		t.Fatalf("libraries differ: A %+v B %+v", a.Locals(), b.Locals())
	}
	waitFor := func(what string, ok func() bool) {
		t.Helper()
		for i := 0; i < 100; i++ {
			if ok() {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatal(what)
	}
	// A likes Low Tide; B sees the heart.
	if _, err := a.Like(a.ArtistID(), onA.ID, true, false); err != nil {
		t.Fatal(err)
	}
	waitFor("B sees A's like", func() bool { b.applyShared(); return find(b, onA.Hash).Liked })
	// A playlist made on A, with B's song in it, appears on B with B's own entries.
	pl, err := a.SavePlaylist("Night drive", []PlaylistTrack{{a.ArtistID(), onA.ID}, {a.ArtistID(), find(a, onB.Hash).ID}}, false)
	if err != nil {
		t.Fatal(err)
	}
	waitFor("B gets the playlist", func() bool {
		b.applyShared()
		for _, p := range b.Playlists() {
			if p.ID == pl.ID && len(p.Tracks) == 2 && p.Tracks[0].Track == find(b, onA.Hash).ID && p.Tracks[1].Track == onB.ID {
				return true
			}
		}
		return false
	})
	// Later, B removes the heart; A follows.
	time.Sleep(5 * time.Millisecond)
	if _, err := b.Like(b.ArtistID(), find(b, onA.Hash).ID, false, false); err != nil {
		t.Fatal(err)
	}
	waitFor("A sees B's unlike", func() bool { a.applyShared(); return !find(a, onA.Hash).Liked })
	// B renames it; A follows. Then A deletes it; B follows.
	cur := b.Playlists()[0]
	time.Sleep(5 * time.Millisecond)
	if _, err := b.EditPlaylist(cur.ID, cur.Revision, "Late drive", cur.Tracks, false); err != nil {
		t.Fatal(err)
	}
	waitFor("A sees the rename", func() bool { a.applyShared(); ps := a.Playlists(); return len(ps) == 1 && ps[0].Name == "Late drive" })
	time.Sleep(5 * time.Millisecond)
	if err := a.RemovePlaylist(pl.ID, false); err != nil {
		t.Fatal(err)
	}
	waitFor("B sees the delete", func() bool { b.applyShared(); return len(b.Playlists()) == 0 })
	// Both songs are still on both devices, and the files are untouched.
	if len(a.Locals()) != 2 || len(b.Locals()) != 2 {
		t.Fatal("a song went missing")
	}
	if again, _ := b.SyncLibrary(ctx); again != 0 {
		t.Fatal("adopted twice")
	}
}
