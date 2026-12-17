package node

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"

	"strings"
	"testing"
)

func TestLibraryMetadataStablePairAndPersistence(t *testing.T) {
	n := openTestNode(t)
	a, b := "artist-a", "artist-b"
	id := "t" + strings.Repeat("a", 25)
	n.library = []LibraryItem{{Artist: a, Track: id, Title: "A"}, {Artist: b, Track: id, Title: "B"}}
	for _, wrong := range []struct {
		album  string
		number int
	}{{"A\nB", 1}, {"A", 1000}, {"", 1}, {" ", 1}, {"A", -1}} {
		if _, err := n.EditLibraryMetadata(a, id, wrong.album, wrong.number, false); err == nil {
			t.Fatal("bad labels accepted")
		}
	}
	if _, err := n.EditLibraryMetadata(a, id, "Preview", 3, true); err != nil || n.library[0].Album != "" {
		t.Fatal("dry run changed metadata", err)
	}
	if _, err := n.EditLibraryMetadata(a, id, " Same Album ", 2, false); err != nil {
		t.Fatal(err)
	}
	if _, err := n.EditLibraryMetadata(b, id, "Same Album", 1, false); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(Options{Dir: n.dir})
	if err != nil {
		t.Fatal(err)
	}
	x := reopened.Library()
	if len(x) != 2 || x[0].Artist != b || x[0].TrackNumber != 1 || x[1].Artist != a || x[1].TrackNumber != 2 || x[1].Album != "Same Album" || x[1].Title != "A" {
		t.Fatalf("wrong metadata %+v", x)
	}
}

func TestLibraryPrivateImportStaysPrivate(t *testing.T) {
	ctx := context.Background()
	n := openTestNode(t)
	fixture, err := os.ReadFile("../../fixtures/audio/low-tide.flac")
	if err != nil {
		t.Fatal(err)
	}
	track, err := n.UploadAudio(ctx, bytes.NewReader(fixture), "owned-low-tide.flac")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := n.SaveLocalImport(track.ID, true); err != nil || len(n.Library()) != 0 {
		t.Fatalf("dry run: %v", err)
	}
	item, err := n.SaveLocalImport(track.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := n.EditLibraryMetadata(item.Artist, item.Track, "Local album", 4, false); err != nil {
		t.Fatal(err)
	}
	if _, err := n.SaveLocalImport(track.ID, false); err != nil || len(n.Library()) != 1 {
		t.Fatalf("duplicate import: %v", err)
	}
	l := n.Library()[0]
	if !l.LocalImport || !l.Available || !l.OwnSource || l.Album != "Local album" || l.VerifiedOnHost {
		t.Fatalf("wrong library entry: %+v", l)
	}
	hash := strings.TrimPrefix(track.Media.Hash, "sha256:")
	priv := n.PrivateHandler(PrivateOptions{Token: "test-only"})
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/draft/"+hash, nil)
	req.Header.Set("Range", "bytes=0-3")
	for _, h := range []http.Handler{priv, n.MediaHandler()} {
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		if rr.Code == http.StatusOK || rr.Code == http.StatusPartialContent {
			t.Fatal("draft accessible without private session")
		}
	}
	req.AddCookie(&http.Cookie{Name: "ares_session", Value: "test-only"})
	rr := httptest.NewRecorder()
	priv.ServeHTTP(rr, req)
	if rr.Code != http.StatusPartialContent || rr.Body.String() != "fLaC" {
		t.Fatalf("private range %d %q", rr.Code, rr.Body.String())
	}
	if err := n.DeleteTrack(ctx, track.ID); err != nil {
		t.Fatal(err)
	}
	if n.Library()[0].Available {
		t.Fatal("deleted import advertised as playable")
	}
}
