package node

import (
	"context"
	"os"
	"testing"
	"time"
)

// TestRealServices asks the real YouTube Music (through yt-dlp) and MusicBrainz the
// questions people ask, and logs what comes back. It runs only with ARES_REAL_SERVICES=1
// and ARES_YTDLP set to a yt-dlp command (CI's "Real services" workflow), never in make check.
func TestRealServices(t *testing.T) {
	if os.Getenv("ARES_REAL_SERVICES") != "1" {
		t.Skip("set ARES_REAL_SERVICES=1 and ARES_YTDLP")
	}
	t.Setenv("SOL_FILES", t.TempDir())
	n := openTestNode(t)
	n.bundled = os.Getenv("ARES_YTDLP")
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	for _, q := range []string{"Drake", "xxx", "xxxtentacon", "hope", "help", "hope xxxtentacion", "Hallelujah", "Hoppipolla", "radiohed"} {
		songs, err := n.searchSongs(ctx, q)
		if err != nil {
			t.Errorf("YouTube Music %q: %v", q, err)
			continue
		}
		var top []string
		for i, s := range songs {
			if i == 8 {
				break
			}
			top = append(top, s.Title+" / "+s.Artist)
		}
		t.Logf("YouTube Music %q: %d songs: %q", q, len(songs), top)
		if len(songs) == 0 {
			t.Errorf("YouTube Music %q found nothing", q)
		}
	}
	first, err := n.searchSongs(ctx, "Drake Hotline Bling")
	if err != nil || len(first) == 0 {
		t.Fatal("seed song", err)
	}
	radio, err := n.songRadio(ctx, first[0].ID, "", "")
	if err != nil || len(radio) < 5 {
		t.Errorf("radio for %s: %d songs, %v", first[0].Title, len(radio), err)
	}
	var names []string
	for i, s := range radio {
		if i == 10 {
			break
		}
		names = append(names, s.Title+" / "+s.Artist)
	}
	t.Logf("radio after %q: %q", first[0].Title, names)
	if r2, err := n.songRadio(ctx, "", "Karma Police", "Radiohead"); err != nil || len(r2) < 5 {
		t.Errorf("radio by name: %d, %v", len(r2), err)
	}
	for _, q := range []string{"xxx", "xxxtentacon", "drake", "hope xxxtentacion"} {
		res, err := n.SearchIndex(ctx, q, true)
		if err != nil {
			t.Errorf("index %q: %v", q, err)
			continue
		}
		var artists []string
		for _, a := range res.Artists {
			artists = append(artists, a.Name)
		}
		t.Logf("index %q: live=%v error=%q songs_error=%q artists=%q songs=%d", q, res.Live, res.Error, res.SongsError, artists, len(res.Songs))
		if q == "drake" && len(res.Artists) > 0 {
			page, err := n.IndexArtist(ctx, res.Artists[0].ID)
			if err != nil {
				t.Errorf("artist page %s: %v", res.Artists[0].Name, err)
			} else {
				t.Logf("artist page %s: albums=%d songs=%d error=%q", page.Artist.Name, len(page.Albums), len(page.Songs), page.Error)
			}
		}
	}
	// Save one song for real: the download path people use.
	saved, err := n.saveSong(ctx, first[0].ID)
	if err != nil {
		t.Errorf("save %s: %v", first[0].Title, err)
	} else {
		l := n.Locals()[0]
		t.Logf("saved %v: %q by %q, album %q, %d bytes, cover=%v", saved, l.Title, l.Artist, l.Album, l.Size, l.Artwork != nil)
	}
}
