package node

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/apv022/ares/internal/media"
	"github.com/apv022/ares/internal/record"
	"github.com/apv022/ares/internal/store"
	"github.com/apv022/sol/sdk/go/sol"
)

// Visibility of a track. A draft is private; a published track is in the signed catalog the
// media listener serves. Whether indexes may list the catalog is the separate Discoverable opt-in.
const (
	Draft     = "draft"
	Published = "published"
)

// Track is a creator's track as kept locally (draft or published).
type Track struct {
	Quality        media.Quality   `json:"quality,omitzero"`
	ID             string          `json:"id"`
	Title          string          `json:"title"`
	Credits        []record.Credit `json:"credits,omitempty"`
	Rights         string          `json:"rights,omitempty"`
	Media          record.Media    `json:"media"`
	DurationMS     int64           `json:"duration_ms,omitempty"`
	Artwork        *record.Media   `json:"artwork,omitempty"`
	Visibility     string          `json:"visibility"`
	FileName       string          `json:"file_name,omitempty"`
	Uploaded       time.Time       `json:"uploaded"`
	TagSuggestions *media.FLACTags `json:"tag_suggestions,omitempty"`
	Acquired       string          `json:"acquired,omitempty"`
}

// Submission is the outcome of sending my record to one index.
type Submission struct {
	Seq   int64     `json:"seq"`
	At    time.Time `json:"at"`
	Error string    `json:"error,omitempty"`
}

// Creator is my artist profile, tracks and what is published (creator.json).
type Creator struct {
	Catalog      string        `json:"catalog"`
	Name         string        `json:"name"`
	Bio          string        `json:"bio,omitempty"`
	Artwork      *record.Media `json:"artwork,omitempty"`
	Tracks       []*Track      `json:"tracks"`
	Endpoints    []string      `json:"endpoints"`
	Mirrors      []string      `json:"mirrors,omitempty"`
	Discoverable bool          `json:"discoverable"`
	// Seq is the highest seq I have signed (catalog or withdrawal).
	Seq int64 `json:"seq"`
	// Published is the record the media listener serves (a catalog or an all-scope withdrawal).
	Published   json.RawMessage        `json:"published,omitempty"`
	PublishedAt time.Time              `json:"published_at,omitempty"`
	Submitted   map[string]*Submission `json:"submitted,omitempty"`
	// Listed is true while some index may hold a discoverable catalog of mine, so turning
	// Discoverable off also signs and sends a discovery withdrawal.
	Listed bool `json:"listed,omitempty"`
	// ArtPool is uploaded artwork that tracks or the profile may refer to by hash.
	ArtPool []record.Media `json:"art_pool,omitempty"`
}

func (n *Node) findTrack(id string) (*Track, int) {
	for i, t := range n.creator.Tracks {
		if t.ID == id {
			return t, i
		}
	}
	return nil, -1
}

// TrackInput is the metadata a creator edits.
type TrackInput struct {
	ID         string          `json:"id,omitempty"`
	Title      *string         `json:"title,omitempty"`
	Credits    []record.Credit `json:"credits,omitempty"`
	Rights     *string         `json:"rights,omitempty"`
	Visibility *string         `json:"visibility,omitempty"`
	Artwork    *string         `json:"artwork,omitempty"` // a hash from UploadArtwork, or "" to clear
}

func validateCredits(cs []record.Credit) error {
	if len(cs) > record.MaxCredits {
		return fmt.Errorf("at most %d credits", record.MaxCredits)
	}
	for _, c := range cs {
		if err := record.ValidateText("credit name", c.Name, 1, 100, false); err != nil {
			return err
		}
		if err := record.ValidateText("credit role", c.Role, 1, 40, false); err != nil {
			return err
		}
	}
	return nil
}

// UploadAudio validates and stores an audio file as a new draft track. The type comes from the
// bytes; the file name is only a display hint and the default title.
func (n *Node) UploadAudio(ctx context.Context, r io.Reader, fileName string) (*Track, error) {
	return n.uploadAudio(ctx, r, fileName, "")
}

func (n *Node) uploadAudio(ctx context.Context, r io.Reader, fileName, source string) (*Track, error) {
	n.mu.Lock()
	max := int64(n.cfg.MaxUploadMB) << 20
	n.mu.Unlock()
	if max <= 0 || max > record.MaxMediaBytes {
		max = record.MaxMediaBytes
	}
	head := make([]byte, 64)
	hn, err := io.ReadFull(r, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, sol.Errorf("bad_request", "empty upload")
	}
	head = head[:hn]
	typ, err := media.SniffAudio(head)
	if err != nil {
		return nil, sol.Errorf("bad_request", "not an audio file Ares accepts (MP3, Ogg Opus/Vorbis, FLAC, WAV, M4A)")
	}
	if source != "" && !keepFormatOK(n.Config().KeepFormat, typ) {
		return nil, sol.Errorf("bad_request", "not a supported source lossless format")
	}
	name := store.SafeName(fileName)
	// Validate a bounded, private completed file before admitting it to Sol blobs.
	stage, err := os.CreateTemp(n.dir, ".audio-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(stage.Name())
	defer stage.Close()
	length, err := io.Copy(stage, io.LimitReader(io.MultiReader(bytes.NewReader(head), r), max+1))
	if err != nil {
		return nil, err
	}
	if length > max {
		return nil, sol.Errorf("bad_request", "audio exceeds upload limit")
	}
	quality, err := media.Inspect(typ, stage, length)
	if err != nil {
		return nil, sol.Errorf("bad_request", "unsupported or incomplete audio; video is not accepted")
	}
	if _, err := stage.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	hash, size, err := n.blobs.Put(ctx, stage, name, max)
	if errors.Is(err, store.ErrTooLarge) {
		return nil, sol.Errorf("bad_request", fmt.Sprintf("file larger than %d MB", max>>20))
	}
	if err != nil {
		return nil, err
	}
	var suggestions *media.FLACTags
	if typ == "audio/flac" {
		if _, err := stage.Seek(0, io.SeekStart); err == nil {
			if tags, err := media.ReadFLACTags(stage); err == nil && tags != (media.FLACTags{}) {
				suggestions = &tags
			}
		}
	}
	title := strings.TrimSuffix(name, media.Extension(typ))
	if i := strings.LastIndexByte(title, '.'); i > 0 {
		title = title[:i]
	}
	title = strings.TrimSpace(title)
	if record.ValidateText("title", title, 1, 200, false) != nil {
		title = "Untitled"
	}
	t := &Track{ID: record.NewTrackID(), Title: title, Media: record.Media{Hash: hash, Type: typ, Size: size},
		DurationMS: quality.Duration, Quality: quality, Visibility: Draft, FileName: name, TagSuggestions: suggestions, Uploaded: n.now().UTC(), Acquired: source}
	n.mu.Lock()
	defer n.mu.Unlock()
	if source != "" {
		for _, old := range n.creator.Tracks {
			if old.Media.Hash == hash {
				return nil, nil
			}
		}
	}
	n.creator.Tracks = append(n.creator.Tracks, t)
	if err := n.saveCreator(); err != nil {
		n.creator.Tracks = n.creator.Tracks[:len(n.creator.Tracks)-1]
		return nil, err
	}
	cp := *t
	return &cp, nil
}

// AddTrackFromBlob makes a draft from audio already stored as a Sol blob (the Sol action path,
// where the UI or agent uploaded with PUT /v1/blobs).
func (n *Node) AddTrackFromBlob(ctx context.Context, hash, fileName string) (*Track, error) {
	if !record.ValidHash(hash) {
		return nil, sol.Errorf("bad_request", "blob must be a sha256: hash")
	}
	f, _, err := n.blobs.Open(ctx, hash)
	if err != nil {
		return nil, sol.Errorf("not_found", "no such blob")
	}
	defer f.Close()
	return n.UploadAudio(ctx, f, fileName)
}

// UploadArtwork validates and stores a PNG or JPEG and returns its media description.
func (n *Node) UploadArtwork(ctx context.Context, r io.Reader, fileName string) (record.Media, error) {
	data, err := io.ReadAll(io.LimitReader(r, record.MaxArtBytes+1))
	if err != nil {
		return record.Media{}, err
	}
	if len(data) > record.MaxArtBytes {
		return record.Media{}, sol.Errorf("bad_request", "artwork larger than 4 MB")
	}
	typ, err := media.SniffImage(bytes.NewReader(data))
	if err != nil {
		return record.Media{}, sol.Errorf("bad_request", "artwork must be a PNG or JPEG: "+err.Error())
	}
	hash, size, err := n.blobs.Put(ctx, bytes.NewReader(data), store.SafeName(fileName), record.MaxArtBytes)
	if err != nil {
		return record.Media{}, err
	}
	m := record.Media{Hash: hash, Type: typ, Size: size}
	n.mu.Lock()
	defer n.mu.Unlock()
	n.rememberArt(m)
	return m, n.saveCreator()
}

// artPool remembers uploaded artwork so a later edit can refer to it by hash.
func (n *Node) rememberArt(m record.Media) {
	for _, a := range n.creator.artPool() {
		if a.Hash == m.Hash {
			return
		}
	}
	n.creator.ArtPool = append(n.creator.ArtPool, m)
	if len(n.creator.ArtPool) > 200 {
		n.creator.ArtPool = n.creator.ArtPool[len(n.creator.ArtPool)-200:]
	}
}

func (c *Creator) artPool() []record.Media { return c.ArtPool }

func (n *Node) artByHash(h string) (*record.Media, error) {
	if h == "" {
		return nil, nil
	}
	for _, a := range n.creator.ArtPool {
		if a.Hash == h {
			m := a
			return &m, nil
		}
	}
	return nil, sol.Errorf("bad_request", "unknown artwork; upload it first")
}

// UpdateTrack edits a track's metadata or visibility. Nothing public changes until Publish.
func (n *Node) UpdateTrack(in TrackInput) (*Track, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	t, _ := n.findTrack(in.ID)
	if t == nil {
		return nil, sol.Errorf("not_found", "no such track")
	}
	next := *t
	if in.Title != nil {
		if err := record.ValidateText("title", *in.Title, 1, 200, false); err != nil {
			return nil, sol.Errorf("bad_request", err.Error())
		}
		next.Title = strings.TrimSpace(*in.Title)
	}
	if in.Credits != nil {
		if err := validateCredits(in.Credits); err != nil {
			return nil, sol.Errorf("bad_request", err.Error())
		}
		next.Credits = in.Credits
	}
	if in.Rights != nil {
		if err := record.ValidateText("rights", *in.Rights, 0, 500, true); err != nil {
			return nil, sol.Errorf("bad_request", err.Error())
		}
		next.Rights = *in.Rights
	}
	if in.Visibility != nil {
		if *in.Visibility != Draft && *in.Visibility != Published {
			return nil, sol.Errorf("bad_request", "visibility is draft or published")
		}
		next.Visibility = *in.Visibility
	}
	if in.Artwork != nil {
		a, err := n.artByHash(*in.Artwork)
		if err != nil {
			return nil, err
		}
		next.Artwork = a
	}
	if next.Acquired != "" && next.Visibility == Published && strings.TrimSpace(next.Rights) == "" {
		return nil, sol.Errorf("bad_request", "record the redistribution permission before including an imported draft")
	}
	*t = next
	if err := n.saveCreator(); err != nil {
		return nil, err
	}
	cp := *t
	return &cp, nil
}

// DeleteTrack removes a track locally. If it was published it stays public until the next
// Publish (which drops it); its media is deleted once nothing refers to it.
func (n *Node) DeleteTrack(ctx context.Context, id string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	t, i := n.findTrack(id)
	if t == nil {
		return sol.Errorf("not_found", "no such track")
	}
	n.creator.Tracks = append(n.creator.Tracks[:i], n.creator.Tracks[i+1:]...)
	if err := n.saveCreator(); err != nil {
		return err
	}
	n.gcMediaLocked(t.Media.Hash)
	return nil
}

func (n *Node) gcMediaLocked(hash string) {
	if n.referencedLocked(hash) {
		return
	}
	if d, ok := n.blobs.(store.Disk); ok {
		_ = d.Delete(hash)
	} else if n.sol != nil {
		_ = n.sol.Unpin(context.Background(), []string{hash})
	}
}

func (n *Node) referencedLocked(hash string) bool {
	for _, t := range n.creator.Tracks {
		if t.Media.Hash == hash {
			return true
		}
	}
	if v := n.servedLocked(); v != nil && v.Catalog != nil {
		return catalogHas(v.Catalog, hash)
	}
	return false
}

func catalogHas(c *record.Catalog, hash string) bool {
	if c.Artwork != nil && c.Artwork.Hash == hash {
		return true
	}
	for _, t := range c.Tracks {
		if t.Media.Hash == hash || (t.Artwork != nil && t.Artwork.Hash == hash) {
			return true
		}
	}
	return false
}

// ProfileInput edits the artist profile and where the catalog is served.
type ProfileInput struct {
	Name         *string  `json:"name,omitempty"`
	Bio          *string  `json:"bio,omitempty"`
	Artwork      *string  `json:"artwork,omitempty"`
	Endpoints    []string `json:"endpoints,omitempty"`
	Mirrors      []string `json:"mirrors,omitempty"`
	Discoverable *bool    `json:"discoverable,omitempty"`
}

// SetProfile edits the profile. Like tracks, it takes effect publicly on the next Publish.
func (n *Node) SetProfile(in ProfileInput) (Creator, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	c := n.creator
	if in.Name != nil {
		if err := record.ValidateText("name", *in.Name, 1, 100, false); err != nil {
			return Creator{}, sol.Errorf("bad_request", err.Error())
		}
		c.Name = strings.TrimSpace(*in.Name)
	}
	if in.Bio != nil {
		if err := record.ValidateText("bio", *in.Bio, 0, 2000, true); err != nil {
			return Creator{}, sol.Errorf("bad_request", err.Error())
		}
		c.Bio = *in.Bio
	}
	if in.Artwork != nil {
		a, err := n.artByHash(*in.Artwork)
		if err != nil {
			return Creator{}, err
		}
		c.Artwork = a
	}
	norm := func(list []string, max int) ([]string, error) {
		if len(list) > max {
			return nil, sol.Errorf("bad_request", fmt.Sprintf("at most %d", max))
		}
		var out []string
		for _, e := range list {
			e = strings.TrimSpace(e)
			if e == "" {
				continue
			}
			if !strings.Contains(e, "://") {
				e = "http://" + e
			}
			e = record.NormalizeEndpoint(e)
			if err := record.ValidateEndpoint(e); err != nil {
				return nil, sol.Errorf("bad_request", err.Error())
			}
			out = append(out, e)
		}
		return out, nil
	}
	if in.Endpoints != nil {
		eps, err := norm(in.Endpoints, record.MaxEndpoints)
		if err != nil {
			return Creator{}, err
		}
		c.Endpoints = eps
	}
	if in.Mirrors != nil {
		ms, err := norm(in.Mirrors, record.MaxMirrors)
		if err != nil {
			return Creator{}, err
		}
		c.Mirrors = ms
	}
	if in.Discoverable != nil {
		c.Discoverable = *in.Discoverable
	}
	n.creator = c
	if err := n.saveCreator(); err != nil {
		return Creator{}, err
	}
	return n.creatorCopyLocked(), nil
}

func (n *Node) creatorCopyLocked() Creator {
	c := n.creator
	c.Tracks = nil
	for _, t := range n.creator.Tracks {
		cp := *t
		c.Tracks = append(c.Tracks, &cp)
	}
	return c
}

// CreatorState returns my profile and tracks.
func (n *Node) CreatorState() Creator {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.creatorCopyLocked()
}

// PublishResult reports a publish.
type PublishResult struct {
	Seq          int64               `json:"seq"`
	Artist       string              `json:"artist"`
	Tracks       int                 `json:"tracks"`
	Endpoints    []string            `json:"endpoints"`
	Discoverable bool                `json:"discoverable"`
	Links        []string            `json:"links"`
	Submitted    map[string]string   `json:"submitted,omitempty"`
	DryRun       bool                `json:"dry_run,omitempty"`
	Record       json.RawMessage     `json:"record,omitempty"`
	Warnings     []string            `json:"warnings,omitempty"`
	Feed         string              `json:"feed,omitempty"`
	TrackLinks   map[string][]string `json:"track_links,omitempty"`
}

// Publish signs a new catalog from the published tracks and the profile and makes it the one
// the media listener serves, in one write. When the catalog is discoverable it is then sent to
// the configured indexes; when it no longer is, a discovery withdrawal is sent instead.
func (n *Node) Publish(ctx context.Context, dryRun bool) (*PublishResult, error) {
	n.mu.Lock()
	c := n.creator
	if strings.TrimSpace(c.Name) == "" {
		n.mu.Unlock()
		return nil, sol.Errorf("bad_request", "set an artist name first (ares profile --name)")
	}
	cat := &record.Catalog{Type: record.TypeCatalog, V: 1, Artist: n.key.ID(), Catalog: c.Catalog,
		Seq: record.NextSeq(c.Seq, n.now()), Time: n.now().Unix(), Name: c.Name, Bio: c.Bio, Artwork: c.Artwork,
		Endpoints: c.Endpoints, Mirrors: c.Mirrors, Discoverable: c.Discoverable, Tracks: []record.Track{}}
	if cat.Endpoints == nil {
		cat.Endpoints = []string{}
	}
	var warnings []string
	for _, t := range c.Tracks {
		if t.Visibility != Published {
			continue
		}
		if t.Acquired != "" && strings.TrimSpace(t.Rights) == "" {
			n.mu.Unlock()
			return nil, sol.Errorf("bad_request", "record redistribution permission for "+t.Title)
		}
		if !n.blobs.Has(ctx, t.Media.Hash) {
			n.mu.Unlock()
			return nil, sol.Errorf("unavailable", "media for "+t.Title+" is missing")
		}
		cat.Tracks = append(cat.Tracks, record.Track{ID: t.ID, Title: t.Title, Credits: t.Credits,
			DurationMS: t.DurationMS, Media: t.Media, Artwork: t.Artwork, Rights: t.Rights})
	}
	if len(cat.Tracks) > 0 && len(cat.Endpoints) == 0 && len(cat.Mirrors) == 0 {
		n.mu.Unlock()
		return nil, sol.Errorf("bad_request", "add an endpoint first: the onion address of your media listener (ares onion, or ares profile --endpoint)")
	}
	if len(cat.Endpoints) == 0 {
		warnings = append(warnings, "no endpoint: followers cannot fetch this catalog yet")
	}
	env, err := record.Sign(n.key, cat)
	if err != nil {
		n.mu.Unlock()
		return nil, sol.Errorf("bad_request", err.Error())
	}
	res := &PublishResult{Seq: cat.Seq, Artist: cat.Artist, Tracks: len(cat.Tracks), Endpoints: cat.Endpoints,
		Discoverable: cat.Discoverable, DryRun: dryRun, Warnings: warnings, Record: env.Marshal()}
	res.Links, res.TrackLinks = shareLinks(cat)
	if dryRun {
		n.mu.Unlock()
		return res, nil
	}
	wasListed := n.creator.Listed
	n.creator.Seq = cat.Seq
	n.creator.Published = env.Marshal()
	n.creator.PublishedAt = n.now().UTC()
	if err := n.saveCreator(); err != nil {
		n.mu.Unlock()
		return nil, err
	}
	indexes := n.indexURLsLocked()
	n.mu.Unlock()
	n.logf("ares: published catalog seq %d with %d tracks", cat.Seq, len(cat.Tracks))
	n.appendSolFeed(ctx, env)
	switch {
	case cat.Discoverable && len(indexes) > 0:
		res.Submitted = n.submitAll(ctx, env, indexes)
		n.mu.Lock()
		n.creator.Listed = true
		_ = n.saveCreator()
		n.mu.Unlock()
	case !cat.Discoverable && wasListed:
		w, err := n.signWithdrawal(record.ScopeDiscovery, "")
		if err == nil {
			res.Submitted = n.submitAll(ctx, w, indexes)
			n.mu.Lock()
			n.creator.Listed = false
			_ = n.saveCreator()
			n.mu.Unlock()
		}
	}
	return res, nil
}

func (n *Node) signWithdrawal(scope, reason string) (record.Envelope, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	w := &record.Withdrawal{Type: record.TypeWithdrawal, V: 1, Artist: n.key.ID(),
		Seq: record.NextSeq(n.creator.Seq, n.now()), Time: n.now().Unix(), Scope: scope, Reason: reason}
	env, err := record.Sign(n.key, w)
	if err != nil {
		return record.Envelope{}, err
	}
	n.creator.Seq = w.Seq
	if scope == record.ScopeAll {
		n.creator.Published = env.Marshal()
		n.creator.PublishedAt = n.now().UTC()
	}
	return env, n.saveCreator()
}

// Withdraw signs a withdrawal. ScopeAll stops the media listener serving the catalog and its
// media, and tells followers and indexes; ScopeDiscovery only asks indexes to delist. Both are
// sent to every configured index (and to the Sol feed for my other devices).
func (n *Node) Withdraw(ctx context.Context, scope, reason string) (map[string]any, error) {
	if scope == "" {
		scope = record.ScopeAll
	}
	if scope != record.ScopeAll && scope != record.ScopeDiscovery {
		return nil, sol.Errorf("bad_request", "scope is all or discovery")
	}
	if err := record.ValidateText("reason", reason, 0, 500, false); err != nil {
		return nil, sol.Errorf("bad_request", err.Error())
	}
	env, err := n.signWithdrawal(scope, reason)
	if err != nil {
		return nil, err
	}
	n.mu.Lock()
	indexes := n.indexURLsLocked()
	n.creator.Listed = false
	if scope == record.ScopeDiscovery {
		n.creator.Discoverable = false
	}
	_ = n.saveCreator()
	seq := n.creator.Seq
	n.mu.Unlock()
	if scope == record.ScopeAll {
		n.appendSolFeed(ctx, env)
	}
	sub := n.submitAll(ctx, env, indexes)
	return map[string]any{"scope": scope, "seq": seq, "submitted": sub}, nil
}

// indexURLsLocked is where my records are submitted: the indexes I search (when discovery is
// on), plus my own index when this node runs one.
func (n *Node) indexURLsLocked() []string {
	var out []string
	if n.cfg.Discovery {
		for _, ix := range n.cfg.Indexes {
			out = append(out, ix.URL)
		}
	}
	return out
}

// submitAll sends env to each index and records the outcome. It also feeds the local index when
// this node runs one.
func (n *Node) submitAll(ctx context.Context, env record.Envelope, indexes []string) map[string]string {
	out := map[string]string{}
	if n.Config().index() {
		if _, err := n.index.Accept(env.Marshal(), "self"); err != nil {
			out["self"] = err.Error()
		} else {
			out["self"] = "ok"
		}
	}
	pol, cl := n.currentPolicy()
	for _, u := range indexes {
		cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
		_, err := pol.Post(cctx, cl, u+"/ares/v1/index/submit", env.Marshal(), 64<<10)
		cancel()
		v, _ := record.Verify(env, n.now())
		s := &Submission{At: n.now().UTC()}
		if v != nil {
			s.Seq = v.Seq
		}
		if err != nil {
			s.Error = err.Error()
			out[u] = err.Error()
		} else {
			out[u] = "ok"
		}
		n.mu.Lock()
		if n.creator.Submitted == nil {
			n.creator.Submitted = map[string]*Submission{}
		}
		n.creator.Submitted[u] = s
		_ = n.saveCreator()
		n.mu.Unlock()
	}
	return out
}

// Submit sends my currently published record to one index (or all configured ones).
func (n *Node) Submit(ctx context.Context, index string) (map[string]string, error) {
	n.mu.Lock()
	pub := n.creator.Published
	targets := n.indexURLsLocked()
	n.mu.Unlock()
	if len(pub) == 0 {
		return nil, sol.Errorf("bad_request", "nothing published yet")
	}
	env, err := record.Parse(pub)
	if err != nil {
		return nil, err
	}
	if index != "" {
		u, err := normalizeIndexURL(index)
		if err != nil {
			return nil, sol.Errorf("bad_request", err.Error())
		}
		targets = []string{u}
	}
	if len(targets) == 0 && !n.Config().index() {
		return nil, sol.Errorf("bad_request", "no index to submit to (discovery is off or the list is empty)")
	}
	return n.submitAll(ctx, env, targets), nil
}

// servedLocked is the record the media listener serves: my latest published record, or a newer
// one another of my devices published (seen on my Sol feed).
func (n *Node) servedLocked() *record.Verified {
	var mine *record.Verified
	if len(n.creator.Published) > 0 {
		mine, _ = record.ParseVerify(n.creator.Published, n.now())
	}
	if n.hosted != nil && (mine == nil || n.hosted.Seq > mine.Seq) {
		return n.hosted
	}
	return mine
}

// Served returns the record the media listener serves, or nil.
func (n *Node) Served() *record.Verified {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.servedLocked()
}

// shareLinks returns the catalog's public page per endpoint and each track's page.
func shareLinks(c *record.Catalog) ([]string, map[string][]string) {
	var links []string
	tl := map[string][]string{}
	for _, e := range c.Endpoints {
		links = append(links, e+"/")
		for _, t := range c.Tracks {
			tl[t.ID] = append(tl[t.ID], e+"/t/"+t.ID)
		}
	}
	return links, tl
}

// ShareLinks returns the public links of what is currently published.
func (n *Node) ShareLinks() map[string]any {
	v := n.Served()
	if v == nil || v.Catalog == nil {
		return map[string]any{"links": []string{}, "tracks": map[string][]string{}, "published": false}
	}
	links, tl := shareLinks(v.Catalog)
	type trackLink struct {
		ID    string   `json:"id"`
		Title string   `json:"title"`
		Links []string `json:"links"`
	}
	var tracks []trackLink
	for _, t := range v.Catalog.Tracks {
		tracks = append(tracks, trackLink{t.ID, t.Title, tl[t.ID]})
	}
	sort.SliceStable(tracks, func(i, j int) bool { return false })
	return map[string]any{"links": links, "tracks": tracks, "published": true, "seq": v.Seq, "artist": v.Artist}
}
