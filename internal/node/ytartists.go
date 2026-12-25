package node

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/apv022/ares/internal/store"
	"github.com/apv022/sol/sdk/go/sol"
)

// Artists (APV, Dec 23: "artist following????", "discography to see all albums??? and
// singles???"): follow any YouTube Music artist, see every album, EP and single, and hear
// about new releases on Home. Follows are the same on every device: each change is an event
// in this device's log in the shared Ares folder (and a local copy for a device alone).

// ---------- Discography ----------

// Discography is an artist's whole list of releases, newest first.
type Discography struct {
	Artist  YTArtist  `json:"artist"`
	Albums  []YTAlbum `json:"albums"`
	Partial bool      `json:"partial,omitempty"` // only the artist page's shelves could be read
	Error   string    `json:"error,omitempty"`
	Checked time.Time `json:"checked"`
}

const discographyFresh = 24 * time.Hour

// YTMDiscography reads every release on an artist's "See all" pages, keeps it for a day, and
// falls back to a kept copy, then to the artist page's shelves, saying so.
func (n *Node) YTMDiscography(ctx context.Context, id string) (*Discography, error) {
	if !strings.HasPrefix(id, "UC") || len(id) > 64 || strings.ContainsAny(id, "/\\.") {
		return nil, sol.Errorf("bad_request", "not a YouTube Music artist")
	}
	cache := n.path(filepath.Join("discography-v2", id+".json")) // v2: past the first 100
	var kept Discography
	if b, err := os.ReadFile(cache); err == nil && json.Unmarshal(b, &kept) == nil && kept.Artist.ID == id {
		if n.now().Sub(kept.Checked) < discographyFresh && !kept.Partial {
			return &kept, nil
		}
	} else {
		kept = Discography{}
	}
	page, err := n.YTMArtist(ctx, id)
	if err != nil {
		if kept.Artist.ID != "" {
			kept.Error = "Couldn’t refresh the list from YouTube Music; this is the one kept " + kept.Checked.Format("Jan 2") + "."
			return &kept, nil
		}
		return nil, sol.Errorf("source_failed", "YouTube Music didn’t answer. Try again.")
	}
	d := &Discography{Artist: page.Artist, Checked: n.now().UTC()}
	seen := map[string]bool{}
	add := func(a YTAlbum) {
		if !seen[a.ID] {
			seen[a.ID] = true
			d.Albums = append(d.Albums, a)
		}
	}
	gotAll := true
	for _, more := range page.more {
		list, err := n.ytmReleases(ctx, more, page.Artist)
		if err != nil {
			gotAll = false
			continue
		}
		for _, a := range list {
			add(a)
		}
	}
	for _, a := range page.Albums { // a shelf without a "See all" page lists everything already
		add(a)
	}
	if !gotAll {
		d.Partial = true
		d.Error = "YouTube Music sent only part of the list this time. Try again later for the rest."
	}
	sort.SliceStable(d.Albums, func(i, j int) bool { return d.Albums[i].Year > d.Albums[j].Year })
	if b, err := json.Marshal(d); err == nil {
		_ = os.MkdirAll(filepath.Dir(cache), 0o700)
		_ = store.WriteFileAtomic(cache, b, 0o600)
	}
	return d, nil
}

// ytmReleases reads one "See all" page: a grid of releases, with up to five continuations.
func (n *Node) ytmReleases(ctx context.Context, b ytBrowse, artist YTArtist) ([]YTAlbum, error) {
	body := map[string]any{"browseId": b.ID}
	if b.Params != "" {
		body["params"] = b.Params
	}
	m, err := n.ytmCall(ctx, "browse", body)
	if err != nil {
		return nil, err
	}
	var out []YTAlbum
	// A grid comes in pages of about 100 (APV, Dec 25: Marty Robbins has more, with
	// specials and repackages). The next page's token is either in the grid's own
	// continuations or, in newer answers, in a last item of its own; both are followed,
	// up to 3,000 releases.
	grid := nav(m, "contents", "singleColumnBrowseResultsRenderer", "tabs", 0, "tabRenderer", "content", "sectionListRenderer", "contents", 0, "gridRenderer")
	items := navList(grid, "items")
	token := releasesToken(grid, items)
	for page := 0; page < 30; page++ {
		for _, it := range items {
			if a, ok := ytReleaseItem(nav(it, "musicTwoRowItemRenderer"), b.Kind, artist.Name, artist.ID); ok {
				out = append(out, a)
			}
		}
		if token == "" {
			break
		}
		next, err := n.ytmCall(ctx, "browse", map[string]any{"continuation": token})
		if err != nil {
			break
		}
		if g := nav(next, "continuationContents", "gridContinuation"); g != nil {
			items = navList(g, "items")
			token = releasesToken(g, items)
		} else {
			items = navList(next, "onResponseReceivedActions", 0, "appendContinuationItemsAction", "continuationItems")
			token = releasesToken(nil, items)
		}
	}
	if len(out) == 0 {
		return nil, sol.Errorf("source_failed", "empty release list")
	}
	return out, nil
}

// releasesToken is the token of a release grid's next page, wherever the answer put it.
func releasesToken(grid any, items []any) string {
	if t := navStr(grid, "continuations", 0, "nextContinuationData", "continuation"); t != "" {
		return t
	}
	if len(items) > 0 {
		last := items[len(items)-1]
		if t := navStr(last, "continuationItemRenderer", "continuationEndpoint", "continuationCommand", "token"); t != "" {
			return t
		}
	}
	return ""
}

// ---------- Following ----------

// FollowedArtist is a YouTube Music artist someone follows.
type FollowedArtist struct {
	YTArtist
	Since time.Time `json:"since"`
}

// NewRelease is a release that appeared after its artist was followed.
type NewRelease struct {
	YTAlbum
	Seen time.Time `json:"seen"`
}

type ytFollowState struct {
	mu    sync.Mutex
	known map[string][]string // artist -> release IDs already there
	fresh []NewRelease
	last  time.Time // last full check
}

func (n *Node) followLogPath() string { return n.path("yt-follows.jsonl") }

// YTFollows lists followed artists, newest change last wins per artist, across devices.
func (n *Node) YTFollows() []FollowedArtist {
	latest := map[string]syncEvent{}
	take := func(events []syncEvent) {
		for _, e := range events {
			if e.Op != "yt_follow" || e.Artist == nil || !strings.HasPrefix(e.Artist.ID, "UC") {
				continue
			}
			if old, ok := latest[e.Artist.ID]; !ok || e.T.After(old.T) {
				latest[e.Artist.ID] = e
			}
		}
	}
	take(readLog(n.followLogPath()))
	if dir := n.sharedDir(); dir != "" {
		paths, _ := filepath.Glob(filepath.Join(dir, "*.jsonl"))
		for _, p := range paths {
			take(readLog(p))
		}
	}
	out := []FollowedArtist{}
	for _, e := range latest {
		if !e.Off {
			out = append(out, FollowedArtist{YTArtist: *e.Artist, Since: e.T})
		}
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out
}

// FollowYT follows or unfollows a YouTube Music artist on every device.
func (n *Node) FollowYT(ctx context.Context, a YTArtist, follow bool) ([]FollowedArtist, error) {
	if !strings.HasPrefix(a.ID, "UC") || len(a.ID) > 64 {
		return nil, sol.Errorf("bad_request", "not a YouTube Music artist")
	}
	a.Name, a.Thumb = clip(strings.TrimSpace(a.Name), 120), clip(a.Thumb, 600)
	if a.Name == "" {
		a.Name = "Artist"
	}
	e := syncEvent{T: n.now().UTC(), Op: "yt_follow", Artist: &a, Off: !follow}
	if line, err := json.Marshal(e); err == nil {
		if f, err := os.OpenFile(n.followLogPath(), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
			_, _ = f.Write(append(line, '\n'))
			f.Close()
		}
	}
	n.share(e)
	if follow {
		// What the artist has now isn't new: only later releases go on Home.
		n.bg.Add(1)
		go func() {
			defer n.bg.Done()
			c, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			n.checkArtist(c, a.ID, true)
		}()
	}
	return n.YTFollows(), nil
}

func (n *Node) followState() *ytFollowState {
	s := &n.ytFollow
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.known == nil {
		s.known = map[string][]string{}
		var saved struct {
			Known map[string][]string `json:"known"`
			Fresh []NewRelease        `json:"fresh"`
			Last  time.Time           `json:"last"`
		}
		if b, err := os.ReadFile(n.path("yt-follow-news.json")); err == nil && json.Unmarshal(b, &saved) == nil {
			if saved.Known != nil {
				s.known = saved.Known
			}
			s.fresh, s.last = saved.Fresh, saved.Last
		}
	}
	return s
}

func (n *Node) saveFollowStateLocked(s *ytFollowState) {
	b, err := json.Marshal(map[string]any{"known": s.known, "fresh": s.fresh, "last": s.last})
	if err == nil {
		_ = store.WriteFileAtomic(n.path("yt-follow-news.json"), b, 0o600)
	}
}

// checkArtist reads an artist page and records releases it hasn't seen. seed records them
// all as already known (just followed).
func (n *Node) checkArtist(ctx context.Context, id string, seed bool) {
	page, err := n.YTMArtist(ctx, id)
	if err != nil {
		return
	}
	s := n.followState()
	s.mu.Lock()
	defer s.mu.Unlock()
	known := map[string]bool{}
	for _, r := range s.known[id] {
		known[r] = true
	}
	first := len(s.known[id]) == 0
	for _, a := range page.Albums {
		if known[a.ID] {
			continue
		}
		s.known[id] = append(s.known[id], a.ID)
		if !seed && !first {
			s.fresh = append(s.fresh, NewRelease{YTAlbum: a, Seen: n.now().UTC()})
		}
	}
	if len(s.known[id]) > 500 {
		s.known[id] = s.known[id][len(s.known[id])-500:]
	}
	// Keep a month of news.
	cut := n.now().Add(-30 * 24 * time.Hour)
	kept := s.fresh[:0]
	for _, r := range s.fresh {
		if r.Seen.After(cut) {
			kept = append(kept, r)
		}
	}
	s.fresh = kept
	n.saveFollowStateLocked(s)
}

// NewReleases lists what followed artists put out lately, newest first.
func (n *Node) NewReleases() []NewRelease {
	following := map[string]bool{}
	for _, f := range n.YTFollows() {
		following[f.ID] = true
	}
	s := n.followState()
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []NewRelease{}
	for i := len(s.fresh) - 1; i >= 0; i-- {
		if following[s.fresh[i].ArtistID] {
			out = append(out, s.fresh[i])
		}
	}
	return out
}

// followGap spaces the artist checks, and followEvery is how often all of them are checked,
// so YouTube Music is asked sparingly.
var followGap, followEvery = 20 * time.Second, 12 * time.Hour

// watchFollowed checks followed artists for new releases twice a day, one every 20 seconds.
func (n *Node) watchFollowed(ctx context.Context) {
	t := time.NewTicker(30 * time.Minute)
	defer t.Stop()
	for {
		s := n.followState()
		s.mu.Lock()
		due := n.now().Sub(s.last) >= followEvery
		s.mu.Unlock()
		if due {
			for _, f := range n.YTFollows() {
				select {
				case <-ctx.Done():
					return
				case <-time.After(followGap):
				}
				c, cancel := context.WithTimeout(ctx, 30*time.Second)
				n.checkArtist(c, f.ID, false)
				cancel()
			}
			s.mu.Lock()
			s.last = n.now().UTC()
			n.saveFollowStateLocked(s)
			s.mu.Unlock()
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
