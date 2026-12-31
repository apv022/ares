package node

// A small YouTube Music client: search, album and artist pages, and a song's radio,
// read from the same InnerTube API the YouTube Music website uses. The request shapes and
// where each field sits in the replies follow ytmusicapi (https://github.com/sigma67/ytmusicapi,
// MIT License, Copyright (c) sigma67); see NOTICE. Downloads still go through yt-dlp.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/apv022/ares/internal/media"
	"github.com/apv022/ares/internal/netx"
	"github.com/apv022/ares/internal/store"
)

const ytmBase = "https://music.youtube.com/youtubei/v1/"

// Search filters (ytmusicapi get_search_params): songs, albums, artists.
var ytmFilter = map[string]string{
	"songs":   "EgWKAQIIAWoMEA4QChADEAQQCRAF",
	"albums":  "EgWKAQIYAWoMEA4QChADEAQQCRAF",
	"artists": "EgWKAQIgAWoMEA4QChADEAQQCRAF",
}

// YTSong is one song as YouTube Music lists it.
type YTSong struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Artist     string `json:"artist,omitempty"`
	ArtistID   string `json:"artist_id,omitempty"` // a channel ID (UC…), for the artist page
	Album      string `json:"album,omitempty"`
	AlbumID    string `json:"album_id,omitempty"` // a browse ID (MPRE…), for the album page
	DurationMS int64  `json:"duration_ms,omitempty"`
	Thumb      string `json:"thumb,omitempty"`
	// VideoType is YouTube Music's kind of upload: ATV for a song's audio track (the album
	// version), OMV for an official music video, UGC for other uploads. Empty when not given.
	VideoType string `json:"video_type,omitempty"`
}

// YTAlbum is an album, EP or single.
type YTAlbum struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Type     string `json:"type,omitempty"`
	Artist   string `json:"artist,omitempty"`
	ArtistID string `json:"artist_id,omitempty"`
	Year     string `json:"year,omitempty"`
	Thumb    string `json:"thumb,omitempty"`
}

// YTArtist is an artist's channel on YouTube Music.
type YTArtist struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Thumb string `json:"thumb,omitempty"`
}

// fixtureYTMURL is set only in the Android test peer's build (with -ldflags -X), so its
// searches fall back to the yt-dlp fixture instead of the real YouTube Music API.
var fixtureYTMURL string

func (n *Node) ytmCall(ctx context.Context, endpoint string, body map[string]any) (map[string]any, error) {
	body["context"] = map[string]any{"client": map[string]any{
		"clientName": "WEB_REMIX", "clientVersion": "1." + time.Now().UTC().Format("20060102") + ".01.00", "hl": "en",
	}, "user": map[string]any{}}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	base := ytmBase
	policy := netx.Policy{AllowClearnet: true}
	fake := n.ytmURL
	if fake == "" {
		fake = fixtureYTMURL
	}
	if fake != "" {
		base, policy.AllowLocal = fake, true
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	var out []byte
	for attempt := 0; attempt < 3; attempt++ {
		out, err = policy.PostHeaders(ctx, policy.Client(12*time.Second), base+endpoint+"?alt=json&prettyPrint=false", raw, 8<<20, map[string]string{
			"User-Agent": "Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:128.0) Gecko/20100101 Firefox/128.0",
			"Origin":     "https://music.youtube.com", "Referer": "https://music.youtube.com/",
		})
		if err == nil || ctx.Err() != nil || fake != "" {
			break
		}
		time.Sleep(time.Duration(attempt+1) * 400 * time.Millisecond)
	}
	if err != nil {
		return nil, errors.New("YouTube is not answering")
	}
	var m map[string]any
	if json.Unmarshal(out, &m) != nil {
		return nil, errors.New("YouTube sent a reply Ares could not read")
	}
	return m, nil
}

// nav walks a decoded JSON value by map keys and list indexes; nil when a step is missing.
func nav(v any, path ...any) any {
	for _, p := range path {
		switch k := p.(type) {
		case string:
			m, ok := v.(map[string]any)
			if !ok {
				return nil
			}
			v = m[k]
		case int:
			l, ok := v.([]any)
			if !ok {
				return nil
			}
			if k < 0 {
				k += len(l)
			}
			if k < 0 || k >= len(l) {
				return nil
			}
			v = l[k]
		}
	}
	return v
}

func navStr(v any, path ...any) string { s, _ := nav(v, path...).(string); return s }
func navList(v any, path ...any) []any { l, _ := nav(v, path...).([]any); return l }

// thumb picks the largest thumbnail and asks for a 400px square version where it can.
func thumb(v any) string {
	l := navList(v, "thumbnail", "musicThumbnailRenderer", "thumbnail", "thumbnails")
	if l == nil {
		l = navList(v, "thumbnail", "thumbnails")
	}
	if l == nil {
		l = navList(v, "thumbnail", "croppedSquareThumbnailRenderer", "thumbnail", "thumbnails")
	}
	u := navStr(l, -1, "url")
	if i := strings.Index(u, "=w"); i > 0 && strings.Contains(u, "googleusercontent.com") {
		u = u[:i] + "=w400-h400-l90-rj"
	}
	return u
}

// sectionItems returns every list item in a search or browse reply's shelves.
func sectionItems(sections []any) []any {
	var out []any
	for _, s := range sections {
		for _, shelf := range []string{"musicShelfRenderer", "musicPlaylistShelfRenderer"} {
			for _, it := range navList(s, shelf, "contents") {
				if r := nav(it, "musicResponsiveListItemRenderer"); r != nil {
					out = append(out, r)
				}
			}
		}
	}
	return out
}

func flexRuns(item any, col int) []any {
	return navList(item, "flexColumns", col, "musicResponsiveListItemFlexColumnRenderer", "text", "runs")
}

var durationText = regexp.MustCompile(`^(\d+:)?\d+:\d\d$`)
var yearText = regexp.MustCompile(`^\d{4}$`)

func parseDuration(s string) int64 {
	var total int64
	for _, part := range strings.Split(s, ":") {
		v, err := strconv.ParseInt(part, 10, 64)
		if err != nil {
			return 0
		}
		total = total*60 + v
	}
	return total * 1000
}

// songFromRuns reads artists, album and duration from a song's second column (or a watch
// item's byline), the way ytmusicapi's parse_song_runs does.
func songFromRuns(s *YTSong, runs []any) {
	var artists []string
	for _, r := range runs {
		text := navStr(r, "text")
		if strings.TrimSpace(text) == "•" || strings.TrimSpace(text) == "&" || strings.TrimSpace(text) == "," || text == " • " {
			continue
		}
		browse := navStr(r, "navigationEndpoint", "browseEndpoint", "browseId")
		switch {
		case browse != "" && (strings.HasPrefix(browse, "MPRE") || strings.Contains(browse, "release_detail")):
			s.Album, s.AlbumID = text, browse
		case browse != "":
			artists = append(artists, text)
			if s.ArtistID == "" {
				s.ArtistID = browse
			}
		case durationText.MatchString(strings.TrimSpace(text)):
			s.DurationMS = parseDuration(strings.TrimSpace(text))
		case yearText.MatchString(strings.TrimSpace(text)), strings.Contains(text, " views"), strings.Contains(text, " plays"):
		case strings.TrimSpace(text) == "Song" || strings.TrimSpace(text) == "Video" || strings.TrimSpace(text) == "":
		default:
			if len(artists) == 0 && s.ArtistID == "" {
				artists = append(artists, strings.TrimSpace(text))
			}
		}
	}
	if len(artists) > 0 {
		s.Artist = strings.Join(artists, ", ")
	}
}

func songItem(item any) (YTSong, bool) {
	s := YTSong{
		ID:    firstSet(navStr(item, "playlistItemData", "videoId"), navStr(flexRuns(item, 0), 0, "navigationEndpoint", "watchEndpoint", "videoId")),
		Title: navStr(flexRuns(item, 0), 0, "text"),
		Thumb: thumb(item),
	}
	play := nav(item, "overlay", "musicItemThumbnailOverlayRenderer", "content", "musicPlayButtonRenderer", "playNavigationEndpoint", "watchEndpoint")
	if s.ID == "" {
		s.ID = navStr(play, "videoId")
	}
	s.VideoType = videoType(firstSet(
		navStr(flexRuns(item, 0), 0, "navigationEndpoint", "watchEndpoint", "watchEndpointMusicSupportedConfigs", "watchEndpointMusicConfig", "musicVideoType"),
		navStr(play, "watchEndpointMusicSupportedConfigs", "watchEndpointMusicConfig", "musicVideoType")))
	songFromRuns(&s, flexRuns(item, 1))
	if s.DurationMS == 0 {
		// album track lists keep the length in a fixed column
		t := navStr(item, "fixedColumns", 0, "musicResponsiveListItemFixedColumnRenderer", "text", "runs", 0, "text")
		s.DurationMS = parseDuration(t)
	}
	return s, songID.MatchString(s.ID) && s.Title != ""
}

// videoType shortens YouTube Music's MUSIC_VIDEO_TYPE_ATV (and OMV, UGC, ...) to ATV.
func videoType(t string) string { return strings.TrimPrefix(t, "MUSIC_VIDEO_TYPE_") }

func searchSections(m map[string]any) []any {
	if tabs := navList(m, "contents", "tabbedSearchResultsRenderer", "tabs"); tabs != nil {
		return navList(tabs, 0, "tabRenderer", "content", "sectionListRenderer", "contents")
	}
	return navList(m, "contents", "sectionListRenderer", "contents")
}

// YTMSearchSongs lists songs for a query, in YouTube Music's order.
func (n *Node) YTMSearchSongs(ctx context.Context, q string) ([]YTSong, error) {
	m, err := n.ytmCall(ctx, "search", map[string]any{"query": q, "params": ytmFilter["songs"]})
	if err != nil {
		return nil, err
	}
	out := []YTSong{}
	for _, it := range sectionItems(searchSections(m)) {
		if s, ok := songItem(it); ok {
			out = append(out, s)
		}
	}
	return out, nil
}

// YTMSearchAlbums lists albums, EPs and singles for a query.
func (n *Node) YTMSearchAlbums(ctx context.Context, q string) ([]YTAlbum, error) {
	m, err := n.ytmCall(ctx, "search", map[string]any{"query": q, "params": ytmFilter["albums"]})
	if err != nil {
		return nil, err
	}
	out := []YTAlbum{}
	for _, it := range sectionItems(searchSections(m)) {
		a := YTAlbum{ID: navStr(it, "navigationEndpoint", "browseEndpoint", "browseId"), Title: navStr(flexRuns(it, 0), 0, "text"), Thumb: thumb(it)}
		for _, r := range flexRuns(it, 1) {
			text := strings.TrimSpace(navStr(r, "text"))
			browse := navStr(r, "navigationEndpoint", "browseEndpoint", "browseId")
			switch {
			case text == "" || text == "•":
			case browse != "" && a.ArtistID == "":
				a.Artist, a.ArtistID = text, browse
			case yearText.MatchString(text):
				a.Year = text
			case a.Type == "" && (text == "Album" || text == "Single" || text == "EP"):
				a.Type = text
			case browse == "" && a.Artist == "" && a.Type != "":
				a.Artist = text
			}
		}
		if strings.HasPrefix(a.ID, "MPRE") && a.Title != "" {
			out = append(out, a)
		}
	}
	return out, nil
}

// YTMSearchArtists lists artists for a query.
func (n *Node) YTMSearchArtists(ctx context.Context, q string) ([]YTArtist, error) {
	m, err := n.ytmCall(ctx, "search", map[string]any{"query": q, "params": ytmFilter["artists"]})
	if err != nil {
		return nil, err
	}
	out := []YTArtist{}
	for _, it := range sectionItems(searchSections(m)) {
		a := YTArtist{ID: navStr(it, "navigationEndpoint", "browseEndpoint", "browseId"), Name: navStr(flexRuns(it, 0), 0, "text"), Thumb: thumb(it)}
		if strings.HasPrefix(a.ID, "UC") && a.Name != "" {
			out = append(out, a)
		}
	}
	return out, nil
}

// YTMRadio lists what YouTube Music plays after a song (its "radio").
func (n *Node) YTMRadio(ctx context.Context, video string) ([]YTSong, error) {
	return n.ytmStation(ctx, video, false)
}

func (n *Node) ytmStation(ctx context.Context, video string, includeSeed bool) ([]YTSong, error) {
	m, err := n.ytmCall(ctx, "next", map[string]any{"videoId": video, "playlistId": "RDAMVM" + video,
		"isAudioOnly": true, "enablePersistentPlaylistPanel": true, "tunerSettingValue": "AUTOMIX_SETTING_NORMAL"})
	if err != nil {
		return nil, err
	}
	tabs := navList(m, "contents", "singleColumnMusicWatchNextResultsRenderer", "tabbedRenderer", "watchNextTabbedResultsRenderer", "tabs")
	items := navList(tabs, 0, "tabRenderer", "content", "musicQueueRenderer", "content", "playlistPanelRenderer", "contents")
	out := []YTSong{}
	for _, it := range items {
		r := nav(it, "playlistPanelVideoRenderer")
		if r == nil {
			r = nav(it, "playlistPanelVideoWrapperRenderer", "primaryRenderer", "playlistPanelVideoRenderer")
		}
		if r == nil || nav(r, "unplayableText") != nil {
			continue
		}
		s := YTSong{ID: navStr(r, "videoId"), Title: navStr(r, "title", "runs", 0, "text"), Thumb: thumb(r),
			DurationMS: parseDuration(navStr(r, "lengthText", "runs", 0, "text")),
			VideoType:  videoType(navStr(r, "navigationEndpoint", "watchEndpoint", "watchEndpointMusicSupportedConfigs", "watchEndpointMusicConfig", "musicVideoType"))}
		songFromRuns(&s, navList(r, "longBylineText", "runs"))
		if songID.MatchString(s.ID) && s.Title != "" && (includeSeed || s.ID != video) {
			out = append(out, s)
		}
	}
	return out, nil
}

// YTAlbumPage is an album with its tracks.
type YTAlbumPage struct {
	Album YTAlbum  `json:"album"`
	Songs []YTSong `json:"songs"`
}

// YTMAlbum reads an album page (a browse ID starting MPRE).
func (n *Node) YTMAlbum(ctx context.Context, id string) (*YTAlbumPage, error) {
	if !strings.HasPrefix(id, "MPRE") || len(id) > 64 {
		return nil, errors.New("not a YouTube Music album")
	}
	m, err := n.ytmCall(ctx, "browse", map[string]any{"browseId": id})
	if err != nil {
		return nil, err
	}
	page := &YTAlbumPage{Album: YTAlbum{ID: id}, Songs: []YTSong{}}
	// Newer layout: a two-column page with the header on the left.
	head := nav(m, "contents", "twoColumnBrowseResultsRenderer", "tabs", 0, "tabRenderer", "content", "sectionListRenderer", "contents", 0, "musicResponsiveHeaderRenderer")
	if head == nil {
		head = nav(m, "header", "musicDetailHeaderRenderer")
	}
	page.Album.Title = navStr(head, "title", "runs", 0, "text")
	page.Album.Thumb = thumb(head)
	for _, r := range navList(head, "straplineTextOne", "runs") {
		if b := navStr(r, "navigationEndpoint", "browseEndpoint", "browseId"); b != "" && page.Album.ArtistID == "" {
			page.Album.Artist, page.Album.ArtistID = navStr(r, "text"), b
		}
	}
	for _, r := range navList(head, "subtitle", "runs") {
		t := strings.TrimSpace(navStr(r, "text"))
		switch {
		case yearText.MatchString(t):
			page.Album.Year = t
		case t == "Album" || t == "Single" || t == "EP":
			page.Album.Type = t
		}
	}
	sections := navList(m, "contents", "twoColumnBrowseResultsRenderer", "secondaryContents", "sectionListRenderer", "contents")
	if sections == nil {
		sections = navList(m, "contents", "singleColumnBrowseResultsRenderer", "tabs", 0, "tabRenderer", "content", "sectionListRenderer", "contents")
	}
	for _, it := range sectionItems(sections) {
		s, ok := songItem(it)
		if !ok {
			continue
		}
		if s.Artist == "" {
			s.Artist, s.ArtistID = page.Album.Artist, page.Album.ArtistID
		}
		s.Album, s.AlbumID = page.Album.Title, id
		if s.Thumb == "" {
			s.Thumb = page.Album.Thumb
		}
		page.Songs = append(page.Songs, s)
	}
	if page.Album.Title == "" && len(page.Songs) == 0 {
		return nil, errors.New("YouTube has no such album")
	}
	// An album page can list a song's music video in place of the song (a different
	// length, a video still for a cover). The album's audio playlist (OLAK5uy_…) holds the
	// album versions: use those, matched by title and length, not by position alone.
	if list := findString(m, "OLAK5uy_"); list != "" && anyVideo(page.Songs) {
		if audio, err := n.ytmPlaylistSongs(ctx, list); err == nil {
			n.logf("ares: album %s: %d of %d tracks swapped from a video to the album's audio track", id, albumVersions(page.Songs, audio), len(page.Songs))
		} else {
			n.logf("ares: album %s audio playlist: %v", id, err)
		}
	}
	return page, nil
}

func anyVideo(songs []YTSong) bool {
	for _, s := range songs {
		if s.VideoType != "" && s.VideoType != "ATV" {
			return true
		}
	}
	return false
}

// albumVersions swaps each album track that is a video for the audio track of the same
// song from the album's audio playlist: same title (notes in brackets aside), a length
// within 3 seconds of what the album page lists when the playlist has it, preferring the
// same position. A video with no audio version stays, keeping the album page's length.
func albumVersions(songs, audio []YTSong) (swapped int) {
	used := map[int]bool{}
	for i := range songs {
		s := &songs[i]
		if s.VideoType == "" || s.VideoType == "ATV" {
			continue
		}
		best := -1
		for j, a := range audio {
			if used[j] || a.ID == s.ID || (a.VideoType != "" && a.VideoType != "ATV") || plainTitle(a.Title) != plainTitle(s.Title) {
				continue
			}
			if s.DurationMS > 0 && a.DurationMS > 0 && absMS(s.DurationMS-a.DurationMS) > 3000 {
				continue
			}
			if best < 0 || absInt(j-i) < absInt(best-i) {
				best = j
			}
		}
		if best >= 0 {
			used[best] = true
			swapped++
			s.ID, s.VideoType = audio[best].ID, "ATV"
			if s.DurationMS == 0 {
				s.DurationMS = audio[best].DurationMS
			}
		}
	}
	return swapped
}

func absMS(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// plainTitle is a title for comparing two uploads of one song: lower case, no notes in
// brackets ("(Official Video)", "[feat. ...]"), letters and digits only.
func plainTitle(t string) string {
	t = bracketNote.ReplaceAllString(strings.ToLower(t), "")
	var b strings.Builder
	for _, r := range t {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// findString returns the first string in a reply that starts with prefix.
func findString(v any, prefix string) string {
	switch t := v.(type) {
	case string:
		if strings.HasPrefix(t, prefix) {
			return t
		}
	case []any:
		for _, x := range t {
			if s := findString(x, prefix); s != "" {
				return s
			}
		}
	case map[string]any:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if s := findString(t[k], prefix); s != "" {
				return s
			}
		}
	}
	return ""
}

// ytmPlaylistSongs reads the songs of a YouTube Music playlist (an album's audio playlist).
func (n *Node) ytmPlaylistSongs(ctx context.Context, list string) ([]YTSong, error) {
	if !strings.HasPrefix(list, "OLAK5uy_") || len(list) > 64 {
		return nil, errors.New("not an album playlist")
	}
	m, err := n.ytmCall(ctx, "browse", map[string]any{"browseId": "VL" + list})
	if err != nil {
		return nil, err
	}
	sections := navList(m, "contents", "twoColumnBrowseResultsRenderer", "secondaryContents", "sectionListRenderer", "contents")
	if sections == nil {
		sections = navList(m, "contents", "singleColumnBrowseResultsRenderer", "tabs", 0, "tabRenderer", "content", "sectionListRenderer", "contents")
	}
	out := []YTSong{}
	for _, it := range sectionItems(sections) {
		if s, ok := songItem(it); ok {
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("empty playlist")
	}
	return out, nil
}

// YTArtistPage is an artist's top songs and releases.
type YTArtistPage struct {
	Artist YTArtist  `json:"artist"`
	Songs  []YTSong  `json:"songs"`
	Albums []YTAlbum `json:"albums"`
	// more are the "See all" pages of the Albums and Singles shelves (ytdiscography.go).
	more []ytBrowse
}

// ytBrowse is a YouTube Music page to open: a browse ID and its parameters.
type ytBrowse struct{ ID, Params, Kind string }

// YTMArtist reads an artist page (a channel ID starting UC).
func (n *Node) YTMArtist(ctx context.Context, id string) (*YTArtistPage, error) {
	if !strings.HasPrefix(id, "UC") || len(id) > 64 {
		return nil, errors.New("not a YouTube Music artist")
	}
	m, err := n.ytmCall(ctx, "browse", map[string]any{"browseId": id})
	if err != nil {
		return nil, err
	}
	page := &YTArtistPage{Artist: YTArtist{ID: id}, Songs: []YTSong{}, Albums: []YTAlbum{}}
	head := nav(m, "header", "musicImmersiveHeaderRenderer")
	if head == nil {
		head = nav(m, "header", "musicVisualHeaderRenderer")
	}
	page.Artist.Name = navStr(head, "title", "runs", 0, "text")
	page.Artist.Thumb = thumb(head)
	sections := navList(m, "contents", "singleColumnBrowseResultsRenderer", "tabs", 0, "tabRenderer", "content", "sectionListRenderer", "contents")
	for _, it := range sectionItems(sections) {
		if s, ok := songItem(it); ok {
			if s.Artist == "" {
				s.Artist, s.ArtistID = page.Artist.Name, id
			}
			page.Songs = append(page.Songs, s)
		}
	}
	for _, sec := range sections {
		car := nav(sec, "musicCarouselShelfRenderer")
		title := navStr(car, "header", "musicCarouselShelfBasicHeaderRenderer", "title", "runs", 0, "text")
		if title != "Albums" && title != "Singles" && title != "Singles & EPs" && title != "EPs" {
			continue
		}
		kind := "Album"
		if title != "Albums" {
			kind = "Single"
		}
		if more := nav(car, "header", "musicCarouselShelfBasicHeaderRenderer", "title", "runs", 0, "navigationEndpoint", "browseEndpoint"); more != nil {
			if bid := navStr(more, "browseId"); bid != "" {
				page.more = append(page.more, ytBrowse{ID: bid, Params: navStr(more, "params"), Kind: kind})
			}
		}
		for _, c := range navList(car, "contents") {
			if a, ok := ytReleaseItem(nav(c, "musicTwoRowItemRenderer"), kind, page.Artist.Name, id); ok {
				page.Albums = append(page.Albums, a)
			}
		}
	}
	if page.Artist.Name == "" {
		return nil, errors.New("YouTube has no such artist")
	}
	return page, nil
}

// ytThumbHosts are where YouTube Music keeps covers and artist pictures.
var ytThumbHosts = map[string]bool{"lh3.googleusercontent.com": true, "yt3.googleusercontent.com": true,
	"yt3.ggpht.com": true, "i.ytimg.com": true}

// YTThumb fetches a YouTube Music cover or artist picture through the host, so the
// device never contacts Google for it, and keeps it for a week.
func (n *Node) YTThumb(ctx context.Context, raw string) ([]byte, error) {
	if !ytPictureURL(raw) {
		return nil, errors.New("not a YouTube Music picture")
	}
	if n.thumbFake != nil {
		return n.thumbFake(raw)
	}
	sum := sha256.Sum256([]byte(raw))
	// v3: from 0.1.48 a square picture keeps its edges (v2 copies were cut, as covers were).
	cache := n.path(filepath.Join("thumbs-v3", hex.EncodeToString(sum[:16])+".jpg"))
	if b, err := os.ReadFile(cache); err == nil {
		return b, nil
	}
	data, err := n.ytPicture(ctx, raw)
	if err != nil {
		return nil, err
	}
	if sq, err := media.SquareCover(data, 400); err == nil {
		data = sq
	} else {
		return nil, err
	}
	_ = os.MkdirAll(filepath.Dir(cache), 0o700)
	_ = store.WriteFileAtomic(cache, data, 0o600)
	return data, nil
}

func ytPictureURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && ytThumbHosts[u.Hostname()] && u.Port() == "" && len(raw) <= 600
}

// ytPicture fetches a YouTube or YouTube Music picture as it is, uncropped and uncached.
func (n *Node) ytPicture(ctx context.Context, raw string) ([]byte, error) {
	if !ytPictureURL(raw) {
		return nil, errors.New("not a YouTube Music picture")
	}
	if n.thumbFake != nil {
		return n.thumbFake(raw)
	}
	policy := netx.Policy{AllowClearnet: true}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	return policy.Get(ctx, policy.Client(12*time.Second), raw, 4<<20)
}

// bigCover asks YouTube Music for a 1000 px copy of a cover (thumb asks for 400, for lists).
func bigCover(raw string) string {
	if i := strings.Index(raw, "=w"); i > 0 && strings.Contains(raw, "googleusercontent.com") {
		return raw[:i] + "=w1000-h1000-l90-rj"
	}
	return raw
}

func (n *Node) serveYTThumb(w http.ResponseWriter, r *http.Request) {
	data, err := n.YTThumb(r.Context(), r.URL.Query().Get("u"))
	if err != nil {
		w.Header().Set("Cache-Control", "private, max-age=600")
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "image/jpeg")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "private, max-age=604800")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	_, _ = w.Write(data)
}

// YTResults is one search across YouTube Music: songs, albums and artists.
type YTResults struct {
	Songs   []song     `json:"songs"`
	Albums  []YTAlbum  `json:"albums"`
	Artists []YTArtist `json:"artists"`
	Error   string     `json:"error,omitempty"`
}

// YTSearch asks YouTube Music for songs, albums and artists at once.
func (n *Node) YTSearch(ctx context.Context, q string) *YTResults {
	res := &YTResults{Songs: []song{}, Albums: []YTAlbum{}, Artists: []YTArtist{}}
	var wg sync.WaitGroup
	var songs []song
	var serr error
	wg.Add(3)
	go func() { defer wg.Done(); songs, serr = n.searchSongs(ctx, q) }()
	go func() {
		defer wg.Done()
		if a, err := n.YTMSearchAlbums(ctx, q); err == nil {
			res.Albums = a[:min(len(a), 12)]
		}
	}()
	go func() {
		defer wg.Done()
		if a, err := n.YTMSearchArtists(ctx, q); err == nil {
			res.Artists = a[:min(len(a), 8)]
		}
	}()
	wg.Wait()
	if serr != nil {
		res.Error = serr.Error()
	} else {
		res.Songs = songs // the page asks for its first results to be looked up ahead (prepare.go)
	}
	return res
}

// YTAlbumOffered is YTMAlbum with its songs offered for saving.
func (n *Node) YTAlbumOffered(ctx context.Context, id string) (*YTAlbumPage, error) {
	p, err := n.YTMAlbum(ctx, id)
	if err == nil {
		list := make([]song, 0, len(p.Songs))
		for _, y := range p.Songs {
			s := songOf(y)
			s.cover = p.Album.Thumb // saved songs get the album's cover, not a video still
			list = append(list, s)
		}
		n.offerSongs(list)
	}
	return p, err
}

// YTArtistOffered is YTMArtist with its songs offered for saving.
func (n *Node) YTArtistOffered(ctx context.Context, id string) (*YTArtistPage, error) {
	p, err := n.YTMArtist(ctx, id)
	if err == nil {
		n.ytmSongs(p.Songs)
	}
	return p, err
}

// ytReleaseItem reads an album, EP or single tile.
func ytReleaseItem(r any, kind, artist, artistID string) (YTAlbum, bool) {
	a := YTAlbum{ID: navStr(r, "navigationEndpoint", "browseEndpoint", "browseId"), Title: navStr(r, "title", "runs", 0, "text"),
		Thumb: thumb(nav(r, "thumbnailRenderer", "musicThumbnailRenderer")), Artist: artist, ArtistID: artistID, Type: kind}
	for _, sr := range navList(r, "subtitle", "runs") {
		t := strings.TrimSpace(navStr(sr, "text"))
		if yearText.MatchString(t) {
			a.Year = t
		} else if t == "EP" || t == "Single" || t == "Album" {
			a.Type = t
		}
	}
	if a.Thumb == "" {
		a.Thumb = thumb(nav(r, "thumbnailRenderer"))
	}
	return a, strings.HasPrefix(a.ID, "MPRE") && a.Title != ""
}
