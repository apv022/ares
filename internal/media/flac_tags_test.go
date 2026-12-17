package media

import (
	"bytes"
	"encoding/binary"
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
