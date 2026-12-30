package node

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/apv022/ares/internal/media"
	"github.com/apv022/ares/internal/record"
	"github.com/apv022/ares/internal/store"
	"github.com/apv022/sol/sdk/go/sol"
)

// Listening state is private to this host: the resumable player session, the listening
// history and likes. None of it is signed, published, sent to indexes or shared with artists.

const (
	maxSessionQueue = 100
	maxHistory      = 200
	maxRadio        = 50
	maxLyricsBytes  = 16 << 10
)

// QueueRef names one queued track. Draft is set for a private Studio import, which plays from
// the authenticated draft route rather than a published catalog.
type QueueRef struct {
	Artist string `json:"artist"`
	Track  string `json:"track"`
	Draft  string `json:"draft,omitempty"`
}

// Session is the resumable player: what plays, what is next and how. Restoring it never
// starts audio by itself.
type Session struct {
	// QueueEpoch changes when the listener replaces or clears Up next.
	// Zero keeps sessions from older clients readable.
	QueueEpoch int64      `json:"queue_epoch,omitempty"`
	Radio      bool       `json:"radio,omitempty"`
	Automatic  []bool     `json:"automatic,omitempty"`
	Current    *QueueRef  `json:"current,omitempty"`
	Queue      []QueueRef `json:"queue"`
	Played     []QueueRef `json:"played"`
	PositionMS int64      `json:"position_ms"`
	Shuffle    bool       `json:"shuffle"`
	Repeat     string     `json:"repeat"`
	Speed      float64    `json:"speed"`
	Saved      time.Time  `json:"saved,omitempty"`
}

// HistoryEntry is one completed or started play.
type HistoryEntry struct {
	Artist string    `json:"artist"`
	Track  string    `json:"track"`
	Draft  string    `json:"draft,omitempty"`
	Played time.Time `json:"played"`
}

// listeningState is history.json.
type listeningState struct {
	Off     bool           `json:"off,omitempty"`
	Entries []HistoryEntry `json:"entries"`
	// Changed is when history was last turned off, on or erased, here or on another device;
	// ClearedAt when it was last erased (plays from before it are never added back).
	Changed   time.Time `json:"changed,omitzero"`
	ClearedAt time.Time `json:"cleared_at,omitzero"`
}

// TrackView is a track resolved against what this host currently knows, for history and radio.
type TrackView struct {
	Artist     string          `json:"artist"`
	Track      string          `json:"track"`
	Draft      string          `json:"draft,omitempty"`
	Title      string          `json:"title"`
	Name       string          `json:"name"`
	Available  bool            `json:"available"`
	DurationMS int64           `json:"duration_ms,omitempty"`
	Credits    []record.Credit `json:"credits,omitempty"`
	Artwork    *record.Media   `json:"artwork,omitempty"`
	Played     *time.Time      `json:"played,omitempty"`
	Reason     string          `json:"reason,omitempty"`
	Liked      bool            `json:"liked,omitempty"`
}

func (q QueueRef) valid() bool {
	if !record.ValidArtistID(q.Artist) || !record.ValidTrackID(q.Track) {
		return false
	}
	return q.Draft == "" || record.ValidHash(q.Draft)
}

func cleanRefs(refs []QueueRef, max int, what string) ([]QueueRef, error) {
	if len(refs) > max {
		return nil, sol.Errorf("bad_request", fmt.Sprintf("%s holds at most %d tracks", what, max))
	}
	out := make([]QueueRef, 0, len(refs))
	for _, r := range refs {
		if !r.valid() {
			return nil, sol.Errorf("bad_request", what+" has an invalid track reference")
		}
		out = append(out, r)
	}
	return out, nil
}

// SaveSession stores the player session after validating every reference and bound.
func (n *Node) SaveSession(s Session, dry bool) (Session, error) {
	var err error
	if s.Queue, err = cleanRefs(s.Queue, maxSessionQueue, "Up next"); err != nil {
		return Session{}, err
	}
	if s.QueueEpoch < 0 || s.QueueEpoch > 1<<52 || (len(s.Automatic) != 0 && len(s.Automatic) != len(s.Queue)) {
		return Session{}, sol.Errorf("bad_request", "invalid queue state")
	}
	if s.Played, err = cleanRefs(s.Played, maxSessionQueue, "the played list"); err != nil {
		return Session{}, err
	}
	if s.Current != nil && !s.Current.valid() {
		return Session{}, sol.Errorf("bad_request", "invalid current track")
	}
	if s.PositionMS < 0 || s.PositionMS > 48*3600*1000 {
		return Session{}, sol.Errorf("bad_request", "invalid position")
	}
	switch s.Repeat {
	case "":
		s.Repeat = "off"
	case "off", "all", "one":
	default:
		return Session{}, sol.Errorf("bad_request", "repeat is off, all or one")
	}
	if s.Speed == 0 {
		s.Speed = 1
	}
	if math.IsNaN(s.Speed) || s.Speed < 0.5 || s.Speed > 2 {
		return Session{}, sol.Errorf("bad_request", "speed is between 0.5 and 2")
	}
	if dry {
		s.Saved = n.now().UTC()
		return s, nil
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	// Assign the timestamp under the same lock as the write. A late
	// autosave from another open page must not restore a replaced queue.
	var prior Session
	_ = store.LoadJSON(n.path("session.json"), &prior)
	if prior.QueueEpoch > 1 && s.QueueEpoch < prior.QueueEpoch {
		return Session{}, sol.Errorf("conflict", "Up next was replaced on another device. Reopen the player to use it.")
	}
	s.QueueEpoch = max(s.QueueEpoch, prior.QueueEpoch)
	s.Saved = n.now().UTC()
	if !s.Saved.After(prior.Saved) {
		s.Saved = prior.Saved.Add(time.Nanosecond)
	}
	if err := store.SaveJSON(n.path("session.json"), s); err != nil {
		return Session{}, err
	}
	go n.shareSession(s)
	return s, nil
}

// Listening returns the saved session with every reference resolved, plus the history state.
func (n *Node) Listening() map[string]any {
	var s Session
	_ = store.LoadJSON(n.path("session.json"), &s)
	if s.Repeat == "" {
		s.Repeat = "off"
	}
	if s.Speed == 0 {
		s.Speed = 1
	}
	if s.Queue == nil {
		s.Queue = []QueueRef{}
	}
	if s.Played == nil {
		s.Played = []QueueRef{}
	}
	// The newest player of any device in the Sol: carry on where you left off elsewhere.
	from := ""
	if other, name := n.newestSharedSession(s); other != nil {
		s, from = *other, name
	}
	h := n.loadHistory()
	n.mu.Lock()
	defer n.mu.Unlock()
	resolve := func(refs []QueueRef) []TrackView {
		out := make([]TrackView, 0, len(refs))
		for _, r := range refs {
			out = append(out, n.resolveLocked(r.Artist, r.Track, r.Draft))
		}
		return out
	}
	var cur *TrackView
	if s.Current != nil {
		v := n.resolveLocked(s.Current.Artist, s.Current.Track, s.Current.Draft)
		cur = &v
	}
	out := map[string]any{
		"session": map[string]any{"current": cur, "queue": resolve(s.Queue), "played": resolve(s.Played),
			"queue_epoch": s.QueueEpoch, "radio": s.Radio, "automatic": s.Automatic,
			"position_ms": s.PositionMS, "shuffle": s.Shuffle, "repeat": s.Repeat, "speed": s.Speed, "saved": s.Saved, "from": from},
		"history_enabled": !h.Off,
	}
	if u := n.privateUntil(); !u.IsZero() {
		out["private_until"] = u
	}
	return out
}

func (n *Node) loadHistory() listeningState {
	var h listeningState
	_ = store.LoadJSON(n.path("history.json"), &h)
	return h
}

// AddHistory records one play when history is on. Repeated plays of the same track move it to
// the front instead of filling the list.
func (n *Node) AddHistory(ref QueueRef, dry bool) (map[string]any, error) {
	return n.addHistory(ref, 0, dry)
}

func (n *Node) addHistory(ref QueueRef, delay time.Duration, dry bool) (map[string]any, error) {
	if !ref.valid() {
		return nil, sol.Errorf("bad_request", "invalid track reference")
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	h := n.loadHistory()
	if h.Off {
		return map[string]any{"recorded": false, "reason": "listening history is off"}, nil
	}
	if !n.privateUntil().IsZero() {
		return map[string]any{"recorded": false, "reason": "private session"}, nil
	}
	// Measure the wait for a stream's saved ID against the host clock,
	// even when the paired phone and Anchor have different clocks.
	at := n.now().UTC().Add(-delay)
	if delay > 0 && !at.After(h.Changed) {
		return map[string]any{"recorded": false}, nil
	}
	for i, e := range h.Entries {
		if e.Artist == ref.Artist && e.Track == ref.Track {
			if e.Played.After(at) {
				return map[string]any{"recorded": false}, nil
			}
			h.Entries = append(h.Entries[:i], h.Entries[i+1:]...)
			break
		}
	}
	h.Entries = append(h.Entries, HistoryEntry{Artist: ref.Artist, Track: ref.Track, Draft: ref.Draft, Played: at})
	sort.SliceStable(h.Entries, func(i, j int) bool { return h.Entries[i].Played.Before(h.Entries[j].Played) })
	if len(h.Entries) > maxHistory {
		h.Entries = h.Entries[len(h.Entries)-maxHistory:]
	}
	if dry {
		return map[string]any{"recorded": false, "dry_run": true}, nil
	}
	if err := store.SaveJSON(n.path("history.json"), h); err != nil {
		return nil, err
	}
	n.sharePlay(ref, at)
	return map[string]any{"recorded": true}, nil
}

// SetHistory turns history on or off; turning it off erases it.
func (n *Node) SetHistory(enabled, clear, dry bool) (map[string]any, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	h := n.loadHistory()
	at := n.now().UTC()
	h.Off, h.Changed = !enabled, at
	if clear || !enabled {
		h.Entries = nil
		h.ClearedAt = at
	}
	if !dry && (clear || !enabled) {
		if err := n.clearPlaysLocked(); err != nil {
			return nil, err
		}
	}
	if !dry {
		if err := store.SaveJSON(n.path("history.json"), h); err != nil {
			return nil, err
		}
		n.shareHistorySetting(!enabled, clear, at)
	}
	return map[string]any{"enabled": enabled, "entries": len(h.Entries)}, nil
}

// History lists recent plays, newest first.
func (n *Node) History(limit int) map[string]any {
	if limit <= 0 || limit > maxHistory {
		limit = maxHistory
	}
	h := n.loadHistory()
	n.mu.Lock()
	defer n.mu.Unlock()
	out := []TrackView{}
	for i := len(h.Entries) - 1; i >= 0 && len(out) < limit; i-- {
		e := h.Entries[i]
		v := n.resolveLocked(e.Artist, e.Track, e.Draft)
		played := e.Played
		v.Played = &played
		out = append(out, v)
	}
	return map[string]any{"enabled": !h.Off, "tracks": out}
}

// resolveLocked describes a track from the newest verified catalog, my Studio drafts (for a
// private import) or the Library snapshot when the catalog is gone.
func (n *Node) resolveLocked(artist, track, draft string) TrackView {
	v := TrackView{Artist: artist, Track: track, Draft: draft}
	for _, it := range n.library {
		if it.Artist == artist && it.Track == track {
			v.Title, v.Name, v.Liked = it.Title, it.Name, it.Liked
		}
	}
	if artist == n.key.ID() {
		if t, _ := n.findTrack(track); t != nil {
			v.Title, v.Name, v.Available = t.Title, n.creator.Name, true
			v.DurationMS, v.Credits, v.Artwork = t.DurationMS, t.Credits, t.Artwork
			if v.Artwork == nil {
				v.Artwork = n.creator.Artwork
			}
			if draft != "" && draft != t.Media.Hash {
				v.Available = false
			}
			return v
		}
	}
	if draft != "" {
		// The file's hash names the song: a saved player or play still finds it after the
		// folder was read again and gave the song another ID.
		if lt := n.localByHash(draft); lt != nil {
			v.Track = lt.ID
			// A saved song keeps its cover and its heart wherever it is listed (Listen again,
			// history, the player after a restart), already listed plays included; a play
			// from before its file was rewritten names the file as it is now.
			v.Draft = lt.Hash
			v.Title, v.Name, v.DurationMS, v.Available = lt.Title, lt.Artist, lt.DurationMS, true
			v.Artwork, v.Liked = lt.Artwork, lt.Liked
		}
		return v // otherwise a private import whose source is gone
	}
	if rec := n.knownLocked(artist); rec != nil && rec.Catalog != nil {
		v.Name = rec.Catalog.Name
		for _, t := range rec.Catalog.Tracks {
			if t.ID == track {
				v.Title, v.Available, v.DurationMS, v.Credits = t.Title, true, t.DurationMS, t.Credits
				v.Artwork = t.Artwork
				if v.Artwork == nil {
					v.Artwork = rec.Catalog.Artwork
				}
			}
		}
	}
	return v
}

// Like marks a track liked (saving it to Library first) or removes the mark. Unliking keeps
// the saved track.
func (n *Node) Like(artist, track string, liked, dry bool) (*LibraryItem, error) {
	// Files imported into the library folder (downloads, songs, uploads) keep their own mark.
	if artist == n.ArtistID() {
		if it, ok, err := n.likeLocal(track, liked, dry); ok {
			return it, err
		}
	}
	n.mu.Lock()
	idx := -1
	for i, it := range n.library {
		if it.Artist == artist && it.Track == track {
			idx = i
		}
	}
	n.mu.Unlock()
	if idx < 0 {
		if !liked {
			return nil, sol.Errorf("not_found", "not in library")
		}
		if dry {
			return &LibraryItem{Artist: artist, Track: track, Liked: true}, nil
		}
		if _, err := n.SaveTrack(artist, track); err != nil {
			return nil, err
		}
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	for i, it := range n.library {
		if it.Artist != artist || it.Track != track {
			continue
		}
		updated := it
		updated.Liked = liked
		updated.LikedAt = time.Time{}
		if liked {
			updated.LikedAt = n.now().UTC()
			if it.Liked {
				updated.LikedAt = it.LikedAt
			}
		}
		if dry {
			return &updated, nil
		}
		n.library[i] = updated
		if err := n.saveLibrary(); err != nil {
			n.library[i] = it
			return nil, err
		}
		return &updated, nil
	}
	return nil, sol.Errorf("not_found", "not in library")
}

// Radio builds an endless-feeling, bounded list from catalogs this host already verified:
// shared credits first, then artists I follow and tracks I saved or liked, with the seed
// artist's other tracks spread through. It uses only signed catalog metadata (artist key,
// title and credits); Ares v1 records carry no genre, tempo or mood. It never fetches.
func (n *Node) Radio(artist, track string, limit int) (map[string]any, error) {
	if !record.ValidArtistID(artist) || !record.ValidTrackID(track) {
		return nil, sol.Errorf("bad_request", "invalid seed")
	}
	if limit <= 0 || limit > maxRadio {
		limit = 25
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	seed := n.resolveLocked(artist, track, "")
	if !seed.Available {
		return nil, sol.Errorf("not_found", "the seed track is not in a catalog this host knows")
	}
	seedPeople := map[string]bool{}
	for _, c := range seed.Credits {
		seedPeople[strings.ToLower(strings.TrimSpace(c.Name))] = true
	}
	saved, liked := map[string]bool{}, map[string]bool{}
	for _, it := range n.library {
		saved[it.Artist+"/"+it.Track] = true
		if it.Liked {
			liked[it.Artist+"/"+it.Track] = true
		}
	}
	artists := map[string]bool{}
	for a := range n.records {
		artists[a] = true
	}
	for a := range n.follows {
		artists[a] = true
	}
	if n.servedLocked() != nil {
		artists[n.key.ID()] = true
	}
	type cand struct {
		v     TrackView
		score int
	}
	var pool []cand
	catalogs := 0
	for a := range artists {
		rec := n.knownLocked(a)
		if rec == nil || rec.Catalog == nil {
			continue
		}
		catalogs++
		_, following := n.follows[a]
		for _, t := range rec.Catalog.Tracks {
			if a == artist && t.ID == track {
				continue
			}
			key := a + "/" + t.ID
			score, reason := 0, ""
			var shared []string
			for _, c := range t.Credits {
				if seedPeople[strings.ToLower(strings.TrimSpace(c.Name))] {
					shared = append(shared, c.Name)
				}
			}
			switch {
			case len(shared) > 0:
				score, reason = 40+5*len(shared), "Shares credits: "+strings.Join(dedupe(shared), ", ")
			case a == artist:
				score, reason = 30, "More from "+rec.Catalog.Name
			case liked[key]:
				score, reason = 25, "You liked this"
			case following:
				score, reason = 20, "From an artist you follow"
			case saved[key]:
				score, reason = 15, "Saved in your Library"
			default:
				score, reason = 5, "Found in Discover"
			}
			art := t.Artwork
			if art == nil {
				art = rec.Catalog.Artwork
			}
			pool = append(pool, cand{TrackView{Artist: a, Track: t.ID, Title: t.Title, Name: rec.Catalog.Name,
				Available: true, DurationMS: t.DurationMS, Credits: t.Credits, Artwork: art, Reason: reason,
				Liked: liked[key]}, score})
		}
	}
	sort.SliceStable(pool, func(i, j int) bool {
		if pool[i].score != pool[j].score {
			return pool[i].score > pool[j].score
		}
		if pool[i].v.Name != pool[j].v.Name {
			return pool[i].v.Name < pool[j].v.Name
		}
		return pool[i].v.Title < pool[j].v.Title
	})
	// Spread artists: never play the same artist twice in a row while another is waiting.
	out := []TrackView{}
	last := artist
	for len(pool) > 0 && len(out) < limit {
		pick := 0
		for i, c := range pool {
			if c.v.Artist != last {
				pick = i
				break
			}
		}
		out = append(out, pool[pick].v)
		last = pool[pick].v.Artist
		pool = append(pool[:pick], pool[pick+1:]...)
	}
	res := map[string]any{"seed": seed, "tracks": out, "catalogs": catalogs}
	if len(out) == 0 {
		res["note"] = "Not enough catalog metadata for a radio yet: follow or search for more artists first."
	}
	return res, nil
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	out := in[:0]
	for _, s := range in {
		if !seen[strings.ToLower(s)] {
			seen[strings.ToLower(s)] = true
			out = append(out, s)
		}
	}
	return out
}

// LyricLine is one timed line of synchronized lyrics. Words are there only when the source
// timed each word (enhanced LRC, from LRCLIB's word-synced entries); the app never makes them up.
type LyricLine struct {
	MS    int64       `json:"ms"`
	Text  string      `json:"text"`
	Words []LyricWord `json:"words,omitempty"`
	// EndMS is when the last word ends, when the source says (word-timed lines).
	EndMS int64 `json:"end_ms,omitempty"`
}

// LyricWord is one timed word of a line ("text" keeps its trailing space).
type LyricWord struct {
	MS   int64  `json:"ms"`
	Text string `json:"text"`
}

// Lyrics returns lyrics the artist supplied inside the track's own audio file (a FLAC LYRICS or
// UNSYNCEDLYRICS comment, plain or LRC-timed). Only bytes that match the signed media hash are
// read: my own source files and verified host copies. Ares v1 catalogs carry no lyrics field.
func (n *Node) Lyrics(ctx context.Context, artist, track, draft string) (map[string]any, error) {
	ref := QueueRef{Artist: artist, Track: track, Draft: draft}
	if !ref.valid() {
		return nil, sol.Errorf("bad_request", "invalid track reference")
	}
	tags, local, why := n.flacTagsReason(ctx, ref)
	out := map[string]any{"available": false}
	if tags.Lyrics == "" && artist == n.ArtistID() {
		// A saved song: lyrics kept beside it, fetched from YouTube Music if not yet.
		if lt := n.localByID(track); lt != nil {
			if text := n.fetchLyrics(ctx, *lt); text != "" {
				if tags.HasGain {
					out["gain_db"] = tags.TrackGainDB
				}
				out["available"], out["text"], out["source"] = true, text, n.lyricsSource(*lt, text)
				if lines := parseLRC(text); len(lines) > 0 {
					out["synced"], out["offset_ms"], out["offset_saved"] = lines, lrcOffset(text), true
				}
				return out, nil
			}
		}
	}
	if tags.HasGain {
		// ReplayGain from the same verified file, for volume leveling.
		out["gain_db"] = tags.TrackGainDB
	}
	if why != "" {
		out["reason"] = why
		return out, nil
	}
	if tags.Lyrics == "" {
		out["reason"] = "The artist did not embed lyrics in this track."
		return out, nil
	}
	out["available"] = true
	out["source"] = map[bool]string{true: "Embedded in the imported file (unverified)", false: "Embedded by the artist in the signed audio file"}[local]
	out["text"] = tags.Lyrics
	if lines := parseLRC(tags.Lyrics); len(lines) > 0 {
		out["synced"], out["offset_ms"] = lines, lrcOffset(tags.Lyrics)
	}
	return out, nil
}

// flacTagsFor reads the tags of a track's FLAC file when a verified copy (or an imported
// file) is on this host.
func (n *Node) flacTagsFor(ctx context.Context, ref QueueRef) (media.FLACTags, bool, bool) {
	tags, local, why := n.flacTagsReason(ctx, ref)
	return tags, local, why == ""
}

func (n *Node) flacTagsReason(ctx context.Context, ref QueueRef) (media.FLACTags, bool, string) {
	artist, track := ref.Artist, ref.Track
	n.mu.Lock()
	var m record.Media
	own := false
	if artist == n.key.ID() {
		if t, _ := n.findTrack(track); t != nil {
			m, own = t.Media, true
		}
	}
	if !own {
		if rec := n.knownLocked(artist); rec != nil && rec.Catalog != nil {
			for _, t := range rec.Catalog.Tracks {
				if t.ID == track {
					m = t.Media
				}
			}
		}
	}
	n.mu.Unlock()
	local := false
	if m.Hash == "" && artist == n.ArtistID() {
		if lt := n.localByID(track); lt != nil {
			m, local = record.Media{Hash: lt.Hash, Type: lt.Type, Size: lt.Size}, true
		}
	}
	if m.Hash == "" {
		return media.FLACTags{}, local, "This track is not in a catalog this host knows."
	}
	if m.Type != "audio/flac" && m.Type != "audio/ogg" && m.Type != "audio/mpeg" {
		return media.FLACTags{}, local, "No lyrics supplied. Ares catalogs have no lyrics field yet; Ares reads lyrics from FLAC, Ogg and MP3 tags only."
	}
	var (
		f   io.ReadCloser
		err error
	)
	if local {
		var lf *os.File
		lf, _, err = n.openLocal(m.Hash)
		if err == nil {
			f = lf
		}
	} else if own {
		f, _, err = n.blobs.Open(ctx, m.Hash)
	} else if kf, ok := n.openKept(m); ok {
		f = kf
	} else {
		if n.isBad(m.Hash) || !n.cacheHasMedia(m) {
			return media.FLACTags{}, local, "Download on host to read lyrics embedded in the artist's signed file."
		}
		f, _, err = n.cache.Open(ctx, m.Hash)
	}
	if err != nil {
		return media.FLACTags{}, local, "The audio file is not on this host."
	}
	defer f.Close()
	head, err := io.ReadAll(io.LimitReader(f, 256<<10))
	if err != nil {
		return media.FLACTags{}, local, "The audio file could not be read."
	}
	tags, err := media.ReadTags(m.Type, bytes.NewReader(head))
	if err != nil {
		return media.FLACTags{}, local, "The artist did not embed lyrics in this track."
	}
	return tags, local, ""
}

// parseLRC reads [mm:ss.xx] timed lines. It returns nil unless most lines are timed.
func parseLRC(s string) []LyricLine {
	var out []LyricLine
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	nonEmpty := 0
	for _, l := range lines {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		nonEmpty++
		var stamps []int64
		for strings.HasPrefix(l, "[") {
			end := strings.IndexByte(l, ']')
			if end < 0 {
				break
			}
			ms, ok := lrcStamp(l[1:end])
			if !ok {
				break
			}
			stamps = append(stamps, ms)
			l = strings.TrimSpace(l[end+1:])
		}
		text, words, end := lrcWords(l)
		for _, ms := range stamps {
			out = append(out, LyricLine{MS: ms, Text: text, Words: words, EndMS: end})
		}
	}
	if len(out) == 0 || len(out)*2 < nonEmpty {
		return nil
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].MS < out[j].MS })
	return out
}

// lrcWords reads enhanced LRC's word stamps in a line, "<00:12.00>Some <00:12.50>words <00:13.40>",
// where a stamp with nothing after it ends the last word. It returns the plain text, the words
// (nil when the line has no word stamps) and when the last word ends (0 when not given).
func lrcWords(l string) (string, []LyricWord, int64) {
	if !strings.Contains(l, "<") {
		return l, nil, 0
	}
	var words []LyricWord
	var plain strings.Builder
	var end int64
	rest := l
	for {
		i := strings.IndexByte(rest, '<')
		if i < 0 {
			break
		}
		j := strings.IndexByte(rest[i:], '>')
		if j < 0 {
			break
		}
		ms, ok := lrcStamp(rest[i+1 : i+j])
		if !ok {
			return l, nil, 0 // a "<" that isn't a stamp: plain text
		}
		if i > 0 {
			if len(words) == 0 {
				return l, nil, 0 // text before the first stamp: not enhanced LRC
			}
			words[len(words)-1].Text += rest[:i]
			plain.WriteString(rest[:i])
		}
		rest = rest[i+j+1:]
		next := strings.IndexByte(rest, '<')
		if next < 0 {
			next = len(rest)
		}
		if strings.TrimSpace(rest[:next]) == "" {
			end = ms // a closing stamp
			plain.WriteString(rest[:next])
			rest = rest[next:]
			continue
		}
		words = append(words, LyricWord{MS: ms, Text: rest[:next]})
		plain.WriteString(rest[:next])
		rest = rest[next:]
	}
	if len(words) == 0 {
		return l, nil, 0
	}
	if rest != "" {
		words[len(words)-1].Text += rest
		plain.WriteString(rest)
	}
	return strings.TrimSpace(plain.String()), words, end
}

func lrcStamp(s string) (int64, bool) {
	min, rest, ok := strings.Cut(s, ":")
	if !ok || len(min) == 0 || len(min) > 3 {
		return 0, false
	}
	sec, frac, _ := strings.Cut(rest, ".")
	if len(sec) != 2 || len(frac) > 3 {
		return 0, false
	}
	var m, sc, f int64
	for _, c := range min {
		if c < '0' || c > '9' {
			return 0, false
		}
		m = m*10 + int64(c-'0')
	}
	for _, c := range sec {
		if c < '0' || c > '9' {
			return 0, false
		}
		sc = sc*10 + int64(c-'0')
	}
	if sc >= 60 {
		return 0, false
	}
	scale := int64(100)
	for _, c := range frac {
		if c < '0' || c > '9' {
			return 0, false
		}
		f += int64(c-'0') * scale
		scale /= 10
	}
	return m*60000 + sc*1000 + f, true
}
