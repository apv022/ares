package node

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/apv022/ares/internal/browsertest"
)

// publishTones publishes two of the CC0 test tones under a demo artist.
func publishTones(t *testing.T, n *Node) {
	t.Helper()
	ctx := context.Background()
	if _, err := n.Call(ctx, "ares.set", []byte(`{"mode":"creator"}`), false); err != nil {
		t.Fatal(err)
	}
	name, bio, yes := "Low Tide Tapes", "Test tones made for Ares (CC0). Replace them with your own music.", true
	cover, err := os.Open("../../fixtures/art/cover.png")
	if err != nil {
		t.Fatal(err)
	}
	art, err := n.UploadArtwork(ctx, cover, "cover.png")
	cover.Close()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := n.SetProfile(ProfileInput{Name: &name, Bio: &bio, Artwork: &art.Hash, Discoverable: &yes}); err != nil {
		t.Fatal(err)
	}
	for _, f := range []struct{ file, title string }{{"low-tide.flac", "Low Tide"}, {"vbr.mp3", "Harbor Bell"}} {
		data, err := os.ReadFile(filepath.Join("../../fixtures/audio", f.file))
		if err != nil {
			t.Fatal(err)
		}
		tr, err := n.UploadAudio(ctx, bytes.NewReader(data), f.file)
		if err != nil {
			t.Fatal(err)
		}
		args, _ := json.Marshal(map[string]any{"id": tr.ID, "title": f.title, "visibility": "published", "rights": "CC0 1.0",
			"credits": []map[string]string{{"name": "Ares fixtures", "role": "composer"}}})
		if _, err := n.Call(ctx, "ares.track_edit", args, false); err != nil {
			t.Fatal(err)
		}
	}
}

func TestShareExportPlaysWithoutAres(t *testing.T) {
	n := openTestNode(t)
	ctx := context.Background()
	if _, err := n.ExportShareTo(ctx, filepath.Join(t.TempDir(), "page")); err == nil {
		t.Fatal("nothing published yet")
	}
	publishTones(t, n)
	dir := os.Getenv("ARES_SHARE_OUT")
	if dir == "" {
		dir = filepath.Join(t.TempDir(), "page")
	} else {
		_ = os.RemoveAll(dir)
	}
	out, err := n.ExportShareTo(ctx, dir)
	if err != nil || out["tracks"] != 2 {
		t.Fatal(out, err)
	}
	page, err := os.ReadFile(filepath.Join(dir, "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Low Tide Tapes", "Low Tide", "Harbor Bell", "CC0 1.0", `<audio controls`, `media/`} {
		if !strings.Contains(string(page), want) {
			t.Fatalf("page lacks %q", want)
		}
	}
	if strings.Contains(string(page), "<script") || strings.Contains(string(page), "/api/") {
		t.Fatal("the share page must be static: no scripts, no app routes")
	}
	files, _ := filepath.Glob(filepath.Join(dir, "media", "*"))
	if len(files) != 3 { // two tracks and the cover
		t.Fatal(files)
	}
	if _, err := n.ExportShareTo(ctx, dir); err == nil {
		t.Fatal("never writes over an existing folder")
	}
	// Any static host: here, a plain file server. A browser plays the first track.
	exe := browsertest.Executable()
	if exe == "" || testing.Short() {
		return
	}
	srv := httptest.NewServer(http.FileServer(http.Dir(dir)))
	defer srv.Close()
	bctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	b, err := browsertest.Launch(bctx, exe)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	for _, size := range []struct {
		name string
		w, h int
	}{{"phone", 390, 844}, {"desktop", 1100, 760}} {
		p, err := b.NewPage(bctx, size.w, size.h, size.name == "phone")
		if err != nil {
			t.Fatal(err)
		}
		if err := p.Go(bctx, srv.URL+"/"); err != nil {
			t.Fatal(err)
		}
		if err := p.WaitFor(bctx, `document.querySelectorAll('audio').length===2 && document.querySelector('.hero img').naturalWidth>0`, 8*time.Second); err != nil {
			t.Fatal(err, p.Errors)
		}
		if err := p.Eval(bctx, `document.querySelector('audio').play()`, nil); err != nil {
			t.Fatal(err)
		}
		if err := p.WaitFor(bctx, `document.querySelector('audio').currentTime>0.3`, 8*time.Second); err != nil {
			t.Fatal("did not play", err, p.Errors)
		}
		if shots := os.Getenv("ARES_SHOTS"); shots != "" {
			_ = p.Screenshot(bctx, filepath.Join(shots, "share-"+size.name+".png"))
		}
	}
}
