package media

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"testing"
)

func testJPEG(t *testing.T, w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{uint8(x), 40, uint8(y), 255})
		}
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestSquareCover(t *testing.T) {
	out, err := SquareCover(testJPEG(t, 320, 180), 100)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(out))
	if err != nil || cfg.Width != 100 || cfg.Height != 100 {
		t.Fatal(cfg, err)
	}
	// A 1x1 lossy WebP, the format yt-dlp writes most thumbnails in.
	webp, _ := base64.StdEncoding.DecodeString("UklGRiQAAABXRUJQVlA4IBgAAAAwAQCdASoBAAEAAwA0JaQAA3AA/vuUAAA=")
	if _, err := SquareCover(webp, 100); err != nil {
		t.Fatal("webp", err)
	}
	if _, err := SquareCover([]byte("not a picture"), 100); err == nil {
		t.Fatal("accepted junk")
	}
}

func TestReadPicture(t *testing.T) {
	pic := testJPEG(t, 8, 8)
	// FLAC: STREAMINFO-free minimal stream with one PICTURE block marked last.
	var body bytes.Buffer
	be := func(v uint32) { _ = binary.Write(&body, binary.BigEndian, v) }
	be(3)
	be(10)
	body.WriteString("image/jpeg")
	be(0)
	be(8)
	be(8)
	be(24)
	be(0)
	be(uint32(len(pic)))
	body.Write(pic)
	flac := []byte("fLaC")
	l := body.Len()
	flac = append(flac, 0x80|6, byte(l>>16), byte(l>>8), byte(l))
	flac = append(flac, body.Bytes()...)
	if got := ReadPicture("audio/flac", bytes.NewReader(flac)); !bytes.Equal(got, pic) {
		t.Fatal("flac picture not found")
	}
	// ID3v2.3 APIC frame.
	frame := append([]byte{0}, []byte("image/jpeg\x00")...)
	frame = append(frame, 3)
	frame = append(frame, []byte("cover\x00")...)
	frame = append(frame, pic...)
	var tag bytes.Buffer
	tag.WriteString("APIC")
	_ = binary.Write(&tag, binary.BigEndian, uint32(len(frame)))
	tag.Write([]byte{0, 0})
	tag.Write(frame)
	size := tag.Len()
	mp3 := append([]byte("ID3\x03\x00\x00"), putSyncsafe(size)...)
	mp3 = append(mp3, tag.Bytes()...)
	if got := ReadPicture("audio/mpeg", bytes.NewReader(mp3)); !bytes.Equal(got, pic) {
		t.Fatal("id3 picture not found")
	}
	if ReadPicture("audio/wav", bytes.NewReader(mp3)) != nil {
		t.Fatal("wav has no pictures")
	}
}

// A YouTube video picture of a song: a square cover with black bars above and below and grey
// bars at the sides, as in APV's "hope" (Dec 23). The cover comes out without the bars. A
// plain cover with a small motif keeps its whole frame.
func TestSquareCoverDropsVideoBars(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 480, 360))
	for y := 0; y < 360; y++ {
		for x := 0; x < 480; x++ {
			c := color.RGBA{0, 0, 0, 255} // black bars
			if y >= 45 && y < 315 {
				c = color.RGBA{70, 70, 70, 255} // grey bars
				if x >= 105 && x < 375 {
					c = color.RGBA{uint8(x), uint8(y), 200, 255} // the cover: 270 x 270
				}
			}
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatal(err)
	}
	out, err := SquareCover(buf.Bytes(), 1000)
	if err != nil {
		t.Fatal(err)
	}
	got, err := jpeg.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	if d := got.Bounds().Dx(); d < 262 || d > 272 {
		t.Fatalf("cover is %d px, want about 270", d)
	}
	for _, p := range []image.Point{{2, 2}, {got.Bounds().Dx() - 3, 2}, {2, got.Bounds().Dy() - 3}} {
		r, g, b, _ := got.At(p.X, p.Y).RGBA()
		if b>>8 < 150 || (r>>8 < 20 && g>>8 < 20) && b>>8 < 150 {
			t.Fatalf("corner %v is a bar (%d %d %d)", p, r>>8, g>>8, b>>8)
		}
	}
	// Run again on the stored square, as the repair of saved songs does: unchanged size.
	again, _ := SquareCover(out, 1000)
	if a, _ := jpeg.Decode(bytes.NewReader(again)); a.Bounds().Dx() < got.Bounds().Dx()-6 {
		t.Fatalf("a clean cover was trimmed again: %d", a.Bounds().Dx())
	}
	// A white cover with a small dark motif keeps its frame.
	plain := image.NewRGBA(image.Rect(0, 0, 600, 600))
	for y := 0; y < 600; y++ {
		for x := 0; x < 600; x++ {
			c := color.RGBA{255, 255, 255, 255}
			if x > 250 && x < 350 && y > 280 && y < 320 {
				c = color.RGBA{10, 10, 10, 255}
			}
			plain.Set(x, y, c)
		}
	}
	buf.Reset()
	jpeg.Encode(&buf, plain, nil)
	out, _ = SquareCover(buf.Bytes(), 1000)
	if p, _ := jpeg.Decode(bytes.NewReader(out)); p.Bounds().Dx() != 600 {
		t.Fatalf("a plain cover was cropped to %d px", p.Bounds().Dx())
	}
}
