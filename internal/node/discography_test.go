package node

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// An artist with more than 100 releases (APV, Dec 25: Marty Robbins, with specials and
// repackages): every page of the "See all" grid is read, in the newer answer shape where the
// next page's token is the grid's last item.
func TestDiscographyPastOneHundred(t *testing.T) {
	const artist = "UCbigartistbigartist00000"
	var albums []any
	for i := 230; i >= 1; i-- {
		albums = append(albums, tile(fmt.Sprintf("MPREbig%03d", i), fmt.Sprintf("Big Album %d", i), fmt.Sprint(1950+i%70)))
	}
	more := func(token string) map[string]any {
		return map[string]any{"continuationItemRenderer": map[string]any{"continuationEndpoint": map[string]any{"continuationCommand": map[string]any{"token": token}}}}
	}
	page := func(from, to int, next string) []any {
		items := append([]any{}, albums[from:to]...)
		if next != "" {
			items = append(items, more(next))
		}
		return items
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var body struct{ BrowseID, Params, Continuation string }
		_ = json.Unmarshal(b, &body)
		wrap := func(v any) map[string]any {
			return map[string]any{"contents": map[string]any{"singleColumnBrowseResultsRenderer": map[string]any{"tabs": []any{map[string]any{"tabRenderer": map[string]any{"content": map[string]any{"sectionListRenderer": map[string]any{"contents": []any{v}}}}}}}}}
		}
		switch {
		case body.BrowseID == artist:
			m := wrap(map[string]any{"musicCarouselShelfRenderer": map[string]any{
				"header": map[string]any{"musicCarouselShelfBasicHeaderRenderer": map[string]any{"title": map[string]any{"runs": []any{map[string]any{"text": "Albums",
					"navigationEndpoint": map[string]any{"browseEndpoint": map[string]any{"browseId": "MPADbig", "params": "p"}}}}}}},
				"contents": albums[:4]}})
			m["header"] = map[string]any{"musicImmersiveHeaderRenderer": map[string]any{"title": map[string]any{"runs": []any{map[string]any{"text": "Big Artist"}}}}}
			_ = json.NewEncoder(w).Encode(m)
		case body.BrowseID == "MPADbig":
			_ = json.NewEncoder(w).Encode(wrap(map[string]any{"gridRenderer": map[string]any{"items": page(0, 100, "page-2")}}))
		case body.Continuation == "page-2":
			_ = json.NewEncoder(w).Encode(map[string]any{"onResponseReceivedActions": []any{map[string]any{"appendContinuationItemsAction": map[string]any{"continuationItems": page(100, 200, "page-3")}}}})
		case body.Continuation == "page-3":
			_ = json.NewEncoder(w).Encode(map[string]any{"onResponseReceivedActions": []any{map[string]any{"appendContinuationItemsAction": map[string]any{"continuationItems": page(200, 230, "")}}}})
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	n := openTestNode(t)
	n.ytmURL = srv.URL + "/"
	d, err := n.YTMDiscography(context.Background(), artist)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Albums) != 230 || d.Partial {
		t.Fatalf("%d releases (partial %v %q), want 230", len(d.Albums), d.Partial, d.Error)
	}
}
