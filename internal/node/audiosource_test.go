package node

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// fakeSource is a source that knows one song and saves a fixture file for it.
type fakeSource struct {
	name, ref, why string
	finds, saves   int
	n              *Node
}

func (f *fakeSource) Name() string { return f.name }

func (f *fakeSource) Find(ctx context.Context, s *IndexSong) (string, string, error) {
	f.finds++
	return f.ref, f.why, nil
}

func (f *fakeSource) Save(ctx context.Context, ref string, s *IndexSong) (string, error) {
	f.saves++
	dir, err := os.MkdirTemp(f.n.dir, ".fake-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	b, err := os.ReadFile("../../fixtures/audio/low-tide.flac")
	if err != nil {
		return "", err
	}
	os.MkdirAll(filepath.Join(dir, "x"), 0o700)
	if err := os.WriteFile(filepath.Join(dir, "x", s.Title+".flac"), b, 0o600); err != nil {
		return "", err
	}
	return f.n.importDownloaded(ctx, dir, f.name+":"+ref, "")
}

// Playing an index song asks the sources in order: one that has no match is passed over, the
// first that has it saves the song, and the next play uses the saved file without asking.
func TestAudioSources(t *testing.T) {
	n := openTestNode(t)
	writeSeed(t, n)
	none := &fakeSource{name: "peer", why: "no peer has it", n: n}
	has := &fakeSource{name: "fake", ref: "item-1", n: n}
	unused := &fakeSource{name: "later", ref: "x", n: n}
	n.audioSources = []audioSource{none, has, unused}
	id := "b2222222-2222-4222-8222-222222222222"
	r, err := n.PlayIndexSong(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	l := n.localByID(r["track"])
	if l == nil || l.Source != "fake:item-1" || l.Recording != id {
		t.Fatalf("saved: %+v", l)
	}
	if none.finds != 1 || has.saves != 1 || unused.finds != 0 {
		t.Fatalf("asked: none %d, has %d saves, later %d", none.finds, has.saves, unused.finds)
	}
	again, err := n.PlayIndexSong(context.Background(), id)
	if err != nil || again["track"] != r["track"] || has.saves != 1 || none.finds != 1 {
		t.Fatalf("second play: %v %v (saves %d)", again, err, has.saves)
	}
	// No source has it: a plain reason, and nothing saved.
	n.audioSources = []audioSource{none}
	if _, err := n.PlayIndexSong(context.Background(), "c3333333-3333-4333-8333-333333333333"); err == nil {
		t.Fatal("a song no source has was saved")
	}
}
