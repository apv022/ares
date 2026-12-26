package node

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/apv022/ares/internal/netx"
	"github.com/apv022/ares/internal/store"
	"github.com/apv022/sol/sdk/go/sol"
)

// The music index: artists, albums and songs from MusicBrainz, whose core data is public domain
// (CC0). Ares asks MusicBrainz only when the owner searches or opens a page, at most once a
// second, and keeps what it learns on this host, so the index works offline and grows with use.
// It holds metadata only: no cover art (Cover Art Archive images are not licensed to Ares) and
// no audio. A song plays once yt-dlp finds a matching recording, which is then saved privately.

const (
	mbDefaultBase  = "https://musicbrainz.org"
	maxIndexArtist = 3000
	maxIndexAlbums = 15000
	maxIndexSongs  = 60000
	indexRefresh   = 30 * 24 * time.Hour
)

var mbIDPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// IndexArtist is one artist in the music index.
type IndexArtist struct {
	ID             string    `json:"id"`
	Name           string    `json:"name"`
	Disambiguation string    `json:"disambiguation,omitempty"`
	Type           string    `json:"type,omitempty"`
	Country        string    `json:"country,omitempty"`
	Begin          string    `json:"begin,omitempty"`
	End            string    `json:"end,omitempty"`
	Albums         []string  `json:"albums,omitempty"` // release group IDs, oldest first
	Fetched        time.Time `json:"fetched,omitzero"` // when the discography was read
	Used           time.Time `json:"used,omitzero"`
	// Thumb is the artist's picture from YouTube Music, added for Home (not kept).
	Thumb string `json:"thumb,omitempty"`
}

// IndexAlbum is one release group: an album, EP or single.
type IndexAlbum struct {
	ID       string    `json:"id"`
	Title    string    `json:"title"`
	Type     string    `json:"type,omitempty"`
	Artist   string    `json:"artist"`
	ArtistID string    `json:"artist_id"`
	Year     string    `json:"year,omitempty"`
	Songs    []string  `json:"songs,omitempty"` // recording IDs in track order
	Fetched  time.Time `json:"fetched,omitzero"`
	Used     time.Time `json:"used,omitzero"`
}

// IndexSong is one recording.
type IndexSong struct {
	ID       string    `json:"id"`
	Title    string    `json:"title"`
	Artist   string    `json:"artist"`
	ArtistID string    `json:"artist_id"`
	Album    string    `json:"album,omitempty"`
	AlbumID  string    `json:"album_id,omitempty"`
	Number   int       `json:"number,omitempty"`
	LengthMS int64     `json:"length_ms,omitempty"`
	Releases int       `json:"releases,omitempty"` // how many releases carry it: a rough popularity hint
	Video    string    `json:"video,omitempty"`    // the YouTube ID yt-dlp matched
	Local    string    `json:"local,omitempty"`    // the saved library file
	Miss     string    `json:"miss,omitempty"`     // why yt-dlp's results did not match, last try
	Used     time.Time `json:"used,omitzero"`
}

type mbIndexFile struct {
	Artists map[string]*IndexArtist `json:"artists"`
	Albums  map[string]*IndexAlbum  `json:"albums"`
	Songs   map[string]*IndexSong   `json:"songs"`
}

type mbState struct {
	mu     sync.Mutex
	loaded bool
	data   mbIndexFile
	// seed is the prebuilt index searched on this device (music-seed.json.gz in the data
	// folder): read only, never trimmed or written back, so typing finds songs that aren't in
	// the library without asking anyone. data wins where both know an ID.
	seed mbIndexFile
	// seedSongs and seedPrefix let a search look only at seed songs that share the first
	// letters of every query word, so typing stays fast with a big seed.
	seedSongs  []*IndexSong
	seedPrefix map[string][]int32
	// seedArtistPrefix and seedAlbumPrefix do the same for the seed's artists and albums (ids
	// by the first letters of each word of a name, title or album artist), so a search doesn't
	// match every one of the index's 30,000 artists and 90,000 albums.
	seedArtistPrefix map[string][]string
	seedAlbumPrefix  map[string][]string
	base             string // tests point this at a fake server
	gate             sync.Mutex
	last             time.Time
	// artistRuns are artist pages being fetched from MusicBrainz, each fetched once however
	// many pages wait for it, and carried on after a page stopped waiting (under gate).
	artistRuns map[string]*artistRun
}

type artistRun struct {
	done        chan struct{}
	err, groups error
}

func (n *Node) mbIndex() *mbState {
	m := &n.mb
	m.mu.Lock()
	if !m.loaded {
		_ = store.LoadJSON(n.path("music-index.json"), &m.data)
		if m.data.Artists == nil {
			m.data.Artists = map[string]*IndexArtist{}
		}
		if m.data.Albums == nil {
			m.data.Albums = map[string]*IndexAlbum{}
		}
		if m.data.Songs == nil {
			m.data.Songs = map[string]*IndexSong{}
		}
		m.seed = loadSeed(n.path("music-seed.json.gz"))
		m.indexSeedLocked()
		m.loaded = true
	}
	m.mu.Unlock()
	return m
}

// saveIndexLocked trims the least recently used entries and writes the index.
func (n *Node) saveIndexLocked(m *mbState) error {
	trim := func(count int, max int, used func(i int) (string, time.Time), del func(string)) {
		if count <= max {
			return
		}
		type kv struct {
			id string
			t  time.Time
		}
		all := make([]kv, 0, count)
		for i := 0; i < count; i++ {
			id, t := used(i)
			all = append(all, kv{id, t})
		}
		sort.Slice(all, func(a, b int) bool { return all[a].t.Before(all[b].t) })
		for _, e := range all[:count-max] {
			del(e.id)
		}
	}
	songIDs := keysOf(m.data.Songs)
	trim(len(songIDs), maxIndexSongs, func(i int) (string, time.Time) {
		s := m.data.Songs[songIDs[i]]
		if s.Local != "" {
			return s.ID, time.Now().Add(time.Hour) // saved songs stay
		}
		return s.ID, s.Used
	}, func(id string) { delete(m.data.Songs, id) })
	albumIDs := keysOf(m.data.Albums)
	trim(len(albumIDs), maxIndexAlbums, func(i int) (string, time.Time) { a := m.data.Albums[albumIDs[i]]; return a.ID, a.Used },
		func(id string) { delete(m.data.Albums, id) })
	artistIDs := keysOf(m.data.Artists)
	trim(len(artistIDs), maxIndexArtist, func(i int) (string, time.Time) { a := m.data.Artists[artistIDs[i]]; return a.ID, a.Used },
		func(id string) { delete(m.data.Artists, id) })
	return store.SaveJSON(n.path("music-index.json"), m.data)
}

func keysOf[T any](m map[string]T) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// mbGet calls the MusicBrainz web service, at most once a second, with a generic user agent
// that names the app and nothing about its owner.
func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func (n *Node) mbGet(ctx context.Context, path string, q url.Values, out any) error {
	m := n.mbIndex()
	base := m.base
	if base == "" {
		base = mbDefaultBase
	}
	q.Set("fmt", "json")
	u := base + path + "?" + q.Encode()
	policy := netx.Policy{AllowClearnet: true, AllowLocal: m.base != "" || n.Config().AllowLocal}
	var body []byte
	var err error
	// MusicBrainz answers 503 when requests come too fast, and phones drop requests
	// now and then; try three times, spaced by the shared one-a-second gate. Each request
	// books its turn and waits outside the lock (Dec 25: a request held the gate through its
	// retries and every page queued behind it, so Dion's artist page took ages to give up).
	for attempt := 0; attempt < 3; attempt++ {
		gap := 1100 * time.Millisecond
		if attempt > 0 {
			gap = time.Duration(attempt) * 2 * time.Second
		}
		m.gate.Lock()
		now := time.Now()
		at := m.last.Add(1100 * time.Millisecond)
		if attempt > 0 {
			at = later(at, now.Add(gap))
		}
		if m.base != "" { // a test's stand-in: no real rate to keep
			at = now
			if attempt > 0 {
				at = now.Add(10 * time.Millisecond)
			}
		}
		at = later(at, now)
		m.last = at
		m.gate.Unlock()
		if wait := time.Until(at); wait > 0 {
			select {
			case <-time.After(wait):
			case <-ctx.Done():
				return sol.Errorf("unavailable", "The music index (MusicBrainz) is not answering. Saved results still work.")
			}
		}
		rctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		body, err = policy.GetUA(rctx, policy.Client(15*time.Second), u, 24<<20, "Ares/1 ( https://github.com/apv022/ares )")
		cancel()
		var se *netx.StatusError
		if err == nil || ctx.Err() != nil || errors.As(err, &se) && se.Code != 503 && se.Code != 502 && se.Code != 504 {
			break
		}
	}
	if err != nil {
		var se *netx.StatusError
		if errors.As(err, &se) && se.Code == 503 {
			return sol.Errorf("unavailable", "The music index (MusicBrainz) is busy right now. Saved results still work.")
		}
		return sol.Errorf("unavailable", "The music index (MusicBrainz) is not answering. Saved results still work.")
	}
	if json.Unmarshal(body, out) != nil {
		return sol.Errorf("unavailable", "The music index sent a reply Ares could not read.")
	}
	return nil
}

// ---------- MusicBrainz JSON ----------

type mbCredit struct {
	Name   string `json:"name"`
	Join   string `json:"joinphrase"`
	Artist struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"artist"`
}

func creditName(cs []mbCredit) (string, string) {
	var b strings.Builder
	id := ""
	for i, c := range cs {
		if i == 0 {
			id = c.Artist.ID
		}
		b.WriteString(firstSet(c.Name, c.Artist.Name))
		b.WriteString(c.Join)
	}
	return clip(strings.TrimSpace(b.String()), 200), id
}

type mbReleaseGroupRef struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	PrimaryType string   `json:"primary-type"`
	Secondary   []string `json:"secondary-types"`
	FirstDate   string   `json:"first-release-date"`
}

type mbRecording struct {
	ID       string     `json:"id"`
	Title    string     `json:"title"`
	Length   int64      `json:"length"`
	Score    int        `json:"score"`
	Credit   []mbCredit `json:"artist-credit"`
	Video    bool       `json:"video"`
	Releases []struct {
		ID           string            `json:"id"`
		Title        string            `json:"title"`
		Status       string            `json:"status"`
		Date         string            `json:"date"`
		ReleaseGroup mbReleaseGroupRef `json:"release-group"`
		Media        []struct {
			Track []struct {
				Number string `json:"number"`
			} `json:"track"`
		} `json:"media"`
	} `json:"releases"`
}

type mbArtist struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Score          int    `json:"score"`
	Type           string `json:"type"`
	Country        string `json:"country"`
	Disambiguation string `json:"disambiguation"`
	Life           struct {
		Begin string `json:"begin"`
		End   string `json:"end"`
	} `json:"life-span"`
}

func year(date string) string {
	if len(date) >= 4 {
		return date[:4]
	}
	return ""
}

// albumKind names a release group the way a music app does.
func albumKind(rg mbReleaseGroupRef) string {
	for _, s := range rg.Secondary {
		switch s {
		case "Compilation", "Live", "Remix", "Soundtrack", "DJ-mix", "Mixtape/Street":
			return s
		}
	}
	return firstSet(rg.PrimaryType, "Album")
}

// noteRecording adds a search result to the index and returns the song.
func (m *mbState) noteRecording(r mbRecording, now time.Time) *IndexSong {
	if !mbIDPattern.MatchString(r.ID) || strings.TrimSpace(r.Title) == "" || r.Video {
		return nil
	}
	artist, artistID := creditName(r.Credit)
	if artist == "" || !mbIDPattern.MatchString(artistID) {
		return nil
	}
	s := m.data.Songs[r.ID]
	if s == nil {
		s = &IndexSong{ID: r.ID}
		m.data.Songs[r.ID] = s
	}
	s.Title, s.Artist, s.ArtistID, s.LengthMS = clip(r.Title, 200), artist, artistID, r.Length
	official := 0
	// Prefer the earliest official album, then single, for the album label.
	best, bestRank := -1, 99
	for i, rel := range r.Releases {
		if rel.Status != "" && rel.Status != "Official" {
			continue
		}
		official++
		rank := 3
		switch albumKind(rel.ReleaseGroup) {
		case "Album":
			rank = 0
		case "EP":
			rank = 1
		case "Single":
			rank = 2
		}
		if rank < bestRank || rank == bestRank && best >= 0 && rel.Date != "" && rel.Date < r.Releases[best].Date {
			best, bestRank = i, rank
		}
	}
	s.Releases = max(official, len(r.Releases)/4)
	if best >= 0 {
		rel := r.Releases[best]
		rg := rel.ReleaseGroup
		if mbIDPattern.MatchString(rg.ID) {
			s.Album, s.AlbumID = clip(rg.Title, 200), rg.ID
			a := m.data.Albums[rg.ID]
			if a == nil {
				a = &IndexAlbum{ID: rg.ID}
				m.data.Albums[rg.ID] = a
			}
			a.Title, a.Type, a.Artist, a.ArtistID = s.Album, albumKind(rg), artist, artistID
			if y := year(firstSet(rg.FirstDate, rel.Date)); y != "" {
				a.Year = y
			}
		}
		if len(rel.Media) > 0 && len(rel.Media[0].Track) > 0 {
			if v, err := strconv.Atoi(rel.Media[0].Track[0].Number); err == nil {
				s.Number = v
			}
		}
	}
	if m.data.Artists[artistID] == nil {
		m.data.Artists[artistID] = &IndexArtist{ID: artistID, Name: clip(firstSet(r.Credit[0].Artist.Name, artist), 200)}
	}
	return s
}

func (m *mbState) noteArtist(a mbArtist) *IndexArtist {
	if !mbIDPattern.MatchString(a.ID) || strings.TrimSpace(a.Name) == "" {
		return nil
	}
	x := m.data.Artists[a.ID]
	if x == nil {
		x = &IndexArtist{ID: a.ID}
		m.data.Artists[a.ID] = x
	}
	x.Name, x.Type, x.Country, x.Disambiguation = clip(a.Name, 200), a.Type, a.Country, clip(a.Disambiguation, 200)
	x.Begin, x.End = year(a.Life.Begin), year(a.Life.End)
	return x
}

// ---------- Search ----------

// IndexResults is what the music index knows for a query.
type IndexResults struct {
	Songs   []IndexSong   `json:"songs"`
	Artists []IndexArtist `json:"artists"`
	Albums  []IndexAlbum  `json:"albums"`
	Live    bool          `json:"live"`
	Error   string        `json:"error,omitempty"`
	// SongsError says the song lookup failed even when artists came back.
	SongsError string `json:"songs_error,omitempty"`
}

// SearchIndex matches the query against the saved index, and with live set also asks
// MusicBrainz and saves what it returns. Results are fuzzy: spelling need not be exact.
// mbArtistQuery turns what someone typed into a MusicBrainz search that also finds a name
// from its start ("xxx" for XXXTentacion) or with a typo ("xxxtentacon"): the exact
// phrase ranks first, then every word as a prefix, then every word with a fuzzy match.
func mbArtistQuery(q string) string {
	var words []string
	for _, w := range strings.Fields(q) {
		w = strings.Map(func(r rune) rune {
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				return unicode.ToLower(r)
			}
			return -1
		}, w)
		if w != "" {
			words = append(words, w)
		}
	}
	if len(words) == 0 {
		return `"` + strings.ReplaceAll(q, `"`, ``) + `"`
	}
	if len(words) > 6 {
		words = words[:6]
	}
	part := func(suffix string) string {
		ws := make([]string, len(words))
		for i, w := range words {
			ws[i] = w + suffix
			if suffix == "~" && len([]rune(w)) < 4 {
				ws[i] = w // a fuzzy match on a short word matches almost anything
			}
		}
		return "(" + strings.Join(ws, " AND ") + ")"
	}
	phrase := `"` + strings.Join(words, " ") + `"^4`
	return phrase + " OR " + part("*") + "^2 OR " + part("~")
}

func (n *Node) SearchIndex(ctx context.Context, q string, live bool) (*IndexResults, error) {
	q = strings.TrimSpace(q)
	if q == "" || len([]rune(q)) > maxQueryLen {
		return nil, sol.Errorf("bad_request", "type 1 to 100 characters")
	}
	res := &IndexResults{Songs: []IndexSong{}, Artists: []IndexArtist{}, Albums: []IndexAlbum{}}
	m := n.mbIndex()
	if live {
		var recs struct {
			Recordings []mbRecording `json:"recordings"`
		}
		var arts struct {
			Artists []mbArtist `json:"artists"`
		}
		errA := n.mbGet(ctx, "/ws/2/artist", url.Values{"query": {mbArtistQuery(q)}, "limit": {"8"}}, &arts)
		errR := n.mbGet(ctx, "/ws/2/recording", url.Values{"query": {q}, "limit": {"25"}, "dismax": {"true"}}, &recs)
		if errR != nil {
			res.SongsError = errR.Error()
		}
		if errA != nil && errR != nil {
			res.Error = errR.Error()
		} else {
			res.Live = true
			now := n.now().UTC()
			m.mu.Lock()
			for _, a := range arts.Artists {
				if a.Score >= 60 {
					m.noteArtist(a)
				}
			}
			for _, r := range recs.Recordings {
				if r.Score >= 50 {
					m.noteRecording(r, now)
				}
			}
			_ = n.saveIndexLocked(m)
			m.mu.Unlock()
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	type scored[T any] struct {
		v T
		s int
	}
	var songs []scored[IndexSong]
	seen := map[string]int{} // title+artist -> index in songs, to drop duplicate recordings
	for _, s := range m.searchSongsLocked(q) {
		title := fuzzyContains(q, s.Title)
		both := fuzzyContains(q, s.Title, s.Artist)
		album := fuzzyContains(q, s.Album, s.Artist)
		score := max(title*10, both*6, album*3)
		if score == 0 {
			continue
		}
		score = score*100 + min(s.Releases, 99)
		if s.Local != "" {
			score += 50
		}
		key := songTitleKey(s.Title) + "\x00" + strings.ToLower(s.Artist)
		if i, ok := seen[key]; ok {
			if songs[i].s >= score {
				continue
			}
			songs[i] = scored[IndexSong]{*s, score}
			continue
		}
		seen[key] = len(songs)
		songs = append(songs, scored[IndexSong]{*s, score})
	}
	sort.SliceStable(songs, func(i, j int) bool { return songs[i].s > songs[j].s })
	for i := 0; i < len(songs) && i < 30; i++ {
		res.Songs = append(res.Songs, songs[i].v)
	}
	var artists []scored[IndexArtist]
	for _, a := range m.searchArtistsLocked(q) {
		// "radiohead karma police" still shows Radiohead: every word of the name is in the query.
		if s := max(fuzzyContains(q, a.Name), fuzzyContains(a.Name, q)); s > 0 {
			artists = append(artists, scored[IndexArtist]{*a, s*1000 + m.artistWeightLocked(a.ID)})
		}
	}
	sort.SliceStable(artists, func(i, j int) bool { return artists[i].s > artists[j].s })
	for i := 0; i < len(artists) && i < 10; i++ {
		res.Artists = append(res.Artists, artists[i].v)
	}
	// The Anchor's catalog knows many more artists than the search index (catalog.go).
	if len(res.Artists) < 10 {
		have := map[string]bool{}
		for _, a := range res.Artists {
			have[a.ID] = true
		}
		for _, a := range n.searchCatalog(q, 10) {
			if !have[a.ID] && len(res.Artists) < 10 {
				res.Artists = append(res.Artists, a)
			}
		}
	}
	var albums []scored[IndexAlbum]
	for _, a := range m.searchAlbumsLocked(q) {
		if s := max(fuzzyContains(q, a.Title)*2, fuzzyContains(q, a.Title, a.Artist), fuzzyContains(q, a.Artist)); s > 0 {
			w := 0
			if a.Type == "Album" {
				w = 5
			}
			albums = append(albums, scored[IndexAlbum]{*a, s*100 + w})
		}
	}
	sort.SliceStable(albums, func(i, j int) bool {
		if albums[i].s != albums[j].s {
			return albums[i].s > albums[j].s
		}
		return albums[i].v.Year < albums[j].v.Year
	})
	for i := 0; i < len(albums) && i < 12; i++ {
		res.Albums = append(res.Albums, albums[i].v)
	}
	return res, nil
}

// loadSeed reads the prebuilt index, if this device has one. A missing or broken file is no
// seed: search falls back to what this device has seen.
func loadSeed(path string) mbIndexFile {
	f, err := os.Open(path)
	if err != nil {
		return mbIndexFile{}
	}
	defer f.Close()
	return loadSeedReader(f)
}

func loadSeedReader(r io.Reader) mbIndexFile {
	var out mbIndexFile
	if zr, err := gzip.NewReader(r); err == nil {
		_ = json.NewDecoder(io.LimitReader(zr, 512<<20)).Decode(&out)
	}
	return out
}

// seedPrefixLen is how many letters of a word the seed's index keys on.
const seedPrefixLen = 3

func wordPrefix(w string) string {
	if r := []rune(w); len(r) > seedPrefixLen {
		return string(r[:seedPrefixLen])
	}
	return w
}

// indexSeedLocked lists the seed's songs by the first letters of each word of their title,
// artist and album.
func (m *mbState) indexSeedLocked() {
	m.seedSongs = make([]*IndexSong, 0, len(m.seed.Songs))
	m.seedPrefix = map[string][]int32{}
	m.seedArtistPrefix = prefixIDs(len(m.seed.Artists), func(add func(id string, texts ...string)) {
		for id, a := range m.seed.Artists {
			add(id, a.Name)
		}
	})
	m.seedAlbumPrefix = prefixIDs(len(m.seed.Albums), func(add func(id string, texts ...string)) {
		for id, a := range m.seed.Albums {
			add(id, a.Title, a.Artist)
		}
	})
	for id, s := range m.seed.Songs {
		s.ID = id
		i := int32(len(m.seedSongs))
		m.seedSongs = append(m.seedSongs, s)
		seen := map[string]bool{}
		for _, text := range []string{s.Title, s.Artist, s.Album} {
			for _, w := range searchWords(text) {
				p := wordPrefix(w)
				if !seen[p] {
					seen[p] = true
					m.seedPrefix[p] = append(m.seedPrefix[p], i)
				}
			}
		}
	}
}

// seedCandidatesLocked is the seed songs with a word starting like each word of q (a
// short last word, still being typed, matches any longer word it starts).
func (m *mbState) seedCandidatesLocked(q string) []*IndexSong {
	words := searchWords(q)
	if len(words) == 0 || len(m.seedSongs) == 0 {
		return nil
	}
	var have map[int32]bool
	for _, w := range words {
		p := wordPrefix(w)
		set := map[int32]bool{}
		if len([]rune(p)) == seedPrefixLen {
			for _, i := range m.seedPrefix[p] {
				set[i] = true
			}
		} else {
			for k, ids := range m.seedPrefix {
				if strings.HasPrefix(k, p) {
					for _, i := range ids {
						set[i] = true
					}
				}
			}
		}
		if have == nil {
			have = set
			continue
		}
		next := map[int32]bool{}
		for i := range set {
			if have[i] {
				next[i] = true
			}
		}
		if len(next) == 0 {
			break // a word that matches nothing (or a typo early in it): keep what the rest found
		}
		have = next
	}
	out := make([]*IndexSong, 0, len(have))
	for i := range have {
		out = append(out, m.seedSongs[i])
		if len(out) >= 5000 {
			break
		}
	}
	return out
}

// searchSongsLocked is the songs a search for q looks at: what this device has seen, and
// the seed songs that could match.
func (m *mbState) searchSongsLocked(q string) []*IndexSong {
	cands := m.seedCandidatesLocked(q)
	out := make([]*IndexSong, 0, len(m.data.Songs)+len(cands))
	for _, s := range m.data.Songs {
		out = append(out, s)
	}
	for _, s := range cands {
		if m.data.Songs[s.ID] == nil {
			out = append(out, s)
		}
	}
	return out
}

// prefixIDs keys ids by the first letters of each word of their texts.
func prefixIDs(n int, each func(add func(id string, texts ...string))) map[string][]string {
	out := make(map[string][]string, n/4)
	each(func(id string, texts ...string) {
		seen := map[string]bool{}
		for _, text := range texts {
			for _, w := range searchWords(text) {
				if p := wordPrefix(w); !seen[p] {
					seen[p] = true
					out[p] = append(out[p], id)
				}
			}
		}
	})
	return out
}

// seedIDsLocked is the ids in index whose texts have a word starting like any word of q (a
// short word, still being typed, matches any longer word it starts).
func seedIDsLocked(index map[string][]string, q string) map[string]bool {
	ids := map[string]bool{}
	for _, w := range searchWords(q) {
		p := wordPrefix(w)
		if len([]rune(p)) == seedPrefixLen {
			for _, id := range index[p] {
				ids[id] = true
			}
			continue
		}
		for k, list := range index {
			if strings.HasPrefix(k, p) {
				for _, id := range list {
					ids[id] = true
				}
			}
		}
	}
	return ids
}

// searchArtistsLocked is the artists a search for q looks at: all fetched ones, and the
// seed's that share a word's first letters with q.
func (m *mbState) searchArtistsLocked(q string) []*IndexArtist {
	out := make([]*IndexArtist, 0, len(m.data.Artists))
	for _, a := range m.data.Artists {
		out = append(out, a)
	}
	for id := range seedIDsLocked(m.seedArtistPrefix, q) {
		if a := m.seed.Artists[id]; a != nil && m.data.Artists[id] == nil {
			a.ID = id
			out = append(out, a)
		}
	}
	return out
}

// searchAlbumsLocked is searchArtistsLocked for albums.
func (m *mbState) searchAlbumsLocked(q string) []*IndexAlbum {
	out := make([]*IndexAlbum, 0, len(m.data.Albums))
	for _, a := range m.data.Albums {
		out = append(out, a)
	}
	for id := range seedIDsLocked(m.seedAlbumPrefix, q) {
		if a := m.seed.Albums[id]; a != nil && m.data.Albums[id] == nil {
			a.ID = id
			out = append(out, a)
		}
	}
	return out
}

func (m *mbState) allArtistsLocked() []*IndexArtist {
	out := make([]*IndexArtist, 0, len(m.data.Artists)+len(m.seed.Artists))
	for _, a := range m.data.Artists {
		out = append(out, a)
	}
	for id, a := range m.seed.Artists {
		if m.data.Artists[id] == nil {
			a.ID = id
			out = append(out, a)
		}
	}
	return out
}

func (m *mbState) allAlbumsLocked() []*IndexAlbum {
	out := make([]*IndexAlbum, 0, len(m.data.Albums)+len(m.seed.Albums))
	for _, a := range m.data.Albums {
		out = append(out, a)
	}
	for id, a := range m.seed.Albums {
		if m.data.Albums[id] == nil {
			a.ID = id
			out = append(out, a)
		}
	}
	return out
}

// artistWeightLocked ranks better-known artists first: how many of their songs the index holds.
func (m *mbState) artistWeightLocked(id string) int {
	w := 0
	for _, s := range m.data.Songs {
		if s.ArtistID == id {
			w += 1 + min(s.Releases, 20)
		}
	}
	return min(w, 999)
}

// searchKey folds a title for duplicate detection: case, accents and bracketed notes.
var bracketNote = regexp.MustCompile(`\s*[\(\[][^\)\]]*[\)\]]`)

func searchKey(title string) string {
	return strings.Join(searchWords(bracketNote.ReplaceAllString(title, "")), " ")
}

// ---------- Artist and album pages ----------

// IndexArtistPage is an artist with discography and the songs the index knows.
type IndexArtistPage struct {
	Artist IndexArtist  `json:"artist"`
	Albums []IndexAlbum `json:"albums"`
	Songs  []IndexSong  `json:"songs"`
	Error  string       `json:"error,omitempty"`
	// Refreshing: the index hadn't answered yet; ask again in a few seconds.
	Refreshing bool `json:"refreshing,omitempty"`
}

// indexArtistWait shortens how long an artist page waits for the index, for tests.
var indexArtistWait time.Duration

// artistRun starts fetching an artist from MusicBrainz, or joins the fetch already running.
func (n *Node) artistRun(id string) *artistRun {
	m := n.mbIndex()
	m.gate.Lock()
	defer m.gate.Unlock()
	if r := m.artistRuns[id]; r != nil {
		return r
	}
	if m.artistRuns == nil {
		m.artistRuns = map[string]*artistRun{}
	}
	r := &artistRun{done: make(chan struct{})}
	m.artistRuns[id] = r
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		r.err, r.groups = n.fetchIndexArtist(ctx, id)
		close(r.done)
		m.gate.Lock()
		delete(m.artistRuns, id)
		m.gate.Unlock()
	}()
	return r
}

// fetchIndexArtist reads an artist and its releases from MusicBrainz into the index.
func (n *Node) fetchIndexArtist(ctx context.Context, id string) (err error, errGroups error) {
	m := n.mbIndex()
	var info mbArtist
	var groups struct {
		Groups []mbReleaseGroupRef `json:"release-groups"`
	}
	err = n.mbGet(ctx, "/ws/2/artist/"+id, url.Values{}, &info)
	if err == nil {
		errGroups = n.mbGet(ctx, "/ws/2/release-group", url.Values{"artist": {id}, "type": {"album|ep|single"}, "limit": {"100"}}, &groups)
	}
	if err != nil {
		return err, nil
	} else {
		// Keep the artist even when the album list didn't come; the page shows what it has.
		m.mu.Lock()
		x := m.noteArtist(info)
		if x != nil && errGroups == nil {
			sort.SliceStable(groups.Groups, func(i, j int) bool { return groups.Groups[i].FirstDate < groups.Groups[j].FirstDate })
			x.Albums = x.Albums[:0]
			for _, g := range groups.Groups {
				if !mbIDPattern.MatchString(g.ID) || len(g.Secondary) > 0 && albumKind(g) != "Soundtrack" {
					continue // live sets, compilations and remixes crowd an artist page
				}
				al := m.data.Albums[g.ID]
				if al == nil {
					al = &IndexAlbum{ID: g.ID}
					m.data.Albums[g.ID] = al
				}
				al.Title, al.Type, al.Artist, al.ArtistID, al.Year = clip(g.Title, 200), albumKind(g), x.Name, id, year(g.FirstDate)
				x.Albums = append(x.Albums, g.ID)
			}
			x.Fetched = n.now().UTC()
		}
		_ = n.saveIndexLocked(m)
		m.mu.Unlock()
	}
	return nil, errGroups
}

func (n *Node) IndexArtist(ctx context.Context, id string) (*IndexArtistPage, error) {
	if !mbIDPattern.MatchString(id) {
		return nil, sol.Errorf("bad_request", "not a music index artist")
	}
	m := n.mbIndex()
	m.mu.Lock()
	a := m.data.Artists[id]
	stale := a == nil || a.Fetched.IsZero() || n.now().Sub(a.Fetched) > indexRefresh
	m.mu.Unlock()
	// The Anchor's catalog (catalog.go) has the whole discography: the page opens from it,
	// with no wait for MusicBrainz.
	if stale {
		if name, albums, ok := n.catalogArtist(id); ok {
			m.mu.Lock()
			x := m.data.Artists[id]
			if x == nil {
				x = &IndexArtist{ID: id, Name: clip(name, 200)}
				m.data.Artists[id] = x
			}
			x.Albums = x.Albums[:0]
			for i := len(albums) - 1; i >= 0; i-- { // the index keeps them oldest first
				al := albums[i]
				if old := m.data.Albums[al.ID]; old != nil {
					old.Title, old.Type, old.Artist, old.ArtistID, old.Year = al.Title, al.Type, x.Name, id, al.Year
				} else {
					m.data.Albums[al.ID] = &al
				}
				x.Albums = append(x.Albums, al.ID)
			}
			x.Fetched = n.now().UTC()
			_ = n.saveIndexLocked(m)
			m.mu.Unlock()
			stale = false
		}
	}
	page := &IndexArtistPage{Albums: []IndexAlbum{}, Songs: []IndexSong{}}
	if stale {
		// A page waits a few seconds for MusicBrainz, not as long as MusicBrainz takes: the
		// fetch carries on behind it, and the page asks again (Refreshing) or fills in from
		// YouTube Music meanwhile (Dec 25: Dion's page sat for ages, then showed one song).
		wait := 8 * time.Second
		if a != nil {
			wait = 2500 * time.Millisecond
		}
		if m.base != "" && indexArtistWait > 0 {
			wait = indexArtistWait
		}
		run := n.artistRun(id)
		select {
		case <-run.done:
			if run.err != nil {
				page.Error = run.err.Error()
				if a == nil {
					return nil, run.err
				}
			} else if run.groups != nil {
				page.Error = run.groups.Error()
			}
		case <-time.After(wait):
			page.Refreshing = true
			page.Error = "The music index is slow right now; this page fills in when it answers."
			if a == nil {
				return nil, sol.Errorf("unavailable", page.Error)
			}
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	a = m.data.Artists[id]
	if a == nil {
		return nil, sol.Errorf("not_found", "unknown artist")
	}
	a.Used = n.now().UTC()
	n.shareIndexUsed(a, nil)
	page.Artist = *a
	for i := len(a.Albums) - 1; i >= 0; i-- { // newest first, like a music app
		if al := m.data.Albums[a.Albums[i]]; al != nil {
			page.Albums = append(page.Albums, *al)
		}
	}
	var songs []IndexSong
	for _, s := range m.data.Songs {
		if s.ArtistID == id {
			songs = append(songs, *s)
		}
	}
	sort.SliceStable(songs, func(i, j int) bool {
		if songs[i].Releases != songs[j].Releases {
			return songs[i].Releases > songs[j].Releases
		}
		return songs[i].Title < songs[j].Title
	})
	seen := map[string]bool{}
	for _, s := range songs {
		k := songTitleKey(s.Title) // a song and its re-recording both show
		if seen[k] || len(page.Songs) >= 20 {
			continue
		}
		seen[k] = true
		page.Songs = append(page.Songs, s)
	}
	return page, nil
}

// IndexAlbumPage is an album with its track list.
type IndexAlbumPage struct {
	Album IndexAlbum  `json:"album"`
	Songs []IndexSong `json:"songs"`
}

func (n *Node) IndexAlbum(ctx context.Context, id string) (*IndexAlbumPage, error) {
	if !mbIDPattern.MatchString(id) {
		return nil, sol.Errorf("bad_request", "not a music index album")
	}
	m := n.mbIndex()
	m.mu.Lock()
	a := m.data.Albums[id]
	need := a == nil || a.Fetched.IsZero() || len(a.Songs) == 0
	m.mu.Unlock()
	if need {
		var rels struct {
			Releases []struct {
				ID     string            `json:"id"`
				Title  string            `json:"title"`
				Status string            `json:"status"`
				Date   string            `json:"date"`
				Credit []mbCredit        `json:"artist-credit"`
				Group  mbReleaseGroupRef `json:"release-group"`
				Media  []struct {
					Format string `json:"format"`
					Tracks []struct {
						Number    string `json:"number"`
						Position  int    `json:"position"`
						Title     string `json:"title"`
						Length    int64  `json:"length"`
						Recording struct {
							ID     string     `json:"id"`
							Title  string     `json:"title"`
							Length int64      `json:"length"`
							Credit []mbCredit `json:"artist-credit"`
						} `json:"recording"`
					} `json:"tracks"`
				} `json:"media"`
			} `json:"releases"`
		}
		if err := n.mbGet(ctx, "/ws/2/release", url.Values{"release-group": {id}, "inc": {"recordings artist-credits release-groups"}, "limit": {"25"}}, &rels); err != nil {
			if a == nil {
				return nil, err
			}
		} else {
			// The earliest official release stands for the album.
			best := -1
			for i, r := range rels.Releases {
				if r.Status != "" && r.Status != "Official" || len(r.Media) == 0 {
					continue
				}
				if best < 0 || r.Date != "" && (rels.Releases[best].Date == "" || r.Date < rels.Releases[best].Date) {
					best = i
				}
			}
			if best < 0 && len(rels.Releases) > 0 {
				best = 0
			}
			m.mu.Lock()
			if best >= 0 {
				r := rels.Releases[best]
				artist, artistID := creditName(r.Credit)
				al := m.data.Albums[id]
				if al == nil {
					al = &IndexAlbum{ID: id}
					m.data.Albums[id] = al
				}
				if al.Title == "" {
					al.Title = clip(firstSet(r.Group.Title, r.Title), 200)
				}
				if al.Type == "" {
					al.Type = albumKind(r.Group)
				}
				if al.Year == "" {
					al.Year = year(firstSet(r.Group.FirstDate, r.Date))
				}
				if artist != "" {
					al.Artist, al.ArtistID = artist, artistID
				}
				al.Songs = al.Songs[:0]
				for _, md := range r.Media {
					for _, t := range md.Tracks {
						rec := t.Recording
						if !mbIDPattern.MatchString(rec.ID) {
							continue
						}
						sa, sid := creditName(rec.Credit)
						if sa == "" {
							sa, sid = al.Artist, al.ArtistID
						}
						s := m.data.Songs[rec.ID]
						if s == nil {
							s = &IndexSong{ID: rec.ID}
							m.data.Songs[rec.ID] = s
						}
						s.Title, s.Artist, s.ArtistID = clip(firstSet(t.Title, rec.Title), 200), sa, sid
						s.Album, s.AlbumID = al.Title, id
						s.Number = len(al.Songs) + 1
						s.LengthMS = firstLength(t.Length, rec.Length)
						al.Songs = append(al.Songs, rec.ID)
						if len(al.Songs) >= 200 {
							break
						}
					}
				}
				al.Fetched = n.now().UTC()
			}
			_ = n.saveIndexLocked(m)
			m.mu.Unlock()
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	a = m.data.Albums[id]
	if a == nil {
		return nil, sol.Errorf("not_found", "unknown album")
	}
	a.Used = n.now().UTC()
	n.shareIndexUsed(nil, a)
	page := &IndexAlbumPage{Album: *a, Songs: []IndexSong{}}
	for _, sid := range a.Songs {
		if s := m.data.Songs[sid]; s != nil {
			page.Songs = append(page.Songs, *s)
		}
	}
	return page, nil
}

func firstLength(a, b int64) int64 {
	if a > 0 {
		return a
	}
	return b
}

// indexSong returns a copy of one indexed song.
func (n *Node) indexSong(id string) *IndexSong {
	m := n.mbIndex()
	m.mu.Lock()
	defer m.mu.Unlock()
	if s := m.data.Songs[id]; s != nil {
		c := *s
		return &c
	}
	if s := m.seed.Songs[id]; s != nil {
		c := *s
		c.ID = id
		return &c
	}
	return nil
}

// songLocked is a song to change: a seed song becomes one of this device's own first.
func (m *mbState) songLocked(id string) *IndexSong {
	if s := m.data.Songs[id]; s != nil {
		return s
	}
	if s := m.seed.Songs[id]; s != nil {
		c := *s
		c.ID = id
		m.data.Songs[id] = &c
		return &c
	}
	return nil
}

func (n *Node) noteSongSaved(id, video, local string) {
	m := n.mbIndex()
	m.mu.Lock()
	defer m.mu.Unlock()
	if s := m.songLocked(id); s != nil {
		s.Video, s.Local, s.Used, s.Miss = video, local, n.now().UTC(), ""
		_ = n.saveIndexLocked(m)
	}
}

func (n *Node) noteSongMiss(id, why string) {
	m := n.mbIndex()
	m.mu.Lock()
	defer m.mu.Unlock()
	if s := m.songLocked(id); s != nil {
		s.Miss = clip(why, 200)
		_ = n.saveIndexLocked(m)
	}
}

func fmtMS(ms int64) string {
	s := ms / 1000
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

// IndexHomeView is what Home shows from the music index: artists and albums you opened or
// played from most recently.
type IndexHomeView struct {
	Artists []IndexArtist `json:"artists"`
	Albums  []IndexAlbum  `json:"albums"`
}

func (n *Node) IndexHome() *IndexHomeView {
	m := n.mbIndex()
	m.mu.Lock()
	defer m.mu.Unlock()
	v := &IndexHomeView{Artists: []IndexArtist{}, Albums: []IndexAlbum{}}
	// Artists of saved songs count as used.
	used := map[string]time.Time{}
	for _, s := range m.data.Songs {
		if s.Local != "" && s.Used.After(used[s.ArtistID]) {
			used[s.ArtistID] = s.Used
		}
	}
	var artists []IndexArtist
	for _, a := range m.data.Artists {
		t := a.Used
		if used[a.ID].After(t) {
			t = used[a.ID]
		}
		if !t.IsZero() {
			c := *a
			c.Used = t
			artists = append(artists, c)
		}
	}
	sort.Slice(artists, func(i, j int) bool { return artists[i].Used.After(artists[j].Used) })
	if len(artists) > 16 {
		artists = artists[:16]
	}
	// Pictures: YouTube Music's, looked up by name once (homelisten.go); m.mu is held, so the
	// lookups start after it is let go.
	pics := n.pictures()
	var missing []string
	pics.mu.Lock()
	for i := range artists {
		p, ok := pics.m[leadArtistKey(artists[i].Name)]
		artists[i].Thumb = tileSize(p.Thumb)
		if !ok || p.Thumb == "" && n.now().Sub(p.Tried) > 7*24*time.Hour {
			missing = append(missing, artists[i].Name)
		}
	}
	pics.mu.Unlock()
	if len(missing) > 0 {
		defer n.findArtistPictures(missing)
	}
	v.Artists = append(v.Artists, artists...)
	var albums []IndexAlbum
	for _, a := range m.data.Albums {
		if !a.Used.IsZero() {
			albums = append(albums, *a)
		}
	}
	sort.Slice(albums, func(i, j int) bool { return albums[i].Used.After(albums[j].Used) })
	if len(albums) > 16 {
		albums = albums[:16]
	}
	v.Albums = append(v.Albums, albums...)
	return v
}

// shareIndexUsed tells the other devices an index artist or album was opened, so Home's
// Artists and Albums rows are the same on every device (APV, Dec 24: three Homes). Only the
// names go: a device fetches the rest when it opens the page. Callers hold m.mu.
func (n *Node) shareIndexUsed(a *IndexArtist, al *IndexAlbum) {
	e := syncEvent{Op: "idx_used"}
	if a != nil {
		c := *a
		c.Albums, c.Fetched = nil, time.Time{}
		e.IdxArtist, e.T = &c, c.Used
	}
	if al != nil {
		c := *al
		c.Songs, c.Fetched = nil, time.Time{}
		e.IdxAlbum, e.T = &c, c.Used
	}
	go n.share(e)
}

// applyIndexUsed takes the other devices' opened artists and albums.
func (n *Node) applyIndexUsed(events []syncEvent) {
	m := n.mbIndex()
	m.mu.Lock()
	defer m.mu.Unlock()
	changed := false
	for _, e := range events {
		if e.Op != "idx_used" {
			continue
		}
		if x := e.IdxArtist; x != nil && mbIDPattern.MatchString(x.ID) && x.Name != "" && len(x.Name) <= 300 {
			cur := m.data.Artists[x.ID]
			if cur == nil && len(m.data.Artists) < maxIndexArtist {
				c := *x
				c.Albums, c.Fetched = nil, time.Time{}
				m.data.Artists[x.ID], changed = &c, true
			} else if cur != nil && e.T.After(cur.Used) {
				cur.Used, changed = e.T, true
			}
		}
		if x := e.IdxAlbum; x != nil && mbIDPattern.MatchString(x.ID) && x.Title != "" && len(x.Title) <= 300 {
			cur := m.data.Albums[x.ID]
			if cur == nil && len(m.data.Albums) < maxIndexAlbums {
				c := *x
				c.Songs, c.Fetched = nil, time.Time{}
				m.data.Albums[x.ID], changed = &c, true
			} else if cur != nil && e.T.After(cur.Used) {
				cur.Used, changed = e.T, true
			}
		}
	}
	if changed {
		_ = n.saveIndexLocked(m)
	}
}
