package node

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// An artist page never waits on a slow or broken music index for long (Dec 25: Dion's page
// sat a long while, then showed one song): it answers in a few seconds with what is saved,
// says the index is being asked again, and the fetch carries on behind it.
func TestArtistPageWhenTheIndexIsDownSlowOrBusy(t *testing.T) {
	old := indexArtistWait
	indexArtistWait = 300 * time.Millisecond
	defer func() { indexArtistWait = old }()
	ctx := context.Background()
	seed := func(t *testing.T, n *Node) {
		var calls atomic.Int32
		srv := fakeMusicBrainz(t, &calls)
		n.mbIndex().base = srv.URL
		if _, err := n.SearchIndex(ctx, "radiohed karma", true); err != nil {
			t.Fatal(err)
		}
		srv.Close()
	}
	for _, tc := range []struct {
		name    string
		handler http.HandlerFunc
	}{
		{"down", nil},
		{"slow", func(w http.ResponseWriter, r *http.Request) { time.Sleep(2 * time.Second); http.NotFound(w, r) }},
		{"503", func(w http.ResponseWriter, r *http.Request) { http.Error(w, "busy", 503) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := openTestNode(t)
			seed(t, n)
			if tc.handler != nil {
				srv := httptest.NewServer(tc.handler)
				defer srv.Close()
				n.mbIndex().base = srv.URL
			}
			began := time.Now()
			page, err := n.IndexArtist(ctx, mbRadiohead)
			took := time.Since(began)
			if err != nil {
				t.Fatal(err)
			}
			if took > 1500*time.Millisecond {
				t.Fatalf("the page waited %v for the index", took)
			}
			if page.Artist.Name != "Radiohead" || len(page.Songs) == 0 || page.Error == "" {
				t.Fatalf("the saved artist and songs, with a note: %+v", page)
			}
			t.Logf("%s: answered in %v (refreshing %v): %s", tc.name, took.Round(time.Millisecond), page.Refreshing, page.Error)
		})
	}
	// An artist the index never answered for is refused quickly, so the page fills in from
	// YouTube Music instead.
	n := openTestNode(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { time.Sleep(3 * time.Second) }))
	defer srv.Close()
	n.mbIndex().base = srv.URL
	began := time.Now()
	if _, err := n.IndexArtist(ctx, mbRadiohead); err == nil || time.Since(began) > 1500*time.Millisecond {
		t.Fatalf("unknown artist with a slow index: %v after %v", err, time.Since(began))
	}
	// The fetch went on: once the index answers, the next visit has the albums.
	var calls atomic.Int32
	good := fakeMusicBrainz(t, &calls)
	defer good.Close()
	n2 := openTestNode(t)
	n2.mbIndex().base = good.URL
	page, err := n2.IndexArtist(ctx, mbRadiohead)
	if err != nil || len(page.Albums) != 1 || page.Refreshing {
		t.Fatalf("a working index fills the page at once: %+v %v", page, err)
	}
}
