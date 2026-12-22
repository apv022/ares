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
