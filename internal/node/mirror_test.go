package node

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/apv022/ares/internal/record"
)

func TestMirrorSignedAuthorizationRangeAndWithdrawal(t *testing.T) {
	k, _ := record.NewKey()
	media := []byte("OggS" + strings.Repeat("z", 2000))
	var revision atomic.Value
	var calls atomic.Int64
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ares/v1/catalog":
			_, _ = w.Write(revision.Load().([]byte))
		case "/ares/v1/media/" + record.HashHex(record.HashBytes(sum(media))):
			calls.Add(1)
			_, _ = w.Write(media)
		default:
			http.NotFound(w, r)
		}
	}))
	defer origin.Close()
	n := openTestNode(t)
	yes := true
	if _, err := n.SetSettings(SettingsInput{AllowLocal: &yes}); err != nil {
		t.Fatal(err)
	}
	self := "http://127.0.0.1:19861"
	m, err := NewMirror(n, origin.URL, k.ID(), self)
	if err != nil {
		t.Fatal(err)
	}
	c := &record.Catalog{Type: record.TypeCatalog, V: 1, Artist: k.ID(), Catalog: "c" + strings.Repeat("a", 25), Seq: 1, Time: time.Now().Unix(), Name: "Fixture", Endpoints: []string{origin.URL},
		Tracks: []record.Track{{ID: "t" + strings.Repeat("a", 25), Title: "One", Media: record.Media{Hash: record.HashBytes(sum(media)), Type: "audio/ogg", Size: int64(len(media))}}}}
	publish := func() {
		t.Helper()
		v, err := record.Sign(k, c)
		if err != nil {
			t.Fatal(err)
		}
		revision.Store(v.Marshal())
	}
	request := func(method, path, rg string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(method, path, nil)
		if rg != "" {
			r.Header.Set("Range", rg)
		}
		m.Handler().ServeHTTP(w, r)
		return w
	}
	ctx := context.Background()
	publish()
	if err := m.Refresh(ctx); err == nil || calls.Load() != 0 {
		t.Fatal("mirror attempted to fetch an unauthorized catalog")
	}
	c.Seq++
	c.Mirrors = []string{self}
	publish()
	if err := m.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	path := "/ares/v1/media/" + record.HashHex(c.Tracks[0].Media.Hash)
	if rr := request("GET", path, "bytes=0-3"); rr.Code != 206 || rr.Body.String() != "OggS" {
		t.Fatalf("range: %d, %s", rr.Code, rr.Body)
	}
	for _, path := range []string{"/api/state", "/api/upload", "/ares/v1/media/" + strings.Repeat("0", 64)} {
		if rr := request("GET", path, ""); rr.Code != 404 {
			t.Errorf("private or absent route %s: %d", path, rr.Code)
		}
	}
	if rr := request("POST", path, ""); rr.Code != 405 {
		t.Fatalf("write route: %d", rr.Code)
	}
	if calls.Load() != 1 {
		t.Fatalf("mirror fetched %d times", calls.Load())
	}
	previous := revision.Load().([]byte)
	revision.Store(withdrawal(t, k, 3, record.ScopeAll))
	if err := m.Refresh(ctx); err == nil {
		t.Fatal("expected withdrawal to end authorization")
	}
	if rr := request("GET", path, ""); rr.Code != 404 {
		t.Fatalf("withdrawn media returned %d", rr.Code)
	}
	revision.Store(previous)
	if err := m.Refresh(ctx); err == nil {
		t.Fatal("replayed mirror authorization accepted")
	}
	if rr := request("GET", path, ""); rr.Code != 404 {
		t.Fatalf("replayed media returned %d", rr.Code)
	}
}
