package node

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// A host with Node (or Deno, or Bun) gives yt-dlp that runtime for YouTube's challenges
// instead of the bundled QuickJS; without one, QuickJS as before.
func TestFasterJavaScriptRuntimeWhenTheHostHasOne(t *testing.T) {
	n := openTestNode(t)
	bin := t.TempDir()
	n.bundled = filepath.Join(bin, "helper")
	n.jsRuntime = filepath.Join(bin, "qjs")
	// The stand-in helper accepts node only.
	_ = os.WriteFile(n.bundled, []byte("#!/bin/sh\nfor a; do :; done\ncase \"$a\" in */node) echo ok node-22.0.0 ;; *) echo 'AssertionError: not supported' >&2; exit 1 ;; esac\n"), 0o700)
	t.Setenv("PATH", bin)
	if got := n.FindFastJS(context.Background()); got == "" || n.JSRuntimeName() != "quickjs" {
		t.Fatalf("no runtime on the host: %q %q", got, n.JSRuntimeName())
	}
	if !slices.Contains(n.jsRuntimeArgs(), "quickjs:"+n.jsRuntime) {
		t.Fatal(n.jsRuntimeArgs())
	}
	for _, name := range []string{"deno", "node"} {
		_ = os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"), 0o700)
	}
	got := n.FindFastJS(context.Background())
	if n.JSRuntimeName() != "node" || !slices.Contains(n.jsRuntimeArgs(), "node:"+filepath.Join(bin, "node")) {
		t.Fatalf("deno refused, node accepted: %q %v", got, n.jsRuntimeArgs())
	}
}
