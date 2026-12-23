package node

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"testing"

	"github.com/apv022/ares/internal/record"
)

// A song saved before 0.1.42 with a cover cut from a video picture (black bars above and
// below, grey at the sides) gets a cover that fills the square, once; a clean cover stays.
func TestRepairCovers(t *testing.T) {
	n := openTestNode(t)
	ctx := context.Background()
	barred := image.NewRGBA(image.Rect(0, 0, 360, 360))
	for y := 0; y < 360; y++ {
		for x := 0; x < 360; x++ {
			c := color.RGBA{0, 0, 0, 255}
			if y >= 60 && y < 300 {
				c = color.RGBA{70, 70, 70, 255}
				if x >= 60 && x < 300 {
					c = color.RGBA{uint8(x), uint8(y), 200, 255}
				}
			}
			barred.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	jpeg.Encode(&buf, barred, &jpeg.Options{Quality: 90})
	hash, size, err := n.blobs.Put(ctx, bytes.NewReader(buf.Bytes()), "cover.jpg", 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	lt := importFixture(t, n, "beep.wav", beepWAV(t))
	lf := n.folder()
	lf.mu.Lock()
	for i := range lf.local {
		if lf.local[i].ID == lt.ID {
			lf.local[i].Artwork = &record.Media{Hash: hash, Type: "image/jpeg", Size: size}
		}
	}
	lf.mu.Unlock()
	if got := n.RepairCovers(ctx); got != 1 {
		t.Fatalf("repaired %d covers, want 1", got)
	}
	after := n.localByID(lt.ID).Artwork
	f, _, err := n.blobs.Open(ctx, after.Hash)
	if err != nil {
		t.Fatal(err)
	}
	img, err := jpeg.Decode(f)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	if d := img.Bounds().Dx(); d > 250 || d < 230 {
		t.Fatalf("repaired cover is %d px, want about 240", d)
	}
	if n.RepairCovers(ctx) != 0 {
		t.Fatal("repaired twice")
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
