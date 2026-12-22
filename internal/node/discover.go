package node

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/apv022/ares/internal/record"
	"github.com/apv022/sol/sdk/go/sol"
)

// Hit is one track (or artist) Discover found, from a record this node verified itself.
type Hit struct {
	Artist    string          `json:"artist"`
	Name      string          `json:"name"`
	Track     *record.Track   `json:"track,omitempty"`
	Artwork   *record.Media   `json:"artwork,omitempty"`
	Seq       int64           `json:"seq"`
	Endpoints []string        `json:"endpoints"`
	Sources   []string        `json:"sources"`
	Following bool            `json:"following"`
	Score     int             `json:"score"`
	Catalog   *record.Catalog `json:"-"`
}

// SearchResult is a Discover answer.
type SearchResult struct {
	Library []LibraryView     `json:"library,omitempty"`
	Query   string            `json:"query"`
	Hits    []Hit             `json:"hits"`
	Errors  map[string]string `json:"errors,omitempty"`
	Cached  bool              `json:"cached,omitempty"`
	Indexes int               `json:"indexes"`
}

const maxQueryLen = 100
const maxIndexSearchPageHits = 200

// Search asks every enabled index (and my own index, when I run one) at once, verifies each
// record, keeps the newest per artist key, and matches tracks locally. Records I already know
// (follows, earlier results) are searched too, so results survive indexes going away.
func (n *Node) Search(ctx context.Context, q string) (*SearchResult, error) {
	q = strings.TrimSpace(q)
	if q == "" || len([]rune(q)) > maxQueryLen || record.ValidateText("query", q, 1, maxQueryLen, false) != nil {
		return nil, sol.Errorf("bad_request", "type 1 to 100 characters")
	}
	cfg := n.Config()
	if !cfg.Discovery {
		res := &SearchResult{Query: q}
		for _, h := range n.localMatches(q, nil) {
			if h.Following {
				res.Hits = append(res.Hits, h)
			}
		}
		n.mergeLibrary(res)
		return res, nil
	}
	res := &SearchResult{Query: q, Errors: map[string]string{}}
	sources := map[string]map[string]bool{} // artist -> index URLs that returned it
	note := func(artist, src string) {
		if sources[artist] == nil {
			sources[artist] = map[string]bool{}
		}
		sources[artist][src] = true
	}
	take := func(raw json.RawMessage, src string) {
		v, err := n.ingest(raw, src)
		if err != nil && !errors.Is(err, ErrStale) {
			return
		}
		if v != nil {
			note(v.Artist, src)
		}
	}
	if cfg.index() {
		res.Indexes++
		for offset := 0; ; {
			hits, next := n.index.SearchPage(q, offset)
			for _, h := range hits {
				take(h.Record, "this node")
			}
			if next <= offset {
				break
			}
			offset = next
		}
	}
	pol, cl := n.currentPolicy()
	var wg sync.WaitGroup
	var mu sync.Mutex
	for _, ix := range cfg.Indexes {
		res.Indexes++
		wg.Add(1)
		go func(u string) {
			defer wg.Done()
			cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
			defer cancel()
			for offset, page := 0, 0; page < 4; page++ {
				values := url.Values{"q": {q}}
				if offset > 0 {
					values.Set("offset", strconv.Itoa(offset))
				}
				body, err := pol.Get(cctx, cl, u+"/ares/v1/index/search?"+values.Encode(), 8<<20)
				if err != nil {
					mu.Lock()
					res.Errors[u] = errText(err)
					mu.Unlock()
					return
				}
				var resp struct {
					Hits []SearchHit `json:"hits"`
					Next int         `json:"next_offset"`
				}
				if json.Unmarshal(body, &resp) != nil {
					mu.Lock()
					res.Errors[u] = "bad reply"
					mu.Unlock()
					return
				}
				if len(resp.Hits) > maxSearchHits {
					resp.Hits = resp.Hits[:maxSearchHits]
				}
				mu.Lock()
				for _, h := range resp.Hits {
					take(h.Record, u)
				}
				mu.Unlock()
				if resp.Next <= offset || resp.Next >= maxIndexSearchPageHits {
					break
				}
				offset = resp.Next
			}
		}(ix.URL)
	}
	wg.Wait()
	res.Hits = n.localMatches(q, sources)
	// Cached results no index returned this time may have been delisted or withdrawn since I
	// saw them. When an index answered, ask about the first few so opt-outs reach this device.
	if len(cfg.Indexes) > 0 && len(res.Errors) < len(cfg.Indexes) {
		var check []string
		for _, h := range res.Hits {
			if !h.Following && sources[h.Artist] == nil && h.Artist != n.ArtistID() && !contains(check, h.Artist) && len(check) < 10 {
				check = append(check, h.Artist)
			}
		}
		var cw sync.WaitGroup
		for _, a := range check {
			cw.Add(1)
			go func(a string) {
				defer cw.Done()
				cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
				defer cancel()
				_, _ = n.lookupOnIndexes(cctx, a)
			}(a)
		}
		cw.Wait()
		if len(check) > 0 {
			res.Hits = n.localMatches(q, sources)
		}
	}
	res.Cached = len(cfg.Indexes) > 0 && len(res.Errors) == len(cfg.Indexes) && !cfg.index()
	if len(res.Errors) == 0 {
		res.Errors = nil
	}
	n.mergeLibrary(res)
	return res, nil
}

// mergeLibrary adds only the host owner's library to the private response.
// Never pass those rows to the public index, or identify tracks by their title.
func (n *Node) mergeLibrary(res *SearchResult) {
	type key struct{ artist, track string }
	seen := map[key]bool{}
	unique := res.Hits[:0]
	for _, hit := range res.Hits {
		k := key{artist: hit.Artist}
		if hit.Track != nil {
			k.track = hit.Track.ID
		}
		if seen[k] {
			continue
		}
		seen[k] = true
		unique = append(unique, hit)
	}
	res.Hits = unique
	q := strings.ToLower(res.Query)
	rows := n.Library()
	// Typo-tolerant, best matches first: exact title, then exact or prefix words, then close.
	rank := map[*LibraryView]int{}
	var matched []LibraryView
	for _, row := range rows {
		if row.Track == nil || !row.Available || seen[key{row.Artist, row.Track.ID}] {
			continue
		}
		m := fuzzyContains(res.Query, row.Title, row.Name, row.Album)
		if m == matchNone {
			continue
		}
		if strings.EqualFold(row.Title, q) {
			m = matchExact + 1
		}
		matched = append(matched, row)
		rank[&matched[len(matched)-1]] = m
	}
	order := make([]int, len(matched))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(i, j int) bool { return rank[&matched[order[i]]] > rank[&matched[order[j]]] })
	rows = rows[:0]
	for _, i := range order {
		rows = append(rows, matched[i])
	}
	for _, row := range rows {
		row.KeptPath = ""
		row.Source = shareableSource(row.Source)
		res.Library = append(res.Library, row)
		if len(res.Library) == maxIndexSearchPageHits {
			break
		}
	}
}

// localMatches searches every record I know (newest per artist, withdrawn and
// non-discoverable ones excluded unless I follow the artist) and returns hits, best first.
func (n *Node) localMatches(q string, sources map[string]map[string]bool) []Hit {
	n.mu.Lock()
	var cands []*record.Verified
	for a := range n.records {
		if v := n.knownLocked(a); v != nil {
			cands = append(cands, v)
		}
	}
	follows := map[string]bool{}
	for a := range n.follows {
		follows[a] = true
	}
	delisted := map[string]bool{}
	for _, v := range cands {
		if n.delistedLocked(v) {
			delisted[v.Artist] = true
		}
	}
	mine := n.servedLocked()
	n.mu.Unlock()
	if mine != nil {
		cands = append(cands, mine)
	}
	var hits []Hit
	for _, v := range cands {
		if v.Catalog == nil {
			continue // withdrawn
		}
		c := v.Catalog
		if (!c.Discoverable || delisted[v.Artist]) && !follows[v.Artist] {
			continue
		}
		score, tracks := MatchCatalog(c, q)
		if score == 0 {
			continue
		}
		var src []string
		for s := range sources[v.Artist] {
			src = append(src, s)
		}
		if len(src) == 0 {
			src = []string{"saved on this device"}
		}
		sort.Strings(src)
		base := Hit{Artist: v.Artist, Name: c.Name, Artwork: c.Artwork, Seq: v.Seq, Endpoints: c.Endpoints,
			Sources: src, Following: follows[v.Artist], Score: score, Catalog: c}
		if len(tracks) == 0 {
			hits = append(hits, base)
			continue
		}
		for _, id := range tracks {
			for i := range c.Tracks {
				if c.Tracks[i].ID == id {
					h := base
					t := c.Tracks[i]
					h.Track = &t
					if t.Artwork != nil {
						h.Artwork = t.Artwork
					}
					hits = append(hits, h)
				}
			}
		}
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		if hits[i].Name != hits[j].Name {
			return hits[i].Name < hits[j].Name
		}
		return hits[i].Artist < hits[j].Artist
	})
	if len(hits) > 200 {
		hits = hits[:200]
	}
	return hits
}

// Artist returns the newest catalog I know for an artist, refreshing it first when asked.
func (n *Node) Artist(ctx context.Context, artist string, refresh bool) (*record.Verified, error) {
	if refresh {
		return n.Refresh(ctx, artist)
	}
	if v := n.known(artist); v != nil {
		return v, nil
	}
	return n.Refresh(ctx, artist)
}
