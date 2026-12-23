package node

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// A song saved from YouTube gets the lyrics YouTube Music has for it, kept beside the audio
// as name.lrc (other players read it, and it travels with the file); asked again, they come
// from the file. Songs saved earlier get theirs in the one-time pass. (Made-up lyrics.)
func TestSavedSongLyrics(t *testing.T) {
	lyrics := "First made-up line\nSecond made-up line"
	var asked atomic.Int32
	ytm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		b, _ := io.ReadAll(r.Body)
		var body struct {
			VideoID  string
			BrowseID string
		}
		_ = json.Unmarshal(b, &body)
		switch {
		case strings.HasSuffix(r.URL.Path, "/next"):
			browse := "MPLYt_fixture" + body.VideoID
			if body.VideoID == "nolyrics000" {
				browse = "FEmusic_none"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"contents": map[string]any{"singleColumnMusicWatchNextResultsRenderer": map[string]any{"tabbedRenderer": map[string]any{"watchNextTabbedResultsRenderer": map[string]any{"tabs": []any{
				map[string]any{"tabRenderer": map[string]any{"title": "Up next"}},
				map[string]any{"tabRenderer": map[string]any{"title": "Lyrics", "endpoint": map[string]any{"browseEndpoint": map[string]any{"browseId": browse}}}},
			}}}}}})
		case strings.HasSuffix(r.URL.Path, "/browse") && strings.HasPrefix(body.BrowseID, "MPLY"):
			_ = json.NewEncoder(w).Encode(map[string]any{"contents": map[string]any{"sectionListRenderer": map[string]any{"contents": []any{
				map[string]any{"musicDescriptionShelfRenderer": map[string]any{
					"description": map[string]any{"runs": []any{map[string]any{"text": lyrics}}},
					"footer":      map[string]any{"runs": []any{map[string]any{"text": "Source: Fixture"}}},
				}},
			}}}})
		default:
			w.WriteHeader(404)
		}
	}))
	defer ytm.Close()
	n := openTestNode(t)
	n.ytmURL = ytm.URL + "/"
	lib := t.TempDir()
	if _, err := n.SetLocalPaths(&lib, nil); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	a := importFixture(t, n, "a.wav", beepWAV(t))
	b := importFixture(t, n, "b.wav", append(beepWAV(t), 0))
	c := importFixture(t, n, "c.wav", append(beepWAV(t), 0, 0))
	lf := n.folder()
	lf.mu.Lock()
	for i := range lf.local {
		switch lf.local[i].ID {
		case a.ID:
			lf.local[i].Source = "youtube:lyricsong01"
		case b.ID:
			lf.local[i].Source = "youtube:nolyrics000"
		case c.ID:
			lf.local[i].Source = "youtube:lyricsong02"
		}
	}
	lf.mu.Unlock()
	got, err := n.Lyrics(ctx, n.ArtistID(), a.ID, "")
	if err != nil || got["available"] != true || got["text"] != lyrics {
		t.Fatalf("lyrics: %v %v", got, err)
	}
	file := filepath.Join(n.LibraryDir(), sidecarStem(n.localByID(a.ID).Path)+".lrc")
	if b, err := os.ReadFile(file); err != nil || strings.TrimSpace(string(b)) != lyrics {
		t.Fatalf("lyrics file beside the song: %q %v", b, err)
	}
	before := asked.Load()
	if again, _ := n.Lyrics(ctx, n.ArtistID(), a.ID, ""); again["text"] != lyrics || asked.Load() != before {
		t.Fatal("lyrics asked for again instead of read from the file")
	}
	if none, _ := n.Lyrics(ctx, n.ArtistID(), b.ID, ""); none["available"] == true {
		t.Fatal("a song with no lyrics shows some", none)
	}
	// The one-time pass gives the earlier song its lyrics; the song without any isn't asked again.
	before = asked.Load()
	if got := n.FillLyrics(ctx); got != 1 {
		t.Fatalf("filled %d songs, want 1", got)
	}
	if asked.Load() != before+2 {
		t.Fatalf("%d requests for one song's lyrics", asked.Load()-before)
	}
	if n.FillLyrics(ctx) != 0 {
		t.Fatal("the pass ran twice")
	}
}
