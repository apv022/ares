package node

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestYouTubeLinkID(t *testing.T) {
	for in, want := range map[string]string{
		"https://www.youtube.com/watch?v=abcdefghijk&t=30": "abcdefghijk",
		"youtube.com/watch?v=abcdefghijk":                  "abcdefghijk",
		"https://youtu.be/abcdefghijk?si=x":                "abcdefghijk",
		"https://m.youtube.com/shorts/abcdefghijk":         "abcdefghijk",
		"https://music.youtube.com/watch?v=abcdefghijk":    "abcdefghijk",
		"https://www.youtube.com/live/abcdefghijk":         "abcdefghijk",
		"https://example.com/watch?v=abcdefghijk":          "",
		"https://www.youtube.com/watch?v=short":            "",
		"alan parsons":                                     "",
		"javascript:alert(1)":                              "",
	} {
		if got := youTubeLinkID(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

// uploadsFixture is a node whose yt-dlp finds made-up uploads on all of YouTube.
func uploadsFixture(t *testing.T) *Node {
	t.Setenv("SOL_FILES", t.TempDir())
	n := openTestNode(t)
	n.mbIndex().base = "http://127.0.0.1:9"
	src, _ := filepath.Abs("../../fixtures/audio/youtube-style.m4a")
	thumb := filepath.Join(t.TempDir(), "thumb.jpg")
	writeTestJPEG(t, thumb, 160, 90)
	n.bundled = filepath.Join(t.TempDir(), "fixture")
	script := fmt.Sprintf(`#!/bin/sh
set -eu
for last; do :; done
case "$last" in
 'ytsearch20:fixture opera')
   echo '{"entries":[{"id":"uploadAAAAA","title":"Fixture Opera (Full Album, 1990)","channel":"vinyl rips 77","duration":2700},{"id":"liveBBBBBBB","title":"Fixture Opera live now","channel":"Some Stream","live_status":"is_live"},{"id":"longCCCCCCC","title":"Fixture Opera 10 hours","channel":"Loops","duration":36000}]}' ;;
 'https://www.youtube.com/watch?v=uploadDDDDD')
   case "$*" in
    *--dump-single-json*) echo '{"id":"uploadDDDDD","title":"Pasted Upload","channel":"Someone","duration":200}' ;;
    *) mkdir -p 'NA - NA'; cp %[1]q 'NA - NA/NA Pasted.m4a'; echo '{"id":"uploadDDDDD","title":"Pasted Upload","channel":"Someone","artist":"Guessed Artist","album":"Guessed Album"}' > 'NA - NA/NA Pasted.info.json'; echo uploadDDDDD ;;
   esac ;;
 'https://www.youtube.com/watch?v=uploadAAAAA')
   mkdir -p 'NA - NA'
   cp %[1]q 'NA - NA/NA Fixture Opera.m4a'; cp %[2]q 'NA - NA/NA Fixture Opera.jpg'
   echo '{"id":"uploadAAAAA","title":"Fixture Opera (Full Album, 1990)","channel":"vinyl rips 77","artist":"Guessed Artist","album":"Guessed Album","track_number":1}' > 'NA - NA/NA Fixture Opera.info.json'
   echo uploadAAAAA ;;
 *) exit 2 ;;
esac
`, src, thumb)
	if err := os.WriteFile(n.bundled, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return n
}

// The YouTube pill finds any upload; a live stream and a 10-hour video are shown with why
// they can't be saved. A saved upload keeps its own title and channel, with nothing guessed
// (no album), and isn't merged into another song. A pasted link opens that upload.
func TestYouTubeUploads(t *testing.T) {
	n := uploadsFixture(t)
	ctx := context.Background()
	ups, err := n.YouTubeUploads(ctx, "fixture opera")
	if err != nil || len(ups) != 3 {
		t.Fatal(ups, err)
	}
	if ups[0].Note != "" || ups[0].DurationMS != 2700000 || ups[1].Note == "" || ups[2].Note == "" {
		t.Fatalf("%+v", ups)
	}
	if _, err := n.saveSong(ctx, "liveBBBBBBB"); err == nil {
		t.Fatal("saved a live stream")
	}
	got, err := n.saveSong(ctx, "uploadAAAAA")
	if err != nil {
		t.Fatal(err)
	}
	lt := n.localByID(got["track"])
	if lt == nil || lt.Title != "Fixture Opera (Full Album, 1990)" || lt.Artist != "vinyl rips 77" || lt.Album != "" || lt.TrackNumber != 0 || !lt.Upload || lt.Source != "youtube:uploadAAAAA" {
		t.Fatalf("saved as %+v", lt)
	}
	if lib := n.Library(); len(lib) != 1 || !lib[0].Upload {
		t.Fatalf("library row %+v", lib)
	}
	// Renaming writes the new names into the file too, and the song keeps its ID and place.
	renamed, err := n.RenameSong(ctx, lt.ID, "Fixture Opera", "The Fixture Project")
	if err != nil || renamed.Title != "Fixture Opera" || renamed.Artist != "The Fixture Project" || renamed.Path != lt.Path || renamed.Hash == lt.Hash {
		t.Fatalf("renamed %+v, %v", renamed, err)
	}
	if l := readFileLabels(n.LibraryDir(), filepath.Join(n.LibraryDir(), renamed.Path), "audio/mp4"); l.title != "Fixture Opera" || l.artist != "The Fixture Project" {
		t.Fatalf("labels in the file: %+v", l)
	}
	// A song with the same name from YouTube Music isn't matched to the upload.
	if _, ok := n.localSong("Fixture Opera", "The Fixture Project", "", 0); ok {
		t.Fatal("an upload was matched to another song")
	}
	link, err := n.YouTubeUploads(ctx, "https://youtu.be/uploadDDDDD")
	if err != nil || len(link) != 1 || link[0].Title != "Pasted Upload" {
		t.Fatal(link, err)
	}
	if got, err := n.saveSong(ctx, "uploadDDDDD"); err != nil {
		t.Fatal(err)
	} else if l := n.localByID(got["track"]); l.Title != "Pasted Upload" || l.Artist != "Someone" || l.Album != "" {
		t.Fatalf("pasted upload saved as %+v", l)
	}
}
