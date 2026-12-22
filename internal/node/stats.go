package node

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/apv022/ares/internal/record"
	"github.com/apv022/ares/internal/store"
	"github.com/apv022/sol/sdk/go/sol"
)

// The play log is private to this host, like history: how long each track played and when.
// It feeds listening stats (top tracks and artists, the listening clock, a fingerprint) and
// the playlists an agent or the listener can make from them. It is erased with history, is
// not written during a private session, and is never published or sent anywhere.

const (
	maxPlayEvents   = 20000
	playEventMaxAge = 400 * 24 * time.Hour
	// A listen counts as a play after 30 seconds or half the track, whichever comes first.
	playThresholdS = 30
	privateHours   = 6
)

// PlayEvent is one listen: when it ended and how many seconds actually played.
type PlayEvent struct {
	Artist string `json:"a"`
	Track  string `json:"t"`
	Draft  string `json:"d,omitempty"`
	At     int64  `json:"at"`
	Secs   int    `json:"s"`
	Play   bool   `json:"p,omitempty"`
}

// trackTotal is the all-time total for one track, kept when old events are trimmed.
type trackTotal struct {
	Artist string `json:"a"`
	Track  string `json:"t"`
	Draft  string `json:"d,omitempty"`
	Plays  int    `json:"p"`
	Secs   int64  `json:"s"`
	First  int64  `json:"f"`
	Last   int64  `json:"l"`
}

type playLog struct {
	Events       []PlayEvent            `json:"events"`
	Totals       map[string]*trackTotal `json:"totals"`
	PrivateUntil time.Time              `json:"private_until,omitempty"`
	PrivateSet   time.Time              `json:"private_set,omitzero"` // when a private session last started or ended
}

func refKey(artist, track, draft string) string { return artist + "/" + track + "/" + draft }

func (n *Node) loadPlays() playLog {
	var l playLog
	_ = store.LoadJSON(n.path("plays.json"), &l)
	if l.Totals == nil {
		l.Totals = map[string]*trackTotal{}
	}
	return l
}

// privateLocked reports an active private session.
func (n *Node) privateUntil() time.Time {
	l := n.loadPlays()
	if l.PrivateUntil.After(n.now()) {
		return l.PrivateUntil
	}
	return time.Time{}
}

// SetPrivate starts a private session (nothing is recorded for six hours) or ends it.
func (n *Node) SetPrivate(on bool, dry bool) (map[string]any, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	l := n.loadPlays()
	l.PrivateSet = n.now().UTC()
	if on {
		l.PrivateUntil = l.PrivateSet.Add(privateHours * time.Hour)
	} else {
		l.PrivateUntil = time.Time{}
	}
	if !dry {
		if err := store.SaveJSON(n.path("plays.json"), l); err != nil {
			return nil, err
		}
		n.sharePrivate(l.PrivateUntil, l.PrivateSet)
	}
	out := map[string]any{"private": on}
	if on {
		out["until"] = l.PrivateUntil
	}
	return out, nil
}

// LogPlay records how long a track played. It does nothing while history is off or a private
// session is on.
func (n *Node) LogPlay(ref QueueRef, secs int, dry bool) (map[string]any, error) {
	if !ref.valid() {
		return nil, sol.Errorf("bad_request", "invalid track reference")
	}
	if secs <= 0 || secs > 6*3600 {
		return nil, sol.Errorf("bad_request", "seconds played must be between 1 and 21600")
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.loadHistory().Off {
		return map[string]any{"recorded": false, "reason": "listening history is off"}, nil
	}
	l := n.loadPlays()
	now := n.now()
	if l.PrivateUntil.After(now) {
		return map[string]any{"recorded": false, "reason": "private session"}, nil
	}
	v := n.resolveLocked(ref.Artist, ref.Track, ref.Draft)
	if v.DurationMS > 0 && int64(secs) > v.DurationMS/1000+5 && secs > 60 {
		secs = int(v.DurationMS/1000) + 5 // a looped or stalled player can't add more than a listen
	}
	play := secs >= playThresholdS || (v.DurationMS > 0 && int64(secs)*2000 >= v.DurationMS)
	e := PlayEvent{Artist: ref.Artist, Track: ref.Track, Draft: ref.Draft, At: now.Unix(), Secs: secs, Play: play}
	addPlay(&l, e, now)
	if dry {
		return map[string]any{"recorded": false, "dry_run": true, "play": play}, nil
	}
	if err := store.SaveJSON(n.path("plays.json"), l); err != nil {
		return nil, err
	}
	n.shareListen(ref, now, secs, play)
	return map[string]any{"recorded": true, "play": play}, nil
}

// addPlay adds one listen to the log and its track's totals, keeping events in time order.
func addPlay(l *playLog, e PlayEvent, now time.Time) {
	i := len(l.Events)
	for i > 0 && l.Events[i-1].At > e.At {
		i--
	}
	l.Events = append(l.Events, PlayEvent{})
	copy(l.Events[i+1:], l.Events[i:])
	l.Events[i] = e
	cut := 0
	for cut < len(l.Events) && (len(l.Events)-cut > maxPlayEvents || now.Sub(time.Unix(l.Events[cut].At, 0)) > playEventMaxAge) {
		cut++
	}
	l.Events = l.Events[cut:]
	if l.Totals == nil {
		l.Totals = map[string]*trackTotal{}
	}
	k := refKey(e.Artist, e.Track, e.Draft)
	t := l.Totals[k]
	if t == nil {
		t = &trackTotal{Artist: e.Artist, Track: e.Track, Draft: e.Draft, First: e.At}
		l.Totals[k] = t
	}
	t.Secs += int64(e.Secs)
	if e.At > t.Last {
		t.Last = e.At
	}
	if e.At < t.First {
		t.First = e.At
	}
	if e.Play {
		t.Plays++
	}
}

// erasePlaysBeforeLocked drops listens from before t (history erased on another device).
func (n *Node) erasePlaysBeforeLocked(t time.Time) {
	l := n.loadPlays()
	kept := playLog{Totals: map[string]*trackTotal{}, PrivateUntil: l.PrivateUntil, PrivateSet: l.PrivateSet}
	for _, e := range l.Events {
		if e.At > t.Unix() {
			addPlay(&kept, e, n.now())
		}
	}
	_ = store.SaveJSON(n.path("plays.json"), kept)
}

// clearPlaysLocked erases the play log (history turned off or cleared).
func (n *Node) clearPlaysLocked() error {
	l := n.loadPlays()
	return store.SaveJSON(n.path("plays.json"), playLog{Totals: map[string]*trackTotal{}, PrivateUntil: l.PrivateUntil, PrivateSet: l.PrivateSet})
}

// StatTrack is one entry of a top-tracks list.
type StatTrack struct {
	TrackView
	Plays   int     `json:"plays"`
	Minutes float64 `json:"minutes"`
}

// StatArtist is one entry of a top-artists list. Local is an imported file's tag artist.
type StatArtist struct {
	Artist  string        `json:"artist"`
	Name    string        `json:"name"`
	Local   bool          `json:"local,omitempty"`
	Plays   int           `json:"plays"`
	Minutes float64       `json:"minutes"`
	Artwork *record.Media `json:"artwork,omitempty"`
}

// Trait is one dimension of the listening fingerprint, 0 to 1, with a plain sentence.
type Trait struct {
	Key   string  `json:"key"`
	Label string  `json:"label"`
	Value float64 `json:"value"`
	Note  string  `json:"note"`
}

type nameShare struct {
	Name  string  `json:"name"`
	Role  string  `json:"role,omitempty"`
	Plays int     `json:"plays"`
	Share float64 `json:"share"`
}

var periods = map[string]time.Duration{"week": 7 * 24 * time.Hour, "month": 30 * 24 * time.Hour, "year": 365 * 24 * time.Hour, "all": 0}

// Stats summarises listening for a period (week, month, year or all). tzOffsetMin is the
// listener's offset from UTC in minutes (east positive), for the clock and weekdays.
func (n *Node) Stats(ctx context.Context, period string, tzOffsetMin int) (map[string]any, error) {
	if period == "" {
		period = "month"
	}
	span, ok := periods[period]
	if !ok {
		return nil, sol.Errorf("bad_request", "period is week, month, year or all")
	}
	if tzOffsetMin < -14*60 || tzOffsetMin > 14*60 {
		return nil, sol.Errorf("bad_request", "tz_offset_min is minutes east of UTC, between -840 and 840")
	}
	hist := n.loadHistory()
	l := n.loadPlays()
	now := n.now()
	from := int64(0)
	if span > 0 {
		from = now.Add(-span).Unix()
	}
	zone := time.FixedZone("listener", tzOffsetMin*60)

	type agg struct {
		plays int
		secs  int64
		ref   QueueRef
	}
	tracks := map[string]*agg{}
	var events []PlayEvent
	for _, e := range l.Events {
		if e.At >= from {
			events = append(events, e)
		}
	}
	if span == 0 {
		for k, t := range l.Totals {
			tracks[k] = &agg{t.Plays, t.Secs, QueueRef{t.Artist, t.Track, t.Draft}}
		}
	} else {
		for _, e := range events {
			k := refKey(e.Artist, e.Track, e.Draft)
			a := tracks[k]
			if a == nil {
				a = &agg{ref: QueueRef{e.Artist, e.Track, e.Draft}}
				tracks[k] = a
			}
			a.secs += int64(e.Secs)
			if e.Play {
				a.plays++
			}
		}
	}
	var clock [24]float64
	var week [7]float64
	days := map[string]bool{}
	for _, e := range events {
		start := time.Unix(e.At-int64(e.Secs), 0).In(zone)
		clock[start.Hour()] += float64(e.Secs) / 60
		week[int(start.Weekday())] += float64(e.Secs) / 60
		days[start.Format("2006-01-02")] = true
	}
	streak := 0
	for d := now.In(zone); ; d = d.AddDate(0, 0, -1) {
		if days[d.Format("2006-01-02")] {
			streak++
		} else if streak > 0 || d.Format("2006-01-02") != now.In(zone).Format("2006-01-02") {
			break
		}
	}

	n.mu.Lock()
	following := map[string]bool{}
	for a := range n.follows {
		following[a] = true
	}
	counts := map[string]int{"followed": len(n.follows), "saved": len(n.library), "playlists": len(n.playlists)}
	liked := 0
	for _, it := range n.library {
		if it.Liked {
			liked++
		}
	}
	counts["liked"] = liked
	var top []StatTrack
	artists := map[string]*StatArtist{}
	people := map[[2]string]int{}
	var totalSecs int64
	totalPlays, losslessSecs, followedPlays, newArtistPlays := 0, int64(0), 0, 0
	firstHeard := map[string]int64{}
	for _, t := range l.Totals {
		ak := t.Artist
		if t.Draft != "" {
			ak = "local:" + t.Track
		}
		if f, ok := firstHeard[ak]; !ok || t.First < f {
			firstHeard[ak] = t.First
		}
	}
	for _, a := range tracks {
		if a.secs == 0 && a.plays == 0 {
			continue
		}
		v := n.resolveLocked(a.ref.Artist, a.ref.Track, a.ref.Draft)
		if v.Title == "" {
			v.Title = "Unknown track"
		}
		totalSecs += a.secs
		totalPlays += a.plays
		top = append(top, StatTrack{TrackView: v, Plays: a.plays, Minutes: math.Round(float64(a.secs)/6) / 10})
		local := a.ref.Draft != "" && a.ref.Artist == n.key.ID() && v.Name != n.creator.Name
		ak := a.ref.Artist
		if local {
			ak = "local:" + strings.ToLower(v.Name)
		}
		sa := artists[ak]
		if sa == nil {
			sa = &StatArtist{Artist: a.ref.Artist, Name: v.Name, Local: local, Artwork: v.Artwork}
			artists[ak] = sa
		}
		sa.Plays += a.plays
		sa.Minutes += float64(a.secs) / 60
		if m := n.mediaLocked(a.ref); m.Type == "audio/flac" || m.Type == "audio/wav" {
			losslessSecs += a.secs
		}
		if following[a.ref.Artist] {
			followedPlays += a.plays
		}
		fk := a.ref.Artist
		if a.ref.Draft != "" {
			fk = "local:" + a.ref.Track
		}
		if span > 0 && firstHeard[fk] >= from {
			newArtistPlays += a.plays
		}
		for _, c := range v.Credits {
			people[[2]string{c.Name, c.Role}] += max(a.plays, 1)
		}
	}
	n.mu.Unlock()

	sort.Slice(top, func(i, j int) bool {
		if top[i].Plays != top[j].Plays {
			return top[i].Plays > top[j].Plays
		}
		return top[i].Minutes > top[j].Minutes
	})
	var topArtists []StatArtist
	for _, a := range artists {
		a.Minutes = math.Round(a.Minutes*10) / 10
		topArtists = append(topArtists, *a)
	}
	sort.Slice(topArtists, func(i, j int) bool {
		if topArtists[i].Plays != topArtists[j].Plays {
			return topArtists[i].Plays > topArtists[j].Plays
		}
		return topArtists[i].Minutes > topArtists[j].Minutes
	})
	genres := n.genreShares(ctx, top)
	if len(top) > 10 {
		top = top[:10]
	}
	if len(topArtists) > 10 {
		topArtists = topArtists[:10]
	}
	var credits []nameShare
	for k, p := range people {
		credits = append(credits, nameShare{Name: k[0], Role: k[1], Plays: p})
	}
	sort.Slice(credits, func(i, j int) bool {
		if credits[i].Plays != credits[j].Plays {
			return credits[i].Plays > credits[j].Plays
		}
		return credits[i].Name < credits[j].Name
	})
	if len(credits) > 5 {
		credits = credits[:5]
	}
	for i := range credits {
		if totalPlays > 0 {
			credits[i].Share = math.Min(1, float64(credits[i].Plays)/float64(totalPlays))
		}
	}

	minutes := math.Round(float64(totalSecs)/6) / 10
	peak := -1
	for h, m := range clock {
		if m > 0 && (peak < 0 || m > clock[peak]) {
			peak = h
		}
	}
	for i := range clock {
		clock[i] = math.Round(clock[i]*10) / 10
	}
	for i := range week {
		week[i] = math.Round(week[i]*10) / 10
	}
	kept, imported := 0, 0
	lf := n.folder()
	lf.mu.Lock()
	kept, imported = len(lf.kept), len(lf.local)
	lf.mu.Unlock()
	counts["kept"], counts["imported"] = kept, imported
	allPlays := 0
	for _, t := range l.Totals {
		allPlays += t.Plays
	}
	counts["plays_all_time"] = allPlays

	traits := fingerprint(totalPlays, totalSecs, len(artists), top, clock, losslessSecs, followedPlays, newArtistPlays, span > 0)
	out := map[string]any{
		"period": period, "history_enabled": !hist.Off, "minutes": minutes, "plays": totalPlays,
		"tracks_played": len(tracks), "artists_played": len(artists), "days_listened": len(days), "streak_days": streak,
		"top_tracks": nonNil(top), "top_artists": nonNilA(topArtists), "clock": clock, "weekdays": week,
		"traits": traits, "genres": genres, "credits": credits, "counts": counts,
	}
	if peak >= 0 {
		out["peak_hour"] = peak
		out["listening_oclock"] = clockLabel(peak)
	}
	if u := l.PrivateUntil; u.After(now) {
		out["private_until"] = u
	}
	if span == 0 && len(l.Events) > 0 {
		out["clock_since"] = time.Unix(l.Events[0].At, 0).UTC()
	}
	out["headline"] = headline(traits, minutes)
	if hist.Off {
		out["note"] = "Listening history is off, so nothing is recorded for stats."
	} else if totalPlays == 0 && totalSecs == 0 {
		out["note"] = "Nothing played in this period yet."
	}
	return out, nil
}

func nonNil(s []StatTrack) []StatTrack {
	if s == nil {
		return []StatTrack{}
	}
	return s
}

func nonNilA(s []StatArtist) []StatArtist {
	if s == nil {
		return []StatArtist{}
	}
	return s
}

// mediaLocked returns the media a reference plays, when known.
func (n *Node) mediaLocked(ref QueueRef) record.Media {
	if ref.Artist == n.key.ID() {
		if t, _ := n.findTrack(ref.Track); t != nil {
			return t.Media
		}
	}
	if ref.Draft != "" {
		if lt := n.localByHash(ref.Draft); lt != nil {
			return record.Media{Hash: lt.Hash, Type: lt.Type, Size: lt.Size}
		}
		return record.Media{}
	}
	if rec := n.knownLocked(ref.Artist); rec != nil && rec.Catalog != nil {
		for _, t := range rec.Catalog.Tracks {
			if t.ID == ref.Track {
				return t.Media
			}
		}
	}
	return record.Media{}
}

// genreShares reads GENRE tags from the FLAC files of the most played tracks that are on this
// host. Ares catalogs carry no genre, so this only knows what the files say.
func (n *Node) genreShares(ctx context.Context, top []StatTrack) []nameShare {
	byGenre := map[string]int{}
	total := 0
	for i, t := range top {
		if i >= 50 {
			break
		}
		tags, _, ok := n.flacTagsFor(ctx, QueueRef{t.Artist, t.Track, t.Draft})
		if !ok || tags.Genre == "" {
			continue
		}
		w := max(t.Plays, 1)
		for _, g := range strings.FieldsFunc(tags.Genre, func(r rune) bool { return r == ';' || r == '/' || r == ',' }) {
			if g = strings.TrimSpace(g); g != "" {
				byGenre[strings.Title(strings.ToLower(g))] += w
			}
		}
		total += w
	}
	out := []nameShare{}
	for g, c := range byGenre {
		out = append(out, nameShare{Name: g, Plays: c, Share: math.Round(float64(c)/float64(total)*100) / 100})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Plays != out[j].Plays {
			return out[i].Plays > out[j].Plays
		}
		return out[i].Name < out[j].Name
	})
	if len(out) > 6 {
		out = out[:6]
	}
	return out
}

func fingerprint(plays int, secs int64, artists int, top []StatTrack, clock [24]float64, losslessSecs int64, followedPlays, newPlays int, period bool) []Trait {
	if plays == 0 && secs == 0 {
		return []Trait{}
	}
	ratio := func(a, b float64) float64 {
		if b <= 0 {
			return 0
		}
		return math.Round(math.Min(1, a/b)*100) / 100
	}
	var night, morning, total float64
	for h, m := range clock {
		total += m
		if h >= 22 || h < 5 {
			night += m
		}
		if h >= 5 && h < 10 {
			morning += m
		}
	}
	topPlays := 0
	topTitle := ""
	if len(top) > 0 {
		topPlays, topTitle = top[0].Plays, top[0].Title
	}
	pl := float64(max(plays, 1))
	ts := []Trait{
		{Key: "variety", Label: "Variety", Value: ratio(float64(artists)*3, pl), Note: fmt.Sprintf("%d artists across %d plays.", artists, plays)},
		{Key: "repeat", Label: "On repeat", Value: ratio(float64(topPlays), pl), Note: fmt.Sprintf("Your top track, %s, is %d of your plays.", topTitle, topPlays)},
		{Key: "night", Label: "Night owl", Value: ratio(night, total), Note: "Share of your listening between 10 PM and 5 AM."},
		{Key: "morning", Label: "Early riser", Value: ratio(morning, total), Note: "Share of your listening between 5 and 10 AM."},
		{Key: "lossless", Label: "Lossless", Value: ratio(float64(losslessSecs), float64(secs)), Note: "Share of your listening in FLAC or WAV."},
		{Key: "loyal", Label: "Loyal", Value: ratio(float64(followedPlays), pl), Note: "Share of your plays from artists you follow."},
	}
	if period {
		ts = append(ts, Trait{Key: "explorer", Label: "Explorer", Value: ratio(float64(newPlays), pl), Note: "Share of your plays from artists you first heard in this period."})
	}
	if total == 0 {
		ts = append(ts[:2], ts[4:]...)
	}
	return ts
}

func headline(ts []Trait, minutes float64) string {
	if len(ts) == 0 {
		return ""
	}
	best := Trait{}
	for _, t := range ts {
		if t.Value > best.Value {
			best = t
		}
	}
	if best.Value < 0.4 {
		return fmt.Sprintf("%s minutes, and a bit of everything.", trimFloat(minutes))
	}
	return fmt.Sprintf("%s minutes. Your strongest trait: %s.", trimFloat(minutes), strings.ToLower(best.Label))
}

func trimFloat(f float64) string {
	if f == math.Trunc(f) {
		return fmt.Sprintf("%.0f", f)
	}
	return fmt.Sprintf("%.1f", f)
}

func clockLabel(h int) string {
	switch {
	case h == 0:
		return "12 AM"
	case h < 12:
		return fmt.Sprintf("%d AM", h)
	case h == 12:
		return "12 PM"
	default:
		return fmt.Sprintf("%d PM", h-12)
	}
}

// MakePlaylist builds and saves a private playlist from listening (for the listener or an
// agent): on_repeat (most played in 30 days), forgotten (played a lot, not in 60 days),
// discover (radio from top artists, never played) or mix (radio from top tracks). Tracks it
// picks are saved to the Library first, since playlists hold Library tracks.
func (n *Node) MakePlaylist(ctx context.Context, kind, name string, limit int, dry bool) (map[string]any, error) {
	if limit <= 0 || limit > 100 {
		limit = 25
	}
	names := map[string]string{"on_repeat": "On repeat", "forgotten": "Forgotten favourites", "discover": "Discover", "mix": "Your mix"}
	def, ok := names[kind]
	if !ok {
		return nil, sol.Errorf("bad_request", "kind is on_repeat, forgotten, discover or mix")
	}
	if name = strings.TrimSpace(name); name == "" {
		name = def
	}
	l := n.loadPlays()
	now := n.now().Unix()
	type cand struct {
		ref   QueueRef
		plays int
		last  int64
	}
	recent := map[string]*cand{}
	for _, e := range l.Events {
		if now-e.At > 30*86400 {
			continue
		}
		k := refKey(e.Artist, e.Track, e.Draft)
		c := recent[k]
		if c == nil {
			c = &cand{ref: QueueRef{e.Artist, e.Track, e.Draft}}
			recent[k] = c
		}
		if e.Play {
			c.plays++
		}
		c.last = e.At
	}
	byPlays := func(m map[string]*cand) []QueueRef {
		var cs []*cand
		for _, c := range m {
			if c.plays > 0 {
				cs = append(cs, c)
			}
		}
		sort.Slice(cs, func(i, j int) bool {
			if cs[i].plays != cs[j].plays {
				return cs[i].plays > cs[j].plays
			}
			return cs[i].last > cs[j].last
		})
		var out []QueueRef
		for _, c := range cs {
			out = append(out, c.ref)
		}
		return out
	}
	var picks []QueueRef
	reason := ""
	switch kind {
	case "on_repeat":
		picks = byPlays(recent)
		reason = "Your most played tracks of the last 30 days."
	case "forgotten":
		old := map[string]*cand{}
		for k, t := range l.Totals {
			if t.Plays >= 3 && now-t.Last > 60*86400 {
				old[k] = &cand{ref: QueueRef{t.Artist, t.Track, t.Draft}, plays: t.Plays, last: t.Last}
			}
		}
		picks = byPlays(old)
		reason = "Tracks you played often that you haven't played in over 60 days."
	case "discover", "mix":
		seeds := byPlays(recent)
		if len(seeds) == 0 {
			all := map[string]*cand{}
			for k, t := range l.Totals {
				all[k] = &cand{ref: QueueRef{t.Artist, t.Track, t.Draft}, plays: t.Plays, last: t.Last}
			}
			seeds = byPlays(all)
		}
		played := map[string]bool{}
		for _, t := range l.Totals {
			played[t.Artist+"/"+t.Track] = true
		}
		seen := map[string]bool{}
		used := 0
		for _, s := range seeds {
			if s.Draft != "" {
				continue // imported files have no catalog to build radio from
			}
			if used >= 3 {
				break
			}
			used++
			r, err := n.Radio(s.Artist, s.Track, 50)
			if err != nil {
				continue
			}
			if kind == "mix" && !seen[s.Artist+"/"+s.Track] {
				seen[s.Artist+"/"+s.Track] = true
				picks = append(picks, s)
			}
			for _, v := range r["tracks"].([]TrackView) {
				k := v.Artist + "/" + v.Track
				if seen[k] || (kind == "discover" && played[k]) || !v.Available {
					continue
				}
				seen[k] = true
				picks = append(picks, QueueRef{Artist: v.Artist, Track: v.Track})
			}
		}
		reason = map[string]string{"discover": "Tracks you haven't played yet, from catalogs on this host that share people with your most played music.",
			"mix": "Your most played tracks mixed with related tracks from catalogs on this host."}[kind]
	}
	if len(picks) > limit {
		picks = picks[:limit]
	}
	if len(picks) == 0 {
		msg := map[string]string{
			"on_repeat": "Nothing has played for 30 seconds or more in the last 30 days.",
			"forgotten": "No tracks played three or more times have gone unplayed for 60 days yet.",
			"discover":  "No unplayed tracks related to your listening are in the catalogs on this host. Follow or search for more artists first.",
			"mix":       "Not enough listening yet to build a mix.",
		}[kind]
		if n.loadHistory().Off {
			msg = "Listening history is off, so there is nothing to build from."
		}
		return nil, sol.Errorf("not_enough", msg)
	}
	refs := make([]PlaylistTrack, 0, len(picks))
	for _, p := range picks {
		refs = append(refs, PlaylistTrack{p.Artist, p.Track})
	}
	if dry {
		return map[string]any{"dry_run": true, "name": name, "tracks": len(refs), "reason": reason}, nil
	}
	for _, p := range picks {
		if p.Draft == "" && p.Artist != n.ArtistID() {
			if _, err := n.SaveTrack(p.Artist, p.Track); err != nil && !strings.Contains(err.Error(), "already") {
				return nil, err
			}
		}
	}
	pl, err := n.SavePlaylist(name, refs, false)
	if err != nil {
		return nil, err
	}
	return map[string]any{"playlist": pl, "reason": reason}, nil
}
