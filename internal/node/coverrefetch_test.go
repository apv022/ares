package node

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/apv022/ares/internal/media"
)

// Songs saved up to 0.1.47 kept a cover cut on all sides (APV's "Eye in the Sky", Dec 23).
// The repair fetches each one again from its source and puts it, whole, in the library and in
// the file; the audio stays the same. Offline, it waits for the next start. Made-up pictures.
func TestRefetchCovers(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("no ffmpeg")
	}
	t.Setenv("SOL_FILES", t.TempDir())
	n := openTestNode(t)
	// YouTube Music doesn't answer here, so the video's own picture is used.
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "no", 500) }))
	defer down.Close()
	n.ytmURL = down.URL + "/"
	song, _ := os.ReadFile("../../fixtures/audio/youtube-style.m4a")
	dir := t.TempDir()
	sub := filepath.Join(dir, "Band - Album")
	_ = os.MkdirAll(sub, 0o700)
	_ = os.WriteFile(filepath.Join(sub, "01 fixtureAAAA.m4a"), song, 0o600)
	writeTestJPEG(t, filepath.Join(sub, "01 fixtureAAAA.jpg"), 300, 300) // the cut copy
	_ = os.WriteFile(filepath.Join(sub, "01 fixtureAAAA.info.json"), []byte(`{"id":"fixtureAAAA","title":"Made Up","artist":"Band","album":"Album","track_number":1}`), 0o600)
	id, err := n.importDownloaded(context.Background(), dir, "youtube:fixtureAAAA", "")
	if err != nil {
		t.Fatal(err)
	}
	before := *n.localByID(id)
	p := filepath.Join(n.LibraryDir(), before.Path)
	orig := mustRead(t, p)
	// Offline: nothing changes, and the repair runs again next time.
	n.thumbFake = func(string) ([]byte, error) { return nil, errors.New("offline") }
	if got := n.RefetchCovers(context.Background()); got != 0 {
		t.Fatalf("offline: %d", got)
	}
	if _, err := os.Stat(n.path(coverRefetchMark)); err == nil {
		t.Fatal("marked done while offline")
	}
	// The video's picture: a 16:9 frame with the square cover, teal with a gold border at its
	// very edge, between black side bars.
	frame := image.NewRGBA(image.Rect(0, 0, 1280, 720))
	for y := 0; y < 720; y++ {
		for x := 0; x < 1280; x++ {
			c := color.RGBA{0, 0, 0, 255}
			if x >= 280 && x < 1000 {
				c = color.RGBA{40, 140, 150, 255}
				if x < 300 || x >= 980 || y < 20 || y >= 700 {
					c = color.RGBA{230, 200, 120, 255}
				}
			}
			frame.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	_ = jpeg.Encode(&buf, frame, &jpeg.Options{Quality: 92})
	var asked []string
	n.thumbFake = func(raw string) ([]byte, error) {
		asked = append(asked, raw)
		if strings.HasSuffix(raw, "/fixtureAAAA/maxresdefault.jpg") {
			return buf.Bytes(), nil
		}
		return nil, errors.New("not found")
	}
	if got := n.RefetchCovers(context.Background()); got != 1 {
		t.Fatalf("fixed %d covers (asked %v)", got, asked)
	}
	after := n.localByID(id)
	if after == nil || after.Artwork == nil || after.Artwork.Hash == before.Artwork.Hash || after.Path != before.Path {
		t.Fatalf("library entry: %+v", after)
	}
	f, _, err := n.blobs.Open(context.Background(), after.Artwork.Hash)
	if err != nil {
		t.Fatal(err)
	}
	stored, _ := io.ReadAll(f)
	f.Close()
	img, err := jpeg.Decode(bytes.NewReader(stored))
	if err != nil || img.Bounds().Dx() != 720 || img.Bounds().Dy() != 720 {
		t.Fatalf("stored cover: %v %v", img.Bounds(), err)
	}
	for _, pt := range []image.Point{{5, 360}, {714, 360}, {360, 5}, {360, 714}} {
		if r, g, _, _ := img.At(pt.X, pt.Y).RGBA(); r>>8 < 180 || g>>8 < 160 {
			t.Fatalf("the cover's border is cut at %v", pt)
		}
	}
	tags, _ := media.ReadMP4Tags(mustRead(t, p))
	if !bytes.Equal(tags.Cover, stored) {
		t.Fatalf("the file's own cover wasn't replaced (%d bytes, stored %d, %q)", len(tags.Cover), len(stored), tags.Title)
	}
	o := filepath.Join(t.TempDir(), "orig.m4a")
	_ = os.WriteFile(o, orig, 0o600)
	if audioMD5(t, p) != audioMD5(t, o) {
		t.Fatal("the audio changed")
	}
	if h, _, _ := hashFile(p); h != n.localByID(id).Hash {
		t.Fatal("hash not taken again")
	}
	if n.RefetchCovers(context.Background()) != 0 {
		t.Fatal("ran twice")
	}
}
func beepWAV(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile("../../fixtures/audio/beep.wav")
	if err != nil {
		t.Fatal(err)
	}
	return b
}
