package node

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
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

// fakeLyrics is YouTube Music answering made-up lyrics for any song.
func fakeLyrics(t *testing.T, lyrics string) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var body struct{ VideoID, BrowseID string }
		_ = json.Unmarshal(b, &body)
		switch {
		case strings.HasSuffix(r.URL.Path, "/next"):
			_ = json.NewEncoder(w).Encode(map[string]any{"contents": map[string]any{"singleColumnMusicWatchNextResultsRenderer": map[string]any{"tabbedRenderer": map[string]any{"watchNextTabbedResultsRenderer": map[string]any{"tabs": []any{
				map[string]any{"tabRenderer": map[string]any{"title": "Lyrics", "endpoint": map[string]any{"browseEndpoint": map[string]any{"browseId": "MPLYt_" + body.VideoID}}}},
			}}}}}})
		case strings.HasSuffix(r.URL.Path, "/browse"):
			_ = json.NewEncoder(w).Encode(map[string]any{"contents": map[string]any{"sectionListRenderer": map[string]any{"contents": []any{
				map[string]any{"musicDescriptionShelfRenderer": map[string]any{"description": map[string]any{"runs": []any{map[string]any{"text": lyrics}}}}},
			}}}})
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func audioMD5(t *testing.T, path string) string {
	t.Helper()
	out, err := exec.Command("ffmpeg", "-loglevel", "error", "-i", path, "-map", "0:a", "-f", "md5", "-").Output()
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

// A song saved from YouTube is a file any music player shows properly: its title, artist,
// album, album artist, track number, year, cover (without video bars) and lyrics are inside
// it, and the audio is what YouTube sent. (Made-up labels and lyrics.)
func TestSavedSongFileCarriesLabels(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("no ffmpeg")
	}
	t.Setenv("SOL_FILES", t.TempDir())
	n := openTestNode(t)
	n.mbIndex().base = "http://127.0.0.1:9"
	n.ytmURL = fakeLyrics(t, "Made-up first line\nMade-up second line").URL + "/"
	src, _ := filepath.Abs("../../fixtures/audio/youtube-style.m4a")
	thumb := filepath.Join(t.TempDir(), "thumb.jpg")
	writeTestJPEG(t, thumb, 160, 90)
	n.bundled = filepath.Join(t.TempDir(), "fixture")
	script := fmt.Sprintf(`#!/bin/sh
set -eu
for last; do :; done
case "$last" in
 https://music.youtube.com/search*) echo '{"entries":[{"id":"tagsAAAAAAA","title":"Tide Song","artist":"Fixture Band"}]}' ;;
 'https://music.youtube.com/watch?v=tagsAAAAAAA')
   mkdir -p 'NA - NA'
   cp %[1]q 'NA - NA/NA Tide Song.m4a'; cp %[2]q 'NA - NA/NA Tide Song.jpg'
   echo '{"id":"tagsAAAAAAA","title":"Tide Song (Official Audio)","track":"Tide Song","artist":"Fixture Band","album":"Fixture Record","track_number":4,"release_year":2017}' > 'NA - NA/NA Tide Song.info.json'
   echo tagsAAAAAAA ;;
 *) exit 2 ;;
esac
`, src, thumb)
	if err := os.WriteFile(n.bundled, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := n.searchSongs(ctx, "Tide Song"); err != nil {
		t.Fatal(err)
	}
	if _, err := n.saveSong(ctx, "tagsAAAAAAA"); err != nil {
		t.Fatal(err)
	}
	lt := n.Locals()[0]
	p := filepath.Join(n.LibraryDir(), lt.Path)
	data, _ := os.ReadFile(p)
	tags, ok := media.ReadMP4Tags(data)
	if !ok || tags.Title != "Tide Song" || tags.Artist != "Fixture Band" || tags.AlbumArtist != "Fixture Band" || tags.Album != "Fixture Record" ||
		tags.Track != 4 || tags.Year != "2017" || !strings.Contains(tags.Lyrics, "Made-up second line") || len(tags.Cover) == 0 {
		t.Fatalf("labels in the file: %+v", tags)
	}
	if w, h := jpegSize(t, tags.Cover); w != h {
		t.Fatalf("cover in the file is %dx%d, not square", w, h)
	}
	if audioMD5(t, p) != audioMD5(t, src) {
		t.Fatal("the audio changed")
	}
	if got := n.savedLyrics(lt); !strings.Contains(got, "Made-up first line") {
		t.Fatalf("lyrics beside the song: %q", got)
	}
	if h, _, _ := hashFile(p); h != lt.Hash {
		t.Fatal("the library's hash isn't the saved file's")
	}
}

// Songs saved before Ares wrote labels get them once: the audio, the song's ID, place and
// like stay, and the library takes the new file's hash. Files with labels already, and
// files people added themselves, are left alone.
func TestRetagSavedFiles(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("no ffmpeg")
	}
	t.Setenv("SOL_FILES", t.TempDir())
	n := openTestNode(t)
	song, _ := os.ReadFile("../../fixtures/audio/youtube-style.m4a")
	dir := t.TempDir()
	sub := filepath.Join(dir, "NA - NA")
	_ = os.MkdirAll(sub, 0o700)
	_ = os.WriteFile(filepath.Join(sub, "NA fixtureAAAA.m4a"), song, 0o600)
	writeTestJPEG(t, filepath.Join(sub, "NA fixtureAAAA.jpg"), 120, 120)
	_ = os.WriteFile(filepath.Join(sub, "NA fixtureAAAA.info.json"), []byte(`{"id":"fixtureAAAA","title":"Old Song","artist":"Old Artist","album":"Old Album","track_number":2}`), 0o600)
	id, err := n.importDownloaded(context.Background(), dir, "youtube:fixtureAAAA", "")
	if err != nil {
		t.Fatal(err)
	}
	before := *n.localByID(id)
	if _, err := n.Like(n.ArtistID(), id, true, false); err != nil {
		t.Fatal(err)
	}
	n.keepLyrics(before, "Made-up old lyrics")
	p := filepath.Join(n.LibraryDir(), before.Path)
	orig, _ := os.ReadFile(p)
	if got := n.RetagFiles(context.Background()); got != 1 {
		t.Fatalf("retagged %d", got)
	}
	data, _ := os.ReadFile(p)
	tags, _ := media.ReadMP4Tags(data)
	if tags.Title != "Old Song" || tags.Artist != "Old Artist" || tags.Album != "Old Album" || tags.Track != 2 || tags.Lyrics != "Made-up old lyrics" || len(tags.Cover) == 0 {
		t.Fatalf("labels: %+v", tags)
	}
	orig2 := filepath.Join(t.TempDir(), "orig.m4a")
	_ = os.WriteFile(orig2, orig, 0o600)
	if audioMD5(t, p) != audioMD5(t, orig2) {
		t.Fatal("the audio changed")
	}
	after := n.localByID(id)
	if after == nil || after.Path != before.Path || !after.Liked || after.Hash == before.Hash {
		t.Fatalf("library entry after: %+v", after)
	}
	if h, _, _ := hashFile(p); h != after.Hash {
		t.Fatal("hash not taken again")
	}
	if n.RetagFiles(context.Background()) != 0 || !bytes.Equal(mustRead(t, p), data) {
		t.Fatal("ran twice")
	}
	_ = os.Remove(n.path(tagsMark))
	if n.RetagFiles(context.Background()) != 0 {
		t.Fatal("rewrote a file that has labels")
	}
}

func mustRead(t *testing.T, p string) []byte {
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func jpegSize(t *testing.T, b []byte) (int, int) {
	c, err := jpeg.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	return c.Width, c.Height
}

// One song is one song however its upload credits it; a different song stays separate.
func TestSameSongKeys(t *testing.T) {
	for _, c := range [][2]string{
		{"Night Drive (feat. Someone)", "Night Drive"},
		{"Night Drive feat. Someone", "Night Drive"},
		{"Night Drive ft. Someone Else", "night drive"},
		{"Stuck with You", "Stuck with You"},
	} {
		if songTitleKey(c[0]) != songTitleKey(c[1]) {
			t.Fatalf("%q and %q differ", c[0], c[1])
		}
	}
	if songTitleKey("Stuck with You") == songTitleKey("Stuck") {
		t.Fatal("cut a title at 'with'")
	}
	for _, a := range []string{"Fixture Band", "Fixture Band - Topic", "Fixture Band, Guest", "Fixture Band & Guest", "Fixture Band feat. Guest"} {
		if leadArtistKey(a) != leadArtistKey("Fixture Band") {
			t.Fatalf("%q isn't Fixture Band", a)
		}
	}
	if leadArtistKey("Guest") == leadArtistKey("Fixture Band") {
		t.Fatal("different artists match")
	}
}

// A compilation's songs are filed together under its album artist, and each keeps its own
// artist; the album artist goes into the file too.
func TestCompilationFiledTogether(t *testing.T) {
	t.Setenv("SOL_FILES", t.TempDir())
	n := openTestNode(t)
	song, _ := os.ReadFile("../../fixtures/audio/youtube-style.m4a")
	for i, artist := range []string{"First Fixture", "Second Fixture"} {
		dir := t.TempDir()
		distinct, _ := media.WithMP4Tags(song, media.MP4Tags{Title: fmt.Sprint(i)}) // two different files
		_ = os.WriteFile(filepath.Join(dir, "s.m4a"), distinct, 0o600)
		info, _ := json.Marshal(map[string]any{"title": fmt.Sprintf("Song %d", i+1), "artist": artist, "album": "Fixture Hits", "album_artist": "Various Artists", "track_number": i + 1, "release_year": 2011})
		_ = os.WriteFile(filepath.Join(dir, "s.info.json"), info, 0o600)
		if _, err := n.importDownloaded(context.Background(), dir, fmt.Sprintf("youtube:compilatio%d", i), ""); err != nil {
			t.Fatal(err)
		}
	}
	for _, lt := range n.Locals() {
		if !strings.HasPrefix(lt.Path, filepath.Join("Various Artists", "Fixture Hits")) || lt.AlbumArtist != "Various Artists" || lt.Year != 2011 || !strings.Contains(lt.Artist, "Fixture") {
			t.Fatalf("filed as %+v", lt)
		}
	}
}
