package media

import (
	"os"
	"testing"
)

func TestMeasuredFiles(t *testing.T) {
	for _, tc := range []struct {
		path, codec string
		ms          int64
	}{{"audio/vbr.mp3", "MPEG Layer III", 3000}, {"audio/low-tide.flac", "FLAC", 6000}, {"audio/beep.wav", "PCM", 2000}, {"audio/first-light.ogg", "", 12000}, {"video-rejected.mp4", "", 0}} {
		t.Run(tc.path, func(t *testing.T) {
			f, e := os.Open("../../fixtures/" + tc.path)
			if e != nil {
				t.Fatal(e)
			}
			defer f.Close()
			st, _ := f.Stat()
			var b [64]byte
			f.Read(b[:])
			typ, _ := SniffAudio(b[:])
			q, e := Inspect(typ, f, st.Size())
			if tc.ms == 0 {
				if e == nil {
					t.Fatal("accepted video")
				}
				return
			}
			if e != nil || q.Duration < tc.ms-100 || q.Duration > tc.ms+100 || q.Average != 8000*st.Size()/q.Duration || q.Channels < 1 || q.Hz < 8000 || tc.codec != "" && q.Codec != tc.codec {
				t.Fatalf("%+v %v", q, e)
			}
			if tc.codec == "FLAC" && q.Bits == 0 || tc.codec == "MPEG Layer III" && q.Bits != 0 {
				t.Fatal(q)
			}
			t.Logf("%+v", q)
		})
	}
}
