package media

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Labels written into M4A files of every layout yt-dlp or a converter makes (moov after the
// audio, before it, fragmented) are read by ffprobe, and the decoded audio is bit for bit
// the same. Made-up labels and lyrics.
func TestWithMP4Tags(t *testing.T) {
	ff, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("no ffmpeg")
	}
	probe, _ := exec.LookPath("ffprobe")
	dir := t.TempDir()
	cover := testJPEG(t, 64, 64)
	tags := MP4Tags{Title: "Fixture Song", Artist: "Fixture Artist", AlbumArtist: "Fixture Artist", Album: "Fixture Album", Year: "2019",
		Track: 3, Tracks: 11, Lyrics: "made-up line one\nmade-up line two", Cover: cover}
	for name, flags := range map[string][]string{
		"moov-last":  nil,
		"faststart":  {"-movflags", "+faststart"},
		"fragmented": {"-movflags", "frag_keyframe+empty_moov+default_base_moof"},
		"dash-sidx":  {"-movflags", "dash+frag_keyframe+global_sidx"}, // like YouTube's m4a
	} {
		src := filepath.Join(dir, name+".m4a")
		args := append([]string{"-loglevel", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=4", "-c:a", "aac", "-b:a", "96k"}, flags...)
		if out, err := exec.Command(ff, append(args, src)...).CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		}
		orig, _ := os.ReadFile(src)
		tagged, err := WithMP4Tags(orig, tags)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		dst := filepath.Join(dir, name+"-tagged.m4a")
		os.WriteFile(dst, tagged, 0o644)
		md5 := func(p string) string {
			out, err := exec.Command(ff, "-loglevel", "error", "-i", p, "-map", "0:a", "-f", "md5", "-").Output()
			if err != nil {
				t.Fatalf("%s: decoding %s: %v", name, p, err)
			}
			return string(out)
		}
		if md5(src) != md5(dst) {
			t.Fatalf("%s: the audio changed", name)
		}
		got, ok := ReadMP4Tags(tagged)
		if !ok || got.Title != tags.Title || got.Artist != tags.Artist || got.Album != tags.Album || got.Track != 3 || got.Tracks != 11 ||
			got.Year != "2019" || got.Lyrics != tags.Lyrics || !bytes.Equal(got.Cover, cover) {
			t.Fatalf("%s: read back %+v", name, got)
		}
		if probe != "" {
			out, _ := exec.Command(probe, "-loglevel", "error", "-show_entries", "format_tags", "-of", "default=nw=1", dst).Output()
			for _, want := range []string{"title=Fixture Song", "artist=Fixture Artist", "album=Fixture Album", "track=3/11", "date=2019"} {
				if !strings.Contains(string(out), want) {
					t.Fatalf("%s: ffprobe doesn't see %q in:\n%s", name, want, out)
				}
			}
		}
		// Writing again replaces the labels instead of adding a second set.
		again, err := WithMP4Tags(tagged, MP4Tags{Title: "Renamed"})
		if err != nil {
			t.Fatal(err)
		}
		if g, _ := ReadMP4Tags(again); g.Title != "Renamed" || g.Artist != "" {
			t.Fatalf("%s: rewritten labels %+v", name, g)
		}
	}
}
