package node

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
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
}
