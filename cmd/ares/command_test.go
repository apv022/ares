package main

import (
	"io"
	"log"
	"os"
	"path/filepath"
	"testing"
)

// After Sol updates Ares, the next start brings ~/.local/bin/ares to the same build; a
// command that isn't Ares, or a link someone made, is left alone.
func TestRefreshCommand(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	bin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(bin, "ares")
	logger := log.New(io.Discard, "", 0)
	self, _ := os.Executable()
	want, _ := fileSum(self)
	// An older Ares: replaced.
	if err := os.WriteFile(dst, []byte("old build of github.com/apv022/ares"), 0o755); err != nil {
		t.Fatal(err)
	}
	refreshCommand(logger)
	if got, _ := fileSum(dst); got != want {
		t.Fatal("the old ares command wasn't updated")
	}
	if info, _ := os.Stat(dst); info.Mode().Perm() != 0o755 {
		t.Fatal(info.Mode())
	}
	// Something else named ares: kept.
	if err := os.WriteFile(dst, []byte("#!/bin/sh\necho mine\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	refreshCommand(logger)
	if b, _ := os.ReadFile(dst); string(b) != "#!/bin/sh\necho mine\n" {
		t.Fatal("replaced a command that isn't Ares")
	}
	// A link: kept.
	os.Remove(dst)
	target := filepath.Join(home, "elsewhere")
	_ = os.WriteFile(target, []byte("github.com/apv022/ares"), 0o755)
	if err := os.Symlink(target, dst); err != nil {
		t.Fatal(err)
	}
	refreshCommand(logger)
	if b, _ := os.ReadFile(target); string(b) != "github.com/apv022/ares" {
		t.Fatal("followed a link")
	}
}
