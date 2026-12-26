package node

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/apv022/ares/internal/netx"
	"github.com/apv022/ares/internal/record"
)

var testOnion = "http://" + strings.Repeat("b", 56) + ".onion"

func catalog(t *testing.T, k *record.Key, seq int64, discoverable bool, title string) []byte {
	t.Helper()
	c := &record.Catalog{Type: record.TypeCatalog, V: 1, Artist: k.ID(), Catalog: "c" + strings.Repeat("a", 25), Seq: seq,
		Time: time.Now().Unix(), Name: "Test Artist", Endpoints: []string{testOnion}, Discoverable: discoverable,
		Tracks: []record.Track{{ID: "t" + strings.Repeat("a", 25), Title: title,
			Media: record.Media{Hash: "sha256:" + strings.Repeat("ab", 32), Type: "audio/ogg", Size: 1000}}}}
	env, err := record.Sign(k, c)
	if err != nil {
		t.Fatal(err)
	}
	return env.Marshal()
}

func withdrawal(t *testing.T, k *record.Key, seq int64, scope string) []byte {
	t.Helper()
	env, err := record.Sign(k, &record.Withdrawal{Type: record.TypeWithdrawal, V: 1, Artist: k.ID(), Seq: seq, Time: time.Now().Unix(), Scope: scope})
	if err != nil {
		t.Fatal(err)
	}
	return env.Marshal()
}

func codeOf(err error) string {
	if e := asError(err); e != nil {
		return e.Code
	}
	return ""
}

func TestIndexAcceptsOnlyNewerValidListedRecords(t *testing.T) {
	ix, err := openIndex(t.TempDir(), time.Now, t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	k, _ := record.NewKey()
	first := catalog(t, k, 10, true, "Harbor")
	if ok, err := ix.Accept(first, "test"); !ok || err != nil {
		t.Fatalf("first submit: %v %v", ok, err)
	}
	if ok, err := ix.Accept(first, "test"); ok || err != nil {
		t.Fatalf("same record again should be a no-op: %v %v", ok, err)
	}
	if _, err := ix.Accept(catalog(t, k, 9, true, "Older"), "test"); !errors.Is(err, ErrStale) {
		t.Fatalf("replay of an older record: want stale, got %v", err)
	}
	if _, err := ix.Accept(catalog(t, k, 10, true, "Different"), "test"); err == nil {
		t.Fatal("same seq with different content must be refused")
	}
	bad := catalog(t, k, 11, true, "Harbor")
	bad = []byte(strings.Replace(string(bad), "Harbor", "Hijack", 1))
	if _, err := ix.Accept(bad, "test"); err == nil {
		t.Fatal("tampered record accepted")
	}
	if hits := ix.Search("harb"); len(hits) != 1 || hits[0].Artist != k.ID() {
		t.Fatalf("search: %+v", hits)
	}
	// A newer non-discoverable catalog delists without being stored.
	if ok, err := ix.Accept(catalog(t, k, 12, false, "Harbor"), "test"); !ok || err != nil {
		t.Fatalf("opt-out: %v %v", ok, err)
	}
	if ix.Lookup(k.ID()) != nil || len(ix.Search("harbor")) != 0 {
		t.Fatal("opted-out catalog still listed")
	}
	if _, err := ix.Accept(catalog(t, k, 11, true, "Harbor"), "test"); !errors.Is(err, ErrStale) {
		t.Fatalf("replay after opt-out: %v", err)
	}
	// A non-discoverable catalog from an unknown artist is refused outright.
	k2, _ := record.NewKey()
	if _, err := ix.Accept(catalog(t, k2, 5, false, "Quiet"), "test"); codeOf(err) != "forbidden" {
		t.Fatalf("unlisted catalog: %v", err)
	}
	// Withdrawals are kept and block older catalogs.
	if ok, err := ix.Accept(catalog(t, k2, 6, true, "Quiet"), "test"); !ok || err != nil {
		t.Fatal(err)
	}
	if ok, err := ix.Accept(withdrawal(t, k2, 7, record.ScopeAll), "test"); !ok || err != nil {
		t.Fatal(err)
	}
	v, err := record.ParseVerify(ix.Lookup(k2.ID()), time.Now())
	if err != nil || v.Withdrawal == nil {
		t.Fatalf("withdrawal not kept: %v", err)
	}
	if len(ix.Search("quiet")) != 0 {
		t.Fatal("withdrawn artist still searchable")
	}
	// Operator rules.
	k3, _ := record.NewKey()
	if _, err := ix.SetRules(RulesInput{Deny: k3.ID()}); err != nil {
		t.Fatal(err)
	}
	if _, err := ix.Accept(catalog(t, k3, 5, true, "Denied"), "test"); codeOf(err) != "forbidden" {
		t.Fatalf("denied artist: %v", err)
	}
	p := "allowlist"
	if _, err := ix.SetRules(RulesInput{Policy: &p}); err != nil {
		t.Fatal(err)
	}
	k4, _ := record.NewKey()
	if _, err := ix.Accept(catalog(t, k4, 5, true, "Stranger"), "test"); codeOf(err) != "forbidden" {
		t.Fatalf("allowlist: %v", err)
	}
}

func TestIndexStatePersists(t *testing.T) {
	dir := t.TempDir()
	ix, _ := openIndex(dir, time.Now, t.Logf)
	k, _ := record.NewKey()
	if _, err := ix.Accept(catalog(t, k, 10, true, "Persist"), "test"); err != nil {
		t.Fatal(err)
	}
	ix2, err := openIndex(dir, time.Now, t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	if len(ix2.Search("persist")) != 1 {
		t.Fatal("index lost its entries on reopen")
	}
	ents, pos := ix2.Since(0, 100)
	if len(ents) != 1 || pos != 1 {
		t.Fatalf("export: %d entries, pos %d", len(ents), pos)
	}
}

func TestMatchCatalog(t *testing.T) {
	k, _ := record.NewKey()
	v, _ := record.ParseVerify(catalog(t, k, 1, true, "Low Tide Choir Hymn"), time.Now())
	if s, tr := MatchCatalog(v.Catalog, "tide"); s == 0 || len(tr) != 1 {
		t.Fatalf("track match: %d %v", s, tr)
	}
	if s, _ := MatchCatalog(v.Catalog, "test art"); s == 0 {
		t.Fatal("artist name prefix match")
	}
	if s, _ := MatchCatalog(v.Catalog, "zzz"); s != 0 {
		t.Fatal("unexpected match")
	}
}

func TestParseLink(t *testing.T) {
	k, _ := record.NewKey()
	tid := "t" + strings.Repeat("c", 25)
	host := strings.Repeat("d", 56) + ".onion"
	for in, want := range map[string]ParsedLink{
		"http://" + host + "/":                {Endpoint: "http://" + host},
		host + "/t/" + tid:                    {Endpoint: "http://" + host, Track: tid},
		"http://" + host + "/ares/v1/catalog": {Endpoint: "http://" + host},
		k.ID():                                {Artist: k.ID()},
		strings.ToUpper(k.ID()):               {Artist: k.ID()},
		"ares:" + k.ID() + "/" + tid:          {Artist: k.ID(), Track: tid},
	} {
		got, err := ParseLink(in)
		if err != nil || got != want {
			t.Errorf("ParseLink(%q) = %+v, %v; want %+v", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "ftp://x.onion", "http://user@" + host, "http://" + host + "/admin", "ares:nope"} {
		if _, err := ParseLink(bad); err == nil {
			t.Errorf("ParseLink(%q) accepted", bad)
		}
	}
}

func openTestNode(t *testing.T) *Node {
	t.Helper()
	n, err := Open(Options{Dir: t.TempDir(), Logf: t.Logf})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(n.WaitBackground)      // runs before the temp dir is removed
	n.ytmURL = "http://127.0.0.1:9/" // no YouTube Music API in tests: search falls back to the yt-dlp fixture
	n.lyricsGap = time.Millisecond
	n.lrclibURL = "http://127.0.0.1:9/" // no LRCLIB in tests: lrclib_test.go uses a stand-in
	return n
}

func TestListenerKeepsCatalogWhenDiscoveryIsWithdrawn(t *testing.T) {
	n := openTestNode(t)
	k, _ := record.NewKey()
	first := catalog(t, k, 10, true, "Kept")
	if _, err := n.ingest(first, "test"); err != nil {
		t.Fatal(err)
	}
	if hits := n.localMatches("kept", nil); len(hits) != 1 {
		t.Fatalf("before opt-out: %d hits", len(hits))
	}
	if _, err := n.ingest(withdrawal(t, k, 11, record.ScopeDiscovery), "index"); err != nil {
		t.Fatal(err)
	}
	if v := n.known(k.ID()); v == nil || v.Catalog == nil {
		t.Fatal("discovery opt-out took the catalog away")
	}
	if hits := n.localMatches("kept", nil); len(hits) != 0 {
		t.Fatal("delisted catalog still in Discover")
	}
	// Replaying the older discoverable catalog does not relist it.
	if _, err := n.ingest(first, "test"); err != nil && !errors.Is(err, ErrStale) {
		t.Fatal(err)
	}
	if hits := n.localMatches("kept", nil); len(hits) != 0 {
		t.Fatal("replayed catalog relisted")
	}
	// A newer discoverable catalog relists.
	if _, err := n.ingest(catalog(t, k, 12, true, "Kept"), "test"); err != nil {
		t.Fatal(err)
	}
	if hits := n.localMatches("kept", nil); len(hits) != 1 {
		t.Fatal("newer catalog not relisted")
	}
	// A full withdrawal removes it, and older catalogs are refused.
	if _, err := n.ingest(withdrawal(t, k, 13, record.ScopeAll), "test"); err != nil {
		t.Fatal(err)
	}
	if v := n.known(k.ID()); v == nil || v.Catalog != nil {
		t.Fatal("full withdrawal not applied")
	}
	if _, err := n.ingest(catalog(t, k, 12, true, "Kept"), "test"); !errors.Is(err, ErrStale) {
		t.Fatalf("replay after withdrawal: %v", err)
	}
}

func TestNetworkPolicy(t *testing.T) {
	p := netx.Policy{TorSOCKS: "socks5h://127.0.0.1:9050"}
	for _, u := range []string{"http://127.0.0.1:8080/", "http://localhost/", "http://10.0.0.5/", "http://example.com/", "file:///etc/passwd"} {
		if err := p.Check(u); err == nil {
			t.Errorf("%s allowed by default policy", u)
		}
	}
	if err := p.Check(testOnion + "/ares/v1/catalog"); err != nil {
		t.Errorf("onion refused: %v", err)
	}
	if err := (netx.Policy{}).Check(testOnion); err == nil {
		t.Error("onion allowed without Tor")
	}
	// Redirects are never followed, even to an allowed address.
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("secret")) }))
	defer target.Close()
	redir := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer redir.Close()
	lp := netx.Policy{AllowLocal: true}
	if _, err := lp.Get(context.Background(), lp.Client(5*time.Second), redir.URL, 1024); err == nil {
		t.Error("redirect followed")
	}
	// Bodies are bounded.
	big := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(make([]byte, 4096)) }))
	defer big.Close()
	if _, err := lp.Get(context.Background(), lp.Client(5*time.Second), big.URL, 1024); err == nil {
		t.Error("oversized body accepted")
	}
}

func TestManifestMatchesActions(t *testing.T) {
	for _, a := range Actions {
		if !strings.HasPrefix(a.Spec.Name, "ares.") || a.Spec.Description == "" || a.Fn == nil {
			t.Errorf("action %q incomplete", a.Spec.Name)
		}
	}
	if a, ok := ActionByName("ares.key_export"); !ok || !a.Spec.OutputSecret {
		t.Error("key export must be marked secret")
	}
	// app.json is generated by `ares manifest`; it must match the action table.
	raw, err := os.ReadFile("../../app.json")
	if err != nil {
		t.Fatal(err)
	}
	var file, gen any
	_ = json.Unmarshal(raw, &file)
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	b, _ := json.Marshal(Manifest(m["version"].(string)))
	_ = json.Unmarshal(b, &gen)
	if !reflect.DeepEqual(file, gen) {
		t.Fatal("app.json is out of date: run `go run ./cmd/ares manifest > app.json`")
	}
}

// An origin that serves different bytes than its signed catalog names is caught, and the
// track is refused from then on.
func TestSubstitutedMediaIsRefused(t *testing.T) {
	good := []byte("OggS" + strings.Repeat("g", 2000))
	evil := []byte("OggS" + strings.Repeat("e", 2000))
	k, _ := record.NewKey()
	var origin *httptest.Server
	origin = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(evil)
	}))
	defer origin.Close()
	c := &record.Catalog{Type: record.TypeCatalog, V: 1, Artist: k.ID(), Catalog: "c" + strings.Repeat("a", 25), Seq: 5,
		Time: time.Now().Unix(), Name: "Swapper", Endpoints: []string{origin.URL}, Discoverable: true,
		Tracks: []record.Track{{ID: "t" + strings.Repeat("a", 25), Title: "Swap",
			Media: record.Media{Hash: record.HashBytes(sum(good)), Type: "audio/ogg", Size: int64(len(good))}}}}
	env, err := record.Sign(k, c)
	if err != nil {
		t.Fatal(err)
	}
	n := openTestNode(t)
	yes := true
	if _, err := n.SetSettings(SettingsInput{AllowLocal: &yes}); err != nil {
		t.Fatal(err)
	}
	if _, err := n.ingest(env.Marshal(), "test"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		req := httptest.NewRequest("GET", "/api/play/x", nil)
		req.Header.Set("X-Ares-Verified", "1")
		rec := httptest.NewRecorder()
		n.ServePlay(rec, req, k.ID(), c.Tracks[0].ID)
		if rec.Code != http.StatusBadGateway || bytes.Contains(rec.Body.Bytes(), evil[4:20]) {
			t.Fatalf("attempt %d: substituted media served: %d", i, rec.Code)
		}
	}
	rec := httptest.NewRecorder()
	n.ServePlay(rec, httptest.NewRequest("GET", "/api/play/x", nil), k.ID(), c.Tracks[0].ID)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("streaming after a bad hash: %d", rec.Code)
	}
}

func TestColdSmallTrackVerifiesOnceAndSeeksOnMirror(t *testing.T) {
	body := []byte("OggS" + strings.Repeat("a", 2000))
	var requests atomic.Int64
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(503) }))
	defer origin.Close()
	mirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = w.Write(body)
	}))
	defer mirror.Close()
	k, _ := record.NewKey()
	c := &record.Catalog{Type: record.TypeCatalog, V: 1, Artist: k.ID(), Catalog: "c" + strings.Repeat("a", 25), Seq: 5,
		Time: time.Now().Unix(), Name: "Fixture Artist", Endpoints: []string{origin.URL}, Mirrors: []string{mirror.URL},
		Tracks: []record.Track{{ID: "t" + strings.Repeat("a", 25), Title: "Fixture",
			Media: record.Media{Hash: record.HashBytes(sum(body)), Type: "audio/ogg", Size: int64(len(body))}}}}
	env, err := record.Sign(k, c)
	if err != nil {
		t.Fatal(err)
	}
	n := openTestNode(t)
	yes := true
	if _, err := n.SetSettings(SettingsInput{AllowLocal: &yes}); err != nil {
		t.Fatal(err)
	}
	if _, err := n.ingest(env.Marshal(), "fixture"); err != nil {
		t.Fatal(err)
	}
	for _, rangeHeader := range []string{"bytes=0-3", "bytes=4-7"} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/api/play/fixture", nil)
		req.Header.Set("Range", rangeHeader)
		n.ServePlay(rec, req, k.ID(), c.Tracks[0].ID)
		if rec.Code != http.StatusPartialContent || rec.Body.Len() != 4 {
			t.Fatalf("seek status=%d body=%q", rec.Code, rec.Body.String())
		}
	}
	if requests.Load() != 1 {
		t.Fatalf("upstream whole-track transfers = %d, want 1", requests.Load())
	}
}

func TestRestartedIndexDeliversWithdrawalToAnOfflinePeer(t *testing.T) {
	dir := t.TempDir()
	origin, err := openIndex(dir, time.Now, t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	peer, err := openIndex(t.TempDir(), time.Now, t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	k, _ := record.NewKey()
	listed := catalog(t, k, 11, true, "Harbor")
	for _, ix := range []*Index{origin, peer} {
		if ok, err := ix.Accept(listed, "fixture"); !ok || err != nil {
			t.Fatalf("accept catalog: %t %v", ok, err)
		}
	}
	cursor := origin.Info().Pos
	if ok, err := origin.Accept(withdrawal(t, k, 12, record.ScopeDiscovery), "fixture"); !ok || err != nil {
		t.Fatalf("accept withdrawal: %t %v", ok, err)
	}
	origin, err = openIndex(dir, time.Now, t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	page, next := origin.Since(cursor, 1)
	if next <= cursor || len(page) != 1 {
		t.Fatalf("missing withdrawal after restart: next=%d page=%v", next, page)
	}
	if ok, err := peer.Accept(page[0].Record, "peer"); !ok || err != nil {
		t.Fatalf("peer accepts withdrawal: %t %v", ok, err)
	}
	if len(peer.Search("harbor")) != 0 {
		t.Fatal("withdrawn artist kept in peer search")
	}
	if _, err := peer.Accept(listed, "replay"); !errors.Is(err, ErrStale) {
		t.Fatalf("peer accepted replay: %v", err)
	}
}

func TestDiscoverFetchesTheNextIndexPage(t *testing.T) {
	index := openTestNode(t)
	for i := 0; i < maxSearchHits+5; i++ {
		k, _ := record.NewKey()
		if _, err := index.index.Accept(catalog(t, k, 1, true, "Shared title"), "fixture"); err != nil {
			t.Fatal(err)
		}
	}
	first, next := index.index.SearchPage("shared", 0)
	second, end := index.index.SearchPage("shared", next)
	if len(first) != maxSearchHits || next != maxSearchHits || len(second) != 5 || end != 0 {
		t.Fatalf("index page lengths %d/%d, cursors %d/%d", len(first), len(second), next, end)
	}
	if first[len(first)-1].Artist >= second[0].Artist {
		t.Fatal("search page ordering is not stable")
	}
	srv := httptest.NewServer(index.IndexHandler())
	defer srv.Close()
	listener := openTestNode(t)
	yes := true
	if _, err := listener.SetSettings(SettingsInput{AllowLocal: &yes}); err != nil {
		t.Fatal(err)
	}
	if _, err := listener.AddIndex(srv.URL, "Fixture Index"); err != nil {
		t.Fatal(err)
	}
	results, err := listener.Search(context.Background(), "shared")
	if err != nil {
		t.Fatal(err)
	}
	if len(results.Hits) != 55 || len(results.Errors) != 0 {
		t.Fatalf("merged search got %d hits, errors %v", len(results.Hits), results.Errors)
	}
}
