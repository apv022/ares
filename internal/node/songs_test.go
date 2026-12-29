package node

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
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
	n.mbIndex().base = "http://127.0.0.1:9" // no music index: search falls back to YouTube Music
	n.bundled = filepath.Join(t.TempDir(), "fixture")
	src, _ := filepath.Abs("../../fixtures/audio/low-tide.flac")
	thumb := filepath.Join(t.TempDir(), "thumb.jpg")
	writeTestJPEG(t, thumb, 160, 90)
	script := fmt.Sprintf(`#!/bin/sh
set -eu
test "$1" = -I
for last; do :; done
case "$last" in
 'https://music.youtube.com/search?q=Low+Tide#songs')
   echo '{"entries":[{"id":"abcdefghijk","title":"Low Tide","artist":"Ares fixture"},{"id":"abcdefghijk","title":"Duplicate"},{"id":"abcdefghijL","title":"Low Tide","artist":"Second fixture"},{"id":"../../etc","title":"Bad"}]}' ;;
 'https://music.youtube.com/search?q=timeout#songs') exec sleep 10 ;;
 'https://music.youtube.com/search?q=Blocked#songs')
   echo '{"entries":[{"id":"blockedAAAA","title":"First Blocked","artist":"Ares fixture"},{"id":"blockedBBBB","title":"Second Blocked","artist":"Ares fixture"},{"id":"blockedCCCC","title":"Third Blocked","artist":"Ares fixture"}]}' ;;
 'https://music.youtube.com/watch?v=abcdefghijk')
   cp "%s" 'Low Tide.flac'
   cp "%s" 'Low Tide.jpg'
   echo '{"id":"abcdefghijk","title":"Low Tide (Official Audio)","track":"Low Tide","artist":"Ares fixture","album":"Fixture Album","track_number":3,"channel":"Ares fixture - Topic"}' > 'Low Tide.info.json'
   echo abcdefghijk ;;
 'https://music.youtube.com/watch?v=abcdefghijL')
   cp "%s" 'Wrong.flac'
   echo abcdefghijk ;;
 *) exit 2 ;;
esac
`, src, thumb, src)
	if err := os.WriteFile(n.bundled, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestSongsOnlyOnRequest(t *testing.T) {
	n := songsFixture(t)
	ctx := context.Background()
	if _, err := n.saveSong(ctx, "abcdefghijk"); err == nil {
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
	if _, err = n.saveSong(ctx, results[1].ID); err == nil || len(n.Library()) != 0 {
		t.Fatal("wrong identity")
	}
	saved, err := n.saveSong(ctx, results[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	l0 := n.Locals()[0]
	if l0.Title != "Low Tide" || l0.Artist != "Ares fixture" || l0.Album != "Fixture Album" || l0.TrackNumber != 3 || l0.Artwork == nil || l0.Artwork.Type != "image/jpeg" {
		t.Fatalf("labels and cover from the downloader: %+v", l0)
	}
	if !strings.HasPrefix(l0.Path, filepath.Join("Ares fixture", "Fixture Album")) {
		t.Fatal("filed at", l0.Path)
	}
	if lib := n.Library(); len(lib) != 1 || lib[0].Track == nil || lib[0].Track.Artwork == nil || lib[0].Track.Artwork.Hash != l0.Artwork.Hash {
		t.Fatal("library row without cover", lib)
	}
	rec := httptest.NewRecorder()
	n.ServeArt(rec, httptest.NewRequest("GET", "/", nil), n.ArtistID(), l0.Artwork.Hash)
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatal("cover not served", rec.Code, rec.Header())
	}
	if img, err := jpeg.DecodeConfig(rec.Body); err != nil || img.Width != img.Height || img.Width != 90 {
		t.Fatal("cover is not a centred square", img, err)
	}
	n.bundled = ""
	again, err := n.saveSong(ctx, results[0].ID)
	if err != nil || again["track"] != saved["track"] || len(n.Library()) != 1 || len(n.CreatorState().Tracks) != 0 {
		t.Fatal(again, err)
	}
	if _, err = n.saveSong(ctx, results[1].ID); err == nil {
		t.Fatal("reused title")
	}
	l := n.Locals()[0]
	if err = os.WriteFile(filepath.Join(n.LibraryDir(), l.Path), make([]byte, l.Size), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = n.saveSong(ctx, results[0].ID); err == nil {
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
	run(`window.tap=s=>document.querySelector(s).click();tap('#bottom-nav [data-tab=search]');document.querySelector('#q').value='Low Tide';document.querySelector('#search-form').requestSubmit()`)
	check(`document.querySelectorAll('#results .trow.result[data-source=yt]').length===2 && !document.querySelector('#results input[type=checkbox]')`)
	check(`document.documentElement.scrollWidth<=innerWidth`)
	if path := os.Getenv("ARES_SONGS_SCREENSHOT"); path != "" {
		if err := p.Screenshot(ctx, path); err != nil {
			t.Fatal(err)
		}
	}
	run(`document.querySelector('#results .trow.result[data-source=yt] .trow-main').click()`)
	// The fixture can finish on either side of song_stream. A healthy
	// response keeps playing even when the library has adopted the file.
	run(`window.a=document.querySelector('#audio')`)
	check(`!a.paused && a.currentTime>0 && (a.src.includes('/api/owned/') || a.src.endsWith('/api/partial/abcdefghijk')) && document.querySelector('#now-title').textContent==='Low Tide'`)
	run(`aresNativeControl('seek:2000')`)
	check(`!a.paused && a.currentTime>2`)
	run(`tap('#bottom-nav [data-tab=library]')`)
	const row = `#library-list [aria-label="Play Low Tide by Ares fixture"]`
	check(`document.querySelector('` + row + `')`)
	run(`tap('` + row + `')`)
	check(`!a.paused && a.currentTime>0 && a.src.includes('/api/owned/')`)
	run(`aresNativeControl('seek:2000')`)
	check(`!a.paused && a.currentTime>2`)
	if l := n.Locals(); len(l) != 1 {
		t.Fatal("replay must reuse the saved copy", len(l))
	}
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

func writeTestJPEG(t *testing.T, path string, w, h int) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{uint8(x), 90, uint8(y), 255})
		}
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := jpeg.Encode(f, img, nil); err != nil {
		t.Fatal(err)
	}
}

func TestYTErrorIsShortAndPlain(t *testing.T) {
	for in, want := range map[string]string{
		"WARNING: x\nERROR: [youtube] abcdefghijk: Video unavailable\n":                                                                      "Video unavailable",
		"ERROR: [youtube] abcdefghijk: Sign in to confirm you’re not a bot. Use --cookies-from-browser or --cookies for the authentication.": "Sign in to confirm you’re not a bot.",
		"nothing here": "",
	} {
		if got := ytError([]byte(in)); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestConnectionErrorsArePlain(t *testing.T) {
	cert := "ERROR: [youtube] abcdefghijk: Unable to download API page: [SSL: CERTIFICATE_VERIFY_FAILED] certificate verify failed: unable to get local issuer certificate (_ssl.c:1032) (caused by CertificateVerifyError(...))"
	if got := plainNetError([]byte(cert)); !strings.Contains(got, "security certificate") || strings.Contains(got, "_ssl") {
		t.Fatal(got)
	}
	if got := plainNetError([]byte("ERROR: Unable to download webpage: <urlopen error [Errno 7] No address associated with hostname>")); !strings.Contains(got, "internet connection") {
		t.Fatal(got)
	}
	if got := plainNetError([]byte("ERROR: [youtube] abcdefghijk: Video unavailable")); got != "" {
		t.Fatal(got)
	}
}

// A song YouTube won't give up ends in a plain reason: Ares skips it, and stops once the
// next one fails the same way, instead of searching forever.
func TestFailingSongsStopWithAReason(t *testing.T) {
	exe := browsertest.Executable()
	if exe == "" || testing.Short() {
		t.Skip("set ARES_CHROMIUM")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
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
		if err := p.WaitFor(ctx, q, 20*time.Second); err != nil {
			t.Fatal(err, p.Errors)
		}
	}
	check(`document.querySelector('#bottom-nav [data-tab=search]')`)
	if err := p.Eval(ctx, `document.querySelector('#bottom-nav [data-tab=search]').click();document.querySelector('#q').value='Blocked';document.querySelector('#search-form').requestSubmit()`, nil); err != nil {
		t.Fatal(err)
	}
	check(`document.querySelectorAll('#results .trow.result[data-source=yt]').length===3`)
	// Queue the second and third results (the second waits in the player), then press
	// play: two songs that fail the same way.
	for _, i := range []int{1, 2} {
		if err := p.Eval(ctx, fmt.Sprintf(`document.querySelectorAll('#results .trow.result[data-source=yt]')[%d].querySelector('[aria-label^="More for"]').click(); [...document.querySelectorAll('#menu .menu-item')].find(b => b.textContent.startsWith('Add to queue')).click()`, i), nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.Eval(ctx, `document.getElementById('pp').click()`, nil); err != nil {
		t.Fatal(err)
	}
	check(`/^Couldn’t play: ./.test(document.querySelector('#now-sub').textContent) && document.querySelector('#now-title, .now-title').textContent.includes('Third Blocked')`)
	var sub string
	_ = p.Eval(ctx, `document.querySelector('#now-sub').textContent`, &sub)
	time.Sleep(1500 * time.Millisecond)
	var still string
	_ = p.Eval(ctx, `document.querySelector('#now-title, .now-title').textContent + ' | ' + document.querySelector('#now-sub').textContent`, &still)
	if !strings.Contains(still, "Third Blocked") || strings.Contains(still, "Finding") {
		t.Fatalf("player moved on or kept searching: %q (was %q)", still, sub)
	}
	t.Logf("player says: %s", sub)
}

// YouTube refusing the audio link (HTTP 403) gets a fresh lookup, then another player
// client, before the song counts as failed.
func TestRefusedLinkIsTriedAgain(t *testing.T) {
	t.Setenv("SOL_FILES", t.TempDir())
	n := openTestNode(t)
	n.mbIndex().base = "http://127.0.0.1:9"
	src, _ := filepath.Abs("../../fixtures/audio/low-tide.flac")
	calls := filepath.Join(t.TempDir(), "calls")
	n.bundled = filepath.Join(t.TempDir(), "fixture")
	script := fmt.Sprintf(`#!/bin/sh
set -eu
for last; do :; done
case "$last" in
 'https://music.youtube.com/search?q=Refused#songs') echo '{"entries":[{"id":"refusedAAAA","title":"Low Tide","artist":"Ares fixture"}]}' ;;
 'https://music.youtube.com/watch?v=refusedAAAA')
   echo "$*" >> '%s'
   case "$*" in *player_client=ios_producer*) ;; *) echo 'ERROR: [download] Got error: HTTP Error 403: Forbidden' >&2; exit 1 ;; esac
   cp '%s' 'Low Tide.flac'; echo refusedAAAA ;;
 *) exit 2 ;;
esac
`, calls, src)
	if err := os.WriteFile(n.bundled, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := n.searchSongs(ctx, "Refused"); err != nil {
		t.Fatal(err)
	}
	if _, err := n.saveSong(ctx, "refusedAAAA"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(calls)
	if lines := strings.Split(strings.TrimSpace(string(b)), "\n"); len(lines) != 3 || !strings.Contains(lines[2], "ios_producer") {
		t.Fatalf("tries: %q", lines)
	}
	if len(n.Locals()) != 1 {
		t.Fatal("not saved")
	}
}
