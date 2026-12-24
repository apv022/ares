package node

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/apv022/ares/internal/browsertest"
)

// Home's artists and albums come from what was played, newest first, with the artist's
// picture and page from YouTube Music (APV, Dec 24: "i want that to be relavant"). Made-up
// names and pictures.
func TestHomeFromListening(t *testing.T) {
	ctx := context.Background()
	n := openTestNode(t)
	ytm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Query string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		row := map[string]any{"musicResponsiveListItemRenderer": map[string]any{
			"navigationEndpoint": map[string]any{"browseEndpoint": map[string]any{"browseId": "UCmadeupband00000000000"}},
			"thumbnail":          map[string]any{"musicThumbnailRenderer": map[string]any{"thumbnail": map[string]any{"thumbnails": []any{map[string]any{"url": "https://lh3.googleusercontent.com/madeup=w60-h60"}}}}},
			"flexColumns":        []any{map[string]any{"musicResponsiveListItemFlexColumnRenderer": map[string]any{"text": map[string]any{"runs": []any{map[string]any{"text": body.Query}}}}}},
		}}
		json.NewEncoder(w).Encode(map[string]any{"contents": map[string]any{"sectionListRenderer": map[string]any{"contents": []any{
			map[string]any{"musicShelfRenderer": map[string]any{"contents": []any{row}}}}}}})
	}))
	defer ytm.Close()
	n.ytmURL = ytm.URL + "/"
	add := func(fixture, name, title, artist, album string) LocalTrack {
		f, _ := os.Open("../../fixtures/audio/" + fixture)
		defer f.Close()
		r, err := n.ImportUpload(ctx, f, name)
		if err != nil || len(r.Imported) != 1 {
			t.Fatal(r, err)
		}
		lt := r.Imported[0]
		lf := n.folder()
		lf.mu.Lock()
		for i := range lf.local {
			if lf.local[i].ID == lt.ID {
				lf.local[i].Title, lf.local[i].Artist, lf.local[i].Album = title, artist, album
			}
		}
		lf.mu.Unlock()
		return lt
	}
	tide := add("low-tide.flac", "a.flac", "Low Tide", "Made Up Band", "Shore")
	bell := add("vbr.mp3", "b.mp3", "Harbor Bell", "Other Made Up", "Bells")
	for _, lt := range []LocalTrack{tide, bell, tide} {
		if _, err := n.AddHistory(QueueRef{Artist: n.ArtistID(), Track: lt.ID, Draft: lt.Hash}, false); err != nil {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Millisecond)
	}
	h := n.HomeListening()
	artists := h["artists"].([]HomeArtist)
	albums := h["albums"].([]HomeAlbum)
	if len(artists) != 2 || artists[0].Name != "Made Up Band" || artists[1].Name != "Other Made Up" {
		t.Fatalf("artists: %+v", artists)
	}
	if len(albums) != 2 || albums[0].Title != "Shore" {
		t.Fatalf("albums: %+v", albums)
	}
	// The pictures arrive in the background; the next Home has them.
	var got []HomeArtist
	for i := 0; i < 100; i++ {
		time.Sleep(20 * time.Millisecond)
		got = n.HomeListening()["artists"].([]HomeArtist)
		if got[0].Thumb != "" && got[1].Thumb != "" {
			break
		}
	}
	if got[0].YTID != "UCmadeupband00000000000" || got[0].Thumb == "" {
		t.Fatalf("no picture: %+v", got)
	}
	if dir, exe := os.Getenv("ARES_SHOTS"), browsertest.Executable(); dir != "" && exe != "" {
		n.thumbFake = func(string) ([]byte, error) {
			img := image.NewRGBA(image.Rect(0, 0, 300, 300))
			for y := 0; y < 300; y++ {
				for x := 0; x < 300; x++ {
					img.Set(x, y, color.RGBA{uint8(80 + x/3), uint8(40 + y/4), 160, 255})
				}
			}
			var b bytes.Buffer
			_ = jpeg.Encode(&b, img, nil)
			return b.Bytes(), nil
		}
		srv := httptest.NewServer(n.PrivateHandler(PrivateOptions{Token: "test"}))
		defer srv.Close()
		for _, size := range []struct {
			w, h   int
			mobile bool
			tag    string
		}{{1280, 800, false, "desktop"}, {412, 915, true, "phone"}} {
			c, cancel := context.WithTimeout(ctx, 60*time.Second)
			b, err := browsertest.Launch(c, exe)
			if err != nil {
				t.Fatal(err)
			}
			p, _ := b.NewPage(c, size.w, size.h, size.mobile)
			_ = p.Go(c, srv.URL+"/login?token=test")
			if err := p.WaitFor(c, `[...document.querySelectorAll('#home-shelves h2')].some(h => h.textContent === 'Artists')`, 15*time.Second); err != nil {
				t.Fatal(err, p.Errors)
			}
			time.Sleep(1200 * time.Millisecond)
			_ = p.Screenshot(c, filepath.Join(dir, "home-listening-"+size.tag+".png"))
			b.Close()
			cancel()
		}
	}
}
