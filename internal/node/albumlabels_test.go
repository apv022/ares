package node

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/apv022/ares/internal/browsertest"
	"github.com/apv022/ares/internal/media"
)

const albumTitle = "Epitaph - Including _March for No Reason_ and _Test Suite_"

func albumFixture(t *testing.T, n *Node, data []byte, ext string) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "Ares", "Music")
	p := filepath.Join(root, "King Crimson", "In The Court Of The Crimson King", albumTitle+ext)
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := n.SetLocalPaths(&root, nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sidecarStem(p)+".lrc", []byte("[00:00.00]Synthetic test line"), 0600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestAlbumLabelsSync(t *testing.T) {
	n := openTestNode(t)
	data, err := os.ReadFile("../../fixtures/audio/youtube-style.m4a")
	if err != nil {
		t.Fatal(err)
	}
	p := albumFixture(t, n, data, ".m4a")
	if got, err := n.SyncLibrary(t.Context()); err != nil || got != 1 {
		t.Fatal(got, err)
	}
	lt := n.Locals()[0]
	if lt.Artist != "King Crimson" || lt.Title != albumTitle {
		t.Errorf("got %q by %q", lt.Title, lt.Artist)
	}
	if _, err := n.Like(n.ArtistID(), lt.ID, true, false); err != nil {
		t.Fatal(err)
	}
	if _, err := n.SavePlaylist("Test", []PlaylistTrack{{n.ArtistID(), lt.ID}}, false); err != nil {
		t.Fatal(err)
	}
	n.editLocal(lt.ID, func(l *LocalTrack) bool { l.Artist, l.Title, _ = strings.Cut(albumTitle, " - "); return true })
	for range 2 {
		if got, err := n.SyncLibrary(t.Context()); err != nil || got != 0 {
			t.Fatal(got, err)
		}
		l := n.localByID(lt.ID)
		if l == nil || l.Artist != "King Crimson" || l.Title != albumTitle || !l.Liked || l.Hash != lt.Hash || l.Path != lt.Path || n.Playlists()[0].Tracks[0].Track != l.ID || n.savedLyrics(*l) != "[00:00.00]Synthetic test line" {
			t.Fatalf("after rescan %+v", l)
		}
	}
	if _, err := n.RenameSong(t.Context(), lt.ID, "My edit", "My credit"); err != nil {
		t.Fatal(err)
	}
	_, _ = n.SyncLibrary(t.Context())
	if l := n.localByID(lt.ID); l.Title != "My edit" || l.Artist != "My credit" {
		t.Fatal(l)
	}
	tagged, err := media.WithMP4Tags(data, media.MP4Tags{Title: "Épílogue", Artist: "坂本", AlbumArtist: "Various Artists", Album: "Collected"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, tagged, 0600); err != nil {
		t.Fatal(err)
	}
	if l := readFileLabels(n.LibraryDir(), p, "audio/mp4"); l.title != "Épílogue" || l.artist != "坂本" || l.albumArtist != "Various Artists" || l.album != "Collected" {
		t.Fatal(l)
	}
}

func TestAlbumNowPlayingInBrowser(t *testing.T) {
	exe := browsertest.Executable()
	if exe == "" {
		t.Skip("set ARES_CHROMIUM")
	}
	n := openTestNode(t)
	data, err := os.ReadFile("../../fixtures/audio/youtube-style.m4a")
	if err != nil {
		t.Fatal(err)
	}
	albumFixture(t, n, data, ".m4a")
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	if got, err := n.SyncLibrary(ctx); err != nil || got != 1 {
		t.Fatal(got, err)
	}
	srv := httptest.NewServer(n.PrivateHandler(PrivateOptions{Token: "test"}))
	defer srv.Close()
	b, err := browsertest.Launch(ctx, exe)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	for _, mobile := range []bool{false, true} {
		w, h := 1280, 840
		if mobile {
			w, h = 411, 923
		}
		p, err := b.NewPage(ctx, w, h, mobile)
		if err != nil {
			t.Fatal(err)
		}
		if err = p.Go(ctx, srv.URL+"/login?token=test"); err != nil {
			t.Fatal(err)
		}
		if err = p.Go(ctx, srv.URL+"/#library"); err != nil {
			t.Fatal(err)
		}
		if err := p.WaitFor(ctx, `document.querySelector('#history-on')`, 15*time.Second); err != nil {
			t.Fatal(err)
		}
		_ = p.Eval(ctx, `document.querySelector('[data-lib=saved]').click()`, nil)
		if err = p.WaitFor(ctx, `!!document.querySelector('#library .trow .trow-main')`, 10*time.Second); err != nil {
			t.Fatal(err, p.Errors)
		}
		if err = p.Eval(ctx, `document.querySelector('#library .trow .trow-main').click()`, nil); err != nil {
			t.Fatal(err)
		}
		if err = p.WaitFor(ctx, `document.querySelector('#audio').currentTime>0.05 && document.querySelector('#np-title').textContent==='`+albumTitle+`' && document.querySelector('#np-artist').textContent==='King Crimson'`, 10*time.Second); err != nil {
			t.Fatal("playback or labels", mobile, err, p.Errors)
		}
		if err = p.Eval(ctx, `document.querySelector('#now-playing').showModal();document.querySelector('#np-lyrics').click()`, nil); err != nil {
			t.Fatal(err)
		}
		if err = p.WaitFor(ctx, `document.querySelector('#now-playing .lyrics-panel')?.textContent.includes('Synthetic test line')`, 8*time.Second); err != nil {
			t.Fatal("lyrics", mobile, err, p.Errors)
		}
	}
}

func TestAlbumPaths(t *testing.T) {
	for _, tc := range []struct {
		path, artist, album, title string
		number                     int
	}{
		{"Artist - Song - Mix.mp3", "Artist", "", "Song - Mix", 0},
		{"Artist - Album/Song - Mix.mp3", "Artist", "Album", "Song - Mix", 0},
		{"坂本/春 - 秋/CD 2/03 前奏曲 — 夜.m4a", "坂本", "春 - 秋", "前奏曲 — 夜", 3},
		{"Björk/Record/BJÖRK – A-B – Mix.flac", "Björk", "Record", "A-B – Mix", 0},
		{"Various Artists/Collection/01 Guest - Song.mp3", "Guest", "Collection", "Song", 1},
		{"Various Artists/Collection/Guest - Song.mp3", "Guest", "Collection", "Song", 0},
		{"Band/Record/02 Part - Finale.wav", "Band", "Record", "Part - Finale", 2},
	} {
		title, artist, album, num := guessLabels("Music", filepath.Join("Music", tc.path), "")
		if title != tc.title || artist != tc.artist || album != tc.album || num != tc.number {
			t.Errorf("%s: %q %q %q %d", tc.path, title, artist, album, num)
		}
	}
}

func TestAlbumIncomingLyrics(t *testing.T) {
	n := openTestNode(t)
	title := "Overture - " + strings.Repeat("Reprise ", 10) + "Finale"
	p := filepath.Join(n.LibraryDir(), incomingName, "Band", "Record", title+".wav")
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, toneWAV(2), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sidecarStem(p)+".lrc", []byte("Test"), 0600); err != nil {
		t.Fatal(err)
	}
	r, err := n.ImportIncoming(t.Context())
	if err != nil || len(r.Imported) != 1 {
		t.Fatal(err, r)
	}
	if l := r.Imported[0]; l.Artist != "Band" || l.Title != title || n.savedLyrics(l) != "Test" {
		t.Fatal(l)
	}
}
