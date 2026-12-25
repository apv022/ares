package node

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Made-up artists and albums (no real names): the Anchor's catalog in the file's own form.
const (
	catArtist1 = "11111111-1111-4111-8111-111111111111"
	catArtist2 = "22222222-2222-4222-8222-222222222222"
)

func fakeCatalog(t *testing.T) []byte {
	t.Helper()
	var raw strings.Builder
	fmt.Fprintf(&raw, "%s\tThe Velvet Lanterns\t%s|A|2024|Night Market\t%s|S|2023|Paper Moon\t%s|E|0|Basement Tapes\n", catArtist1,
		"aaaaaaaa-0000-4000-8000-000000000003", "aaaaaaaa-0000-4000-8000-000000000002", "aaaaaaaa-0000-4000-8000-000000000001")
	for i := 0; i < 2000; i++ { // enough lines that the reader seeks, not reads it all
		fmt.Fprintf(&raw, "%08x-3333-4333-8333-333333333333\tFiller Band %d\tbbbbbbbb-0000-4000-8000-%012d|A|1999|Record %d\n", i, i, i, i)
	}
	fmt.Fprintf(&raw, "%s\tMarigold Static\tcccccccc-0000-4000-8000-000000000001|A|2010|Weather Report Card\n", catArtist2)
	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	zw.Write([]byte(raw.String()))
	zw.Close()
	return gz.Bytes()
}

func serveCatalog(t *testing.T, body []byte, sum string) (*httptest.Server, *atomic.Int32) {
	var gets atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/dl/" + catalogSums:
			fmt.Fprintf(w, "%s  %s\n", sum, catalogAsset)
		case "/dl/" + catalogAsset:
			gets.Add(1)
			w.Write(body)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	old := seedReleaseBase
	seedReleaseBase = srv.URL + "/dl/"
	t.Cleanup(func() { seedReleaseBase = old })
	return srv, &gets
}

func TestCatalogOpensArtistPagesOffline(t *testing.T) {
	ctx := context.Background()
	body := fakeCatalog(t)
	h := sha256.Sum256(body)
	_, gets := serveCatalog(t, body, hex.EncodeToString(h[:]))
	catalogOnAnyHost = true
	defer func() { catalogOnAnyHost = false }()

	n := openTestNode(t)
	var mbCalls atomic.Int32
	mb := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mbCalls.Add(1)
		time.Sleep(3 * time.Second) // MusicBrainz at its slowest: the page must not wait for it
		w.WriteHeader(503)
	}))
	defer mb.Close()
	n.mbIndex().base = mb.URL

	if ok, err := n.FetchCatalog(ctx); err != nil || !ok {
		t.Fatalf("download: %v %v", ok, err)
	}
	if st := n.CatalogStatus(); st["artists"] != 2002 {
		t.Fatalf("status %+v", st)
	}
	began := time.Now()
	page, err := n.IndexArtist(ctx, catArtist1)
	if err != nil {
		t.Fatal(err)
	}
	if took := time.Since(began); took > 500*time.Millisecond {
		t.Fatalf("the page waited %v", took)
	}
	if page.Artist.Name != "The Velvet Lanterns" || len(page.Albums) != 3 {
		t.Fatalf("page %+v", page)
	}
	if a := page.Albums; a[0].Title != "Night Market" || a[0].Type != "Album" || a[0].Year != "2024" || a[1].Type != "Single" || a[2].Type != "EP" || a[2].Year != "" {
		t.Fatalf("albums newest first, with kinds and years: %+v", a)
	}
	if mbCalls.Load() != 0 {
		t.Fatalf("the page asked MusicBrainz %d times", mbCalls.Load())
	}
	// The last line of the file, found by its offset.
	if p, err := n.IndexArtist(ctx, catArtist2); err != nil || p.Artist.Name != "Marigold Static" || len(p.Albums) != 1 {
		t.Fatalf("last artist: %+v %v", p, err)
	}
	// Search finds catalog artists with no network.
	res, err := n.SearchIndex(ctx, "velvet lantern", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Artists) == 0 || res.Artists[0].ID != catArtist1 {
		t.Fatalf("search: %+v", res.Artists)
	}
	// The same catalog again: nothing downloaded twice.
	n.catalog.mu.Lock()
	n.catalog.loaded = false
	n.catalog.mu.Unlock()
	if ok, err := n.FetchCatalog(ctx); err != nil || ok {
		t.Fatalf("second look: %v %v", ok, err)
	}
	if gets.Load() != 1 {
		t.Fatalf("downloaded %d times", gets.Load())
	}
}

func TestCatalogRefusesABadDownload(t *testing.T) {
	ctx := context.Background()
	serveCatalog(t, fakeCatalog(t), strings.Repeat("0", 64))
	catalogOnAnyHost = true
	defer func() { catalogOnAnyHost = false }()
	n := openTestNode(t)
	if ok, err := n.FetchCatalog(ctx); ok || err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("a mismatched catalog is refused: %v %v", ok, err)
	}
	if st := n.CatalogStatus(); st["artists"] != 0 {
		t.Fatalf("nothing kept: %+v", st)
	}
}

// A phone, or any device that isn't the Anchor, never downloads it.
func TestCatalogOnlyOnTheAnchor(t *testing.T) {
	body := fakeCatalog(t)
	h := sha256.Sum256(body)
	_, gets := serveCatalog(t, body, hex.EncodeToString(h[:]))
	n := openTestNode(t)
	if ok, err := n.FetchCatalog(context.Background()); ok || err != nil || gets.Load() != 0 {
		t.Fatalf("not the Anchor: %v %v %d", ok, err, gets.Load())
	}
}
