package node

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/apv022/ares/internal/browsertest"
)

// writeSeed puts a small prebuilt index where Ares looks for one.
func writeSeed(t *testing.T, n *Node) {
	t.Helper()
	f, err := os.Create(n.path("music-seed.json.gz"))
	if err != nil {
		t.Fatal(err)
	}
	zw := gzip.NewWriter(f)
	_ = json.NewEncoder(zw).Encode(mbIndexFile{
		Artists: map[string]*IndexArtist{"a1111111-1111-1111-1111-111111111111": {Name: "Harbor Lights"}},
		Songs: map[string]*IndexSong{
			"r2222222-2222-2222-2222-222222222222": {Title: "Starlight Hollow", Artist: "Harbor Lights", ArtistID: "a1111111-1111-1111-1111-111111111111", Releases: 9},
			"r3333333-3333-3333-3333-333333333333": {Title: "Other Song", Artist: "Someone Else", Releases: 1},
		},
	})
	zw.Close()
	f.Close()
}

// The prebuilt index finds a song that isn't in the library, with no request leaving the
// device, and the song plays as that recording.
func TestSeedSearchOffline(t *testing.T) {
	n := openTestNode(t)
	var asked atomic.Int32
	mb := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { asked.Add(1); w.WriteHeader(503) }))
	defer mb.Close()
	writeSeed(t, n)
	n.mbIndex().base = mb.URL
	for _, q := range []string{"starlight", "starlite hollow", "harbor lights starlight"} {
		r, err := n.SearchIndex(context.Background(), q, false)
		if err != nil {
			t.Fatal(err)
		}
		if len(r.Songs) == 0 || r.Songs[0].Title != "Starlight Hollow" || r.Songs[0].ID != "r2222222-2222-2222-2222-222222222222" {
			t.Fatalf("%q: %+v", q, r.Songs)
		}
	}
	if s := n.indexSong("r2222222-2222-2222-2222-222222222222"); s == nil || s.Artist != "Harbor Lights" {
		t.Fatalf("seed song not playable by its ID: %+v", s)
	}
	if asked.Load() != 0 {
		t.Fatalf("searching the seed asked MusicBrainz %d times", asked.Load())
	}
	// Playing it records what was found in this device's own index, not in the seed file.
	n.noteSongSaved("r2222222-2222-2222-2222-222222222222", "abcdefghijk", "")
	if s := n.indexSong("r2222222-2222-2222-2222-222222222222"); s == nil || s.Video != "abcdefghijk" {
		t.Fatalf("after a play: %+v", s)
	}
}

// Typing shows the seed's song as a suggestion, with no request to MusicBrainz or YouTube.
func TestSeedSuggestionsInBrowser(t *testing.T) {
	exe := browsertest.Executable()
	if exe == "" || testing.Short() {
		t.Skip("set ARES_CHROMIUM")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	n := openTestNode(t)
	var asked atomic.Int32
	mb := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { asked.Add(1); w.WriteHeader(503) }))
	defer mb.Close()
	writeSeed(t, n)
	n.mbIndex().base = mb.URL
	n.ytmURL = mb.URL + "/"
	srv := httptest.NewServer(n.PrivateHandler(PrivateOptions{Listener: true, Token: "test"}))
	defer srv.Close()
	b, err := browsertest.Launch(ctx, exe)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	p, err := b.NewPage(ctx, 412, 900, true)
	if err != nil {
		t.Fatal(err)
	}
	if err = p.Go(ctx, srv.URL+"/login?token=test"); err != nil {
		t.Fatal(err)
	}
	if err := p.WaitFor(ctx, `document.querySelector('#bottom-nav [data-tab=search]')`, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	_ = p.Eval(ctx, `document.querySelector('#bottom-nav [data-tab=search]').click(); const q=document.querySelector('#q'); q.focus();
		for (const s of ['st','sta','star','starl']) { q.value=s; q.dispatchEvent(new Event('input',{bubbles:true})); }`, nil)
	if err := p.WaitFor(ctx, `[...document.querySelectorAll('#search-suggest .sugg.song')].some(b=>b.textContent.includes('Starlight Hollow · Harbor Lights')) && !document.querySelector('#search-suggest').hidden`, 10*time.Second); err != nil {
		var dump string
		_ = p.Eval(ctx, `document.querySelector('#search-suggest').outerHTML`, &dump)
		t.Fatal(err, dump, p.Errors)
	}
	if asked.Load() != 0 {
		t.Fatalf("typing asked a service %d times", asked.Load())
	}
	if err := p.WaitFor(ctx, `/Search online for “starl”/.test(document.querySelector('#search-suggest .sugg.online')?.textContent||'')`, 5*time.Second); err != nil {
		t.Fatal("no row to search online for what the index lacks", err)
	}
}

// TestSeedScale measures a seed of n made-up songs: file size, load time and search time
// (ARES_SEED_BENCH=200000). Titles are random words, so sizes are close to real ones.
func TestSeedScale(t *testing.T) {
	count, _ := strconv.Atoi(os.Getenv("ARES_SEED_BENCH"))
	if count == 0 {
		t.Skip("set ARES_SEED_BENCH")
	}
	n := openTestNode(t)
	words := strings.Fields("love night light heart fire rain blue dream city road home time star girl boy summer cold gold black white river sky moon sun dance song baby world life soul wild sweet")
	rnd := rand.New(rand.NewSource(1))
	name := func(k int) string {
		var b []string
		for i := 0; i < k; i++ {
			b = append(b, words[rnd.Intn(len(words))])
		}
		return strings.Title(strings.Join(b, " "))
	}
	seed := mbIndexFile{Artists: map[string]*IndexArtist{}, Albums: map[string]*IndexAlbum{}, Songs: map[string]*IndexSong{}}
	for i := 0; i < count; i++ {
		aid := fmt.Sprintf("%08x-0000-4000-8000-%012x", i/12, i/12)
		artist := name(2) + fmt.Sprint(i/12)
		seed.Artists[aid] = &IndexArtist{Name: artist}
		seed.Songs[fmt.Sprintf("%08x-1111-4000-8000-%012x", i, i)] = &IndexSong{Title: name(3), Artist: artist, ArtistID: aid, Album: name(2),
			AlbumID: fmt.Sprintf("%08x-2222-4000-8000-%012x", i/10, i/10), Releases: rnd.Intn(99)}
	}
	f, _ := os.Create(n.path("music-seed.json.gz"))
	zw, _ := gzip.NewWriterLevel(f, gzip.BestCompression)
	_ = json.NewEncoder(zw).Encode(seed)
	zw.Close()
	f.Close()
	info, _ := os.Stat(n.path("music-seed.json.gz"))
	start := time.Now()
	n.mbIndex()
	load := time.Since(start)
	var worst time.Duration
	for _, q := range []string{"lo", "love ni", "midnight", "fire rain", "summer road"} {
		s := time.Now()
		if _, err := n.SearchIndex(context.Background(), q, false); err != nil {
			t.Fatal(err)
		}
		worst = max(worst, time.Since(s))
	}
	t.Logf("%d songs: %.1f MB file, loaded in %s, slowest search %s", count, float64(info.Size())/1e6, load.Round(time.Millisecond), worst.Round(time.Millisecond))
}

// The music index comes from the release once, checked against its SHA256SUMS; a file that
// doesn't match is refused and changes nothing.
func TestFetchSeed(t *testing.T) {
	n := openTestNode(t)
	var good bytes.Buffer
	zw := gzip.NewWriter(&good)
	_ = json.NewEncoder(zw).Encode(mbIndexFile{Songs: map[string]*IndexSong{"r1": {Title: "Fetched Song", Artist: "Somebody"}}})
	zw.Close()
	body := good.Bytes()
	sum := sha256.Sum256(body)
	sums := hex.EncodeToString(sum[:]) + "  " + seedAsset + "\n"
	var served atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/dl/SHA256SUMS":
			_, _ = w.Write([]byte(sums))
		case "/dl/" + seedAsset:
			served.Add(1)
			_, _ = w.Write(body)
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	old := seedReleaseBase
	seedReleaseBase = srv.URL + "/dl/"
	defer func() { seedReleaseBase = old }()
	if ok, err := n.FetchSeed(context.Background()); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if r, _ := n.SearchIndex(context.Background(), "fetched song", false); len(r.Songs) != 1 {
		t.Fatalf("downloaded index not searched: %+v", r.Songs)
	}
	if ok, _ := n.FetchSeed(context.Background()); ok || served.Load() != 1 {
		t.Fatal("downloaded the same index again within a month")
	}
	// A tampered file is refused.
	os.Remove(n.path("music-seed.json.gz"))
	sums = strings.Repeat("0", 64) + "  " + seedAsset + "\n"
	if ok, err := n.FetchSeed(context.Background()); ok || err == nil {
		t.Fatal("a file that doesn't match its checksum was kept")
	}
	if _, err := os.Stat(n.path("music-seed.json.gz")); err == nil {
		t.Fatal("the mismatched file was written")
	}
}
