package node

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/apv022/ares/internal/store"
	"github.com/apv022/sol/sdk/go/sol"
)

// Playing an index song: yt-dlp searches YouTube for the recording, Ares keeps only a result
// whose title, channel and length agree with the index, saves it privately with the index's
// labels, and links the file to the song so it is never fetched twice.

type ytCandidate struct {
	ID         string  `json:"id"`
	Title      string  `json:"title"`
	Duration   float64 `json:"duration"`
	Channel    string  `json:"channel"`
	Uploader   string  `json:"uploader"`
	LiveStatus string  `json:"live_status"`
}

// Words that mark a different version of a song; a candidate with one is skipped unless the
// indexed title has it too.
var versionWords = []string{"live", "cover", "remix", "karaoke", "instrumental", "8d", "slowed", "reverb", "sped", "nightcore", "acoustic", "reaction", "tutorial", "lesson", "mashup", "edit", "extended", "demo", "loop", "hour", "1 hour", "10 hours"}

var videoNoise = regexp.MustCompile(`(?i)\s*[\(\[](official|lyric|lyrics|audio|music|video|visualizer|hd|hq|4k|remaster(ed)?( \d{4})?|explicit|clean)[^\)\]]*[\)\]]`)

// matchScore says how well a YouTube result fits an index song; 0 means not at all, with the
// reason it was skipped.
func matchScore(s *IndexSong, c ytCandidate) (int, string) {
	if c.ID == "" || !songID.MatchString(c.ID) {
		return 0, "not a video"
	}
	if c.LiveStatus == "is_live" || c.LiveStatus == "is_upcoming" {
		return 0, "a live stream"
	}
	title := videoNoise.ReplaceAllString(c.Title, "")
	// "Artist - Title" is the usual video naming.
	if a, t, ok := strings.Cut(title, " - "); ok && fuzzyContains(s.Artist, a) > 0 {
		title = t
	}
	want := strings.Join(searchWords(s.Title), " ")
	have := strings.Join(searchWords(title), " ")
	for _, w := range versionWords {
		if containsWord(have, w) && !containsWord(want, w) {
			if strings.Contains(w, "hour") {
				return 0, "an hours-long loop"
			}
			return 0, "a " + w + " version"
		}
	}
	if v := songVersion(c.Title); v != "" && v != songVersion(s.Title) && !onlyRemaster(v) {
		return 0, "another version (" + v + ")" // "Song (2012 Version)" for "Song"
	}
	t := fuzzyContains(s.Title, title)
	if t == 0 {
		return 0, "a different title"
	}
	score := t * 20
	channel := strings.TrimSuffix(firstSet(c.Channel, c.Uploader), " - Topic")
	named := true
	if fuzzyContains(s.Artist, channel) >= matchPrefix || fuzzyContains(channel, s.Artist) >= matchPrefix {
		score += 30
		if strings.HasSuffix(firstSet(c.Channel, c.Uploader), " - Topic") {
			score += 15 // the label's own audio upload
		}
	} else if fuzzyContains(s.Artist, c.Title) == 0 {
		score -= 25 // neither the channel nor the title names the artist
		named = false
	}
	if s.LengthMS > 0 && c.Duration > 0 {
		diff := math.Abs(c.Duration - float64(s.LengthMS)/1000)
		switch {
		case diff <= 3:
			score += 30
		case diff <= 8:
			score += 15
		case diff > 45:
			return 0, "the wrong length (" + fmtMS(int64(c.Duration*1000)) + " against " + fmtMS(s.LengthMS) + ")"
		case diff > 20:
			score -= 20
		}
	}
	if score < 45 {
		if !named {
			return 0, "not from " + s.Artist
		}
		return 0, "too unlike the song"
	}
	return score, ""
}

func containsWord(s, w string) bool {
	return strings.Contains(" "+s+" ", " "+w+" ")
}

// bestCandidate picks the result that fits best, or "" and why nothing fit: the reason the
// top results were skipped, most common first.
func bestCandidate(s *IndexSong, cs []ytCandidate) (string, string) {
	best, id := 0, ""
	reasons := map[string]int{}
	order := []string{}
	for i, c := range cs {
		sc, why := matchScore(s, c)
		sc -= i // earlier results break ties
		if why != "" {
			if reasons[why] == 0 {
				order = append(order, why)
			}
			reasons[why]++
		}
		if sc > best {
			best, id = sc, c.ID
		}
	}
	if id != "" {
		return id, ""
	}
	if len(cs) == 0 {
		return "", "YouTube returned no results"
	}
	sort.SliceStable(order, func(i, j int) bool { return reasons[order[i]] > reasons[order[j]] })
	if len(order) > 2 {
		order = order[:2]
	}
	return "", "the results were " + strings.Join(order, " or ")
}

// PlayIndexSong returns the saved library track for an index song, finding and saving it with
// yt-dlp first when needed.
func (n *Node) PlayIndexSong(ctx context.Context, id string) (map[string]string, error) {
	if !mbIDPattern.MatchString(id) {
		return nil, sol.Errorf("bad_request", "not a music index song")
	}
	s := n.indexSong(id)
	if s == nil {
		return nil, sol.Errorf("not_found", "search for the song again")
	}
	result := func(track string) map[string]string { return map[string]string{"artist": n.ArtistID(), "track": track} }
	if l, ok := n.indexSongLocal(s); ok {
		return result(l), nil
	}
	if l, ok := n.localSong(s.Title, s.Artist, s.Album, 0); ok {
		n.linkLocalRecording(l, id)
		return result(l), nil
	}
	release, err := n.takeSlot(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer release()
	var lastErr error
	why := ""
	for _, src := range n.sources() {
		ref, miss, err := src.Find(ctx, s)
		if err != nil {
			lastErr = err
			continue
		}
		if ref == "" {
			if why == "" {
				why = miss
			}
			continue
		}
		source := src.Name() + ":" + ref
		video := ""
		if src.Name() == "youtube" {
			video = ref
		}
		for _, l := range n.Locals() {
			if l.Source == source {
				n.linkLocalRecording(l.ID, id)
				n.noteSongSaved(id, video, l.ID)
				return result(l.ID), nil
			}
		}
		track, err := src.Save(ctx, ref, s)
		if err != nil {
			lastErr = err
			continue
		}
		n.linkLocalRecording(track, id)
		n.noteSongSaved(id, video, track)
		return result(track), nil
	}
	if why != "" || lastErr == nil {
		if why == "" {
			why = "no source had it"
		}
		n.noteSongMiss(id, why)
		return nil, sol.Errorf("not_found", "Couldn't match "+s.Title+" by "+s.Artist+" on YouTube: "+why+". Nothing was saved.")
	}
	return nil, lastErr
}

// downloadVideo saves one YouTube recording into the library. With an index song, its labels
// replace the video's. The caller holds a download place (see takeSlot).
func (n *Node) downloadVideo(ctx context.Context, vid string, s *IndexSong) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	dir, err := os.MkdirTemp(n.dir, ".song-")
	if err != nil {
		return "", sol.Errorf("source_failed", "Host storage unavailable.")
	}
	defer os.RemoveAll(dir)
	data, err := n.ytDownload(ctx, dir, vid, false, nil)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(string(data)) != vid {
		return "", sol.Errorf("source_failed", "Source identity changed. Nothing imported.")
	}
	if s != nil {
		relabel(dir, s)
	}
	lyrics := n.tagDownloaded(ctx, dir, "youtube:"+vid)
	if err := n.waitSongs(ctx); err != nil {
		return "", err
	}
	defer n.songs.Unlock()
	return n.importDownloaded(ctx, dir, "youtube:"+vid, lyrics)
}

// relabel writes the index song's labels over the downloader's .info.json files in dir.
func relabel(dir string, s *IndexSong) {
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".info.json") {
			return nil
		}
		labels := map[string]any{"title": s.Title, "track": s.Title, "artist": s.Artist, "album": s.Album}
		if s.Number > 0 && s.Album != "" {
			labels["track_number"] = s.Number
		}
		if b, err := json.Marshal(labels); err == nil {
			_ = os.WriteFile(p, b, 0o600)
		}
		return nil
	})
	// A downloader that wrote no info file still gets the labels.
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if e.IsDir() {
			sub, _ := os.ReadDir(filepath.Join(dir, e.Name()))
			for _, f := range sub {
				p := filepath.Join(dir, e.Name(), f.Name())
				if isSidecar(p) {
					continue
				}
				if _, err := os.Stat(sidecarStem(p) + ".info.json"); err != nil {
					b, _ := json.Marshal(map[string]any{"title": s.Title, "artist": s.Artist, "album": s.Album, "track_number": s.Number})
					_ = os.WriteFile(sidecarStem(p)+".info.json", b, 0o600)
				}
			}
		}
	}
}

func (n *Node) linkLocalRecording(local, recording string) {
	lf := n.folder()
	lf.mu.Lock()
	defer lf.mu.Unlock()
	for i := range lf.local {
		if lf.local[i].ID == local && lf.local[i].Recording != recording {
			lf.local[i].Recording = recording
			_ = store.SaveJSON(n.path("local.json"), lf.local)
		}
	}
}

// IndexRadio picks index songs to follow one: more by the same artist, then by artists
// already in the library. Only indexed songs, never the same recording twice.
func (n *Node) IndexRadio(ctx context.Context, id string, exclude []string, limit int) ([]IndexSong, error) {
	if !mbIDPattern.MatchString(id) {
		return nil, sol.Errorf("bad_request", "not a music index song")
	}
	if limit <= 0 || limit > 25 {
		limit = 10
	}
	s := n.indexSong(id)
	if s == nil {
		return []IndexSong{}, nil
	}
	m := n.mbIndex()
	count := func() int {
		m.mu.Lock()
		defer m.mu.Unlock()
		c := 0
		for _, x := range m.data.Songs {
			if x.ArtistID == s.ArtistID {
				c++
			}
		}
		return c
	}
	// Learn a little more about the artist when the index knows few of their songs.
	if count() < limit+1 {
		if page, err := n.IndexArtist(ctx, s.ArtistID); err == nil {
			for _, al := range page.Albums {
				if al.Type == "Album" && len(al.Songs) == 0 {
					_, _ = n.IndexAlbum(ctx, al.ID)
					break
				}
			}
		}
	}
	skip := map[string]bool{id: true, searchKey(s.Title) + "\x00" + s.ArtistID: true}
	for _, e := range exclude {
		skip[e] = true
	}
	libArtists := map[string]bool{}
	for _, l := range n.Locals() {
		libArtists[strings.ToLower(l.Artist)] = true
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	var same, near []IndexSong
	for _, x := range m.data.Songs {
		k := searchKey(x.Title) + "\x00" + x.ArtistID
		if skip[x.ID] || skip[k] {
			continue
		}
		if x.ArtistID == s.ArtistID {
			same = append(same, *x)
		} else if libArtists[strings.ToLower(x.Artist)] {
			near = append(near, *x)
		}
	}
	byPopularity := func(a []IndexSong) {
		sortSongs(a)
	}
	byPopularity(same)
	byPopularity(near)
	out := []IndexSong{}
	seen := map[string]bool{}
	add := func(x IndexSong) {
		k := searchKey(x.Title) + "\x00" + x.ArtistID
		if seen[k] || len(out) >= limit {
			return
		}
		seen[k] = true
		out = append(out, x)
	}
	// Two by the same artist, then one by another library artist, and so on.
	for i, j := 0, 0; len(out) < limit && (i < len(same) || j < len(near)); {
		for k := 0; k < 2 && i < len(same); k++ {
			add(same[i])
			i++
		}
		if j < len(near) {
			add(near[j])
			j++
		}
	}
	return out, nil
}

func sortSongs(a []IndexSong) {
	sort.SliceStable(a, func(i, j int) bool {
		if a[i].Releases != a[j].Releases {
			return a[i].Releases > a[j].Releases
		}
		return a[i].Title < a[j].Title
	})
}

// FindIndexVideo finds the YouTube upload for an index song quickly, so the song can play
// while it downloads like any Songs result (APV, Dec 23: "instantaneous play isn't there
// yet"). Up to 0.1.42 an index song waited for a yt-dlp search (a second program run before
// the download) and then for the whole download. This asks YouTube Music's own API, which
// answers in a fraction of a second, and keeps the same matching rules (title, artist,
// length). It returns the saved track when the song is already in the library, the video
// to stream otherwise, or nothing, and then the app falls back to index_play.
func (n *Node) FindIndexVideo(ctx context.Context, id string) (map[string]string, error) {
	if !mbIDPattern.MatchString(id) {
		return nil, sol.Errorf("bad_request", "not a music index song")
	}
	s := n.indexSong(id)
	if s == nil {
		return nil, sol.Errorf("not_found", "search for the song again")
	}
	if l, ok := n.indexSongLocal(s); ok {
		return map[string]string{"artist": n.ArtistID(), "track": l}, nil
	}
	if l, ok := n.localSong(s.Title, s.Artist, s.Album, 0); ok {
		n.linkLocalRecording(l, id)
		return map[string]string{"artist": n.ArtistID(), "track": l}, nil
	}
	// Found a moment ago (the page looks songs up ahead, before they're tapped): offer the
	// same upload again rather than asking YouTube Music twice.
	if y, ok := n.foundVideo(id); ok {
		n.ytmSongs([]YTSong{y})
		return map[string]string{"video": y.ID, "title": y.Title, "artist": y.Artist, "album": y.Album, "thumb": y.Thumb}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	list, err := n.YTMSearchSongs(ctx, s.Artist+" "+s.Title)
	if err != nil || len(list) == 0 {
		return map[string]string{}, nil
	}
	if len(list) > 10 {
		list = list[:10]
	}
	songs := n.ytmSongs(list) // offered, so song_stream and song_save take them
	cands := make([]ytCandidate, 0, len(songs))
	for _, y := range songs {
		c := ytCandidate{ID: y.ID, Title: y.Title, Duration: float64(y.DurationMS) / 1000, Channel: y.Artist}
		if y.VideoType == "MUSIC_VIDEO_TYPE_ATV" {
			c.Channel = y.Artist + " - Topic" // the album's own audio, as a label's Topic upload
		}
		cands = append(cands, c)
	}
	vid, _ := bestCandidate(s, cands)
	if s.Video != "" {
		for _, y := range songs {
			if y.ID == s.Video {
				vid = s.Video // the upload this song was saved from before
			}
		}
	}
	for i, y := range songs {
		if y.ID == vid {
			n.keepFoundVideo(id, list[i])
			return map[string]string{"video": y.ID, "title": y.Title, "artist": y.Artist, "album": y.Album, "thumb": y.Thumb}, nil
		}
	}
	return map[string]string{}, nil
}

// linkSavedVideo marks a song saved from a Songs result as the index song it was found for,
// so the library and the index know them as one song.
func (n *Node) linkSavedVideo(recording, video, track string) {
	if !mbIDPattern.MatchString(recording) || track == "" || n.indexSong(recording) == nil {
		return
	}
	n.linkLocalRecording(track, recording)
	n.noteSongSaved(recording, video, track)
}
