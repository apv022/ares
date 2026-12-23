package node

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

const (
	mbRadiohead = "a74b1b7f-71a5-4011-9441-d0b5e4122711"
	mbOKC       = "b1392450-e666-3926-a536-22c65f834433"
	mbKarma     = "11111111-2222-3333-4444-555555555555"
	mbParanoid  = "11111111-2222-3333-4444-666666666666"
	mbKarmaLive = "11111111-2222-3333-4444-777777777777"
)

// fakeMusicBrainz answers the few MusicBrainz web service calls Ares makes.
func fakeMusicBrainz(t *testing.T, calls *atomic.Int32) *httptest.Server {
	credit := `[{"name":"Radiohead","joinphrase":"","artist":{"id":"` + mbRadiohead + `","name":"Radiohead"}}]`
	rg := `{"id":"` + mbOKC + `","title":"OK Computer","primary-type":"Album","secondary-types":[],"first-release-date":"1997-05-21"}`
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if !strings.HasPrefix(r.Header.Get("User-Agent"), "Ares/") || strings.HasPrefix(r.URL.Path, "/ws/") && r.URL.Query().Get("fmt") != "json" {
			http.Error(w, "bad client", 400)
			return
		}
		switch {
		case r.URL.Path == "/release-group/"+mbOKC+"/front-250":
			http.Redirect(w, r, "/images/okc.jpg", http.StatusTemporaryRedirect)
		case r.URL.Path == "/images/okc.jpg":
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write(testCoverJPEG)
		case strings.HasPrefix(r.URL.Path, "/release-group/"):
			http.NotFound(w, r)
		case r.URL.Path == "/ws/2/artist":
			fmt.Fprint(w, `{"artists":[{"id":"`+mbRadiohead+`","name":"Radiohead","score":100,"type":"Group","country":"GB","life-span":{"begin":"1985"}}]}`)
		case r.URL.Path == "/ws/2/recording":
			fmt.Fprint(w, `{"recordings":[
 {"id":"`+mbKarma+`","title":"Karma Police","length":264000,"score":100,"artist-credit":`+credit+`,"releases":[
   {"id":"r1","title":"OK Computer","status":"Official","date":"1997-05-21","release-group":`+rg+`,"media":[{"track":[{"number":"6"}]}]},
   {"id":"r2","title":"Karma Police","status":"Official","date":"1997-08-25","release-group":{"id":"c1392450-e666-3926-a536-22c65f834433","title":"Karma Police","primary-type":"Single","first-release-date":"1997-08-25"},"media":[{"track":[{"number":"1"}]}]}]},
 {"id":"`+mbKarmaLive+`","title":"Karma Police","length":280000,"score":95,"artist-credit":`+credit+`,"releases":[{"id":"r3","title":"Bootleg","status":"Bootleg","release-group":{"id":"d1392450-e666-3926-a536-22c65f834433","title":"Bootleg","primary-type":"Album","secondary-types":["Live"]}}]},
 {"id":"not-an-id","title":"Junk","score":90,"artist-credit":`+credit+`}]}`)
		case r.URL.Path == "/ws/2/artist/"+mbRadiohead:
			fmt.Fprint(w, `{"id":"`+mbRadiohead+`","name":"Radiohead","type":"Group","country":"GB","life-span":{"begin":"1985"}}`)
		case r.URL.Path == "/ws/2/release-group" && r.URL.Query().Get("artist") == mbRadiohead:
			fmt.Fprint(w, `{"release-groups":[`+rg+`,{"id":"e1392450-e666-3926-a536-22c65f834433","title":"I Might Be Wrong","primary-type":"Album","secondary-types":["Live"],"first-release-date":"2001-11-12"}]}`)
		case r.URL.Path == "/ws/2/release" && r.URL.Query().Get("release-group") == mbOKC:
			fmt.Fprint(w, `{"releases":[{"id":"r1","title":"OK Computer","status":"Official","date":"1997-05-21","artist-credit":`+credit+`,"release-group":`+rg+`,"media":[{"format":"CD","tracks":[
 {"number":"1","position":1,"title":"Airbag","length":284000,"recording":{"id":"11111111-2222-3333-4444-888888888888","title":"Airbag","length":284000}},
 {"number":"2","position":2,"title":"Paranoid Android","length":383000,"recording":{"id":"`+mbParanoid+`","title":"Paranoid Android","length":383000}},
 {"number":"6","position":6,"title":"Karma Police","length":264000,"recording":{"id":"`+mbKarma+`","title":"Karma Police","length":264000}}]}]}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
}

func TestMusicIndexSearchPagesAndOffline(t *testing.T) {
	n := openTestNode(t)
	var calls atomic.Int32
	srv := fakeMusicBrainz(t, &calls)
	n.mbIndex().base = srv.URL
	ctx := context.Background()
	res, err := n.SearchIndex(ctx, "radiohed karma", true)
	if err != nil || !res.Live {
		t.Fatal(res, err)
	}
	if len(res.Songs) != 1 || res.Songs[0].ID != mbKarma || res.Songs[0].Album != "OK Computer" || res.Songs[0].Number != 6 {
		t.Fatalf("one Karma Police from the album, duplicates and bootlegs folded: %+v", res.Songs)
	}
	if len(res.Artists) != 1 || res.Artists[0].Country != "GB" {
		t.Fatal(res.Artists)
	}
	page, err := n.IndexArtist(ctx, mbRadiohead)
	if err != nil || len(page.Albums) != 1 || page.Albums[0].Title != "OK Computer" || page.Albums[0].Year != "1997" {
		t.Fatalf("live albums stay off the artist page: %+v %v", page, err)
	}
	album, err := n.IndexAlbum(ctx, mbOKC)
	if err != nil || len(album.Songs) != 3 || album.Songs[1].Title != "Paranoid Android" || album.Songs[1].Number != 2 {
		t.Fatal(album, err)
	}
	// The album cover comes from the cover archive once, then from the private cache.
	cover, err := n.AlbumCover(ctx, mbOKC)
	if err != nil || len(cover) == 0 {
		t.Fatal("cover", err)
	}
	if _, err := n.AlbumCover(ctx, "c1392450-e666-3926-a536-22c65f834433"); err == nil {
		t.Fatal("an album without a cover returns not found")
	}
	// Offline: the saved index still answers, spelling and all, and pages come from it.
	srv.Close()
	before := calls.Load()
	res, err = n.SearchIndex(ctx, "paranoid andriod", false)
	if err != nil || len(res.Songs) != 1 || res.Songs[0].ID != mbParanoid || calls.Load() != before {
		t.Fatal(res, err)
	}
	if res, _ := n.SearchIndex(ctx, "ok computr", true); res.Live || res.Error == "" || len(res.Albums) == 0 {
		t.Fatal("offline live search falls back to the saved index", res)
	}
	if _, err := n.IndexAlbum(ctx, mbOKC); err != nil {
		t.Fatal(err)
	}
	if c, err := n.AlbumCover(ctx, mbOKC); err != nil || len(c) == 0 {
		t.Fatal("cached cover offline", err)
	}
	// It persists.
	n.mb = mbState{}
	if res, _ := n.SearchIndex(ctx, "karma", false); len(res.Songs) == 0 {
		t.Fatal("index not saved")
	}
}

func TestMatchScore(t *testing.T) {
	s := &IndexSong{Title: "Karma Police", Artist: "Radiohead", LengthMS: 264000}
	good := ytCandidate{ID: "aaaaaaaaaaa", Title: "Karma Police", Channel: "Radiohead - Topic", Duration: 263}
	video := ytCandidate{ID: "bbbbbbbbbbb", Title: "Radiohead - Karma Police (Official Music Video)", Channel: "Radiohead", Duration: 270}
	for _, c := range []ytCandidate{good, video} {
		if sc, why := matchScore(s, c); sc == 0 {
			t.Fatal("rejected", c, why)
		}
	}
	if a, _ := matchScore(s, good); a <= first(matchScore(s, video)) {
		t.Fatal("the label's audio upload should win over the video")
	}
	for _, c := range []ytCandidate{
		{ID: "ccccccccccc", Title: "Karma Police (Live at Glastonbury)", Channel: "Radiohead", Duration: 280},
		{ID: "ddddddddddd", Title: "Karma Police - Piano Cover", Channel: "Someone", Duration: 250},
		{ID: "eeeeeeeeeee", Title: "Karma Police 10 hours", Channel: "Loops", Duration: 36000},
		{ID: "fffffffffff", Title: "Paranoid Android", Channel: "Radiohead - Topic", Duration: 383},
		{ID: "ggggggggggg", Title: "Karma Police", Channel: "Random Uploads", Duration: 190},
		{ID: "bad", Title: "Karma Police", Channel: "Radiohead - Topic", Duration: 264},
	} {
		if sc, why := matchScore(s, c); sc != 0 || why == "" {
			t.Errorf("accepted %q from %q (%d)", c.Title, c.Channel, sc)
		} else {
			t.Logf("skipped %q from %q: %s", c.Title, c.Channel, why)
		}
	}
	live := &IndexSong{Title: "Karma Police (live)", Artist: "Radiohead", LengthMS: 280000}
	if sc, _ := matchScore(live, ytCandidate{ID: "ccccccccccc", Title: "Karma Police (Live)", Channel: "Radiohead", Duration: 281}); sc == 0 {
		t.Fatal("a live recording may match a live video")
	}
}

func TestPlayIndexSongFindsSavesAndLinks(t *testing.T) {
	t.Setenv("SOL_FILES", t.TempDir())
	n := openTestNode(t)
	var calls atomic.Int32
	srv := fakeMusicBrainz(t, &calls)
	defer srv.Close()
	n.mbIndex().base = srv.URL
	ctx := context.Background()
	if _, err := n.SearchIndex(ctx, "karma police", true); err != nil {
		t.Fatal(err)
	}
	trace := filepath.Join(t.TempDir(), "trace")
	src, _ := filepath.Abs("../../fixtures/audio/low-tide.flac")
	entries, _ := json.Marshal(map[string]any{"entries": []map[string]any{
		{"id": "ccccccccccc", "title": "Karma Police (Live)", "channel": "Radiohead", "duration": 280},
		{"id": "ddddddddddd", "title": "Karma Police cover", "channel": "Someone", "duration": 250},
		{"id": "aaaaaaaaaaa", "title": "Karma Police", "channel": "Radiohead - Topic", "duration": 263},
	}})
	n.bundled = filepath.Join(t.TempDir(), "fixture")
	script := fmt.Sprintf(`#!/bin/sh
set -eu
for last; do :; done
case "$last" in
 'ytsearch8:Radiohead - Karma Police') echo search >> %q; echo '%s' ;;
 'ytsearch8:Radiohead - Paranoid Android') echo '{"entries":[{"id":"hhhhhhhhhhh","title":"Paranoid Android (Live)","channel":"Radiohead","duration":400},{"id":"iiiiiiiiiii","title":"Paranoid Android piano cover","channel":"Keys","duration":380}]}' ;;
 'https://music.youtube.com/watch?v=aaaaaaaaaaa')
   echo audio >> %q
   mkdir -p 'NA - NA'; cp %q 'NA - NA/NA Karma Police.flac'
   echo '{"title":"Karma Police","channel":"Radiohead - Topic"}' > 'NA - NA/NA Karma Police.info.json'
   echo aaaaaaaaaaa ;;
 *) exit 2 ;;
esac
`, trace, entries, trace, src)
	if err := os.WriteFile(n.bundled, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	got, err := n.PlayIndexSong(ctx, mbKarma)
	if err != nil {
		t.Fatal(err)
	}
	l := n.localByID(got["track"])
	if l == nil || l.Source != "youtube:aaaaaaaaaaa" || l.Recording != mbKarma || l.Title != "Karma Police" || l.Artist != "Radiohead" || l.Album != "OK Computer" || l.TrackNumber != 6 {
		t.Fatalf("saved with the index labels: %+v", l)
	}
	if !strings.HasPrefix(l.Path, filepath.Join("Radiohead", "OK Computer", "06 ")) {
		t.Fatal(l.Path)
	}
	again, err := n.PlayIndexSong(ctx, mbKarma)
	if err != nil || again["track"] != got["track"] {
		t.Fatal(again, err)
	}
	if b, _ := os.ReadFile(trace); string(b) != "search\naudio\n" {
		t.Fatalf("one search and one download, then none: %q", b)
	}
	lib := n.Library()
	if len(lib) != 1 || lib[0].Recording != mbKarma {
		t.Fatal(lib)
	}
	if res, _ := n.SearchIndex(ctx, "karma", false); res.Songs[0].Local != got["track"] {
		t.Fatal("index song not linked to the saved file", res.Songs[0])
	}
	// No match is an error and saves nothing.
	if _, err := n.SearchIndex(ctx, "paranoid", true); err != nil {
		t.Fatal(err)
	}
	if _, err := n.IndexAlbum(ctx, mbOKC); err != nil {
		t.Fatal(err)
	}
	if _, err := n.PlayIndexSong(ctx, mbParanoid); err == nil || len(n.Locals()) != 1 || !strings.Contains(err.Error(), "the results were") {
		t.Fatal("expected no match with a reason", err)
	} else {
		t.Log(err)
	}
	if s := n.indexSong(mbParanoid); s == nil || s.Miss == "" {
		t.Fatal("the miss reason is kept for the song row", s)
	}
	radio, err := n.IndexRadio(ctx, mbKarma, nil, 5)
	if err != nil || len(radio) == 0 {
		t.Fatal(radio, err)
	}
	for _, s := range radio {
		if s.ID == mbKarma || s.Title == "Karma Police" {
			t.Fatal("radio repeats the song", radio)
		}
	}
}

func first(a int, _ string) int { return a }

var testCoverJPEG = func() []byte {
	img := image.NewRGBA(image.Rect(0, 0, 40, 40))
	for y := 0; y < 40; y++ {
		for x := 0; x < 40; x++ {
			img.Set(x, y, color.RGBA{200, uint8(x * 6), 60, 255})
		}
	}
	var b bytes.Buffer
	_ = jpeg.Encode(&b, img, nil)
	return b.Bytes()
}()

func TestMusicBrainzArtistQueryFindsPartsAndTypos(t *testing.T) {
	for q, want := range map[string]string{
		"xxx":          `"xxx"^4 OR (xxx*)^2 OR (xxx)`,
		"XXXTentacon":  `"xxxtentacon"^4 OR (xxxtentacon*)^2 OR (xxxtentacon~)`,
		"daft  punk!":  `"daft punk"^4 OR (daft* AND punk*)^2 OR (daft~ AND punk~)`,
		"Sigur Rós":    `"sigur rós"^4 OR (sigur* AND rós*)^2 OR (sigur~ AND rós)`,
		`AC/DC "live"`: `"acdc live"^4 OR (acdc* AND live*)^2 OR (acdc~ AND live~)`,
	} {
		if got := mbArtistQuery(q); got != want {
			t.Errorf("%q: %s, want %s", q, got, want)
		}
	}
}

// ytmSearchRow is one Songs search result as YouTube Music sends it.
func ytmSearchRow(id, title, artist, length, kind string) map[string]any {
	return map[string]any{"musicResponsiveListItemRenderer": map[string]any{
		"playlistItemData": map[string]any{"videoId": id},
		"flexColumns": []any{
			map[string]any{"musicResponsiveListItemFlexColumnRenderer": map[string]any{"text": map[string]any{"runs": []any{
				map[string]any{"text": title, "navigationEndpoint": map[string]any{"watchEndpoint": map[string]any{"videoId": id,
					"watchEndpointMusicSupportedConfigs": map[string]any{"watchEndpointMusicConfig": map[string]any{"musicVideoType": "MUSIC_VIDEO_TYPE_" + kind}}}}}}}}},
			map[string]any{"musicResponsiveListItemFlexColumnRenderer": map[string]any{"text": map[string]any{"runs": []any{
				map[string]any{"text": artist, "navigationEndpoint": map[string]any{"browseEndpoint": map[string]any{"browseId": "UCfixtureArtist0000000000"}}},
				map[string]any{"text": " • "},
				map[string]any{"text": "OK Computer", "navigationEndpoint": map[string]any{"browseEndpoint": map[string]any{"browseId": "MPREb_fixtureAlbum"}}},
				map[string]any{"text": " • "},
				map[string]any{"text": length},
			}}}},
		},
	}}
}

// An index song finds its upload through YouTube Music's API, in one quick request with no
// yt-dlp run, keeping the matching rules (the live version and a wrong-length upload are
// skipped); saving that result links it to the index song. The app then plays it while it
// downloads (0.1.43, APV: "instantaneous play isn't there yet").
func TestFindIndexVideo(t *testing.T) {
	t.Setenv("SOL_FILES", t.TempDir())
	n := openTestNode(t)
	var calls atomic.Int32
	mb := fakeMusicBrainz(t, &calls)
	defer mb.Close()
	n.mbIndex().base = mb.URL
	ctx := context.Background()
	if _, err := n.SearchIndex(ctx, "karma police", true); err != nil {
		t.Fatal(err)
	}
	var asked atomic.Int32
	ytm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{"contents": map[string]any{"tabbedSearchResultsRenderer": map[string]any{"tabs": []any{
			map[string]any{"tabRenderer": map[string]any{"content": map[string]any{"sectionListRenderer": map[string]any{"contents": []any{
				map[string]any{"musicShelfRenderer": map[string]any{"contents": []any{
					ytmSearchRow("livever0000", "Karma Police (Live)", "Radiohead", "4:40", "ATV"),
					ytmSearchRow("longver0000", "Karma Police", "Radiohead", "5:30", "OMV"),
					ytmSearchRow("albumatv000", "Karma Police", "Radiohead", "4:24", "ATV"),
				}}},
			}}}}},
		}}}})
	}))
	defer ytm.Close()
	n.ytmURL = ytm.URL + "/"
	n.bundled = filepath.Join(t.TempDir(), "never") // no yt-dlp run may happen
	got, err := n.FindIndexVideo(ctx, mbKarma)
	if err != nil || got["video"] != "albumatv000" || asked.Load() != 1 {
		t.Fatalf("found %v (%v), %d requests", got, err, asked.Load())
	}
	n.songs.om.Lock()
	offered := n.songs.offered["albumatv000"]
	n.songs.om.Unlock()
	if !n.now().Before(offered.until) {
		t.Fatal("the found upload isn't offered, so song_stream and song_save would refuse it")
	}
}
