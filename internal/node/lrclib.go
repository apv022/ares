package node

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	ares "github.com/apv022/ares"
	"github.com/apv022/ares/internal/media"
	"github.com/apv022/ares/internal/netx"
	"github.com/apv022/ares/internal/store"
	"github.com/apv022/sol/sdk/go/sol"
	"gopkg.in/yaml.v3"
)

// Timed lyrics from LRCLIB (APV, Dec 25: synced lyrics like SimpMusic's, "as long as they
// don't use like a random API"). LRCLIB (lrclib.net) is a free, open database of timed lyrics
// (its server is MIT-licensed). Ares asks it for one song at a time, only for songs saved in
// the library, and keeps the answer beside the song as name.lrc, so lyrics work offline and
// are asked for once. Nothing is downloaded in bulk.
//
// What LRCLIB asks of clients (lrclib.net/docs, read Dec 25, 2026): name the client in the
// User-Agent (name, version, link); one request at a time with a short pause between (200 to
// 500 ms); about 90 requests a minute for a named client; honour Retry-After (a 503 means busy).
// Its /api/get matches a song by title, artist and length within 2 seconds.
//
// The match must be the same version (versions.go): a remaster, a re-recording or a live
// version never takes another version's timing, even when the lengths agree.

const (
	lrclibBase = "https://lrclib.net"
	lrclibGap  = 500 * time.Millisecond // between requests
	lrclibWait = 30 * 24 * time.Hour    // before asking again for a song LRCLIB didn't have
)

// lrclibRecord is one LRCLIB entry.
type lrclibRecord struct {
	ID           int64   `json:"id"`
	TrackName    string  `json:"trackName"`
	ArtistName   string  `json:"artistName"`
	AlbumName    string  `json:"albumName"`
	Duration     float64 `json:"duration"`
	Instrumental bool    `json:"instrumental"`
	PlainLyrics  string  `json:"plainLyrics"`
	SyncedLyrics string  `json:"syncedLyrics"`
	HasWordSync  bool    `json:"hasWordSync"`
	Lyricsfile   string  `json:"lyricsfile"`
}

// timed is the entry's lyrics as LRC: word-timed (enhanced LRC) when its Lyricsfile has word
// times, else its line-timed LRC.
func (r lrclibRecord) timed() string {
	if r.HasWordSync {
		if t := lyricsfileLRC(r.Lyricsfile); t != "" {
			return t
		}
	}
	return strings.TrimSpace(r.SyncedLyrics)
}

// lyricsfile is the part of LRCLIB's Lyricsfile format (YAML) that Ares reads: lines with their
// words, times in milliseconds (github.com/tranxuanthang/lrcget, LYRICSFILE_CONCEPT.md).
type lyricsfile struct {
	Metadata struct {
		OffsetMS int64 `yaml:"offset_ms"`
	} `yaml:"metadata"`
	Lines []struct {
		Text    string `yaml:"text"`
		StartMS int64  `yaml:"start_ms"`
		EndMS   int64  `yaml:"end_ms"`
		Words   []struct {
			Text    string `yaml:"text"`
			StartMS int64  `yaml:"start_ms"`
			EndMS   int64  `yaml:"end_ms"`
		} `yaml:"words"`
	} `yaml:"lines"`
}

func lrcTime(ms int64) string {
	ms = max(ms, 0)
	return fmt.Sprintf("%02d:%02d.%02d", ms/60000, ms/1000%60, ms%1000/10)
}

// lyricsfileLRC turns a Lyricsfile with word times into enhanced LRC, kept beside the song so
// other players read it too. "" when it has no word times or can't be read.
func lyricsfileLRC(doc string) string {
	if len(doc) == 0 || len(doc) > 1<<20 {
		return ""
	}
	var f lyricsfile
	if err := yaml.Unmarshal([]byte(doc), &f); err != nil {
		return ""
	}
	off := f.Metadata.OffsetMS
	var b strings.Builder
	words := 0
	for _, l := range f.Lines {
		fmt.Fprintf(&b, "[%s]", lrcTime(l.StartMS+off))
		if len(l.Words) == 0 {
			b.WriteString(strings.TrimSpace(strings.ReplaceAll(l.Text, "\n", " ")))
			b.WriteByte('\n')
			continue
		}
		var last int64
		for _, w := range l.Words {
			text := strings.ReplaceAll(w.Text, "<", "‹")
			fmt.Fprintf(&b, "<%s>%s", lrcTime(w.StartMS+off), strings.ReplaceAll(text, "\n", " "))
			last = max(w.EndMS, w.StartMS)
			words++
		}
		if end := max(last, l.EndMS); end > 0 {
			fmt.Fprintf(&b, "<%s>", lrcTime(end+off))
		}
		b.WriteByte('\n')
	}
	if words == 0 {
		return ""
	}
	return strings.TrimSpace(b.String())
}

// lrclibGate keeps LRCLIB requests one at a time, apart, and out of a Retry-After pause.
type lrclibGate struct {
	mu    sync.Mutex
	last  time.Time
	until time.Time // no requests before this (Retry-After)
}

var errLRCLIBBusy = fmt.Errorf("LRCLIB is busy; try again later")

func (n *Node) lrclibEndpoint() (string, netx.Policy, bool) {
	p := netx.Policy{AllowClearnet: true}
	if n.lrclibURL != "" {
		p.AllowLocal = true
		return strings.TrimSuffix(n.lrclibURL, "/"), p, true
	}
	if fixtureYTMURL != "" {
		return "", p, false // the Android test peer: no live services
	}
	return lrclibBase, p, true
}

// lrclibGet asks LRCLIB one thing. It returns the body and status; a 503 or 429 pauses every
// request for as long as Retry-After says (at least a second).
func (n *Node) lrclibGet(ctx context.Context, path string, q url.Values) ([]byte, int, error) {
	base, policy, ok := n.lrclibEndpoint()
	if !ok {
		return nil, 0, fmt.Errorf("LRCLIB is off in this build")
	}
	g := &n.lrclib
	g.mu.Lock()
	defer g.mu.Unlock()
	if wait := time.Until(g.until); wait > 0 {
		if wait > 10*time.Second {
			return nil, 0, errLRCLIBBusy
		}
		select {
		case <-ctx.Done():
			return nil, 0, ctx.Err()
		case <-time.After(wait):
		}
	}
	if wait := lrclibGap - time.Since(g.last); wait > 0 {
		select {
		case <-ctx.Done():
			return nil, 0, ctx.Err()
		case <-time.After(wait):
		}
	}
	defer func() { g.last = time.Now() }()
	u := base + path + "?" + q.Encode()
	if err := policy.Check(u); err != nil {
		return nil, 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("User-Agent", "Ares/"+ares.Version+" (https://github.com/apv022/ares)")
	req.Header.Set("Accept", "application/json")
	res, err := policy.Client(12 * time.Second).Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusServiceUnavailable || res.StatusCode == http.StatusTooManyRequests {
		secs, _ := strconv.Atoi(strings.TrimSpace(res.Header.Get("Retry-After")))
		g.until = time.Now().Add(time.Duration(max(secs, 1)) * time.Second)
		return nil, res.StatusCode, errLRCLIBBusy
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, 2<<20))
	return b, res.StatusCode, err
}

// lrclibTitle is the title to ask LRCLIB for: the song's name and version, without notes
// about the upload ("Official Video", "feat. Someone") or a leading "Artist - ".
func lrclibTitle(title, artist string) string {
	t := cleanVideoTitle(title, artist)
	t = versionNote.ReplaceAllStringFunc(t, func(m string) string {
		if versionWordsOf(m[1:len(m)-1]) != nil {
			return m
		}
		return " "
	})
	if s := featuring.ReplaceAllString(t, ""); strings.TrimSpace(s) != "" {
		t = s
	}
	return strings.Join(strings.Fields(t), " ")
}

func lrclibArtist(artist string) string {
	a := strings.TrimSuffix(strings.TrimSpace(artist), " - Topic")
	if s := featuring.ReplaceAllString(a, ""); strings.TrimSpace(s) != "" {
		a = s
	}
	return strings.TrimSpace(a)
}

// lrclibFits says an LRCLIB entry is this song: timed, the same version, the same artist and
// within 2 seconds of its length.
func lrclibFits(r lrclibRecord, title, artist, album string, durationMS int64) bool {
	return len(parseLRC(r.timed())) > 0 && lrclibRecording(r, title, artist, album, durationMS)
}

func lrclibRecording(r lrclibRecord, title, artist, album string, durationMS int64) bool {
	if r.Instrumental {
		return false
	}
	if math.Abs(r.Duration-float64(durationMS)/1000) > 2 {
		return false
	}
	if songVersion(r.TrackName) != songVersion(cleanVideoTitle(title, artist)) {
		return false // another version: never its timing
	}
	if fuzzyContains(searchKey(r.TrackName), searchKey(lrclibTitle(title, artist))) == 0 && fuzzyContains(searchKey(lrclibTitle(title, artist)), searchKey(r.TrackName)) == 0 {
		return false
	}
	if album != "" && r.AlbumName != "" && songVersion(album) != songVersion(r.AlbumName) {
		return false
	}
	lead := leadArtistKey(artist)
	return lead != "" && (fuzzyContains(lead, r.ArtistName) > 0 || fuzzyContains(searchKey(r.ArtistName), lead) > 0)
}

// LRCLIBTimed finds a song's timed lyrics on LRCLIB. It returns the LRC text, "" when LRCLIB
// has none for this version, and an error when LRCLIB couldn't be asked.
func (n *Node) LRCLIBTimed(ctx context.Context, title, artist, album string, durationMS int64) (string, error) {
	return n.lookupLyrics(ctx, title, artist, album, durationMS, nil)
}

// Keep a matching plain response as a last resort while still searching
// for a timed edition. Plain text must never count as a timed hit.
func (n *Node) lookupLyrics(ctx context.Context, title, artist, album string, durationMS int64, plain *string) (string, error) {
	matches := func(r lrclibRecord) bool {
		if lrclibFits(r, title, artist, album, durationMS) {
			return true
		}
		if plain != nil && *plain == "" && len(r.PlainLyrics) <= 256<<10 && lrclibRecording(r, title, artist, album, durationMS) && strings.EqualFold(r.TrackName, lrclibTitle(title, artist)) {
			*plain = strings.TrimSpace(r.PlainLyrics)
		}
		return false
	}
	if durationMS <= 0 {
		return "", nil // without a length a version can't be told apart
	}
	t, a := lrclibTitle(title, artist), lrclibArtist(artist)
	if t == "" || a == "" {
		return "", nil
	}
	secs := strconv.Itoa(int(math.Round(float64(durationMS) / 1000)))
	b, status, err := n.lrclibGet(ctx, "/api/get", url.Values{"track_name": {t}, "artist_name": {a}, "duration": {secs}})
	if err != nil {
		return "", err
	}
	if status == http.StatusOK {
		var r lrclibRecord
		if json.Unmarshal(b, &r) == nil && matches(r) {
			return r.timed(), nil
		}
	} else if status != http.StatusNotFound {
		return "", fmt.Errorf("LRCLIB answered HTTP %d", status)
	}
	// Not found by name and length: search, and take the first entry that fits.
	b, status, err = n.lrclibGet(ctx, "/api/search", url.Values{"track_name": {t}, "artist_name": {a}})
	if err != nil {
		return "", err
	}
	if status != http.StatusOK {
		return "", fmt.Errorf("LRCLIB answered HTTP %d", status)
	}
	var list []lrclibRecord
	if err := json.Unmarshal(b, &list); err != nil {
		return "", err
	}
	for i, r := range list {
		if i >= 20 {
			break
		}
		if matches(r) {
			return r.timed(), nil
		}
	}
	return "", nil
}

func (n *Node) lrclibMark(id, kind string) string {
	return n.path(filepath.Join("lyrics-lrclib", id+"."+kind))
}

// Provider fallbacks belong to one recording and lookup. A replacement
// file or a corrected label must not inherit another version's timing.
func (n *Node) providerCopy(lt LocalTrack, kind string) string {
	key := sha256.Sum256([]byte(lt.Hash + "\x00" + lyricQuery(lt)))
	return n.lrclibMark(lt.ID, fmt.Sprintf("%x.%s", key[:16], kind))
}

// A miss only applies to the metadata used for that lookup. Keep old
// empty markers for untouched tracks to avoid a library-wide retry.
func lyricQuery(lt LocalTrack) string {
	key := []any{lt.Title, lt.Artist, lt.Album, lt.DurationMS}
	if lt.Subtitle != "" {
		key = append(key, lt.Subtitle)
	}
	b, _ := json.Marshal(key)
	return string(b)
}

func (n *Node) recentLyricMiss(lt LocalTrack) bool {
	p := n.lrclibMark(lt.ID, "none")
	info, err := os.Stat(p)
	if err != nil || time.Since(info.ModTime()) >= lrclibWait {
		return false
	}
	if info.Size() == 0 {
		return lt.Subtitle == "" && !lt.LabelsEdited
	}
	b, err := os.ReadFile(p)
	return err == nil && string(b) == lyricQuery(lt)
}

// lrclibFor gets a saved song's timed lyrics from LRCLIB and keeps them beside it, unless it
// was asked recently. It returns the LRC text or "".
func (n *Node) lrclibFor(ctx context.Context, lt LocalTrack) string {
	if lt.Upload || lt.DurationMS <= 0 || !n.lyricsFromLRCLIB() {
		return ""
	}
	if n.recentLyricMiss(lt) {
		return ""
	}
	if _, err := os.Stat(filepath.Join(n.LibraryDir(), lt.Path)); err != nil {
		return "" // the audio isn't on this device (offloaded): its lyrics come with it
	}
	var plain string
	text, err := n.lookupLyrics(ctx, lt.Title, lt.Artist, lt.Album, lt.DurationMS, &plain)
	if text == "" && plain != "" && lt.Subtitle != "" {
		_ = store.WriteFileAtomic(n.providerCopy(lt, "untimed"), []byte(plain), 0600)
	}
	if err != nil {
		n.logf("ares: lyrics for %q not looked up: %v", lt.Title, err)
		return ""
	}
	_ = os.MkdirAll(filepath.Dir(n.lrclibMark(lt.ID, "none")), 0o700)
	if text == "" {
		_ = store.WriteFileAtomic(n.lrclibMark(lt.ID, "none"), []byte(lyricQuery(lt)), 0o600)
		return ""
	}
	// A manual timing edit or a newer lookup may have finished in flight.
	if saved := n.savedLyrics(lt); len(parseLRC(saved)) > 0 {
		return saved
	} else if saved != "" && lt.Subtitle != "" && lt.Source == "Sol Drive" {
		// The plain sidecar may belong to the listener. Keep timing private.
		if prior := n.privateTiming(lt, saved); prior != "" {
			return prior
		}
		if err := store.WriteFileAtomic(n.providerCopy(lt, "timed"), []byte(text), 0600); err != nil {
			return saved
		}
		return text
	} else if saved != "" && lt.Subtitle != "" {
		// Old YouTube sidecars carry no ownership flag. Retain the
		// original plain text privately when upgrading a repaired track.
		if err := store.WriteFileAtomic(n.lrclibMark(lt.ID, "plain"), []byte(saved), 0600); err != nil {
			return saved
		}
	}
	n.keepLyrics(lt, text)
	_ = os.WriteFile(n.lrclibMark(lt.ID, "got"), nil, 0o600)
	_ = os.Remove(n.lrclibMark(lt.ID, "none"))
	return text
}

// lyricsFromLRCLIB says whether this person lets Ares look lyrics up on LRCLIB (on unless
// turned off in Settings).
func (n *Node) lyricsFromLRCLIB() bool {
	_, err := os.Stat(n.path("lyrics-lrclib-off"))
	return err != nil
}

// SetLyricsFromLRCLIB turns LRCLIB lookups on or off.
func (n *Node) SetLyricsFromLRCLIB(on bool) error {
	if on {
		if err := os.Remove(n.path("lyrics-lrclib-off")); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	return os.WriteFile(n.path("lyrics-lrclib-off"), nil, 0o600)
}

// FillTimedLyrics looks up timed lyrics for saved songs that have none, a song at a time with a
// pause between, and stops when LRCLIB is busy. It runs at start and daily: songs LRCLIB
// didn't have are asked again after a month, and songs it couldn't be asked about (offline,
// busy) at the next run.
func (n *Node) FillTimedLyrics(ctx context.Context) int {
	if !n.lyricsFromLRCLIB() {
		return 0
	}
	if _, _, ok := n.lrclibEndpoint(); !ok {
		return 0
	}
	got := 0
	for _, lt := range n.Locals() {
		if lt.Upload || lt.DurationMS <= 0 || len(parseLRC(n.savedLyrics(lt))) > 0 || !n.mayReplaceLyrics(lt) {
			continue
		}
		if n.recentLyricMiss(lt) {
			continue
		}
		if _, err := os.Stat(filepath.Join(n.LibraryDir(), lt.Path)); err != nil {
			continue
		}
		if n.embeddedLyrics(lt) {
			continue // lyrics inside the file come first and stay
		}
		select {
		case <-ctx.Done():
			return got
		case <-time.After(n.timedLyricsGap()):
		}
		c, cancel := context.WithTimeout(ctx, 30*time.Second)
		if n.lrclibFor(c, lt) != "" {
			got++
		}
		cancel()
		n.lrclib.mu.Lock()
		busy := time.Until(n.lrclib.until) > 10*time.Second
		n.lrclib.mu.Unlock()
		if busy {
			return got
		}
	}
	return got
}

// timedLyricsGap spaces the background pass: well under LRCLIB's 90 a minute.
func (n *Node) timedLyricsGap() time.Duration {
	if n.lyricsGap < 2*time.Second {
		return n.lyricsGap
	}
	return 2 * time.Second
}

// mayReplaceLyrics says untimed lyrics kept beside a song are Ares's own copy of YouTube
// Music's text, which timed lyrics may replace; any other song's .lrc is the person's and
// stays as it is.
func (n *Node) mayReplaceLyrics(lt LocalTrack) bool {
	if n.savedLyrics(lt) == "" {
		return true
	}
	return strings.HasPrefix(lt.Source, "youtube:")
}

// embeddedLyrics says the saved file carries lyrics of its own (a FLAC, Ogg or MP3 tag), which
// come first and are never replaced.
func (n *Node) embeddedLyrics(lt LocalTrack) bool {
	f, err := os.Open(filepath.Join(n.LibraryDir(), lt.Path))
	if err != nil {
		return false
	}
	defer f.Close()
	tags, err := media.ReadTags(lt.Type, io.LimitReader(f, 256<<10))
	return err == nil && strings.TrimSpace(tags.Lyrics) != ""
}

// timedLyricsLoop gives saved songs timed lyrics now and then daily (FillTimedLyrics).
func (n *Node) timedLyricsLoop(ctx context.Context) {
	for {
		n.FillTimedLyrics(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(24 * time.Hour):
		}
	}
}

// lyricsSource says where a saved song's lyrics came from, for the lyrics view.
func (n *Node) lyricsSource(lt LocalTrack, text string) string {
	lines := parseLRC(text)
	if _, err := os.Stat(n.lrclibMark(lt.ID, "got")); err == nil && len(lines) > 0 {
		for _, l := range lines {
			if len(l.Words) > 0 {
				return "Timed word by word, from LRCLIB"
			}
		}
		return "Timed line by line, from LRCLIB"
	}
	if len(lines) > 0 {
		return "Timed lyrics kept with the song"
	}
	if lt.Subtitle != "" {
		if b, err := os.ReadFile(n.providerCopy(lt, "untimed")); err == nil && string(b) == text {
			return "From LRCLIB, not timed"
		}
	}
	if strings.HasPrefix(lt.Source, "youtube:") {
		return "From YouTube Music, not timed"
	}
	return "Kept with the song, not timed"
}

// lrcOffsetTag is LRC's timing tag, "[offset:+300]": positive shows the lyrics that many
// milliseconds earlier. Ares keeps a person's timing fix for a song in the song's own .lrc
// (APV, Dec 25: "move the lyrics up 0.3 seconds, back 0.3 seconds... from then on, it will sync
// that way"), so it travels with the song to their other devices and works offline.
var lrcOffsetTag = regexp.MustCompile(`(?mi)^\[offset:\s*([+-]?\d{1,6})\s*\]\s*$`)

// lrcOffset reads an LRC text's timing tag, 0 when it has none.
func lrcOffset(text string) int64 {
	m := lrcOffsetTag.FindStringSubmatch(text)
	if m == nil {
		return 0
	}
	v, _ := strconv.ParseInt(m[1], 10, 64)
	return max(-maxLyricsOffset, min(maxLyricsOffset, v))
}

const maxLyricsOffset = 10000

// withOffset sets an LRC text's timing tag (none for 0), keeping everything else as it is.
func withOffset(text string, ms int64) string {
	text = strings.TrimSpace(lrcOffsetTag.ReplaceAllString(text, ""))
	if ms == 0 {
		return text
	}
	return fmt.Sprintf("[offset:%+d]\n%s", ms, text)
}

// SetLyricsOffset saves a person's timing fix for a saved song's timed lyrics.
func (n *Node) SetLyricsOffset(track string, ms int64) (int64, error) {
	lt := n.localByID(track)
	if lt == nil {
		return 0, sol.Errorf("not_found", "This song isn't saved here.")
	}
	text := n.savedLyrics(*lt)
	p := n.lyricsPath(*lt)
	mode := os.FileMode(0644)
	if private := n.privateTiming(*lt, text); private != "" {
		text = private
		p = n.providerCopy(*lt, "timed")
		mode = 0600
	}
	if len(parseLRC(text)) == 0 {
		return 0, sol.Errorf("bad_request", "This song has no timed lyrics to move.")
	}
	ms = max(-maxLyricsOffset, min(maxLyricsOffset, ms/10*10))
	if err := store.WriteFileAtomic(p, []byte(withOffset(text, ms)+"\n"), mode); err != nil {
		return 0, err
	}
	return ms, nil
}
