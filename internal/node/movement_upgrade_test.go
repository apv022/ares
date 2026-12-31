package node

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/apv022/ares/internal/media"
	"github.com/apv022/ares/internal/store"
)

func TestUpgradePlainCopies(t *testing.T) {
	n := openTestNode(t)
	n.ytmURL = "http://127.0.0.1:9/"
	n.lrclibURL = n.ytmURL
	s := suites[1]
	data, err := media.WithMP4Tags(mustRead(t, "../../fixtures/audio/youtube-style.m4a"), media.MP4Tags{Title: s.sub, Artist: s.title, Lyrics: "Embedded test marker"})
	if err != nil {
		t.Fatal(err)
	}
	l := importFixture(t, n, "old.m4a", data)
	n.editLocal(l.ID, func(x *LocalTrack) bool { x.Source = "youtube:" + s.id; return true })
	for _, want := range []string{"Embedded test marker", "Private test marker", "Sidecar test marker"} {
		switch want {
		case "Private test marker":
			if err := store.WriteFileAtomic(n.lrclibMark(l.ID, "plain"), []byte(want), 0600); err != nil {
				t.Fatal(err)
			}
		case "Sidecar test marker":
			n.keepLyrics(l, want)
		}
		got, err := n.Lyrics(t.Context(), n.ArtistID(), l.ID, l.Hash)
		if err != nil || got["text"] != want {
			t.Errorf("want %s, got %v %v", want, got, err)
		}
	}
}

func TestUpgradeRadioInBrowser(t *testing.T) {
	for _, paired := range []bool{false, true} {
		t.Run(fmt.Sprint(paired), func(t *testing.T) {
			_, old, person, host := anchorPair(t)
			if !paired {
				old = openTestNode(t)
			}
			var refs []QueueRef
			for i, s := range suites {
				l := importFixture(t, old, s.title+".wav", toneWAV(s.seconds))
				old.editLocal(l.ID, func(x *LocalTrack) bool {
					x.Title, x.Artist = s.sub, s.title
					x.Source = "youtube:" + s.id
					if i == 1 {
						x.Source = "Sol Drive"
						_, x.Title, _ = strings.Cut(pathPart(s.title+" - "+s.sub, ""), " - ")
					}
					return true
				})
				refs = append(refs, QueueRef{Artist: old.ArtistID(), Track: l.ID, Draft: l.Hash})
				for _, p := range []string{old.lrclibMark(l.ID, "none"), old.noLyricsMark(l.ID), old.lrclibMark(l.ID, "plain")} {
					var b []byte
					if filepath.Ext(p) == ".plain" {
						b = []byte("Private test marker")
					}
					if err := store.WriteFileAtomic(p, b, 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			if _, err := old.SaveSession(Session{Current: &refs[0], Queue: refs[1:], Automatic: []bool{true}, Radio: true, Repeat: "off", Speed: 1}, false); err != nil {
				t.Fatal(err)
			}
			old.WaitBackground()
			old.Stop()
			n, err := Open(Options{Dir: old.dir, Sol: old.sol, Logf: t.Logf})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(n.Stop)
			suiteStation(t, n)
			n.mbIndex().base = "http://127.0.0.1:9"
			f := newFakeLRCLIB(t, lrclibRecord{TrackName: suites[1].title, ArtistName: "King Crimson", Duration: 602, SyncedLyrics: markerLRC})
			n.lrclibURL = f.srv.URL
			f.busy.Store(100)
			if _, err := n.AdoptLibraryFolder(t.Context()); err != nil {
				t.Fatal(err)
			}
			var disk []LocalTrack
			if err := store.LoadJSON(n.path("local.json"), &disk); err != nil {
				t.Fatal(err)
			}
			for i, x := range disk {
				s := suites[i]
				if x.Title != s.title || x.Artist != "King Crimson" || x.Subtitle != s.sub || x.DurationMS != int64(s.seconds)*1000 {
					t.Fatalf("persisted %q by %q (%d ms)", x.Title, x.Artist, x.DurationMS)
				}
			}
			var login string
			if paired {
				login = meteredAnchor(t, n, person, host, func(w http.ResponseWriter, r *http.Request, h http.Handler) { h.ServeHTTP(w, r) })
			} else {
				srv := httptest.NewServer(n.PrivateHandler(PrivateOptions{Token: "test"}))
				t.Cleanup(srv.Close)
				login = srv.URL + "/login?token=test"
			}
			u := browserPlayer(t, login, reviewWidth(paired), 864, paired)
			u.wait(`document.querySelector('#np-from').textContent==='Radio · Epitaph' && document.querySelector('#np-artist').textContent==='King Crimson'`)
			u.js(`aresNativeControl('play')`)
			u.wait(`document.querySelector('#audio').currentTime>0.1`)
			u.click("#p-expand")
			u.click("#np-queue")
			u.wait(`document.querySelector('#np-panel .qrow .t1')?.textContent==='The Court of the Crimson King'`)
			u.click("#np-next")
			u.wait(`document.querySelector('#np-title').textContent==='The Court of the Crimson King' && document.querySelector('#np-artist').textContent==='King Crimson'`)
			u.click("#np-lyrics")
			u.wait(`document.querySelector('#now-playing .lyrics-plain')?.textContent==='Private test marker'`)
			f.busy.Store(0)
			u.js(`aresNativeControl('pause');aresNativeControl('seek:6000')`)
			u.wait(`document.querySelector('#audio').currentTime>=5.9`)
			u.js(`location.reload()`)
			u.wait(`document.querySelector('#np-title').textContent==='The Court of the Crimson King'`)
			u.click("#p-expand")
			u.click("#np-lyrics")
			u.wait(`document.querySelector('#now-playing .lyric.on')?.textContent.includes('Second test marker')`)
			u.js(`aresNativeControl('seek:1000');aresNativeControl('play')`)
			u.wait(`document.querySelector('#now-playing .lyric.on')?.textContent.includes('First test marker')`)
			for i, l := range disk {
				hash, _, err := hashFile(filepath.Join(n.LibraryDir(), l.Path))
				if err != nil || hash != refs[i].Draft {
					t.Fatal("changed audio", err)
				}
			}
			t.Log("restored radio seed and queue, plain on outage, timed after reload and seek, audio unchanged")
		})
	}
}

func TestUpgradeRadioSeed(t *testing.T) {
	n := openTestNode(t)
	suiteStation(t, n, `{"playlistPanelVideoRenderer":{"videoId":"saved000004","title":{"runs":[{"text":"High Cloud"}]}}}`)
	// No path, matching album credit or known duration. Only the seed
	// returned by the station can supply this track's artist.
	l := importFixture(t, n, "old.wav", toneWAV(4))
	s := suites[0]
	n.editLocal(l.ID, func(x *LocalTrack) bool {
		x.Source = "youtube:" + s.id
		x.Title, x.Artist, x.Subtitle = s.sub, s.title, s.sub
		return true
	})
	rows, err := n.songRadio(t.Context(), s.id, s.sub, s.title)
	if err != nil || len(rows) != 3 || !rows[0].Repaired {
		t.Fatal(rows, err)
	}
	for _, r := range rows {
		if r.ID == s.id {
			t.Fatal("seed queued again")
		}
	}
	if got := n.localByID(l.ID); got.Title != s.title || got.Artist != "King Crimson" {
		t.Fatal(got)
	}
	x := LocalTrack{Source: "youtube:" + s.id, Artist: "Cycle", Title: "Including _Sun_ and _Moon_", Path: "Group/Album/03 Cycle - Including _Sun_ and _Moon_.m4a"}
	if !x.repairMovement(nil) || x.Title != "Cycle" || x.Artist != "Group" {
		t.Fatal(x)
	}
	for _, src := range []string{"Sol Drive", "youtube:" + s.id} {
		x = LocalTrack{Source: src, Artist: s.title, Title: s.sub, DurationMS: 420000}
		if x.repairMovement(nil) {
			t.Fatal("wrong duration", x)
		}
		x.DurationMS = 526000
		x.Title = "Including _March for No Reason_ and _Another Movement_"
		if x.repairMovement(nil) {
			t.Fatal("wrong subtitle", x)
		}
	}
}

func TestUpgradeDriveLyrics(t *testing.T) {
	n := openTestNode(t)
	s := suites[1]
	l := importFixture(t, n, "old.wav", toneWAV(2))
	n.editLocal(l.ID, func(x *LocalTrack) bool {
		x.Title, x.Artist, x.Subtitle, x.Source, x.DurationMS = s.title, "King Crimson", s.sub, "Sol Drive", 602000
		return true
	})
	l = *n.localByID(l.ID)
	r := lrclibRecord{TrackName: l.Title, ArtistName: l.Artist, Duration: 602, PlainLyrics: "Provider marker"}
	f := newFakeLRCLIB(t, r)
	n.lrclibURL = f.srv.URL
	for range 2 {
		if got := n.fetchLyrics(t.Context(), l); got != r.PlainLyrics {
			t.Fatal(got)
		}
	}
	if f.count() != 2 {
		t.Fatal(f.count())
	}
	n.keepLyrics(l, "My sidecar")
	if got := n.fetchLyrics(t.Context(), l); got != "My sidecar" {
		t.Fatal(got)
	}
	if err := store.WriteFileAtomic(n.lrclibMark(l.ID, "none"), []byte("old metadata"), 0600); err != nil {
		t.Fatal(err)
	}
	r.SyncedLyrics = markerLRC
	n.lrclibURL = newFakeLRCLIB(t, r).srv.URL
	if got := n.fetchLyrics(t.Context(), l); got != markerLRC {
		t.Fatal(got)
	}
	if _, err := n.SetLyricsOffset(l.ID, 300); err != nil {
		t.Fatal(err)
	}
	if got := n.fetchLyrics(t.Context(), l); lrcOffset(got) != 300 || n.savedLyrics(l) != "My sidecar" {
		t.Fatal(got, n.savedLyrics(l))
	}
	l.Title += " (Live)"
	if got := n.fetchLyrics(t.Context(), l); got != "My sidecar" {
		t.Fatal(got)
	}
}
