package node

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// fakeYTMArtists is YouTube Music with one made-up artist whose page shows two albums and
// two singles, with "See all" pages listing 30 albums (in two parts) and 5 singles.
// newSingle adds a release to the page, as when the artist puts one out.
type fakeYTMArtists struct {
	srv       *httptest.Server
	calls     atomic.Int32
	newSingle atomic.Bool
	down      atomic.Bool
}

const fakeArtist = "UCfixtureArtist000000000"

// runs splits "EP • 2018" into YouTube Music's separate text runs.
func runs(sub string) []any {
	var out []any
	for i, p := range strings.Split(sub, " • ") {
		if i > 0 {
			out = append(out, map[string]any{"text": " • "})
		}
		out = append(out, map[string]any{"text": p})
	}
	return out
}

func tile(id, title, sub string) map[string]any {
	return map[string]any{"musicTwoRowItemRenderer": map[string]any{
		"title":              map[string]any{"runs": []any{map[string]any{"text": title}}},
		"subtitle":           map[string]any{"runs": runs(sub)},
		"navigationEndpoint": map[string]any{"browseEndpoint": map[string]any{"browseId": id}},
		"thumbnailRenderer":  map[string]any{"musicThumbnailRenderer": map[string]any{"thumbnail": map[string]any{"thumbnails": []any{map[string]any{"url": "https://lh3.googleusercontent.com/" + id, "width": 226}}}}},
	}}
}

func newFakeYTMArtists(t *testing.T) *fakeYTMArtists {
	f := &fakeYTMArtists{}
	shelf := func(title, moreID string, items []any) map[string]any {
		return map[string]any{"musicCarouselShelfRenderer": map[string]any{
			"header": map[string]any{"musicCarouselShelfBasicHeaderRenderer": map[string]any{"title": map[string]any{"runs": []any{map[string]any{"text": title,
				"navigationEndpoint": map[string]any{"browseEndpoint": map[string]any{"browseId": moreID, "params": "p-" + moreID}}}}}}},
			"contents": items}}
	}
	grid := func(items []any, cont string) map[string]any {
		g := map[string]any{"items": items}
		if cont != "" {
			g["continuations"] = []any{map[string]any{"nextContinuationData": map[string]any{"continuation": cont}}}
		}
		return g
	}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.calls.Add(1)
		if f.down.Load() {
			w.WriteHeader(503)
			return
		}
		b, _ := io.ReadAll(r.Body)
		var body struct{ BrowseID, Params, Continuation string }
		_ = json.Unmarshal(b, &body)
		var albums, singles []any
		for i := 30; i >= 1; i-- {
			albums = append(albums, tile(fmt.Sprintf("MPREalbum%02d", i), fmt.Sprintf("Fixture Album %d", i), fmt.Sprint(1990+i)))
		}
		for i := 5; i >= 1; i-- {
			kind := "Single"
			if i == 3 {
				kind = "EP"
			}
			singles = append(singles, tile(fmt.Sprintf("MPREsingle%d", i), fmt.Sprintf("Fixture Single %d", i), kind+" • "+fmt.Sprint(2015+i)))
		}
		pageSingles := singles[:2]
		if f.newSingle.Load() {
			pageSingles = append([]any{tile("MPREbrandnew", "Brand New Single", "Single • 2026")}, pageSingles...)
		}
		switch {
		case body.Continuation == "more-albums":
			_ = json.NewEncoder(w).Encode(map[string]any{"continuationContents": map[string]any{"gridContinuation": grid(albums[20:], "")}})
		case body.BrowseID == fakeArtist:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"header": map[string]any{"musicImmersiveHeaderRenderer": map[string]any{"title": map[string]any{"runs": []any{map[string]any{"text": "Fixture Artist"}}}}},
				"contents": map[string]any{"singleColumnBrowseResultsRenderer": map[string]any{"tabs": []any{map[string]any{"tabRenderer": map[string]any{"content": map[string]any{"sectionListRenderer": map[string]any{"contents": []any{
					shelf("Albums", "MPADalbums", albums[:2]), shelf("Singles & EPs", "MPADsingles", pageSingles),
				}}}}}}}}})
		case body.BrowseID == "MPADalbums" && body.Params == "p-MPADalbums":
			_ = json.NewEncoder(w).Encode(map[string]any{"contents": map[string]any{"singleColumnBrowseResultsRenderer": map[string]any{"tabs": []any{map[string]any{"tabRenderer": map[string]any{"content": map[string]any{"sectionListRenderer": map[string]any{"contents": []any{
				map[string]any{"gridRenderer": grid(albums[:20], "more-albums")}}}}}}}}}})
		case body.BrowseID == "MPADsingles":
			_ = json.NewEncoder(w).Encode(map[string]any{"contents": map[string]any{"singleColumnBrowseResultsRenderer": map[string]any{"tabs": []any{map[string]any{"tabRenderer": map[string]any{"content": map[string]any{"sectionListRenderer": map[string]any{"contents": []any{
				map[string]any{"gridRenderer": grid(singles, "")}}}}}}}}}})
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

// The discography lists every release from the "See all" pages, newest first, with the EP
// told apart from singles; it is kept for a day and shown from the kept copy when YouTube
// Music is down.
func TestYTDiscography(t *testing.T) {
	f := newFakeYTMArtists(t)
	n := openTestNode(t)
	n.ytmURL = f.srv.URL + "/"
	ctx := context.Background()
	d, err := n.YTMDiscography(ctx, fakeArtist)
	if err != nil {
		t.Fatal(err)
	}
	types := map[string]int{}
	for _, a := range d.Albums {
		types[a.Type]++
	}
	if len(d.Albums) != 35 || types["Album"] != 30 || types["Single"] != 4 || types["EP"] != 1 || d.Partial || d.Artist.Name != "Fixture Artist" {
		t.Fatalf("%d releases %v partial=%v %q", len(d.Albums), types, d.Partial, d.Error)
	}
	if d.Albums[0].Title != "Fixture Album 30" || d.Albums[0].Year != "2020" {
		t.Fatalf("not newest first: %+v", d.Albums[0])
	}
	before := f.calls.Load()
	if _, err := n.YTMDiscography(ctx, fakeArtist); err != nil || f.calls.Load() != before {
		t.Fatal("not kept for a day", err)
	}
	n.now = func() time.Time { return time.Now().Add(25 * time.Hour) }
	f.down.Store(true)
	kept, err := n.YTMDiscography(ctx, fakeArtist)
	if err != nil || len(kept.Albums) != 35 || !strings.Contains(kept.Error, "kept") {
		t.Fatalf("kept copy: %v %+v", err, kept)
	}
	if _, err := n.YTMDiscography(ctx, "../etc"); err == nil {
		t.Fatal("took a path as an artist")
	}
}

// A follow made on one device shows on the other; a release that appears after the follow
// goes on Home, and what the artist had before doesn't.
func TestFollowYTAcrossDevices(t *testing.T) {
	f := newFakeYTMArtists(t)
	shared := filepath.Join(t.TempDir(), "Ares", "Music") // Sol Drive's Ares folder, as both see it
	_ = os.MkdirAll(shared, 0o700)
	laptop, phone := openTestNode(t), openTestNode(t)
	for _, n := range []*Node{laptop, phone} {
		n.ytmURL = f.srv.URL + "/"
		if _, err := n.SetLocalPaths(&shared, nil); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	if _, err := laptop.FollowYT(ctx, YTArtist{ID: fakeArtist, Name: "Fixture Artist", Thumb: "https://lh3.googleusercontent.com/x"}, true); err != nil {
		t.Fatal(err)
	}
	laptop.WaitBackground()
	if got := phone.YTFollows(); len(got) != 1 || got[0].Name != "Fixture Artist" {
		t.Fatalf("phone sees %+v", got)
	}
	if len(laptop.NewReleases()) != 0 {
		t.Fatal("old releases shown as new")
	}
	f.newSingle.Store(true)
	laptop.checkArtist(ctx, fakeArtist, false)
	if fresh := laptop.NewReleases(); len(fresh) != 1 || fresh[0].Title != "Brand New Single" {
		t.Fatalf("new releases %+v", fresh)
	}
	if _, err := phone.FollowYT(ctx, YTArtist{ID: fakeArtist, Name: "Fixture Artist"}, false); err != nil {
		t.Fatal(err)
	}
	if got := laptop.YTFollows(); len(got) != 0 {
		t.Fatalf("unfollow on the phone didn't reach the laptop: %+v", got)
	}
	if len(laptop.NewReleases()) != 0 {
		t.Fatal("news from an unfollowed artist")
	}
}
