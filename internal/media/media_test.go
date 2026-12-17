package media

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestSniffAndDurationOfFixtures(t *testing.T) {
	cases := []struct {
		file, typ string
		ms        int64 // 0: unknown is fine
	}{
		{"first-light.ogg", "audio/ogg", 12000},
		{"harbor-drift.mp3", "audio/mpeg", 0},
		{"low-tide.flac", "audio/flac", 6000},
		{"beep.wav", "audio/wav", 2000},
	}
	for _, c := range cases {
		data, err := os.ReadFile(filepath.Join("..", "..", "fixtures", "audio", c.file))
		if err != nil {
			t.Fatal(err)
		}
		typ, err := SniffAudio(data[:64])
		if err != nil || typ != c.typ {
			t.Fatalf("%s: %q %v", c.file, typ, err)
		}
		got := DurationMS(typ, bytes.NewReader(data), int64(len(data)))
		if c.ms != 0 && (got < c.ms-100 || got > c.ms+100) {
			t.Fatalf("%s: duration %d, want about %d", c.file, got, c.ms)
		}
	}
}

func TestSniffRefusesNonAudio(t *testing.T) {
	for _, head := range [][]byte{
		[]byte("<!doctype html><script>alert(1)</script>"),
		[]byte("\x7fELF\x02\x01\x01"),
		[]byte("PK\x03\x04zipfile"),
		{0xFF, 0xF1, 0x50, 0x80}, // AAC ADTS is not accepted as MPEG
	} {
		if typ, err := SniffAudio(head); err == nil {
			t.Fatalf("accepted %q as %s", head, typ)
		}
	}
}

func TestSniffImage(t *testing.T) {
	var b bytes.Buffer
	_ = png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 8, 8)))
	if typ, err := SniffImage(bytes.NewReader(b.Bytes())); err != nil || typ != "image/png" {
		t.Fatalf("%q %v", typ, err)
	}
	b.Reset()
	_ = png.Encode(&b, image.NewGray(image.Rect(0, 0, 5000, 2)))
	if _, err := SniffImage(bytes.NewReader(b.Bytes())); err == nil {
		t.Fatal("oversized image accepted")
	}
	if _, err := SniffImage(bytes.NewReader([]byte("<svg onload=alert(1)>"))); err == nil {
		t.Fatal("svg accepted")
	}
}
