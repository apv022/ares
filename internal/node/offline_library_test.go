package node

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/apv022/ares/internal/record"
)

func TestOfflineLibrarySurvivesRestartAndOriginLoss(t *testing.T) {
	ctx := context.Background()
	fixture, err := os.ReadFile("../../fixtures/audio/low-tide.flac")
	if err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int64
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = w.Write(fixture)
	}))
	defer origin.Close()
	k, err := record.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	track := record.Track{ID: "t" + strings.Repeat("a", 25), Title: "Fixture",
		Media: record.Media{Hash: record.HashBytes(sum(fixture)), Type: "audio/flac", Size: int64(len(fixture))}}
	c := &record.Catalog{Type: record.TypeCatalog, V: 1, Artist: k.ID(), Catalog: "c" + strings.Repeat("a", 25), Seq: 5,
		Time: time.Now().Unix(), Name: "Fixture Artist", Endpoints: []string{origin.URL}, Tracks: []record.Track{track}}
	large := track
	large.ID, large.Title, large.Media.Size = "t"+strings.Repeat("b", 25), "Too large", 17<<20
	large.Media.Hash = record.HashBytes(sum([]byte("different fixture")))
	c.Tracks = append(c.Tracks, large)
	env, err := record.Sign(k, c)
	if err != nil {
		t.Fatal(err)
	}
	n := openTestNode(t)
	yes := true
	limit := 16
	if _, err := n.SetSettings(SettingsInput{AllowLocal: &yes, CacheMB: &limit}); err != nil {
		t.Fatal(err)
	}
	if _, err := n.ingest(env.Marshal(), "fixture"); err != nil {
		t.Fatal(err)
	}
	if _, err := n.SaveTrack(k.ID(), track.ID); err != nil {
		t.Fatal(err)
	}
	if library := n.Library(); len(library) != 1 || library[0].VerifiedOnHost {
		t.Fatalf("bookmark was not an offline copy: %+v", library)
	}
	if got, err := n.SaveOffline(ctx, k.ID(), large.ID); err != nil || !strings.Contains(got[large.ID], "cache limit") || requests.Load() != 0 {
		t.Fatalf("over-quota transfer not denied before network: %v %v (%d requests)", got, err, requests.Load())
	}
	if got, err := n.SaveOffline(ctx, k.ID(), track.ID); err != nil || got[track.ID] != "ok" {
		t.Fatalf("download: %v %v", got, err)
	}
	origin.Close()
	reopened, err := Open(Options{Dir: n.dir})
	if err != nil {
		t.Fatal(err)
	}
	if library := reopened.Library(); len(library) != 1 || !library[0].VerifiedOnHost {
		t.Fatalf("reopened cache not reported: %+v", library)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/play", nil)
	req.Header.Set("Range", "bytes=0-3")
	r := httptest.NewRecorder()
	reopened.ServePlay(r, req, k.ID(), track.ID)
	if r.Code != http.StatusPartialContent || r.Body.String() != "fLaC" {
		t.Fatalf("offline seek: HTTP %d %q", r.Code, r.Body.String())
	}
	if err := os.Truncate(reopened.cachePath(track.Media.Hash), 4); err != nil {
		t.Fatal(err)
	}
	if library := reopened.Library(); library[0].VerifiedOnHost {
		t.Fatal("truncated cache is reported as verified")
	}
	r = httptest.NewRecorder()
	reopened.ServePlay(r, req, k.ID(), track.ID)
	if r.Code == http.StatusPartialContent {
		t.Fatal("truncated cache was served with a valid range")
	}
}
