package node

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/apv022/ares/internal/record"
	"github.com/apv022/ares/internal/store"
	"github.com/apv022/sol/sdk/go/sol"
)

// Index is an Ares index: signed records that artists or peers submitted, searchable. An index
// never hosts audio; entries point at the artist's own endpoints and mirrors.
type Index struct {
	dir  string
	now  func() time.Time
	logf func(string, ...any)

	mu      sync.Mutex
	state   indexState
	rules   Rules
	subs    map[chan struct{}]struct{}
	changed chan struct{} // closed and replaced when peers change
	limiter *bucket
}

// IndexEntry is the newest record an index holds for one artist.
type IndexEntry struct {
	Artist   string          `json:"artist"`
	Raw      json.RawMessage `json:"raw,omitempty"` // nil for a local-only delisting
	Seq      int64           `json:"seq"`
	Pos      int64           `json:"pos"`
	Listed   bool            `json:"listed"`
	Received time.Time       `json:"received"`
	Source   string          `json:"source"`
}

type indexState struct {
	LogID   string                 `json:"log_id"`
	Pos     int64                  `json:"pos"`
	Entries map[string]*IndexEntry `json:"entries"`
}

// Peer is another index this one pulls records from.
type Peer struct {
	URL      string    `json:"url"`
	Name     string    `json:"name,omitempty"`
	Since    int64     `json:"since"`
	LogID    string    `json:"log_id,omitempty"`
	LastSync time.Time `json:"last_sync,omitempty"`
	Error    string    `json:"error,omitempty"`
}

// Rules are the operator's listing rules and sync peers.
type Rules struct {
	Name   string   `json:"name"`
	Policy string   `json:"policy"` // open | allowlist
	Allow  []string `json:"allow,omitempty"`
	Deny   []string `json:"deny,omitempty"`
	Peers  []*Peer  `json:"peers,omitempty"`
}

// Index limits.
const (
	MaxIndexEntries = 50000
	maxStreams      = 32
	maxSearchHits   = 50
)

var (
	errIndexFull = errors.New("index is full")
)

func openIndex(dir string, now func() time.Time, logf func(string, ...any)) (*Index, error) {
	ix := &Index{dir: dir, now: now, logf: logf, subs: map[chan struct{}]struct{}{},
		changed: make(chan struct{}), limiter: newBucket(20, 100, now)}
	if err := store.LoadJSON(filepath.Join(dir, "state.json"), &ix.state); err != nil {
		return nil, fmt.Errorf("index state: %w", err)
	}
	if err := store.LoadJSON(filepath.Join(dir, "rules.json"), &ix.rules); err != nil {
		return nil, fmt.Errorf("index rules: %w", err)
	}
	if ix.state.Entries == nil {
		ix.state.Entries = map[string]*IndexEntry{}
	}
	if ix.state.LogID == "" {
		ix.state.LogID = randHex(8)
	}
	if ix.rules.Policy == "" {
		ix.rules.Policy = "open"
	}
	if ix.rules.Name == "" {
		ix.rules.Name = "Ares index"
	}
	return ix, nil
}

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (ix *Index) saveState() error {
	return store.SaveJSON(filepath.Join(ix.dir, "state.json"), ix.state)
}
func (ix *Index) saveRules() error {
	return store.SaveJSON(filepath.Join(ix.dir, "rules.json"), ix.rules)
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// Accept verifies and stores a submitted record under the operator's rules. It returns whether
// the index changed. Older records than the one held are refused (replay); an identical one is
// accepted without change.
func (ix *Index) Accept(raw []byte, source string) (bool, error) {
	v, err := record.ParseVerify(raw, ix.now())
	if err != nil {
		return false, err
	}
	ix.mu.Lock()
	defer ix.mu.Unlock()
	if contains(ix.rules.Deny, v.Artist) {
		return false, sol.Errorf("forbidden", "this index does not list that artist")
	}
	if ix.rules.Policy == "allowlist" && !contains(ix.rules.Allow, v.Artist) {
		return false, sol.Errorf("forbidden", "this index lists only artists its operator allowed")
	}
	cur := ix.state.Entries[v.Artist]
	if cur != nil {
		switch {
		case v.Seq < cur.Seq:
			return false, ErrStale
		case v.Seq == cur.Seq:
			if cur.Raw != nil {
				old, perr := record.Parse(cur.Raw)
				if perr == nil {
					if ov, verr := record.Verify(old, ix.now().Add(record.MaxClockSkew)); verr == nil {
						if _, cerr := record.Compare(v, ov); cerr != nil {
							return false, cerr
						}
					}
				}
			}
			return false, nil
		}
	} else if len(ix.state.Entries) >= MaxIndexEntries {
		return false, errIndexFull
	}
	e := &IndexEntry{Artist: v.Artist, Seq: v.Seq, Received: ix.now().UTC(), Source: source}
	switch {
	case v.Catalog != nil && v.Catalog.Discoverable:
		e.Raw, e.Listed = v.Envelope.Marshal(), true
	case v.Catalog != nil:
		// Not discoverable: never redistribute its contents. If I listed an older catalog, delist it
		// locally; otherwise there is nothing to do.
		if cur == nil || !cur.Listed {
			return false, sol.Errorf("forbidden", "catalog is not discoverable")
		}
	case v.Withdrawal != nil:
		// Withdrawals are kept and passed on, so replays of older catalogs fail everywhere.
		e.Raw = v.Envelope.Marshal()
	}
	ix.state.Pos++
	e.Pos = ix.state.Pos
	ix.state.Entries[v.Artist] = e
	if err := ix.saveState(); err != nil {
		return false, err
	}
	for ch := range ix.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	return true, nil
}

// Lookup returns the listed record for an artist, or nil.
func (ix *Index) Lookup(artist string) []byte {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	if e := ix.state.Entries[artist]; e != nil && e.Raw != nil {
		return append([]byte(nil), e.Raw...)
	}
	return nil
}

// Remove drops an artist's entry (operator action). A tombstone keeps its seq so the same
// record cannot simply be resubmitted; a newer signed record from the artist is accepted.
func (ix *Index) Remove(artist string) error {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	e := ix.state.Entries[artist]
	if e == nil {
		return sol.Errorf("not_found", "no such artist in this index")
	}
	e.Raw, e.Listed = nil, false
	return ix.saveState()
}

// IndexInfo describes an index.
type IndexInfo struct {
	Name    string `json:"name"`
	LogID   string `json:"log_id"`
	Pos     int64  `json:"pos"`
	Artists int    `json:"artists"`
	Listed  int    `json:"listed"`
	Policy  string `json:"policy"`
	Peers   int    `json:"peers"`
}

// Info returns the index's public description.
func (ix *Index) Info() IndexInfo {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	listed := 0
	for _, e := range ix.state.Entries {
		if e.Listed {
			listed++
		}
	}
	return IndexInfo{Name: ix.rules.Name, LogID: ix.state.LogID, Pos: ix.state.Pos, Artists: len(ix.state.Entries),
		Listed: listed, Policy: ix.rules.Policy, Peers: len(ix.rules.Peers)}
}

// ExportEntry is one record in the index's change log.
type ExportEntry struct {
	Pos    int64           `json:"pos"`
	Record json.RawMessage `json:"record"`
}

// Since returns the records whose position is after since (latest per artist), oldest first.
func (ix *Index) Since(since int64, limit int) ([]ExportEntry, int64) {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	if limit <= 0 || limit > 500 {
		limit = 500
	}
	var list []*IndexEntry
	for _, e := range ix.state.Entries {
		if e.Pos > since && e.Raw != nil {
			list = append(list, e)
		}
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Pos < list[j].Pos })
	next := since
	out := []ExportEntry{}
	for _, e := range list {
		if len(out) >= limit {
			break
		}
		out = append(out, ExportEntry{Pos: e.Pos, Record: e.Raw})
		next = e.Pos
	}
	if len(out) < limit && ix.state.Pos > next {
		next = ix.state.Pos
	}
	return out, next
}

// subscribe returns a channel poked after every change; cancel removes it.
func (ix *Index) subscribe() (chan struct{}, func(), error) {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	if len(ix.subs) >= maxStreams {
		return nil, nil, sol.Errorf("unavailable", "too many listeners")
	}
	ch := make(chan struct{}, 1)
	ix.subs[ch] = struct{}{}
	return ch, func() {
		ix.mu.Lock()
		delete(ix.subs, ch)
		ix.mu.Unlock()
	}, nil
}

// SearchHit is one artist an index search matched.
type SearchHit struct {
	Artist string          `json:"artist"`
	Record json.RawMessage `json:"record"`
	Score  int             `json:"score"`
}

// tokens lowercases and splits on anything that is not a letter or digit.
func tokens(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

// MatchCatalog scores a catalog against a query and returns the IDs of matching tracks, best
// first. Matching tolerates typos (see fuzzy.go): exact and prefix matches score above close
// ones. An artist-level match (name or bio) matches with no particular track.
func MatchCatalog(c *record.Catalog, q string) (int, []string) {
	qt := searchWords(q)
	if len(qt) == 0 {
		return 0, nil
	}
	name := searchWords(c.Name)
	weight := func(m, exact, prefix, close int) int {
		switch m {
		case matchExact:
			return exact
		case matchPrefix:
			return prefix
		case matchClose:
			return close
		}
		return 0
	}
	score := weight(queryMatch(qt, name), 12, 10, 4)
	type hit struct {
		id    string
		score int
	}
	var hits []hit
	for _, t := range c.Tracks {
		title := searchWords(t.Title)
		fields := [][]string{name, title}
		for _, cr := range t.Credits {
			fields = append(fields, searchWords(cr.Name), searchWords(cr.Role))
		}
		m := queryMatch(qt, fields...)
		if m == matchNone {
			continue
		}
		s := weight(queryMatch(qt, title), 6, 5, 3)
		if s == 0 {
			s = weight(m, 2, 2, 1)
		}
		hits = append(hits, hit{t.ID, s})
		score += s
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].score > hits[j].score })
	if score == 0 && queryMatch(qt, name, searchWords(c.Bio)) != matchNone {
		score = 1
	}
	ids := make([]string, len(hits))
	for i, h := range hits {
		ids[i] = h.id
	}
	if len(ids) == 0 {
		ids = nil
	}
	return score, ids
}

// Search returns listed artists matching q, best first.
func (ix *Index) Search(q string) []SearchHit {
	hits, _ := ix.SearchPage(q, 0)
	return hits
}

// SearchPage retains deterministic ordering and bounds serialized complete catalogs.
func (ix *Index) SearchPage(q string, offset int) ([]SearchHit, int) {
	if offset < 0 || offset >= maxIndexSearchPageHits {
		return []SearchHit{}, 0
	}
	ix.mu.Lock()
	var raws []json.RawMessage
	for _, e := range ix.state.Entries {
		if e.Listed && e.Raw != nil {
			raws = append(raws, e.Raw)
		}
	}
	ix.mu.Unlock()
	var hits []SearchHit
	for _, raw := range raws {
		v, err := record.ParseVerify(raw, ix.now().Add(record.MaxClockSkew))
		if err != nil || v.Catalog == nil {
			continue
		}
		if s, _ := MatchCatalog(v.Catalog, q); s > 0 {
			hits = append(hits, SearchHit{Artist: v.Artist, Record: raw, Score: s})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		return hits[i].Artist < hits[j].Artist
	})
	if offset >= len(hits) {
		return []SearchHit{}, 0
	}
	end, size := offset, 0
	for end < len(hits) && end < maxIndexSearchPageHits && end-offset < maxSearchHits {
		size += len(hits[end].Record)
		if size > 6<<20 && end > offset {
			break
		}
		end++
	}
	next := 0
	if end < len(hits) && end < maxIndexSearchPageHits {
		next = end
	}
	return hits[offset:end], next
}

// Rules returns a copy of the operator's rules.
func (ix *Index) Rules() Rules {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	r := ix.rules
	r.Allow = append([]string(nil), r.Allow...)
	r.Deny = append([]string(nil), r.Deny...)
	r.Peers = nil
	for _, p := range ix.rules.Peers {
		cp := *p
		r.Peers = append(r.Peers, &cp)
	}
	return r
}

// RulesInput edits the operator's rules.
type RulesInput struct {
	Name    *string `json:"name,omitempty"`
	Policy  *string `json:"policy,omitempty"`
	Allow   string  `json:"allow,omitempty"`
	Unallow string  `json:"unallow,omitempty"`
	Deny    string  `json:"deny,omitempty"`
	Undeny  string  `json:"undeny,omitempty"`
}

// SetRules applies an edit. Denying an artist also delists them now.
func (ix *Index) SetRules(in RulesInput) (Rules, error) {
	ix.mu.Lock()
	r := ix.rules
	if in.Name != nil {
		if err := record.ValidateText("name", *in.Name, 1, 100, false); err != nil {
			ix.mu.Unlock()
			return Rules{}, sol.Errorf("bad_request", err.Error())
		}
		r.Name = *in.Name
	}
	if in.Policy != nil {
		if *in.Policy != "open" && *in.Policy != "allowlist" {
			ix.mu.Unlock()
			return Rules{}, sol.Errorf("bad_request", "policy is open or allowlist")
		}
		r.Policy = *in.Policy
	}
	edit := func(list []string, add, del string) ([]string, error) {
		for _, a := range []string{add, del} {
			if a != "" && !record.ValidArtistID(a) {
				return nil, sol.Errorf("bad_request", "not an artist key")
			}
		}
		if add != "" && !contains(list, add) {
			list = append(list, add)
		}
		if del != "" {
			var out []string
			for _, x := range list {
				if x != del {
					out = append(out, x)
				}
			}
			list = out
		}
		return list, nil
	}
	var err error
	if r.Allow, err = edit(append([]string(nil), r.Allow...), in.Allow, in.Unallow); err != nil {
		ix.mu.Unlock()
		return Rules{}, err
	}
	if r.Deny, err = edit(append([]string(nil), r.Deny...), in.Deny, in.Undeny); err != nil {
		ix.mu.Unlock()
		return Rules{}, err
	}
	ix.rules = r
	// Apply the rules to what is listed now.
	for a, e := range ix.state.Entries {
		if contains(r.Deny, a) || (r.Policy == "allowlist" && !contains(r.Allow, a)) {
			if e.Listed {
				e.Listed = false
				e.Raw = nil
			}
		}
	}
	err = ix.saveRules()
	if err == nil {
		err = ix.saveState()
	}
	ix.mu.Unlock()
	return ix.Rules(), err
}

// AddPeer adds an index to pull records from.
func (ix *Index) AddPeer(url, name string) (*Peer, error) {
	u, err := normalizeIndexURL(url)
	if err != nil {
		return nil, sol.Errorf("bad_request", err.Error())
	}
	ix.mu.Lock()
	defer ix.mu.Unlock()
	for _, p := range ix.rules.Peers {
		if p.URL == u {
			cp := *p
			return &cp, nil
		}
	}
	if len(ix.rules.Peers) >= 32 {
		return nil, sol.Errorf("bad_request", "at most 32 peers")
	}
	p := &Peer{URL: u, Name: name}
	ix.rules.Peers = append(ix.rules.Peers, p)
	ix.notifyPeersLocked()
	cp := *p
	return &cp, ix.saveRules()
}

// RemovePeer stops pulling from an index.
func (ix *Index) RemovePeer(url string) error {
	u, _ := normalizeIndexURL(url)
	ix.mu.Lock()
	defer ix.mu.Unlock()
	for i, p := range ix.rules.Peers {
		if p.URL == u || p.URL == url {
			ix.rules.Peers = append(ix.rules.Peers[:i], ix.rules.Peers[i+1:]...)
			ix.notifyPeersLocked()
			return ix.saveRules()
		}
	}
	return sol.Errorf("not_found", "no such peer")
}

func (ix *Index) notifyPeersLocked() {
	close(ix.changed)
	ix.changed = make(chan struct{})
}

func (ix *Index) peersChanged() <-chan struct{} {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	return ix.changed
}

func (ix *Index) updatePeer(url string, f func(p *Peer)) {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	for _, p := range ix.rules.Peers {
		if p.URL == url {
			f(p)
			_ = ix.saveRules()
			return
		}
	}
}

func (ix *Index) peer(url string) *Peer {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	for _, p := range ix.rules.Peers {
		if p.URL == url {
			cp := *p
			return &cp
		}
	}
	return nil
}

// bucket is a token bucket limiting submissions.
type bucket struct {
	mu     sync.Mutex
	rate   float64
	burst  float64
	tokens float64
	last   time.Time
	now    func() time.Time
}

func newBucket(rate, burst float64, now func() time.Time) *bucket {
	return &bucket{rate: rate, burst: burst, tokens: burst, last: now(), now: now}
}

func (b *bucket) allow() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	t := b.now()
	b.tokens += t.Sub(b.last).Seconds() * b.rate
	if b.tokens > b.burst {
		b.tokens = b.burst
	}
	b.last = t
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}
