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
	n.ytmURL = "" // the real YouTube Music API
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	// The YouTube pill: an album the catalogs don't have (APV's example, Dec 23), posted as one
	// long upload. Logged so the Real services run shows what people would see.
	if ups, err := n.YouTubeUploads(ctx, "alan parsons project freudiana"); err != nil || len(ups) == 0 {
		t.Errorf("YouTube uploads: %d, %v", len(ups), err)
	} else {
		long := 0
		for i, u := range ups[:min(8, len(ups))] {
			t.Logf("YouTube upload %d: %s %q by %q, %d min %s", i, u.ID, u.Title, u.Channel, u.DurationMS/60000, u.Note)
			if u.DurationMS > 30*60*1000 {
				long++
			}
		}
		if long == 0 {
			t.Logf("no upload over 30 minutes in the first results")
		}
	}
	// YouTube Music's own API, read the way ytmusicapi does.
	if songs, err := n.YTMSearchSongs(ctx, "xxxtentacion"); err != nil || len(songs) == 0 {
		t.Errorf("YTM songs: %d, %v", len(songs), err)
	} else {
		for i, s := range songs[:min(6, len(songs))] {
			t.Logf("YTM song %d: %+v", i, s)
		}
		if r, err := n.YTMRadio(ctx, songs[0].ID); err != nil || len(r) < 5 {
			t.Errorf("YTM radio: %d, %v", len(r), err)
		} else {
			t.Logf("YTM radio after %q: %+v | %+v | %+v", songs[0].Title, r[0], r[1], r[2])
		}
	}
	if albums, err := n.YTMSearchAlbums(ctx, "xxxtentacion"); err != nil || len(albums) == 0 {
		t.Errorf("YTM albums: %d, %v", len(albums), err)
	} else {
		t.Logf("YTM albums: %+v", albums[:min(4, len(albums))])
		if page, err := n.YTMAlbum(ctx, albums[0].ID); err != nil || len(page.Songs) == 0 {
			t.Errorf("YTM album page: %v", err)
		} else {
			t.Logf("YTM album %+v: %d songs, first %+v", page.Album, len(page.Songs), page.Songs[0])
		}
	}
	// Album pages can list a song's music video; Ares swaps in the album's audio track.
	// Bad Vibes Forever's title track is listed at 2:31 while its video runs 2:42.
	if albums, err := n.YTMSearchAlbums(ctx, "bad vibes forever xxxtentacion"); err != nil || len(albums) == 0 {
		t.Errorf("YTM albums for Bad Vibes Forever: %d, %v", len(albums), err)
	} else if page, err := n.YTMAlbum(ctx, albums[0].ID); err != nil {
		t.Errorf("YTM album Bad Vibes Forever: %v", err)
	} else {
		videos := 0
		for i, s := range page.Songs {
			if s.VideoType != "ATV" {
				videos++
			}
			if i < 6 || s.VideoType != "ATV" {
				t.Logf("album track %d: %s %s %q %d ms", i+1, s.ID, s.VideoType, s.Title, s.DurationMS)
			}
		}
		t.Logf("album %q: %d tracks, %d still not audio tracks after the swap", page.Album.Title, len(page.Songs), videos)
	}
	if artists, err := n.YTMSearchArtists(ctx, "xxx"); err != nil || len(artists) == 0 {
		t.Errorf("YTM artists: %d, %v", len(artists), err)
	} else {
		t.Logf("YTM artists for xxx: %+v", artists[:min(4, len(artists))])
		if page, err := n.YTMArtist(ctx, artists[0].ID); err != nil || len(page.Songs) == 0 {
			t.Errorf("YTM artist page: %v", err)
		} else {
			t.Logf("YTM artist %+v: %d songs, %d albums, first album %+v", page.Artist, len(page.Songs), len(page.Albums), page.Albums)
		}
	}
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
