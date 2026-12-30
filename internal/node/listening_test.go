package node

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/apv022/ares/internal/media"
	"github.com/apv022/ares/internal/record"
)

// signedCatalog makes and ingests a catalog with the given tracks (credits are "Name:role").
func signedCatalog(t *testing.T, n *Node, name string, typ string, tracks map[string][]string) (*record.Key, []record.Track) {
	t.Helper()
	k, err := record.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	var ts []record.Track
	i := 0
	for title, credits := range tracks {
		i++
		tr := record.Track{ID: record.NewTrackID(), Title: title, DurationMS: 60000,
			Media: record.Media{Hash: record.HashBytes(sum([]byte(name + title))), Type: typ, Size: 1000}}
		for _, c := range credits {
			nm, role, _ := strings.Cut(c, ":")
			tr.Credits = append(tr.Credits, record.Credit{Name: nm, Role: role})
		}
		ts = append(ts, tr)
	}
	c := &record.Catalog{Type: record.TypeCatalog, V: 1, Artist: k.ID(), Catalog: record.NewCatalogID(), Seq: 3,
		Time: time.Now().Unix(), Name: name, Endpoints: []string{"http://127.0.0.1:1"}, Tracks: ts}
	env, err := record.Sign(k, c)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := n.ingest(env.Marshal(), "test"); err != nil {
		t.Fatal(err)
	}
	return k, ts
}

func TestSessionValidatesAndResumesAfterRestart(t *testing.T) {
	dir := t.TempDir()
	n, err := Open(Options{Dir: dir, Logf: t.Logf})
	if err != nil {
		t.Fatal(err)
	}
	k, ts := signedCatalog(t, n, "Glass Harbor", "audio/ogg", map[string][]string{"One": nil, "Two": nil})
	a := k.ID()
	ref := func(i int) QueueRef { return QueueRef{Artist: a, Track: ts[i].ID} }
	for _, bad := range []Session{
		{Queue: []QueueRef{{Artist: "nope", Track: ts[0].ID}}},
		{Current: &QueueRef{Artist: a, Track: "t-bad"}},
		{Queue: make([]QueueRef, 101)},
		{Speed: 3},
		{Repeat: "sometimes"},
		{PositionMS: -1},
		{Queue: []QueueRef{{Artist: a, Track: ts[0].ID, Draft: "sha256:zz"}}},
	} {
		if _, err := n.SaveSession(bad, false); err == nil {
			t.Fatalf("accepted bad session %+v", bad)
		}
	}
	if _, err := n.SaveSession(Session{Current: &QueueRef{Artist: a, Track: ts[1].ID}, Queue: []QueueRef{ref(0)},
		PositionMS: 42000, Shuffle: true, Repeat: "all", Speed: 1.25}, false); err != nil {
		t.Fatal(err)
	}
	n2, err := Open(Options{Dir: dir, Logf: t.Logf})
	if err != nil {
		t.Fatal(err)
	}
	l := n2.Listening()
	s := l["session"].(map[string]any)
	cur := s["current"].(*TrackView)
	q := s["queue"].([]TrackView)
	if cur.Title != ts[1].Title || !cur.Available || cur.Name != "Glass Harbor" || len(q) != 1 || q[0].Title != ts[0].Title ||
		s["position_ms"].(int64) != 42000 || s["repeat"] != "all" || s["speed"].(float64) != 1.25 || s["shuffle"] != true {
		t.Fatalf("resumed session %+v current %+v queue %+v", s, cur, q)
	}
	if l["history_enabled"] != true {
		t.Fatal("history should default to on")
	}
}

func TestHistoryRecordsMovesAndErases(t *testing.T) {
	n := openTestNode(t)
	k, ts := signedCatalog(t, n, "Ember Lines", "audio/ogg", map[string][]string{"A": nil, "B": nil})
	add := func(i int) {
		if _, err := n.AddHistory(QueueRef{Artist: k.ID(), Track: ts[i].ID}, false); err != nil {
			t.Fatal(err)
		}
	}
	add(0)
	add(1)
	add(0)
	h := n.History(0)["tracks"].([]TrackView)
	if len(h) != 2 || h[0].Track != ts[0].ID || h[1].Track != ts[1].ID || h[0].Played == nil {
		t.Fatalf("history %+v", h)
	}
	if _, err := n.AddHistory(QueueRef{Artist: "x", Track: ts[0].ID}, false); err == nil {
		t.Fatal("accepted a bad reference")
	}
	if _, err := n.SetHistory(false, false, false); err != nil {
		t.Fatal(err)
	}
	add(1)
	if got := n.History(0); got["enabled"] != false || len(got["tracks"].([]TrackView)) != 0 {
		t.Fatalf("history kept while off: %+v", got)
	}
	if _, err := n.SetHistory(true, false, false); err != nil {
		t.Fatal(err)
	}
	add(1)
	if got := n.History(0)["tracks"].([]TrackView); len(got) != 1 {
		t.Fatalf("history after re-enabling: %+v", got)
	}
	for i := 0; i < maxHistory+20; i++ {
		_, _ = n.AddHistory(QueueRef{Artist: k.ID(), Track: record.NewTrackID()}, false)
	}
	if got := n.History(1000)["tracks"].([]TrackView); len(got) != maxHistory {
		t.Fatalf("history not bounded: %d", len(got))
	}
}

func TestLikeSavesAndUnlikeKeepsTheSavedTrack(t *testing.T) {
	n := openTestNode(t)
	k, ts := signedCatalog(t, n, "Northbound", "audio/ogg", map[string][]string{"Aurora": nil})
	if _, err := n.Like(k.ID(), ts[0].ID, false, false); err == nil {
		t.Fatal("unliked a track that is not saved")
	}
	it, err := n.Like(k.ID(), ts[0].ID, true, false)
	if err != nil || !it.Liked || it.LikedAt.IsZero() {
		t.Fatalf("like: %+v %v", it, err)
	}
	lib := n.Library()
	if len(lib) != 1 || !lib[0].Liked {
		t.Fatalf("library after like: %+v", lib)
	}
	if it, err = n.Like(k.ID(), ts[0].ID, false, false); err != nil || it.Liked {
		t.Fatalf("unlike: %+v %v", it, err)
	}
	if lib = n.Library(); len(lib) != 1 || lib[0].Liked {
		t.Fatalf("unlike removed the saved track or kept the like: %+v", lib)
	}
	if _, err := n.Like(k.ID(), record.NewTrackID(), true, false); err == nil {
		t.Fatal("liked a track that is not in the catalog")
	}
}

func TestRadioUsesSharedCreditsAndSpreadsArtists(t *testing.T) {
	n := openTestNode(t)
	seedKey, seedTracks := signedCatalog(t, n, "Glass Harbor", "audio/ogg", map[string][]string{
		"Seed": {"Ivo Lent:producer"}, "Harbor Two": nil, "Harbor Three": nil})
	otherKey, _ := signedCatalog(t, n, "Ember Lines", "audio/ogg", map[string][]string{"Shares Ivo": {"ivo lent:mixing"}, "Ember Solo": nil})
	thirdKey, _ := signedCatalog(t, n, "Velvet Static", "audio/ogg", map[string][]string{"Static": nil})
	if _, err := n.FollowLink(context.Background(), thirdKey.ID()); err != nil {
		t.Fatal(err)
	}
	var seed record.Track
	for _, tr := range seedTracks {
		if tr.Title == "Seed" {
			seed = tr
		}
	}
	r, err := n.Radio(seedKey.ID(), seed.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	out := r["tracks"].([]TrackView)
	if len(out) != 5 {
		t.Fatalf("radio size %d: %+v", len(out), out)
	}
	if out[0].Title != "Shares Ivo" || !strings.HasPrefix(out[0].Reason, "Shares credits") || out[0].Artist != otherKey.ID() {
		t.Fatalf("shared credit not first: %+v", out[0])
	}
	for i := 1; i < len(out); i++ {
		if out[i].Artist == out[i-1].Artist && out[i].Artist != seedKey.ID() {
			t.Fatalf("same artist twice in a row while others waited: %+v", out)
		}
		if out[i].Track == seed.ID {
			t.Fatal("radio repeated the seed")
		}
	}
	reasons := map[string]string{}
	for _, v := range out {
		reasons[v.Title] = v.Reason
	}
	if reasons["Static"] != "From an artist you follow" || reasons["Harbor Two"] != "More from Glass Harbor" {
		t.Fatalf("reasons %+v", reasons)
	}
	if _, err := n.Radio(seedKey.ID(), record.NewTrackID(), 10); err == nil {
		t.Fatal("radio from an unknown seed")
	}
	lone := openTestNode(t)
	lk, lt := signedCatalog(t, lone, "Alone", "audio/ogg", map[string][]string{"Only": nil})
	r, err = lone.Radio(lk.ID(), lt[0].ID, 10)
	if err != nil || len(r["tracks"].([]TrackView)) != 0 || r["note"] == nil {
		t.Fatalf("empty radio should explain itself: %+v %v", r, err)
	}
}

func TestLyricsComeOnlyFromVerifiedFLAC(t *testing.T) {
	ctx := context.Background()
	n := openTestNode(t)
	flac, err := os.ReadFile("../../fixtures/audio/low-tide.flac")
	if err != nil {
		t.Fatal(err)
	}
	tagged, err := media.WithFLACComments(flac, "TITLE=Low Tide", "LYRICS=[00:01.00]First line\r\n[00:02.50]Second line")
	if err != nil {
		t.Fatal(err)
	}
	tr, err := n.UploadAudio(ctx, bytes.NewReader(tagged), "low-tide.flac")
	if err != nil {
		t.Fatal(err)
	}
	if tr.TagSuggestions == nil || !strings.Contains(tr.TagSuggestions.Lyrics, "Second line") {
		t.Fatalf("tags %+v", tr.TagSuggestions)
	}
	got, err := n.Lyrics(ctx, n.ArtistID(), tr.ID, "")
	if err != nil || got["available"] != true {
		t.Fatalf("own lyrics: %+v %v", got, err)
	}
	lines := got["synced"].([]LyricLine)
	if len(lines) != 2 || lines[1].MS != 2500 || lines[1].Text != "Second line" {
		t.Fatalf("synced %+v", lines)
	}
	plain, err := n.UploadAudio(ctx, bytes.NewReader(flac), "plain.flac")
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := n.Lyrics(ctx, n.ArtistID(), plain.ID, ""); got["available"] != false {
		t.Fatalf("lyrics from an untagged file: %+v", got)
	}
	k, ts := signedCatalog(t, n, "Remote", "audio/flac", map[string][]string{"Cold": nil})
	if got, _ := n.Lyrics(ctx, k.ID(), ts[0].ID, ""); got["available"] != false || !strings.Contains(got["reason"].(string), "Download on host") {
		t.Fatalf("uncached remote lyrics: %+v", got)
	}
	ok, ots := signedCatalog(t, n, "Ogg", "audio/ogg", map[string][]string{"Ogg": nil})
	if got, _ := n.Lyrics(ctx, ok.ID(), ots[0].ID, ""); got["available"] != false || !strings.Contains(got["reason"].(string), "Download on host") {
		t.Fatalf("uncached ogg lyrics: %+v", got)
	}
	wk, wts := signedCatalog(t, n, "Wav", "audio/wav", map[string][]string{"Wav": nil})
	if got, _ := n.Lyrics(ctx, wk.ID(), wts[0].ID, ""); got["available"] != false || !strings.Contains(got["reason"].(string), "no lyrics field") {
		t.Fatalf("wav lyrics: %+v", got)
	}
	// Ogg comment headers and MP3 ID3 tags carry lyrics too.
	oggSrc, _ := os.ReadFile("../../fixtures/audio/first-light.ogg")
	oggTagged, err := media.WithOggComments(oggSrc, "TITLE=First Light", "LYRICS=Plain ogg lyrics")
	if err != nil {
		t.Fatal(err)
	}
	mp3Src, _ := os.ReadFile("../../fixtures/audio/harbor-drift.mp3")
	mp3Tagged := media.WithID3(mp3Src, map[string]string{"TIT2": "Harbor Drift", "USLT": "[00:00.50]MP3 line one\n[00:01.50]MP3 line two", "TXXX:REPLAYGAIN_TRACK_GAIN": "-4.00 dB"})
	for name, data := range map[string][]byte{"first-light.ogg": oggTagged, "harbor-drift.mp3": mp3Tagged} {
		tr, err := n.UploadAudio(ctx, bytes.NewReader(data), name)
		if err != nil {
			t.Fatal(err)
		}
		got, err := n.Lyrics(ctx, n.ArtistID(), tr.ID, "")
		if err != nil || got["available"] != true {
			t.Fatalf("%s lyrics: %+v %v", name, got, err)
		}
		if name == "harbor-drift.mp3" && (len(got["synced"].([]LyricLine)) != 2 || got["gain_db"] != -4.0) {
			t.Fatalf("mp3 synced lyrics and gain: %+v", got)
		}
	}
}

func TestParseLRC(t *testing.T) {
	got := parseLRC("[00:12.34]Hello\n[01:02.5][01:10.00]Chorus\nnot timed\n[bad]x")
	if len(got) != 3 || got[0].MS != 12340 || got[1].MS != 62500 || got[2].MS != 70000 || got[2].Text != "Chorus" {
		t.Fatalf("parsed %+v", got)
	}
	if parseLRC("plain\nlyrics\nonly") != nil {
		t.Fatal("plain lyrics parsed as timed")
	}
	if _, ok := lrcStamp("00:61.00"); ok {
		t.Fatal("accepted 61 seconds")
	}
}

func TestDelayedStreamHistory(t *testing.T) {
	n := openTestNode(t)
	k, tracks := signedCatalog(t, n, "Ember Lines", "audio/ogg", map[string][]string{"A": nil, "B": nil})
	add := func(i int, delay time.Duration) {
		t.Helper()
		if _, err := n.addHistory(QueueRef{Artist: k.ID(), Track: tracks[i].ID}, delay, false); err != nil {
			t.Fatal(err)
		}
	}
	add(1, 0)
	add(0, 10*time.Second) // earlier playback finished saving later
	add(1, 20*time.Second) // an older save cannot displace a replay
	check := func(n *Node) {
		h := n.History(0)["tracks"].([]TrackView)
		if len(h) != 2 || h[0].Track != tracks[1].ID || h[1].Track != tracks[0].ID || !h[0].Played.After(*h[1].Played) {
			t.Fatal(h)
		}
	}
	check(n)
	reopened, err := Open(Options{Dir: n.dir, Logf: t.Logf})
	if err != nil {
		t.Fatal(err)
	}
	check(reopened)
	if _, err = n.SetHistory(true, true, false); err != nil {
		t.Fatal(err)
	}
	add(0, 10*time.Second)
	if len(n.History(0)["tracks"].([]TrackView)) != 0 {
		t.Fatal("late save restored erased play")
	}
}
