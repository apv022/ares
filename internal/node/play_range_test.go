package node

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/apv022/ares/internal/record"
)

func TestPartialMediaEnvelope(t *testing.T) {
	for _, tc := range []struct {
		header string
		length int64
		ok     bool
	}{
		{"bytes 0-9/20", 10, true},
		{"bytes 19-19/20", -1, true},
		{"bytes 0-9/20", 9, false},
		{"bytes 0-9/19", 10, false},
		{"bytes 0-20/20", 21, false},
		{"bytes 19-0/20", 20, false},
		{"units 0-9/20", 10, false},
		{"bytes */20", 0, false},
		{"bytes 0-9/20/20", 10, false},
	} {
		if got := validPartialMedia(tc.header, tc.length, 20); got != tc.ok {
			t.Errorf("%q length %d: got %t, want %t", tc.header, tc.length, got, tc.ok)
		}
	}
}

// A valid mirror must win over an origin describing bytes outside the signed size.
func TestPartialMediaFallsBackToMirror(t *testing.T) {
	respond := func(interval, body string) *httptest.Server {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Range") != "bytes=0-3" {
				t.Error("upstream did not receive requested range")
			}
			w.Header().Set("Content-Range", interval)
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write([]byte(body))
		}))
		t.Cleanup(srv.Close)
		return srv
	}
	origin := respond("bytes 19-22/20", "bad!")
	mirror := respond("bytes 0-3/20", "OggS")
	n := openTestNode(t)
	yes := true
	if _, err := n.SetSettings(SettingsInput{AllowLocal: &yes}); err != nil {
		t.Fatal(err)
	}
	cat := &record.Catalog{Endpoints: []string{origin.URL}, Mirrors: []string{mirror.URL}}
	med := record.Media{Hash: record.HashBytes(sum([]byte("original fixture"))), Type: "audio/ogg", Size: 20}
	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/media", nil)
	req.Header.Set("Range", "bytes=0-3")
	if err := n.proxy(rr, req, cat, med); err != nil {
		t.Fatal(err)
	}
	if rr.Code != http.StatusPartialContent || rr.Body.String() != "OggS" || rr.Header().Get("Content-Range") != "bytes 0-3/20" {
		t.Fatalf("wrong fallback: %d %q %v", rr.Code, rr.Body.String(), rr.Header())
	}
}
