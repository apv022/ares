package node

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/apv022/ares/internal/record"
)

const mirrorMaxAge = 24 * time.Hour

// Mirror serves only a pinned artist who explicitly nominates this mirror in a signed
// catalog. Nothing is served until all media in a revision has passed hash verification.
type Mirror struct {
	node                    *Node
	origin, artist, address string
	mu                      sync.RWMutex
	syncMu                  sync.Mutex
	snapshot                *record.Verified
	lastSuccess             time.Time
}

func NewMirror(n *Node, origin, artist, address string) (*Mirror, error) {
	if !record.ValidArtistID(artist) {
		return nil, errors.New("mirror needs the pinned artist key")
	}
	pol, _ := n.currentPolicy()
	o, err := normalizeIndexURL(origin)
	if err != nil {
		return nil, err
	}
	a, err := normalizeIndexURL(address)
	if err != nil {
		return nil, err
	}
	if a == o {
		return nil, errors.New("origin and mirror addresses must differ")
	}
	if err := pol.Check(o); err != nil {
		return nil, err
	}
	if err := pol.Check(a); err != nil {
		return nil, err
	}
	return &Mirror{node: n, origin: o, artist: artist, address: a}, nil
}

// Refresh reads the signed revision from the configured origin, then verifies every blob.
func (m *Mirror) Refresh(ctx context.Context) error {
	m.syncMu.Lock()
	defer m.syncMu.Unlock()
	n := m.node
	pol, client := n.currentPolicy()
	raw, err := pol.Get(ctx, client, m.origin+"/ares/v1/catalog", record.MaxRecordBytes)
	if err != nil {
		return err
	}
	v, err := record.ParseVerify(raw, n.now())
	if err != nil {
		return err
	}
	if v.Artist != m.artist {
		return errors.New("origin did not answer with the pinned artist")
	}
	if _, err := n.ingest(raw, m.origin); err != nil {
		return err
	}
	set := func(v *record.Verified) {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.snapshot, m.lastSuccess = v, n.now()
	}
	if v.Withdrawal != nil && v.Withdrawal.Scope == record.ScopeDiscovery {
		return nil
	}
	if v.Catalog == nil || !contains(v.Catalog.Mirrors, m.address) {
		set(nil)
		return errors.New("this address is not authorized by the latest signed catalog")
	}
	m.mu.RLock()
	same := m.snapshot != nil && m.snapshot.Seq == v.Seq
	m.mu.RUnlock()
	if same {
		set(v)
		return nil
	}
	// Stop serving an older revision once an updated authorization is known.
	set(nil)
	var media = map[string]record.Media{}
	add := func(p *record.Media) {
		if p != nil {
			media[p.Hash] = *p
		}
	}
	add(v.Catalog.Artwork)
	for _, track := range v.Catalog.Tracks {
		add(&track.Media)
		add(track.Artwork)
	}
	var total int64
	for _, blob := range media {
		total += blob.Size
	}
	if total > int64(n.Config().CacheMB)<<20 {
		return fmt.Errorf("catalog exceeds mirror cache budget (%d bytes)", total)
	}
	// Mirrors never read from themselves or from unconfigured origins.
	c := *v.Catalog
	c.Endpoints, c.Mirrors = []string{m.origin}, nil
	for _, blob := range media {
		if err := n.fetchVerified(ctx, &c, blob); err != nil {
			return err
		}
	}
	for hash := range media {
		if !n.cache.Has(ctx, hash) {
			return errors.New("not every catalog item fits in the mirror cache")
		}
	}
	set(v)
	return nil
}

// Handler exposes the same read-only surface as a creator, backed by verified cache.
func (m *Mirror) Handler() http.Handler {
	return publicMedia{
		served: func() *record.Verified {
			m.mu.RLock()
			defer m.mu.RUnlock()
			if m.node.now().Sub(m.lastSuccess) > mirrorMaxAge {
				return nil
			}
			return m.snapshot
		},
		open: func(ctx context.Context, hash string) (io.ReadSeekCloser, int64, error) {
			return m.node.cache.Open(ctx, hash)
		},
	}.handler()
}
