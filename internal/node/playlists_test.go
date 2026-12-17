package node

import "testing"

func TestPrivatePlaylistKeepsOrderAndSavedTracks(t *testing.T) {
	n := openTestNode(t)
	a, b := PlaylistTrack{"artist-a", "one"}, PlaylistTrack{"artist-b", "two"}
	n.library = []LibraryItem{{Artist: a.Artist, Track: a.Track}, {Artist: b.Artist, Track: b.Track}}
	if err := n.saveLibrary(); err != nil {
		t.Fatal(err)
	}
	if _, err := n.SavePlaylist("x", []PlaylistTrack{{"artist-a", "not-saved"}}, false); err == nil {
		t.Fatal("unsaved references accepted")
	}
	if p, err := n.SavePlaylist("Preview", []PlaylistTrack{b, a}, true); err != nil || p.ID != "" || len(n.Playlists()) != 0 {
		t.Fatal("dry run created a playlist", err)
	}
	p, err := n.SavePlaylist(" A set ", []PlaylistTrack{b, a, b}, false)
	if err != nil {
		t.Fatal(err)
	}
	open, err := Open(Options{Dir: n.dir})
	if err != nil {
		t.Fatal(err)
	}
	got := open.Playlists()
	if len(got) != 1 || got[0].ID != p.ID || got[0].Name != "A set" || len(got[0].Tracks) != 3 || got[0].Tracks[0] != b || got[0].Tracks[1] != a || got[0].Tracks[2] != b {
		t.Fatalf("wrong playlist %#v", got)
	}
	got[0].Tracks[0] = a
	if open.Playlists()[0].Tracks[0] != b {
		t.Fatal("response mutated host state")
	}
	if err := open.RemovePlaylist(p.ID, false); err != nil {
		t.Fatal(err)
	}
	if len(open.Playlists()) != 0 || len(open.Library()) != 2 {
		t.Fatal("deletion did not preserve Library")
	}
}

func TestEditPlaylistRevisionAndOrderedSubset(t *testing.T) {
	n := openTestNode(t)
	a, b := PlaylistTrack{"artist-a", "one"}, PlaylistTrack{"artist-b", "two"}
	n.library = []LibraryItem{{Artist: a.Artist, Track: a.Track}, {Artist: b.Artist, Track: b.Track}}
	p, err := n.SavePlaylist("Original", []PlaylistTrack{b, a, b}, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := n.EditPlaylist(p.ID, p.Revision, "Extra", []PlaylistTrack{a, a}, false); err == nil {
		t.Fatal("inserted duplicate")
	}
	if _, err := n.EditPlaylist(p.ID, p.Revision, "Preview", []PlaylistTrack{a, b}, true); err != nil || n.Playlists()[0].Name != "Original" {
		t.Fatal("dry run persisted", err)
	}
	edit, err := n.EditPlaylist(p.ID, p.Revision, "Edited", []PlaylistTrack{a, b}, false)
	if err != nil || edit.Revision != p.Revision+1 {
		t.Fatal("edit failed", err)
	}
	if _, err := n.EditPlaylist(p.ID, p.Revision, "Stale", []PlaylistTrack{b}, false); err == nil {
		t.Fatal("accepted stale revision")
	}
	reopened, err := Open(Options{Dir: n.dir})
	if err != nil {
		t.Fatal(err)
	}
	list := reopened.Playlists()[0]
	if list.Name != "Edited" || len(list.Tracks) != 2 || list.Tracks[0] != a || list.Tracks[1] != b {
		t.Fatalf("wrong persisted order: %+v", list)
	}
}

func TestAppendPlaylistTrackRequiresSavedSameRevision(t *testing.T) {
	n := openTestNode(t)
	a, b := PlaylistTrack{"a", "t1"}, PlaylistTrack{"b", "t2"}
	n.library = []LibraryItem{{Artist: a.Artist, Track: a.Track}, {Artist: b.Artist, Track: b.Track}}
	p, err := n.SavePlaylist("Queue", []PlaylistTrack{a}, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := n.AppendPlaylistTrack(p.ID, p.Revision, PlaylistTrack{"other", "not-saved"}, false); err == nil {
		t.Fatal("allowed unsaved track")
	}
	if _, err := n.AppendPlaylistTrack(p.ID, p.Revision, b, true); err != nil || len(n.Playlists()[0].Tracks) != 1 {
		t.Fatal("dry run", err)
	}
	next, err := n.AppendPlaylistTrack(p.ID, p.Revision, b, false)
	if err != nil || next.Revision != p.Revision+1 || len(next.Tracks) != 2 || next.Tracks[0] != a || next.Tracks[1] != b {
		t.Fatalf("append: %+v %v", next, err)
	}
	if _, err := n.AppendPlaylistTrack(p.ID, p.Revision, b, false); err == nil {
		t.Fatal("allowed stale append")
	}
	open, err := Open(Options{Dir: n.dir})
	if err != nil {
		t.Fatal(err)
	}
	if open.Playlists()[0].Tracks[1] != b {
		t.Fatal("append order not persisted")
	}
}
