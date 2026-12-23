package node

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/apv022/ares/internal/media"
	"github.com/apv022/ares/internal/netx"
	"github.com/apv022/ares/internal/record"
	"github.com/apv022/sol/sdk/go/sol"
)

// ErrStale is returned when a record is older than one already known for that artist.
var ErrStale = errors.New("stale record: a newer one is already known")

// cachedRecord is the newest verified record this node knows for one artist.
type cachedRecord struct {
	Raw     json.RawMessage `json:"raw"`
	Seq     int64           `json:"seq"`
	Type    string          `json:"type"`
	Fetched time.Time       `json:"fetched"`
	Source  string          `json:"source,omitempty"`
	// Used is when it was last needed (cache trimming keeps follows regardless).
	Used time.Time `json:"used"`
	// Delist holds the artist's newest discovery-only withdrawal. It hides catalogs signed before
	// it from Discover without taking them away from followers.
	Delist    json.RawMessage `json:"delist,omitempty"`
	DelistSeq int64           `json:"delist_seq,omitempty"`
}

// maxCachedRecords bounds records kept for artists I do not follow.
const maxCachedRecords = 2000

// Follow is an artist I follow, keyed by their signing key.
type Follow struct {
	Artist    string    `json:"artist"`
	Name      string    `json:"name"`
	Since     time.Time `json:"since"`
	Seq       int64     `json:"seq"`
	Endpoints []string  `json:"endpoints,omitempty"`
	Checked   time.Time `json:"checked,omitempty"`
	Error     string    `json:"error,omitempty"`
	Withdrawn bool      `json:"withdrawn,omitempty"`
}

// LibraryItem is a saved track.
type LibraryItem struct {
	Artist      string    `json:"artist"`
	Track       string    `json:"track"`
	Title       string    `json:"title"`
	Name        string    `json:"name"`
	Added       time.Time `json:"added"`
	Album       string    `json:"album,omitempty"`
	TrackNumber int       `json:"track_number,omitempty"`
	LocalImport bool      `json:"local_import,omitempty"`
	// Liked is a private mark on a saved track; it never leaves this host.
	Liked   bool      `json:"liked,omitempty"`
	LikedAt time.Time `json:"liked_at,omitempty"`
}

// ingest verifies raw and keeps it if it is newer than what I know for that artist. It returns
// the newest verified record (which may be the one already known when raw is a duplicate).
func (n *Node) ingest(raw []byte, source string) (*record.Verified, error) {
	v, err := record.ParseVerify(raw, n.now())
	if err != nil {
		return nil, err
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.ingestLocked(v, source)
}

func (n *Node) ingestLocked(v *record.Verified, source string) (*record.Verified, error) {
	if v.Artist == n.key.ID() {
		// My own record from the network: newer only if another of my devices signed it.
		if mine := n.servedLocked(); mine != nil {
			if c, err := record.Compare(v, mine); err != nil {
				return nil, err
			} else if c < 0 {
				return mine, ErrStale
			} else if c == 0 {
				return mine, nil
			}
		}
	}
	if v.Withdrawal != nil && v.Withdrawal.Scope == record.ScopeDiscovery {
		return n.ingestDelistLocked(v, source)
	}
	cur := n.records[v.Artist]
	if cur != nil && cur.Type == record.TypeWithdrawal && len(cur.Delist) > 0 && cur.Seq == cur.DelistSeq {
		// All I held was a discovery withdrawal: a catalog of any age is still worth keeping.
		if v.Catalog != nil {
			n.records[v.Artist] = &cachedRecord{Raw: v.Envelope.Marshal(), Seq: v.Seq, Type: v.Type,
				Fetched: n.now().UTC(), Source: source, Used: n.now().UTC(), Delist: cur.Delist, DelistSeq: cur.DelistSeq}
			n.updateFollowLocked(v)
			return v, n.saveRecords()
		}
		cur = nil
	}
	if cur != nil {
		old, err := record.ParseVerify(cur.Raw, n.now().Add(record.MaxClockSkew))
		if err == nil {
			c, err := record.Compare(v, old)
			if err != nil {
				return nil, err
			}
			if c < 0 {
				return old, ErrStale
			}
			if c == 0 {
				cur.Used = n.now().UTC()
				return old, nil
			}
		}
	}
	nr := &cachedRecord{Raw: v.Envelope.Marshal(), Seq: v.Seq, Type: v.Type,
		Fetched: n.now().UTC(), Source: source, Used: n.now().UTC()}
	if cur != nil && cur.DelistSeq > v.Seq {
		nr.Delist, nr.DelistSeq = cur.Delist, cur.DelistSeq
	}
	n.records[v.Artist] = nr
	n.updateFollowLocked(v)
	n.trimRecordsLocked()
	return v, n.saveRecords()
}

// ingestDelistLocked keeps a discovery-only withdrawal beside the catalog it delists.
func (n *Node) ingestDelistLocked(v *record.Verified, source string) (*record.Verified, error) {
	cur := n.records[v.Artist]
	if cur == nil {
		n.records[v.Artist] = &cachedRecord{Raw: v.Envelope.Marshal(), Seq: v.Seq, Type: v.Type,
			Fetched: n.now().UTC(), Source: source, Used: n.now().UTC(), Delist: v.Envelope.Marshal(), DelistSeq: v.Seq}
		n.trimRecordsLocked()
		return v, n.saveRecords()
	}
	held, _ := record.ParseVerify(cur.Raw, n.now().Add(record.MaxClockSkew))
	switch {
	case v.Seq < cur.DelistSeq, held != nil && held.Seq > v.Seq && held.Withdrawal != nil:
		return held, ErrStale
	case v.Seq == cur.DelistSeq:
		return held, nil
	case held != nil && held.Catalog != nil && held.Seq > v.Seq:
		// A catalog signed after the delisting decides for itself.
		return held, ErrStale
	}
	cur.Delist, cur.DelistSeq = v.Envelope.Marshal(), v.Seq
	cur.Used = n.now().UTC()
	if held == nil {
		return v, n.saveRecords()
	}
	return held, n.saveRecords()
}

// delistedLocked reports whether the artist's held catalog was delisted after it was signed.
func (n *Node) delistedLocked(v *record.Verified) bool {
	r := n.records[v.Artist]
	return r != nil && r.DelistSeq > v.Seq
}

func (n *Node) updateFollowLocked(v *record.Verified) {
	if f := n.follows[v.Artist]; f != nil {
		f.Seq = v.Seq
		f.Withdrawn = v.Type == record.TypeWithdrawal && v.Withdrawal.Scope == record.ScopeAll
		if v.Catalog != nil {
			f.Name = v.Catalog.Name
			f.Endpoints = v.Catalog.Endpoints
		}
		_ = n.saveFollows()
	}
}

func (n *Node) trimRecordsLocked() {
	if len(n.records) <= maxCachedRecords {
		return
	}
	type kv struct {
		a string
		t time.Time
	}
	var list []kv
	for a, r := range n.records {
		if n.follows[a] == nil {
			list = append(list, kv{a, r.Used})
		}
	}
	sort.Slice(list, func(i, j int) bool { return list[i].t.Before(list[j].t) })
	for _, e := range list {
		if len(n.records) <= maxCachedRecords {
			break
		}
		delete(n.records, e.a)
	}
}

// known returns the newest verified record for an artist (mine included), or nil.
func (n *Node) known(artist string) *record.Verified {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.knownLocked(artist)
}

func (n *Node) knownLocked(artist string) *record.Verified {
	if artist == n.key.ID() {
		return n.servedLocked()
	}
	r := n.records[artist]
	if r == nil {
		return nil
	}
	// Re-verify with skew allowance: the record was verified on arrival.
	v, err := record.ParseVerify(r.Raw, n.now().Add(record.MaxClockSkew))
	if err != nil {
		return nil
	}
	return v
}

// ParsedLink is what a pasted Ares link points at.
type ParsedLink struct {
	Endpoint string // http(s)://host of a media listener
	Artist   string // when the link names an artist key
	Track    string // when the link names a track
}

// ParseLink accepts a media listener URL (http://x.onion/, .../t/<track>), an artist key, or
// ares:<artist>[/<track>].
func ParseLink(s string) (ParsedLink, error) {
	s = strings.TrimSpace(s)
	if rest, ok := strings.CutPrefix(s, "ares:"); ok {
		a, t, _ := strings.Cut(rest, "/")
		if !record.ValidArtistID(a) || (t != "" && !record.ValidTrackID(t)) {
			return ParsedLink{}, errors.New("not an Ares link")
		}
		return ParsedLink{Artist: a, Track: t}, nil
	}
	if record.ValidArtistID(strings.ToLower(s)) {
		return ParsedLink{Artist: strings.ToLower(s)}, nil
	}
	if !strings.Contains(s, "://") {
		s = "http://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil {
		return ParsedLink{}, errors.New("not an Ares link")
	}
	ep := record.NormalizeEndpoint(u.Scheme + "://" + strings.ToLower(u.Host))
	if err := record.ValidateEndpoint(ep); err != nil {
		return ParsedLink{}, err
	}
	pl := ParsedLink{Endpoint: ep}
	path := strings.Trim(u.Path, "/")
	switch {
	case path == "":
	case strings.HasPrefix(path, "t/") && record.ValidTrackID(path[2:]):
		pl.Track = path[2:]
	case path == "ares/v1/catalog":
	default:
		return ParsedLink{}, errors.New("not an Ares link")
	}
	return pl, nil
}

// fetchCatalogFrom reads and ingests the record an endpoint serves.
func (n *Node) fetchCatalogFrom(ctx context.Context, endpoint string) (*record.Verified, error) {
	pol, cl := n.currentPolicy()
	cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	raw, err := pol.Get(cctx, cl, endpoint+"/ares/v1/catalog", record.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	return n.ingest(raw, endpoint)
}

// lookupOnIndexes asks every configured index (and my own) for an artist's record.
func (n *Node) lookupOnIndexes(ctx context.Context, artist string) (*record.Verified, error) {
	cfg := n.Config()
	var best *record.Verified
	var lastErr error
	if cfg.index() {
		if raw := n.index.Lookup(artist); raw != nil {
			if v, err := n.ingest(raw, "self-index"); err == nil || errors.Is(err, ErrStale) {
				best = v
			}
		}
	}
	if !cfg.Discovery {
		if best == nil {
			return nil, sol.Errorf("unavailable", "discovery is off and no endpoint is known for this artist")
		}
		return best, nil
	}
	pol, cl := n.currentPolicy()
	for _, ix := range cfg.Indexes {
		cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		raw, err := pol.Get(cctx, cl, ix.URL+"/ares/v1/index/artist/"+artist, record.MaxRecordBytes+1024)
		cancel()
		if err != nil {
			lastErr = err
			continue
		}
		var resp struct {
			Record json.RawMessage `json:"record"`
		}
		if json.Unmarshal(raw, &resp) != nil || len(resp.Record) == 0 {
			continue
		}
		v, err := n.ingest(resp.Record, ix.URL)
		if err != nil && !errors.Is(err, ErrStale) {
			lastErr = err
			continue
		}
		if v != nil && v.Artist == artist && (best == nil || v.Seq > best.Seq) {
			best = v
		}
	}
	if best == nil {
		if lastErr == nil {
			lastErr = sol.Errorf("not_found", "no index knows this artist")
		}
		return nil, lastErr
	}
	return best, nil
}

// Resolve fetches the newest record a link points to. Links to an endpoint fetch from it
// (falling back to what I know for that artist); bare keys look at what I know, then indexes.
func (n *Node) Resolve(ctx context.Context, link string) (*record.Verified, ParsedLink, error) {
	pl, err := ParseLink(link)
	if err != nil {
		return nil, pl, sol.Errorf("bad_request", err.Error())
	}
	if pl.Endpoint != "" {
		v, err := n.fetchCatalogFrom(ctx, pl.Endpoint)
		if errors.Is(err, ErrStale) {
			return v, pl, nil
		}
		if err != nil {
			return nil, pl, sol.Errorf("unavailable", "could not read that link: "+err.Error())
		}
		pl.Artist = v.Artist
		return v, pl, nil
	}
	v, err := n.Refresh(ctx, pl.Artist)
	return v, pl, err
}

// Refresh fetches the newest record for an artist: from the endpoints of the newest record I
// know, then from indexes. An artist who moved endpoints is found through the indexes (or any
// still-working old endpoint) by key, and the newer signed record replaces the old endpoints.
func (n *Node) Refresh(ctx context.Context, artist string) (*record.Verified, error) {
	if !record.ValidArtistID(artist) {
		return nil, sol.Errorf("bad_request", "not an artist key")
	}
	if artist == n.ArtistID() {
		if v := n.Served(); v != nil {
			return v, nil
		}
		return nil, sol.Errorf("not_found", "nothing published yet")
	}
	start := n.known(artist)
	var errs []string
	tried := map[string]bool{}
	if start != nil && start.Catalog != nil {
		for _, ep := range start.Catalog.Endpoints {
			tried[ep] = true
			v, err := n.fetchCatalogFrom(ctx, ep)
			if err == nil || errors.Is(err, ErrStale) {
				if v != nil && v.Artist == artist {
					n.noteChecked(artist, "")
					return n.newest(artist, v), nil
				}
				errs = append(errs, ep+": served another artist")
				continue
			}
			errs = append(errs, err.Error())
		}
	}
	v, err := n.lookupOnIndexes(ctx, artist)
	if err == nil {
		// The index may know newer endpoints; confirm from them when they are new to me.
		if v.Catalog != nil {
			for _, ep := range v.Catalog.Endpoints {
				if tried[ep] {
					continue
				}
				if v2, err := n.fetchCatalogFrom(ctx, ep); (err == nil || errors.Is(err, ErrStale)) && v2 != nil && v2.Artist == artist {
					break
				}
			}
		}
		n.noteChecked(artist, "")
		return n.newest(artist, v), nil
	}
	errs = append(errs, err.Error())
	msg := strings.Join(errs, "; ")
	n.noteChecked(artist, msg)
	if start != nil {
		return start, nil // offline: keep what I know
	}
	return nil, sol.Errorf("unavailable", "could not reach this artist: "+msg)
}

func (n *Node) newest(artist string, fallback *record.Verified) *record.Verified {
	if v := n.known(artist); v != nil {
		return v
	}
	return fallback
}

func (n *Node) noteChecked(artist, errMsg string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if f := n.follows[artist]; f != nil {
		f.Checked = n.now().UTC()
		f.Error = errMsg
		_ = n.saveFollows()
	}
}

// FollowLink follows the artist a link or key points at. No Sol contact, login or index is
// needed when the link names an endpoint.
func (n *Node) FollowLink(ctx context.Context, link string) (*Follow, error) {
	v, pl, err := n.Resolve(ctx, link)
	if err != nil {
		return nil, err
	}
	if v.Artist == n.ArtistID() {
		return nil, sol.Errorf("bad_request", "that is your own catalog")
	}
	_ = pl
	n.mu.Lock()
	defer n.mu.Unlock()
	f := n.follows[v.Artist]
	if f == nil {
		f = &Follow{Artist: v.Artist, Since: n.now().UTC()}
		n.follows[v.Artist] = f
	}
	f.Seq = v.Seq
	f.Checked = n.now().UTC()
	f.Error = ""
	if v.Catalog != nil {
		f.Name, f.Endpoints = v.Catalog.Name, v.Catalog.Endpoints
	}
	f.Withdrawn = v.Withdrawal != nil && v.Withdrawal.Scope == record.ScopeAll
	if err := n.saveFollows(); err != nil {
		return nil, err
	}
	cp := *f
	return &cp, nil
}

// Unfollow stops following an artist.
func (n *Node) Unfollow(artist string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.follows[artist] == nil {
		return sol.Errorf("not_found", "not following that artist")
	}
	delete(n.follows, artist)
	return n.saveFollows()
}

// FollowView is a follow with its newest catalog.
type FollowView struct {
	Follow
	Catalog *record.Catalog `json:"catalog,omitempty"`
}

// Follows lists follows, newest catalog included.
func (n *Node) Follows() []FollowView {
	n.mu.Lock()
	defer n.mu.Unlock()
	out := []FollowView{}
	for a, f := range n.follows {
		fv := FollowView{Follow: *f}
		if v := n.knownLocked(a); v != nil && v.Catalog != nil {
			fv.Catalog = v.Catalog
		}
		out = append(out, fv)
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out
}

// RefreshFollows refreshes every follow, one at a time (bounded network use).
func (n *Node) RefreshFollows(ctx context.Context) map[string]string {
	n.mu.Lock()
	var list []string
	for a := range n.follows {
		list = append(list, a)
	}
	n.mu.Unlock()
	out := map[string]string{}
	for _, a := range list {
		if ctx.Err() != nil {
			break
		}
		if _, err := n.Refresh(ctx, a); err != nil {
			out[a] = err.Error()
		} else {
			out[a] = "ok"
		}
	}
	return out
}

// SaveTrack adds a track to the library.
func (n *Node) SaveTrack(artist, track string) (*LibraryItem, error) {
	v := n.known(artist)
	if v == nil || v.Catalog == nil {
		return nil, sol.Errorf("not_found", "unknown artist")
	}
	var t *record.Track
	for i := range v.Catalog.Tracks {
		if v.Catalog.Tracks[i].ID == track {
			t = &v.Catalog.Tracks[i]
		}
	}
	if t == nil {
		return nil, sol.Errorf("not_found", "no such track in the artist's catalog")
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, it := range n.library {
		if it.Artist == artist && it.Track == track {
			if it.LocalImport {
				return nil, sol.Errorf("conflict", "remove the private local entry before saving the published variant")
			}
			cp := it
			return &cp, nil
		}
	}
	if len(n.library) >= 5000 {
		return nil, sol.Errorf("bad_request", "library is full (5000 tracks)")
	}
	it := LibraryItem{Artist: artist, Track: track, Title: t.Title, Name: v.Catalog.Name, Added: n.now().UTC()}
	n.library = append(n.library, it)
	return &it, n.saveLibrary()
}

// SaveLocalImport adds a track already stored privately in Studio. It never
// publishes, fetches media, promotes a draft, or impersonates a remote artist.
func (n *Node) SaveLocalImport(id string, dry bool) (*LibraryItem, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	t, _ := n.findTrack(id)
	if t == nil {
		return nil, sol.Errorf("not_found", "no such local Studio track")
	}
	artist := n.key.ID()
	for _, old := range n.library {
		if old.Artist == artist && old.Track == id {
			item := old
			if !item.LocalImport {
				return nil, sol.Errorf("conflict", "remove the saved published entry before adding the private local import")
			}
			return &item, nil
		}
	}
	if len(n.library) >= 5000 {
		return nil, sol.Errorf("bad_request", "library is full (5000 tracks)")
	}
	it := LibraryItem{Artist: artist, Track: id, Title: t.Title, Name: n.creator.Name, Added: n.now().UTC(), LocalImport: true}
	if !dry {
		n.library = append(n.library, it)
		if err := n.saveLibrary(); err != nil {
			n.library = n.library[:len(n.library)-1]
			return nil, err
		}
	}
	return &it, nil
}

// EditLibraryMetadata updates private labels on one saved artist/track pair.
// These labels do not change the signed catalog, publisher or playback source.
func (n *Node) EditLibraryMetadata(artist, track, album string, number int, dry bool) (*LibraryItem, error) {
	if number < 0 || number > 999 || (album == "" && number != 0) {
		return nil, sol.Errorf("bad_request", "track number must be between 1 and 999 inside a named album, or left blank")
	}
	if err := record.ValidateText("album", album, 0, 120, false); err != nil {
		return nil, sol.Errorf("bad_request", err.Error())
	}
	album = strings.TrimSpace(album)
	if album == "" && number != 0 {
		return nil, sol.Errorf("bad_request", "name the album before adding a track number")
	}
	// A saved file: the labels change in the library and inside the file.
	if artist == n.ArtistID() {
		if lt := n.localByID(track); lt != nil {
			it := &LibraryItem{Artist: artist, Track: track, Title: lt.Title, Name: lt.Artist, Album: album, TrackNumber: number, LocalImport: true}
			if dry {
				return it, nil
			}
			n.editLocal(track, func(l *LocalTrack) bool { l.Album, l.TrackNumber = album, number; return true })
			n.rewriteFileTags(track)
			return it, nil
		}
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	for i, old := range n.library {
		if old.Artist != artist || old.Track != track {
			continue
		}
		updated := old
		updated.Album, updated.TrackNumber = album, number
		if dry {
			return &updated, nil
		}
		n.library[i] = updated
		if err := n.saveLibrary(); err != nil {
			n.library[i] = old
			return nil, err
		}
		return &updated, nil
	}
	return nil, sol.Errorf("not_found", "not in library")
}

// RemoveTrack removes a library item. An imported file is forgotten but stays on disk.
func (n *Node) RemoveTrack(artist, track string) error {
	if artist == n.ArtistID() && n.localByID(track) != nil {
		return n.RemoveLocal(track)
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	for i, it := range n.library {
		if it.Artist == artist && it.Track == track {
			n.library = append(n.library[:i], n.library[i+1:]...)
			return n.saveLibrary()
		}
	}
	return sol.Errorf("not_found", "not in library")
}

// LibraryView is a saved track with whether it is still published.
type LibraryView struct {
	Quality media.Quality `json:"quality,omitzero"`
	LibraryItem
	Available bool `json:"available"`
	// Elsewhere marks a library song whose file is on my other devices, not this one.
	Elsewhere      bool          `json:"elsewhere,omitempty"`
	VerifiedOnHost bool          `json:"verified_on_host"`
	OwnSource      bool          `json:"own_source"`
	Track          *record.Track `json:"track_record,omitempty"`
	// KeptPath is where a verified copy sits in the library folder (relative).
	KeptPath string `json:"kept_path,omitempty"`
	// LocalFile marks an audio file imported into the library folder (unverified labels).
	LocalFile bool   `json:"local_file,omitempty"`
	Source    string `json:"source,omitempty"`
	// Aliases are other sources that play as this file (LocalTrack.Aliases).
	Aliases []string `json:"aliases,omitempty"`
	// Recording links a saved file to its music index song.
	Recording string `json:"recording,omitempty"`
	// IndexArtist and IndexAlbum are the music index pages for a saved file, when known.
	IndexArtist string `json:"artist_id,omitempty"`
	IndexAlbum  string `json:"album_id,omitempty"`
	// AlbumArtist and Year are a saved file's (LocalTrack).
	AlbumArtist string `json:"album_artist,omitempty"`
	Year        int    `json:"year,omitempty"`
	Upload      bool   `json:"upload,omitempty"`
	// Artwork is the catalog's artwork, for tracks without their own.
	Artwork *record.Media `json:"artwork,omitempty"`
}

// Library lists saved tracks, newest first.
func (n *Node) Library() []LibraryView {
	locals := n.Locals()
	indexed := map[string][2]string{}
	for _, lt := range locals {
		if lt.Recording != "" {
			if s := n.indexSong(lt.Recording); s != nil {
				indexed[lt.ID] = [2]string{s.ArtistID, s.AlbumID}
			}
		}
	}
	root := n.LibraryDir()
	keptByHash := map[string]string{}
	qualities := map[string]media.Quality{}
	lf := n.folder()
	lf.mu.Lock()
	for h, k := range lf.kept {
		// A kept copy counts only while it is still a regular file of the signed size; playing
		// re-hashes it whenever its modification time changes.
		if info, err := os.Lstat(filepath.Join(root, k.Path)); err == nil && info.Mode().IsRegular() && info.Size() == k.Size {
			keptByHash[h] = k.Path
			qualities[h] = k.Quality
		}
	}
	lf.mu.Unlock()
	n.mu.Lock()
	defer n.mu.Unlock()
	out := []LibraryView{}
	for i := len(locals) - 1; i >= 0; i-- {
		lt := locals[i]
		lv := LibraryView{LibraryItem: LibraryItem{Artist: n.key.ID(), Track: lt.ID, Title: lt.Title, Name: lt.Artist, Added: lt.Added,
			Album: lt.Album, TrackNumber: lt.TrackNumber, LocalImport: true, Liked: lt.Liked, LikedAt: lt.LikedAt}, Quality: lt.Quality, LocalFile: true, Source: lt.Source, Aliases: lt.Aliases, KeptPath: lt.Path, Recording: lt.Recording,
			IndexArtist: indexed[lt.ID][0], IndexAlbum: indexed[lt.ID][1], AlbumArtist: lt.AlbumArtist, Year: lt.Year, Upload: lt.Upload}
		info, err := os.Lstat(filepath.Join(root, lt.Path))
		here := err == nil && info.Size() == lt.Size
		// Not on this device, but in Sol Drive: it plays from my other devices.
		if here || (n.sol != nil && os.IsNotExist(err)) {
			lv.Available, lv.Elsewhere = true, !here
			lv.Track = &record.Track{ID: lt.ID, Title: lt.Title, DurationMS: lt.DurationMS, Artwork: lt.Artwork,
				Media: record.Media{Hash: lt.Hash, Type: lt.Type, Size: lt.Size}}
		}
		out = append(out, lv)
	}
	defer func() {
		for i := range out {
			if out[i].Track != nil && !out[i].LocalFile {
				out[i].KeptPath = keptByHash[out[i].Track.Media.Hash]
				if out[i].KeptPath != "" {
					out[i].VerifiedOnHost = true
					out[i].Quality = qualities[out[i].Track.Media.Hash]
				}
			}
		}
	}()
	for i := len(n.library) - 1; i >= 0; i-- {
		it := n.library[i]
		lv := LibraryView{LibraryItem: it}
		if it.LocalImport {
			if it.Artist == n.key.ID() {
				if t, _ := n.findTrack(it.Track); t != nil {
					lv.Title = t.Title
					lv.Quality = t.Quality
					lv.Track = &record.Track{ID: t.ID, Title: t.Title, Media: t.Media, DurationMS: t.DurationMS, Credits: t.Credits, Artwork: t.Artwork}
					lv.Artwork = n.creator.Artwork
					lv.Available, lv.OwnSource = true, true
				}
			}
			out = append(out, lv)
			continue
		}
		if v := n.knownLocked(it.Artist); v != nil && v.Catalog != nil {
			for j := range v.Catalog.Tracks {
				if v.Catalog.Tracks[j].ID == it.Track {
					t := v.Catalog.Tracks[j]
					lv.Track, lv.Available = &t, true
					lv.Artwork = v.Catalog.Artwork
					lv.OwnSource = it.Artist == n.key.ID()
					if !lv.OwnSource {
						_, bad := n.bad[t.Media.Hash]
						lv.VerifiedOnHost = !bad && n.cacheHasMedia(t.Media)
					}
				}
			}
		}
		out = append(out, lv)
	}
	return out
}

// errText turns a netx refusal into a readable reason.
func errText(err error) string {
	var se *netx.StatusError
	if errors.As(err, &se) {
		return fmt.Sprintf("%d %s", se.Code, se.Message)
	}
	return err.Error()
}
