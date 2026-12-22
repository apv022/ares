package node

import (
	"context"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/apv022/ares/internal/browsertest"
)

func songsFixture(t *testing.T) *Node {
	t.Helper()
	t.Setenv("SOL_FILES", t.TempDir())
	n := openTestNode(t)
	n.bundled = filepath.Join(t.TempDir(), "fixture")
	src, _ := filepath.Abs("../../fixtures/audio/low-tide.flac")
	script := fmt.Sprintf(`#!/bin/sh
set -eu
test "$1" = -I
for last; do :; done
case "$last" in
 'https://music.youtube.com/search?q=Low+Tide#songs')
   echo '{"entries":[{"id":"abcdefghijk","title":"Low Tide","artist":"Areēs fixture"},{"id":"abcdefghijk","title":"Duplicate"},{"id":"abcdefghijL","title":"Low Tide","artist":"Second fixture"},{"id":"../../etc","title":"Bad"}]}' ;;
 'https://music.youtube.com/search?q=timeout#songs') exec sleep 10 ;;
 'https://music.youtube.com/watch?v=abcdefghijk')
   cp "%s" 'Low Tide.flac'
   echo abcdefghijk ;;
 'https://music.youtube.com/watch?v=abcdefghijL')
   cp "%s" 'Wrong.flac'
   echo abcdefghijk ;;
 *) exit 2 ;;
esac
`, src, src)
	if err := os.WriteFile(n.bundled, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestSongsOnlyOnRequest(t *testing.T) {
	n := songsFixture(t)
	ctx := context.Background()
	if _, err := n.saveSong(ctx, "abcdefghijk", true); err == nil {
		t.Fatal("unrequested id")
	}
	if _, err := n.searchSongs(ctx, "offline"); err == nil {
		t.Fatal("source down")
	}
	short, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	if _, err := n.searchSongs(short, "timeout"); err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatal(err)
	}
	results, err := n.searchSongs(ctx, "Low Tide")
	if err != nil || len(results) != 2 {
		t.Fatal(results, err)
	}
	if _, err = n.saveSong(ctx, results[0].ID, false); err == nil {
		t.Fatal("no consent")
	}
	if _, err = n.saveSong(ctx, results[1].ID, true); err == nil || len(n.Library()) != 0 {
		t.Fatal("wrong identity")
	}
	saved, err := n.saveSong(ctx, results[0].ID, true)
	if err != nil {
		t.Fatal(err)
	}
	n.bundled = ""
	again, err := n.saveSong(ctx, results[0].ID, true)
	if err != nil || again["track"] != saved["track"] || len(n.Library()) != 1 || len(n.CreatorState().Tracks) != 0 {
		t.Fatal(again, err)
	}
	if _, err = n.saveSong(ctx, results[1].ID, true); err == nil {
		t.Fatal("reused title")
	}
	l := n.Locals()[0]
	if err = os.WriteFile(filepath.Join(n.LibraryDir(), l.Path), make([]byte, l.Size), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = n.saveSong(ctx, results[0].ID, true); err == nil {
		t.Fatal("reused damaged file")
	}
}

func TestSongsInBrowser(t *testing.T) {
	exe := browsertest.Executable()
	if exe == "" || testing.Short() {
		t.Skip("set ARES_CHROMIUM")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	n := songsFixture(t)
	srv := httptest.NewServer(n.PrivateHandler(PrivateOptions{Listener: true, Token: "test"}))
	defer srv.Close()
	b, err := browsertest.Launch(ctx, exe)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	p, err := b.NewPage(ctx, 360, 732, true)
	if err != nil {
		t.Fatal(err)
	}
	if err = p.Go(ctx, srv.URL+"/login?token=test"); err != nil {
		t.Fatal(err)
	}
	check := func(q string) {
		t.Helper()
		if err := p.WaitFor(ctx, q, 6*time.Second); err != nil {
			t.Fatal(err, p.Errors)
		}
	}
	run := func(q string) {
		t.Helper()
		if err := p.Eval(ctx, q, nil); err != nil {
			t.Fatal(err)
		}
	}
	check(`document.querySelector('#bottom-nav [data-tab=search]')`)
	run(`window.tap=s=>document.querySelector(s).click();tap('#bottom-nav [data-tab=search]');document.querySelector('#q').value='Low Tide';tap('#songs-search')`)
	check(`document.querySelectorAll('.song-option').length===2 && document.querySelector('.song-option button').disabled && document.querySelector('.song-option a').href==='https://music.youtube.com/watch?v=abcdefghijk'`)
	check(`document.documentElement.scrollWidth<=innerWidth`)
	if path := os.Getenv("ARES_SONGS_SCREENSHOT"); path != "" {
		if err := p.Screenshot(ctx, path); err != nil {
			t.Fatal(err)
		}
	}
	run(`tap('.song-option input');tap('.song-option button')`)
	check(`!document.querySelector('#audio').paused && document.querySelector('#audio').currentTime>0 && document.querySelector('#audio').src.includes('/api/owned/')`)
	run(`document.querySelector('#audio').currentTime=2`)
	check(`document.querySelector('#audio').currentTime>2`)
}

func TestSongsRankExactLibraryTitle(t *testing.T) {
	n := songsFixture(t)
	ctx := context.Background()
	for _, pair := range [][2]string{{"beep.wav", "Pulse.wav"}, {"vbr.mp3", "Pulse Extended.mp3"}} {
		f, err := os.Open("../../fixtures/audio/" + pair[0])
		if err != nil {
			t.Fatal(err)
		}
		_, err = n.ImportUpload(ctx, f, pair[1])
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
	}
	rows, err := n.Search(ctx, "pulse")
	if err != nil || len(rows.Library) != 2 || rows.Library[0].Title != "Pulse" || len(n.songs.offered) != 0 {
		t.Fatal(rows, err)
	}
}
