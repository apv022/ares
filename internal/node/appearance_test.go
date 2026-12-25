package node

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The accent colour chosen on one device shows on the others and stays after a restart.
func TestAccentOnEveryDevice(t *testing.T) {
	ctx := context.Background()
	roots := map[string]string{}
	nodes := map[string]*Node{}
	for _, who := range []string{"homelab", "phone"} {
		root := filepath.Join(t.TempDir(), who)
		lib := filepath.Join(root, "Ares", "Music")
		_ = os.MkdirAll(lib, 0o700)
		n := openTestNode(t)
		if _, err := n.SetLocalPaths(&lib, nil); err != nil {
			t.Fatal(err)
		}
		roots[who], nodes[who] = root, n
	}
	if a := nodes["phone"].Appearance(); a.Accent != "" {
		t.Fatalf("a new Ares has accent %q", a.Accent)
	}
	if _, err := nodes["homelab"].SetAccent("#70c9ff"); err != nil {
		t.Fatal(err)
	}
	if _, err := nodes["homelab"].SetAccent("not a colour"); err == nil {
		t.Fatal("a bad colour was taken")
	}
	time.Sleep(50 * time.Millisecond)
	solCopy(t, roots["homelab"], roots["phone"], false)
	_, _ = nodes["phone"].SyncLibrary(ctx)
	if a := nodes["phone"].Appearance(); a.Accent != "#70c9ff" {
		t.Fatalf("the phone's accent after a sync: %q", a.Accent)
	}
	// Changed on the phone later: the homelab follows; a reopened Ares keeps it.
	time.Sleep(10 * time.Millisecond)
	if _, err := nodes["phone"].SetAccent(""); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	solCopy(t, roots["phone"], roots["homelab"], false)
	_, _ = nodes["homelab"].SyncLibrary(ctx)
	if a := nodes["homelab"].Appearance(); a.Accent != "" || a.T.IsZero() {
		t.Fatalf("the homelab after the phone went back to the default: %+v", a)
	}
	again, err := Open(Options{Dir: nodes["homelab"].dir})
	if err != nil {
		t.Fatal(err)
	}
	if a := again.Appearance(); a.Accent != "" || a.T.IsZero() {
		t.Fatalf("after a restart: %+v", a)
	}
}
