package node

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/apv022/ares/internal/browsertest"
	"github.com/apv022/ares/internal/listener"
	"github.com/apv022/ares/internal/media"
	"github.com/apv022/ares/internal/store"
)

var suites = []struct {
	id, title, sub string
	seconds        int
}{
	{"saved000001", "Epitaph", "Including _March for No Reason_ and _Tomorrow and Tomorrow_", 526},
	{"saved000002", "The Court of the Crimson King", "Including _The Return of the Fire Witch_ and _The Dance of the Puppets_", 602},
}

const markerLRC = "[00:00.00]First test marker\n[00:03.00]Second test marker"

func suiteStation(t *testing.T, n *Node, extra ...string) {
	t.Helper()
	entries := extra
	var timed []lrclibRecord
	for _, s := range suites {
		entries = append(entries, fmt.Sprintf(`{"playlistPanelVideoRenderer":{"videoId":%q,"title":{"runs":[{"text":%q}]},"longBylineText":{"runs":[{"text":"King Crimson","navigationEndpoint":{"browseEndpoint":{"browseId":"UCband"}}}]},"lengthText":{"runs":[{"text":"%d:%02d"}]}}}`, s.id, s.title+" - "+s.sub, s.seconds/60, s.seconds%60))
		timed = append(timed, lrclibRecord{TrackName: s.title, ArtistName: "King Crimson", Duration: float64(s.seconds), SyncedLyrics: markerLRC})
	}
	entries = append(entries, `{"playlistPanelVideoRenderer":{"videoId":"saved000003","title":{"runs":[{"text":"Low Cloud"}]}}}`)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/next" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprintf(w, `{"contents":{"singleColumnMusicWatchNextResultsRenderer":{"tabbedRenderer":{"watchNextTabbedResultsRenderer":{"tabs":[{"tabRenderer":{"content":{"musicQueueRenderer":{"content":{"playlistPanelRenderer":{"contents":[%s]}}}}}}]}}}}}`, strings.Join(entries, ","))
	}))
	t.Cleanup(srv.Close)
	n.ytmURL = srv.URL + "/"
	n.lrclibURL = newFakeLRCLIB(t, timed...).srv.URL
}

func TestMovementRadioSave(t *testing.T) {
	n, _ := versionNode(t)
	suiteStation(t, n)
	rows, err := n.songRadio(t.Context(), "saved000000", "I Talk To The Wind - Duo Version", "King Crimson")
	if err != nil || len(rows) != 3 {
		t.Fatal(rows, err)
	}
	dir := t.TempDir()
	script := "#!/bin/sh\nset -eu\nfor a; do case \"$a\" in\n"
	for i, s := range suites {
		if rows[i].Title != s.title || rows[i].Artist != "King Crimson" || rows[i].Subtitle != s.sub || rows[i].DurationMS != int64(s.seconds)*1000 {
			t.Fatal(rows[i])
		}
		info, _ := json.Marshal(sidecarInfo{Title: s.title + " - " + s.sub, Artist: s.title, Track: s.sub, Album: "In the Court of the Crimson King"})
		p := filepath.Join(dir, s.id)
		if err := os.WriteFile(p+".wav", toneWAV(s.seconds), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p+".info.json", info, 0600); err != nil {
			t.Fatal(err)
		}
		script += fmt.Sprintf("*watch?v=%s) cp %q.wav %q.info.json .; echo %s; exit 0 ;;\n", s.id, p, p, s.id)
	}
	if err := os.WriteFile(n.bundled, []byte(script+"esac; done; exit 2\n"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, s := range suites {
		r, err := n.saveSong(t.Context(), s.id)
		if err != nil {
			t.Fatal(err)
		}
		l := n.localByID(r["track"])
		if l == nil || l.Title != s.title || l.Artist != "King Crimson" || l.Subtitle != s.sub || l.DurationMS != int64(s.seconds)*1000 {
			t.Fatal(l)
		}
		n.WaitBackground()
		out, err := n.Lyrics(t.Context(), n.ArtistID(), l.ID, "")
		if err != nil || out["text"] != markerLRC || out["synced"] == nil {
			t.Fatal(out, err)
		}
		t.Log(l.Title, l.Artist, l.DurationMS, "ms", out["synced"])
	}
}

func TestMovementMP4AndUpgrade(t *testing.T) {
	n := openTestNode(t)
	for _, s := range suites {
		dir := t.TempDir()
		p := filepath.Join(dir, "test.m4a")
		info, _ := json.Marshal(sidecarInfo{Title: s.title + " - " + s.sub, Artist: s.title, Track: s.sub})
		if err := os.WriteFile(sidecarStem(p)+".info.json", info, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, mustRead(t, "../../fixtures/audio/youtube-style.m4a"), 0600); err != nil {
			t.Fatal(err)
		}
		fillLabels(dir, s.title+" - "+strings.ReplaceAll(s.sub, "_", `"`), "King Crimson")
		n.tagDownloaded(t.Context(), dir, "fixture")
		tags, _ := media.ReadMP4Tags(mustRead(t, p))
		if tags.Title != s.title || tags.Artist != "King Crimson" {
			t.Fatal(tags)
		}
		old := LocalTrack{ID: s.id, Source: "youtube:" + s.id, Title: s.sub, Artist: s.title, AlbumArtist: "King Crimson", Hash: "same", Path: "same.m4a", Liked: true}
		if err := store.SaveJSON(n.path("local.json"), []LocalTrack{old}); err != nil {
			t.Fatal(err)
		}
		var folder libraryFolder
		n.loadLocalTracks(&folder)
		var disk []LocalTrack
		if err := store.LoadJSON(n.path("local.json"), &disk); err != nil {
			t.Fatal(err)
		}
		got := disk[0]
		if got.Title != s.title || got.Artist != "King Crimson" || got.Subtitle != s.sub || !got.Liked || got.ID != old.ID || got.Path != old.Path || got.Hash != old.Hash || got.repairMovement(nil) {
			t.Fatal(got)
		}
		for _, x := range []LocalTrack{{Upload: true, Source: old.Source}, {LabelsEdited: true, Source: old.Source}, {Source: "incoming folder"}} {
			x.Title, x.Artist, x.AlbumArtist = old.Title, old.Artist, old.AlbumArtist
			if x.repairMovement(nil) {
				t.Fatal(x)
			}
		}
	}
	for _, title := range []string{"I Talk To The Wind - Duo Version", "Suite (Part I)", "Rain – Part One", "After: Dark (Live)", "Story - Including You & Me", "A - Including _B_ and _C_ (Live)"} {
		if base, sub := movementTitle(title); base != title || sub != "" {
			t.Fatal(title)
		}
	}
}

func TestMovementRadioInBrowser(t *testing.T) {
	if browsertest.Executable() == "" || testing.Short() {
		t.Skip("set ARES_CHROMIUM")
	}
	for _, paired := range []bool{false, true} {
		t.Run(fmt.Sprint(paired), func(t *testing.T) {
			t.Setenv("SOL_FILES", t.TempDir())
			var n *Node
			var login string
			if paired {
				_, anchor, person, host := anchorPair(t)
				n = anchor
				url, stop, err := listener.Connect(t.Context(), person.AddDevice("phone", false).Client("ares"), host.ID)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(stop)
				login = url
			} else {
				n = openTestNode(t)
				srv := httptest.NewServer(n.PrivateHandler(PrivateOptions{Token: "test"}))
				t.Cleanup(srv.Close)
				login = srv.URL + "/login?token=test"
			}
			reviewLibrary(t, n)
			suiteStation(t, n)
			n.editLocal(n.Locals()[0].ID, func(l *LocalTrack) bool {
				l.Title = "I Talk To The Wind - Duo Version"
				l.Artist = "King Crimson"
				return true
			})
			for i, s := range suites {
				l := n.Locals()[i+1]
				p := filepath.Join(n.LibraryDir(), l.Path)
				if err := os.WriteFile(p, toneWAV(s.seconds), 0600); err != nil {
					t.Fatal(err)
				}
				hash, size, err := hashFile(p)
				if err != nil {
					t.Fatal(err)
				}
				n.editLocal(l.ID, func(x *LocalTrack) bool {
					x.Title, x.Artist, x.DurationMS, x.Hash, x.Size = s.sub, s.title, int64(s.seconds)*1000, hash, size
					return true
				})
				n.keepLyrics(l, "Plain test marker")
				if err := store.WriteFileAtomic(n.lrclibMark(l.ID, "none"), nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
			u := openPlayerPage(t, login, reviewWidth(paired), 864, paired)
			u.click(`[aria-label="Play playlist Night Waves"]`)
			u.wait(`document.querySelector('#np-cur').textContent==='0:01'`)
			u.click("#p-expand")
			u.click("#np-radio")
			u.wait(`document.querySelector('#np-panel .qrow .t1')?.textContent==='Epitaph'`)
			for i, s := range suites {
				u.click("#np-next")
				u.wait(`document.querySelector('#np-title').textContent===` + jsq(s.title) + ` && document.querySelector('#np-artist').textContent==='King Crimson'`)
				if i == 0 {
					u.click("#np-lyrics")
				}
				u.wait(`document.querySelector('#now-playing .lyric.on')?.textContent.includes('First test marker')`)
				u.wait(`document.querySelector('#now-playing .lyric.on')?.textContent.includes('Second test marker')`)
				t.Log(s.title, "highlight advanced")
			}
			u.click("#np-close")
			u.click("[data-tab=library]")
			const titles = `[...document.querySelectorAll('#library-list .trow .t1')].map(x=>x.textContent).join('|')`
			u.wait(`document.querySelector('#history-on') && ` + titles + `==="The Court of the Crimson King|Epitaph|I Talk To The Wind - Duo Version"`)
			u.click(`#library-list [aria-label="Play Epitaph by King Crimson"]`)
			u.wait(titles + `==="Epitaph|The Court of the Crimson King|I Talk To The Wind - Duo Version"`)
			u.click("[data-lib=saved]")
			u.wait(`document.querySelectorAll('#library-list .trow').length===8`)
			u.click("[data-tab=library]")
			u.wait(titles + `==="Epitaph|The Court of the Crimson King|I Talk To The Wind - Duo Version"`)
		})
	}
}

func TestMovementMissAndPlainFallback(t *testing.T) {
	n := openTestNode(t)
	s := suites[1]
	l := LocalTrack{ID: s.id, Source: "youtube:" + s.id, Title: s.sub, Artist: s.title, DurationMS: 602000, Path: "suite.wav"}
	if err := os.MkdirAll(n.LibraryDir(), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(n.LibraryDir(), l.Path), toneWAV(1), 0600); err != nil {
		t.Fatal(err)
	}
	n.keepLyrics(l, "Plain test marker")
	timed := lrclibRecord{TrackName: s.title, ArtistName: "King Crimson", Duration: 602, SyncedLyrics: markerLRC}
	wrong := timed
	wrong.Duration = 570
	live := timed
	live.TrackName += " (Live)"
	plain := timed
	plain.SyncedLyrics = ""
	plain.PlainLyrics = "Plain test marker"
	for _, r := range []lrclibRecord{wrong, live, plain} {
		if lrclibFits(r, s.title, "King Crimson", "", 602000) {
			t.Fatal(r)
		}
	}
	f := newFakeLRCLIB(t, timed)
	n.lrclibURL = f.srv.URL
	for range 2 {
		if got := n.fetchLyrics(t.Context(), l); got != "Plain test marker" {
			t.Fatal(got)
		}
	}
	if f.count() != 2 || !n.recentLyricMiss(l) {
		t.Fatal("expected one get/search pair")
	}
	l.AlbumArtist = "King Crimson"
	if !l.repairMovement(nil) || n.recentLyricMiss(l) {
		t.Fatal("stale miss")
	}
	if got := n.fetchLyrics(t.Context(), l); got != markerLRC {
		t.Fatal(got)
	}
	if string(mustRead(t, n.lrclibMark(l.ID, "plain"))) != "Plain test marker" {
		t.Fatal("plain copy lost")
	}
	if got := n.fetchLyrics(t.Context(), l); got != markerLRC || f.count() != 3 {
		t.Fatal(got, f.count())
	}
}
