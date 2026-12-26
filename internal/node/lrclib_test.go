package node

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Made-up lyrics only.
const (
	fakeLineLRC = "[00:01.00]Paper lanterns over water\n[00:04.50]\n[00:09.00]Counting boats along the shore"
	fakeWordDoc = `version: '1.0'
metadata:
  title: 'Paper Moon'
  artist: 'The Band'
  offset_ms: 0
lines:
  - text: 'Paper lanterns glow'
    start_ms: 1000
    end_ms: 3000
    words:
      - text: 'Paper '
        start_ms: 1000
        end_ms: 1500
      - text: 'lanterns '
        start_ms: 1500
        end_ms: 2200
      - text: 'glow'
        start_ms: 2200
        end_ms: 3000
  - text: 'Over the bay'
    start_ms: 7000
    words:
      - text: 'Over '
        start_ms: 7000
      - text: 'the '
        start_ms: 7400
      - text: 'bay'
        start_ms: 7800
        end_ms: 9000
`
)

type fakeLRCLIB struct {
	srv     *httptest.Server
	mu      sync.Mutex
	asked   []string
	agents  []string
	entries []lrclibRecord
	busy    atomic.Int32 // answer this many requests with 503 Retry-After: 1
}

func newFakeLRCLIB(t *testing.T, entries ...lrclibRecord) *fakeLRCLIB {
	f := &fakeLRCLIB{entries: entries}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.asked = append(f.asked, r.URL.Path+"?"+r.URL.RawQuery)
		f.agents = append(f.agents, r.UserAgent())
		f.mu.Unlock()
		if f.busy.Load() > 0 {
			f.busy.Add(-1)
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(503)
			return
		}
		q := r.URL.Query()
		match := func(e lrclibRecord) bool {
			return strings.EqualFold(e.TrackName, q.Get("track_name")) && strings.EqualFold(e.ArtistName, q.Get("artist_name"))
		}
		switch r.URL.Path {
		case "/api/get":
			for _, e := range f.entries {
				var d float64
				_ = json.Unmarshal([]byte(q.Get("duration")), &d)
				if match(e) && (q.Get("duration") == "" || e.Duration-d <= 2 && d-e.Duration <= 2) {
					_ = json.NewEncoder(w).Encode(e)
					return
				}
			}
			w.WriteHeader(404)
			_, _ = w.Write([]byte(`{"message":"Failed to find specified track","name":"TrackNotFound","statusCode":404}`))
		case "/api/search":
			out := []lrclibRecord{}
			for _, e := range f.entries {
				if strings.Contains(strings.ToLower(e.TrackName), strings.ToLower(strings.Fields(q.Get("track_name"))[0])) {
					out = append(out, e)
				}
			}
			_ = json.NewEncoder(w).Encode(out)
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeLRCLIB) count() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.asked) }

func TestLRCLIBPicksTheRightVersion(t *testing.T) {
	ctx := context.Background()
	f := newFakeLRCLIB(t,
		lrclibRecord{ID: 1, TrackName: "Blue Horizon (2012 Version)", ArtistName: "The Band", Duration: 305, SyncedLyrics: "[00:02.00]A different timing"},
		lrclibRecord{ID: 2, TrackName: "Blue Horizon", ArtistName: "The Band", Duration: 303, SyncedLyrics: fakeLineLRC},
		lrclibRecord{ID: 3, TrackName: "Paper Moon (Ana's Version)", ArtistName: "The Band", Duration: 236, HasWordSync: true, Lyricsfile: fakeWordDoc, SyncedLyrics: "[00:01.00]Paper lanterns glow"},
		lrclibRecord{ID: 4, TrackName: "Paper Moon", ArtistName: "The Band", Duration: 235, Instrumental: true},
	)
	n := openTestNode(t)
	n.lrclibURL = f.srv.URL
	// The plain song, from a YouTube title with upload notes: the plain entry, not the 2012 one.
	got, err := n.LRCLIBTimed(ctx, "The Band - Blue Horizon (Official Video)", "The Band - Topic", "", 303400)
	if err != nil || got != fakeLineLRC {
		t.Fatalf("plain: %q %v", got, err)
	}
	// The 2012 version: its own timing.
	if got, _ := n.LRCLIBTimed(ctx, "Blue Horizon (2012 Version)", "The Band", "", 305000); !strings.Contains(got, "different timing") {
		t.Fatalf("2012: %q", got)
	}
	// A version LRCLIB doesn't have never borrows another's timing.
	if got, _ := n.LRCLIBTimed(ctx, "Blue Horizon (Live)", "The Band", "", 303000); got != "" {
		t.Fatalf("live took %q", got)
	}
	// Too long or too short by more than 2 s: not this recording.
	if got, _ := n.LRCLIBTimed(ctx, "Blue Horizon", "The Band", "", 310000); got != "" {
		t.Fatalf("7 s longer took %q", got)
	}
	// Word times from the Lyricsfile, kept as enhanced LRC.
	got, _ = n.LRCLIBTimed(ctx, "Paper Moon (Ana's Version)", "The Band", "Paper Moon (Ana's Version)", 236000)
	lines := parseLRC(got)
	if len(lines) != 2 || len(lines[0].Words) != 3 || lines[0].Words[1].MS != 1500 || lines[0].Words[1].Text != "lanterns " || lines[0].EndMS != 3000 || lines[1].EndMS != 9000 || lines[0].Text != "Paper lanterns glow" {
		t.Fatalf("word times: %q -> %+v", got, lines)
	}
	// An instrumental entry has nothing to show.
	if got, _ := n.LRCLIBTimed(ctx, "Paper Moon", "The Band", "", 235000); got != "" {
		t.Fatalf("instrumental: %q", got)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, a := range f.agents {
		if !strings.HasPrefix(a, "Ares/") || !strings.Contains(a, "github.com/apv022/ares") {
			t.Fatalf("LRCLIB asks clients to name themselves: %q", a)
		}
	}
}

// One request at a time, apart; a busy answer pauses for Retry-After.
func TestLRCLIBIsGentle(t *testing.T) {
	f := newFakeLRCLIB(t, lrclibRecord{TrackName: "Blue Horizon", ArtistName: "The Band", Duration: 303, SyncedLyrics: fakeLineLRC})
	n := openTestNode(t)
	n.lrclibURL = f.srv.URL
	f.busy.Store(1)
	if _, err := n.LRCLIBTimed(context.Background(), "Blue Horizon", "The Band", "", 303000); err == nil {
		t.Fatal("a busy answer is an error, so the song is asked again later")
	}
	began := time.Now()
	got, err := n.LRCLIBTimed(context.Background(), "Blue Horizon", "The Band", "", 303000)
	if err != nil || got == "" {
		t.Fatal(got, err)
	}
	if time.Since(began) < 900*time.Millisecond {
		t.Fatalf("Retry-After not honoured: asked again after %v", time.Since(began))
	}
	var wg sync.WaitGroup
	began = time.Now()
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = n.LRCLIBTimed(context.Background(), "Blue Horizon", "The Band", "", 303000)
		}()
	}
	wg.Wait()
	if took := time.Since(began); took < 2*lrclibGap-50*time.Millisecond {
		t.Fatalf("three requests in %v: not spaced", took)
	}
}

// Every download comes with its timed lyrics, saved beside the song, and they play offline.
// When LRCLIB has none, YouTube Music's untimed text stays; a slow LRCLIB never holds up the song.
func TestDownloadBringsTimedLyrics(t *testing.T) {
	ctx := context.Background()
	f := newFakeLRCLIB(t, lrclibRecord{TrackName: "Blue Horizon", ArtistName: "The Band", Duration: 303, SyncedLyrics: fakeLineLRC})
	n, _ := versionNode(t)
	n.ytmURL = "http://127.0.0.1:1/"
	n.lrclibURL = f.srv.URL
	s := song{ID: "lyrics00001", Title: "Blue Horizon", Artist: "The Band", Album: "Out of Reach", DurationMS: 303000}
	n.offerSongs([]song{s, {ID: "lyrics00002", Title: "Nobody Knows", Artist: "The Band", DurationMS: 200000}})
	track := saveAs(t, n, s) // the stand-in file is short: saveAs gives it the listed length
	lt := n.localByID(track)
	// The background lookup started at import saw the stand-in's own length; a real download
	// has the right one, so ask as the download would.
	time.Sleep(200 * time.Millisecond)
	_ = os.Remove(n.lrclibMark(track, "none"))
	n.lyricsLater(track)
	deadline := time.Now().Add(5 * time.Second)
	for len(parseLRC(n.savedLyrics(*lt))) == 0 && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if got := n.savedLyrics(*lt); got != fakeLineLRC {
		t.Fatalf("lyrics beside the song: %q", got)
	}
	// Offline from here: the lyrics view still has them, timed.
	f.srv.Close()
	res, err := n.Lyrics(ctx, n.ArtistID(), track, "")
	if err != nil || res["available"] != true || res["source"] != "Timed line by line, from LRCLIB" {
		t.Fatalf("offline lyrics: %+v %v", res, err)
	}
	if lines, _ := res["synced"].([]LyricLine); len(lines) != 3 {
		t.Fatalf("timed lines: %+v", res["synced"])
	}
}

// Lyrics the person already has stay: their own .lrc beside an imported song, and timed
// lyrics already kept. Ares's own copy of YouTube Music's untimed text may be replaced.
func TestTimedLyricsNeverReplaceYours(t *testing.T) {
	f := newFakeLRCLIB(t, lrclibRecord{TrackName: "Blue Horizon", ArtistName: "The Band", Duration: 303, SyncedLyrics: fakeLineLRC})
	n, _ := versionNode(t)
	n.ytmURL = "http://127.0.0.1:1/"
	n.lrclibURL = f.srv.URL
	n.lyricsGap = 10 * time.Millisecond
	s := song{ID: "lyrics00003", Title: "Blue Horizon", Artist: "The Band", DurationMS: 303000}
	n.offerSongs([]song{s})
	yt := n.localByID(saveAs(t, n, s))
	time.Sleep(200 * time.Millisecond) // the import's own lookup (stand-in length: no match)
	n.keepLyrics(*yt, "Untimed words from YouTube Music")
	_ = os.Remove(n.lrclibMark(yt.ID, "none"))
	// An imported song with the person's own untimed .lrc.
	mine := *yt
	mine.ID, mine.Source, mine.Path = "mine", "", "mine.flac"
	b, _ := os.ReadFile(n.LibraryDir() + "/" + yt.Path)
	_ = os.WriteFile(n.LibraryDir()+"/mine.flac", b, 0o600)
	lf := n.folder()
	lf.mu.Lock()
	lf.local = append(lf.local, mine)
	lf.mu.Unlock()
	n.keepLyrics(mine, "My own words, typed by me")
	if got := n.FillTimedLyrics(context.Background()); got != 1 {
		t.Fatalf("timed lyrics for %d songs, want 1", got)
	}
	if got := n.savedLyrics(*yt); got != fakeLineLRC {
		t.Fatalf("YouTube Music's text should give way to timed lyrics: %q", got)
	}
	if got := n.savedLyrics(mine); got != "My own words, typed by me" {
		t.Fatalf("the person's own lyrics changed: %q", got)
	}
	// Timed lyrics already kept: nothing asked again.
	before := f.count()
	n.FillTimedLyrics(context.Background())
	if f.count() != before {
		t.Fatal("asked again for a song that has timed lyrics")
	}
	// Turned off in Settings: nothing is sent.
	if err := n.SetLyricsFromLRCLIB(false); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(n.lyricsPath(*yt))
	n.FillTimedLyrics(context.Background())
	if f.count() != before {
		t.Fatal("LRCLIB asked while turned off")
	}
}

func TestEnhancedLRC(t *testing.T) {
	lines := parseLRC("[00:01.00]<00:01.00>Soft <00:01.40>rain <00:02.10>\n[00:03.00]Plain line\n[00:05.00]Less <than> more")
	if len(lines) != 3 {
		t.Fatal(lines)
	}
	if l := lines[0]; l.Text != "Soft rain" || len(l.Words) != 2 || l.Words[0].Text != "Soft " || l.Words[1].MS != 1400 || l.EndMS != 2100 {
		t.Fatalf("%+v", l)
	}
	if lines[1].Words != nil || lines[2].Words != nil || lines[2].Text != "Less <than> more" {
		t.Fatalf("plain lines: %+v %+v", lines[1], lines[2])
	}
}

// A timing fix is kept in the song's own lyrics file ("[offset:+300]"), so it lasts, travels
// with the song to the person's other devices and works offline; lyrics written again keep it.
func TestLyricsOffsetIsKeptWithTheSong(t *testing.T) {
	n := openTestNode(t)
	lt := importFixture(t, n, "Lantern.wav", toneWAV(3))
	if _, err := n.SetLyricsOffset(lt.ID, 300); err == nil {
		t.Fatal("no timed lyrics: nothing to move")
	}
	n.keepLyrics(lt, fakeLineLRC)
	if ms, err := n.SetLyricsOffset(lt.ID, 600); err != nil || ms != 600 {
		t.Fatal(ms, err)
	}
	text := n.savedLyrics(lt)
	if lrcOffset(text) != 600 || len(parseLRC(text)) != 3 || !strings.HasPrefix(text, "[offset:+600]") {
		t.Fatalf("kept in the file: %q", text)
	}
	res, err := n.Lyrics(context.Background(), n.ArtistID(), lt.ID, "")
	if err != nil || res["offset_ms"] != int64(600) || res["offset_saved"] != true {
		t.Fatalf("lyrics say the fix: %+v %v", res, err)
	}
	// Timed lyrics written again (fetched once more) keep the fix.
	n.keepLyrics(lt, fakeLineLRC)
	if lrcOffset(n.savedLyrics(lt)) != 600 {
		t.Fatal("the fix was lost when the lyrics were written again")
	}
	if ms, _ := n.SetLyricsOffset(lt.ID, -300); ms != -300 || lrcOffset(n.savedLyrics(lt)) != -300 {
		t.Fatal("later")
	}
	_, _ = n.SetLyricsOffset(lt.ID, 0)
	if strings.Contains(n.savedLyrics(lt), "offset") {
		t.Fatal("reset leaves no tag")
	}
}
