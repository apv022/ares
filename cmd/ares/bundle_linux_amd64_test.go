//go:build linux && amd64 && !android

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestIsolatedAudioPayload(t *testing.T) {
	dir := t.TempDir()
	p, err := installHelper(dir)
	if err != nil {
		t.Fatal(err)
	}
	if p == "" {
		if os.Getenv("ARES_REQUIRE_PAYLOAD") == "1" {
			t.Fatal("missing staged audio payload")
		}
		t.Skip("development build without helper")
	}
	run := func() {
		cmd := exec.Command(p, "-I", "-S", "-B", "-m", "yt_dlp", "--version")
		cmd.Dir = dir
		cmd.Env = []string{"PATH=", "PYTHONPATH=" + dir}
		out, err := cmd.CombinedOutput()
		if err != nil || strings.TrimSpace(string(out)) != "2026.12.12" {
			t.Fatalf("isolated helper failed: %s %v", out, err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "yt_dlp.py"), []byte("raise RuntimeError('unexpected external module')"), 0600); err != nil {
		t.Fatal(err)
	}
	run()
	for _, name := range []string{"python", "python._pth", "modules.zip", "NOTICES"} {
		file := filepath.Join(filepath.Dir(p), name)
		if err := os.WriteFile(file, []byte("damaged"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if repaired, err := installHelper(dir); err != nil || repaired != p {
		t.Fatal(repaired, err)
	}
	run()
}
