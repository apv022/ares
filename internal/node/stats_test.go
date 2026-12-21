package node

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestListeningStatsAndPlaylists(t *testing.T) {
	ctx := context.Background()
	y, m, d := time.Now().UTC().AddDate(0, 0, 1).Date()
	clock := time.Date(y, m, d, 22, 30, 0, 0, time.UTC)
	n, err := Open(Options{Dir: t.TempDir(), Logf: t.Logf, Now: func() time.Time { return clock }})
	if err != nil {
		t.Fatal(err)
	}
	ka, ta := signedCatalog(t, n, "Glass Harbor", "audio/ogg", map[string][]string{"One": {"Ivo Lent:producer"}, "Two": nil})
	kb, tb := signedCatalog(t, n, "Ember Lines", "audio/ogg", map[string][]string{"Three": {"Ivo Lent:producer"}, "Four": nil})
	byTitle := map[string]QueueRef{}
	for _, tr := range ta {
		byTitle[tr.Title] = QueueRef{Artist: ka.ID(), Track: tr.ID}
	}
	for _, tr := range tb {
		byTitle[tr.Title] = QueueRef{Artist: kb.ID(), Track: tr.ID}
	}
	logp := func(title string, secs int) map[string]any {
		t.Helper()
		r, err := n.LogPlay(byTitle[title], secs, false)
		if err != nil {
			t.Fatal(err)
		}
		clock = clock.Add(2 * time.Minute)
		return r
	}
	for i := 0; i < 3; i++ {
		if r := logp("One", 60); r["play"] != true {
			t.Fatalf("a full listen did not count: %v", r)
		}
	}
	if r := logp("Two", 10); r["play"] != false {
		t.Fatalf("10 seconds of a 60-second track counted as a play: %v", r)
	}
	clock = time.Date(y, m, d+1, 8, 0, 40, 0, time.UTC)
	logp("Three", 40)
	if _, err := n.LogPlay(byTitle["One"], 0, false); err == nil {
		t.Fatal("accepted zero seconds")
	}

	s, err := n.Stats(ctx, "month", 0)
	if err != nil {
		t.Fatal(err)
	}
	top := s["top_tracks"].([]StatTrack)
	artists := s["top_artists"].([]StatArtist)
	if s["plays"] != 4 || s["minutes"] != 3.8 || len(top) != 3 || top[0].Title != "One" || top[0].Plays != 3 ||
		artists[0].Name != "Glass Harbor" || artists[0].Plays != 3 || s["peak_hour"] != 22 || s["listening_oclock"] != "10 PM" {
		t.Fatalf("stats: %+v", s)
	}
	if cr := s["credits"].([]nameShare); len(cr) != 1 || cr[0].Name != "Ivo Lent" {
		t.Fatalf("credits: %+v", cr)
	}
	if s["streak_days"] != 2 || s["days_listened"] != 2 {
		t.Fatalf("streak %v days %v", s["streak_days"], s["days_listened"])
	}
	traits := map[string]float64{}
	for _, tr := range s["traits"].([]Trait) {
		traits[tr.Key] = tr.Value
	}
	if traits["repeat"] != 0.75 || traits["night"] < 0.7 || traits["explorer"] != 1 {
		t.Fatalf("traits: %+v", traits)
	}
	if local, _ := n.Stats(ctx, "month", -7*60); local["peak_hour"] != 15 {
		t.Fatalf("clock in UTC-7: %v", local["peak_hour"])
	}
	if _, err := n.Stats(ctx, "decade", 0); err == nil {
		t.Fatal("accepted a bad period")
	}

	// Private session: nothing recorded until it ends.
	if _, err := n.SetPrivate(true, false); err != nil {
		t.Fatal(err)
	}
	if r := logp("Four", 60); r["recorded"] != false {
		t.Fatalf("recorded during a private session: %v", r)
	}
	if s, _ := n.Stats(ctx, "month", 0); s["private_until"] == nil {
		t.Fatal("stats don't show the private session")
	}
	if _, err := n.SetPrivate(false, false); err != nil {
		t.Fatal(err)
	}

	// Playlists from listening.
	r, err := n.MakePlaylist(ctx, "on_repeat", "", 10, false)
	if err != nil {
		t.Fatal(err)
	}
	pl := r["playlist"].(Playlist)
	if pl.Name != "On repeat" || len(pl.Tracks) != 2 || pl.Tracks[0].Track != byTitle["One"].Track {
		t.Fatalf("on repeat: %+v", pl)
	}
	r, err = n.MakePlaylist(ctx, "discover", "New to me", 10, false)
	if err != nil {
		t.Fatal(err)
	}
	pl = r["playlist"].(Playlist)
	for _, tr := range pl.Tracks {
		for _, played := range []string{"One", "Two", "Three"} {
			if tr.Track == byTitle[played].Track {
				t.Fatalf("discover picked %s, which was played", played)
			}
		}
	}
	if len(pl.Tracks) != 1 || pl.Tracks[0].Track != byTitle["Four"].Track {
		t.Fatalf("discover: %+v", pl)
	}
	if _, err := n.MakePlaylist(ctx, "forgotten", "", 10, false); err == nil || !strings.Contains(err.Error(), "60 days") {
		t.Fatalf("forgotten with nothing old: %v", err)
	}
	clock = clock.Add(70 * 24 * time.Hour)
	if r, err = n.MakePlaylist(ctx, "forgotten", "", 10, false); err != nil {
		t.Fatal(err)
	}
	if pl = r["playlist"].(Playlist); len(pl.Tracks) != 1 || pl.Tracks[0].Track != byTitle["One"].Track {
		t.Fatalf("forgotten: %+v", pl)
	}
	if s, _ := n.Stats(ctx, "week", 0); s["plays"] != 0 {
		t.Fatalf("week window kept old plays: %v", s["plays"])
	}
	if s, _ := n.Stats(ctx, "all", 0); s["plays"] != 4 || s["counts"].(map[string]int)["plays_all_time"] != 4 {
		t.Fatalf("all time: %v", s["plays"])
	}

	// Turning history off erases the stats too.
	if _, err := n.SetHistory(false, false, false); err != nil {
		t.Fatal(err)
	}
	if s, _ := n.Stats(ctx, "all", 0); s["plays"] != 0 || s["note"] == nil {
		t.Fatalf("stats after history off: %+v", s)
	}
	if r := logp("One", 60); r["recorded"] != false {
		t.Fatal("recorded with history off")
	}
}
