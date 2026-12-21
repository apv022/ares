package media

import (
	"bytes"
	"encoding/binary"
	"os"
	"strings"
	"testing"
)

func commentBlock(entries ...string) []byte {
	var buf []byte
	buf = binary.LittleEndian.AppendUint32(buf, 0)
	buf = binary.LittleEndian.AppendUint32(buf, uint32(len(entries)))
	for _, entry := range entries {
		buf = binary.LittleEndian.AppendUint32(buf, uint32(len(entry)))
		buf = append(buf, entry...)
	}
	return buf
}

func wrapComments(b []byte, last bool) []byte {
	typ := byte(4)
	if last {
		typ |= 128
	}
	n := len(b)
	return append([]byte{typ, byte(n >> 16), byte(n >> 8), byte(n)}, b...)
}

func TestReadFLACTags(t *testing.T) {
	for _, case_ := range []struct {
		entries []string
		want    FLACTags
	}{
		{[]string{"TiTlE=Sunrise", "ARTIST=Élan", "ALBUM=My Album", "TRACKNUMBER=02/9"}, FLACTags{Title: "Sunrise", Artist: "Élan", Album: "My Album", TrackNumber: 2}},
		{[]string{"TITLE=one", "title=two", "TITLE=three", "ARTIST=Bad\xff", "ALBUM=bad\u202e", "TRACKNUMBER=1000"}, FLACTags{}},
		{[]string{"ALBUM= " + strings.Repeat("a", 121), "TITLE=hello\n", "TRACKNUMBER=0"}, FLACTags{}},
	} {
		r := bytes.NewReader(append([]byte("fLaC"), wrapComments(commentBlock(case_.entries...), true)...))
		got, err := ReadFLACTags(r)
		if err != nil || got != case_.want {
			t.Fatalf("%#v %v; want %#v", got, err, case_.want)
		}
	}
}
func TestReadFLACMalformed(t *testing.T) {
	valid := commentBlock("ARTIST=A")
	for _, input := range [][]byte{
		[]byte("not flac"), append([]byte("fLaC"), wrapComments(valid, true)[:9]...),
		append(append([]byte("fLaC"), wrapComments(valid, false)...), wrapComments(valid, true)...),
		append([]byte("fLaC"), wrapComments(append(bytes.Clone(valid), 0), true)...),
		append([]byte("fLaC"), 0x84, 0x0f, 0xff, 0xff),
	} {
		if tags, err := ReadFLACTags(bytes.NewReader(input)); err == nil || tags != (FLACTags{}) {
			t.Fatalf("malformed metadata accepted: %#v, %v", tags, err)
		}
	}
}

func TestReadFLACLyrics(t *testing.T) {
	for _, c := range []struct {
		entries []string
		want    string
	}{
		{[]string{"LYRICS=line one\r\nline two"}, "line one\nline two"},
		{[]string{"UNSYNCEDLYRICS=[00:01.00]timed"}, "[00:01.00]timed"},
		{[]string{"LYRICS=bad\x07bell"}, ""},
		{[]string{"LYRICS=first", "LYRICS=second"}, ""},
		{[]string{"LYRICS=" + strings.Repeat("a", 17<<10)}, ""},
	} {
		got, err := ReadFLACTags(bytes.NewReader(append([]byte("fLaC"), wrapComments(commentBlock(c.entries...), true)...)))
		if err != nil || got.Lyrics != c.want {
			t.Fatalf("%q: got %q, %v", c.entries[0][:min(len(c.entries[0]), 30)], got.Lyrics, err)
		}
	}
}

func TestWithFLACCommentsKeepsAudio(t *testing.T) {
	data, err := os.ReadFile("../../fixtures/audio/low-tide.flac")
	if err != nil {
		t.Fatal(err)
	}
	out, err := WithFLACComments(data, "TITLE=Low Tide", "LYRICS=hello")
	if err != nil {
		t.Fatal(err)
	}
	tags, err := ReadFLACTags(bytes.NewReader(out))
	if err != nil || tags.Title != "Low Tide" || tags.Lyrics != "hello" {
		t.Fatalf("%+v %v", tags, err)
	}
	if typ, _ := SniffAudio(out); typ != "audio/flac" {
		t.Fatalf("sniffed %q", typ)
	}
	if _, err := WithFLACComments([]byte("nope"), "A=b"); err == nil {
		t.Fatal("accepted non-FLAC")
	}
}

func TestReadFLACGenreAndGain(t *testing.T) {
	src, err := os.ReadFile("../../fixtures/audio/low-tide.flac")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		entries []string
		genre   string
		gain    float64
		has     bool
	}{
		{[]string{"GENRE=Ambient", "REPLAYGAIN_TRACK_GAIN=-7.25 dB"}, "Ambient", -7.25, true},
		{[]string{"replaygain_track_gain=+1.50 dB"}, "", 1.5, true},
		{[]string{"REPLAYGAIN_TRACK_GAIN=loud"}, "", 0, false},
		{[]string{"REPLAYGAIN_TRACK_GAIN=-90 dB"}, "", 0, false},
		{[]string{"GENRE=A", "GENRE=B"}, "", 0, false},
	} {
		b, err := WithFLACComments(src, c.entries...)
		if err != nil {
			t.Fatal(err)
		}
		tags, err := ReadFLACTags(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		if tags.Genre != c.genre || tags.HasGain != c.has || tags.TrackGainDB != c.gain {
			t.Fatalf("%v: got %+v", c.entries, tags)
		}
	}
}
