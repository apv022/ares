package media

import (
	"bytes"
	"os"
	"testing"
)

func TestReadOggTags(t *testing.T) {
	src, err := os.ReadFile("../../fixtures/audio/first-light.ogg")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ReadTags("audio/ogg", bytes.NewReader(src)); err != nil {
		t.Fatalf("fixture's own comment header: %v", err)
	}
	b, err := WithOggComments(src, "TITLE=First Light", "ARTIST=Sana", "GENRE=Ambient", "LYRICS=[00:01.00]Morning line\n[00:03.00]Second line", "R128_TRACK_GAIN=-512")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := SniffAudio(b[:64]); err != nil {
		t.Fatal("rewritten file no longer sniffs as audio")
	}
	tags, err := ReadTags("audio/ogg", bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	if tags.Title != "First Light" || tags.Artist != "Sana" || tags.Genre != "Ambient" || tags.Lyrics != "[00:01.00]Morning line\n[00:03.00]Second line" {
		t.Fatalf("ogg tags: %+v", tags)
	}
	if _, err := ReadTags("audio/ogg", bytes.NewReader([]byte("OggS\x01garbage................................"))); err == nil {
		t.Fatal("accepted a bad Ogg page")
	}
}

func TestReadID3Tags(t *testing.T) {
	src, err := os.ReadFile("../../fixtures/audio/harbor-drift.mp3")
	if err != nil {
		t.Fatal(err)
	}
	b := WithID3(src, map[string]string{"TIT2": "Harbor Drift", "TPE1": "Glass Harbor", "TALB": "Tide", "TRCK": "3/9", "TCON": "Ambient",
		"USLT": "First line\r\nSecond line", "TXXX:REPLAYGAIN_TRACK_GAIN": "-6.50 dB"})
	tags, err := ReadTags("audio/mpeg", bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	if tags.Title != "Harbor Drift" || tags.Artist != "Glass Harbor" || tags.Album != "Tide" || tags.TrackNumber != 3 || tags.Genre != "Ambient" ||
		tags.Lyrics != "First line\nSecond line" || !tags.HasGain || tags.TrackGainDB != -6.5 {
		t.Fatalf("id3 tags: %+v", tags)
	}
	// UTF-16 with a BOM (ID3v2.3 style encoding 1) in a text frame.
	frame := []byte{1, 0xff, 0xfe, 'H', 0, 'i', 0}
	if got := id3Text(frame); got != "Hi" {
		t.Fatalf("utf-16 text %q", got)
	}
	if _, err := ReadTags("audio/mpeg", bytes.NewReader([]byte("not an id3 tag"))); err == nil {
		t.Fatal("read tags without an ID3 header")
	}
	if _, err := ReadTags("audio/wav", bytes.NewReader(src)); err == nil {
		t.Fatal("WAV has no tag reader")
	}
}
