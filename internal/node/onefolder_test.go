package node

import (
	"os"
	"path/filepath"
	"testing"
)

// APV's devices before 0.1.41: the phone on the old "Areēs" folder, the Anchor on
// Areēs/Music, the laptop on Ares/Music. Under Sol every device now uses Sol Drive/Ares/Music,
// whatever an older version chose, and the old folders are left as they are.
func TestOneAresFolderUnderSol(t *testing.T) {
	root := t.TempDir()
	t.Setenv("SOL_FILES", root)
	old := filepath.Join(root, "Areēs", "Music")
	if err := os.MkdirAll(old, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(old, "kept.m4a"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(root, "Ares", "Music")
	for _, chosen := range []string{"", old, filepath.Join(root, "Areēs"), t.TempDir()} {
		n := openTestNode(t)
		n.sol = &filesFake{}
		if chosen != "" {
			n.mu.Lock()
			n.cfg.LibraryDir = chosen
			n.mu.Unlock()
		}
		if got := n.LibraryDir(); got != want {
			t.Fatalf("library folder chosen %q: got %s, want %s", chosen, got, want)
		}
	}
	if b, err := os.ReadFile(filepath.Join(old, "kept.m4a")); err != nil || string(b) != "old" {
		t.Fatalf("old folder changed: %v", err)
	}
}
