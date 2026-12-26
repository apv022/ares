package node

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// ytmTrack is one album or playlist row as YouTube Music sends it.
func ytmTrack(id, title, length, kind string) map[string]any {
	return map[string]any{"musicResponsiveListItemRenderer": map[string]any{
		"playlistItemData": map[string]any{"videoId": id},
		"flexColumns": []any{
			map[string]any{"musicResponsiveListItemFlexColumnRenderer": map[string]any{"text": map[string]any{"runs": []any{
				map[string]any{"text": title, "navigationEndpoint": map[string]any{"watchEndpoint": map[string]any{"videoId": id,
					"watchEndpointMusicSupportedConfigs": map[string]any{"watchEndpointMusicConfig": map[string]any{"musicVideoType": "MUSIC_VIDEO_TYPE_" + kind}}}}}}}}},
		},
		"fixedColumns": []any{map[string]any{"musicResponsiveListItemFixedColumnRenderer": map[string]any{"text": map[string]any{"runs": []any{map[string]any{"text": length}}}}}},
	}}
}

func ytmTwoColumn(head map[string]any, rows ...any) map[string]any {
	return map[string]any{"contents": map[string]any{"twoColumnBrowseResultsRenderer": map[string]any{
		"tabs": []any{map[string]any{"tabRenderer": map[string]any{"content": map[string]any{"sectionListRenderer": map[string]any{"contents": []any{head}}}}}},
		"secondaryContents": map[string]any{"sectionListRenderer": map[string]any{"contents": []any{
			map[string]any{"musicShelfRenderer": map[string]any{"contents": rows}}}}},
	}}}
}

// An album page that lists a song's music video plays the album's audio track instead,
// matched by title and length from the album's audio playlist, not by position: the
// playlist here is missing track 1, so positions are off by one.
func TestAlbumPlaysAlbumVersionNotVideo(t *testing.T) {
	album := ytmTwoColumn(map[string]any{"musicResponsiveHeaderRenderer": map[string]any{
		"title": map[string]any{"runs": []any{map[string]any{"text": "Bad Vibes Forever"}}},
		"buttons": []any{map[string]any{"musicPlayButtonRenderer": map[string]any{"playNavigationEndpoint": map[string]any{
			"watchEndpoint": map[string]any{"playlistId": "OLAK5uy_fixtureAudioPlaylist00000000000"}}}}},
	}},
		ytmTrack("introATV000", "introduction", "1:44", "ATV"),
		ytmTrack("videoOMV000", "bad vibes forever (feat. PnB Rock & Trippie Redd)", "2:31", "OMV"),
		ytmTrack("onlyVideo00", "a song with only a video", "3:00", "OMV"),
	)
	playlist := ytmTwoColumn(map[string]any{},
		ytmTrack("otherATV000", "bad vibes forever (feat. PnB Rock & Trippie Redd) [live]", "4:10", "ATV"),
		ytmTrack("albumATV000", "bad vibes forever (feat. PnB Rock & Trippie Redd)", "2:31", "ATV"),
	)
	var browsed []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var body struct{ BrowseID string }
		_ = json.Unmarshal(b, &body)
		browsed = append(browsed, body.BrowseID)
		reply := album
		if body.BrowseID == "VLOLAK5uy_fixtureAudioPlaylist00000000000" {
			reply = playlist
		}
		_ = json.NewEncoder(w).Encode(reply)
	}))
	defer srv.Close()
	n := openTestNode(t)
	n.ytmURL = srv.URL + "/"
	p, err := n.YTMAlbum(context.Background(), "MPREb_fixture")
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, s := range p.Songs {
		got = append(got, s.ID+":"+s.VideoType)
	}
	want := []string{"introATV000:ATV", "albumATV000:ATV", "onlyVideo00:OMV"}
	if len(got) != 3 || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Fatalf("songs %v, want %v (browsed %v)", got, want, browsed)
	}
	if p.Songs[1].DurationMS != 151000 || p.Songs[2].DurationMS != 180000 {
		t.Fatalf("lengths %d %d", p.Songs[1].DurationMS, p.Songs[2].DurationMS)
	}
}

// A saved copy of a different length is another version (a video against the album
// track); the same length is the same song.
func TestLocalSongKeepsVersionsApart(t *testing.T) {
	n := openTestNode(t)
	lib := t.TempDir()
	if _, err := n.SetLocalPaths(&lib, nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(n.LibraryDir(), "x.m4a"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	lf := n.folder()
	lf.mu.Lock()
	lf.local = append(lf.local, LocalTrack{ID: "tvideo", Title: "Song", Artist: "Singer", DurationMS: 162000, Path: "x.m4a", Size: 1})
	lf.mu.Unlock()
	if _, ok := n.localSong("Song", "Singer", "", 151000); ok {
		t.Fatal("a 2:31 album track matched the saved 2:42 video")
	}
	if _, ok := n.localSong("Song", "Singer", "", 163000); !ok {
		t.Fatal("same length should match")
	}
}

// Listen again (history) shows a saved song's cover and heart, for plays already recorded.
func TestHistoryShowsSavedSongCover(t *testing.T) {
	n := openTestNode(t)
	lib := t.TempDir()
	if _, err := n.SetLocalPaths(&lib, nil); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	tide, _ := os.ReadFile("../../fixtures/audio/low-tide.flac")
	if err := os.WriteFile(filepath.Join(dir, "Low Tide.flac"), tide, 0o600); err != nil {
		t.Fatal(err)
	}
	writeTestJPEG(t, filepath.Join(dir, "cover.jpg"), 300, 300)
	r, err := n.ImportFolder(context.Background(), dir, "youtube:abcdefghijk")
	if err != nil || len(r.Imported) != 1 || r.Imported[0].Artwork == nil {
		t.Fatal(r, err)
	}
	lt := r.Imported[0]
	if _, err := n.AddHistory(QueueRef{Artist: n.ArtistID(), Track: lt.ID, Draft: lt.Hash}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := n.Like(n.ArtistID(), lt.ID, true, false); err != nil {
		t.Fatal(err)
	}
	tracks := n.History(10)["tracks"].([]TrackView)
	if len(tracks) != 1 || tracks[0].Artwork == nil || tracks[0].Artwork.Hash != lt.Artwork.Hash || !tracks[0].Liked {
		t.Fatalf("history: %+v", tracks)
	}
}
