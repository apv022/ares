//go:build linux

package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Two devices that used Ares apart, each with its own songs, likes, history and player,
// joined afterwards (APV, Dec 24: three different Homes). Everything from both ends up on
// both; a like removed before joining stays removed; a restart in the middle changes nothing.
func TestSolLibrariesJoin(t *testing.T) {
	solBin := os.Getenv("ARES_TEST_SOL")
	if solBin == "" {
		t.Skip("set ARES_TEST_SOL to a Sol executable")
	}
	root, err := os.MkdirTemp("", "ares-join-")
	if err != nil {
		t.Fatal(err)
	}
	var devs []*solDevice
	t.Cleanup(func() {
		for _, d := range devs {
			d.stop()
		}
		if t.Failed() {
			t.Logf("kept %s for the Sol logs", root)
			return
		}
		os.RemoveAll(root)
	})
	bundle := prepareBundle(t)
	laptop := &solDevice{t: t, who: "Laptop", root: root, bin: solBin}
	anchor := &solDevice{t: t, who: "Anchor", root: root, bin: solBin}
	devs = append(devs, laptop, anchor)
	// Fixed ports: both devices restart here, and each must find the other again.
	laptop.run("init", "--name", "Me", "--device", "Laptop", "--files", laptop.drive(), "--ui", freeAddr(t), "--listen", freeAddr(t), "--transport", "clearnet")
	laptop.start()
	anchor.run("init", "--join", "--device", "Anchor", "--files", anchor.drive(), "--ui", freeAddr(t), "--listen", freeAddr(t), "--transport", "clearnet")
	anchor.start()
	anchor.run("pair", laptop.run("invite", "--join"))
	makeAnchor(t, laptop, "Anchor")
	// ARES_TEST_OLD_BUNDLE: both use an older released Ares while apart and update to this
	// one before they meet again, as APV's devices did.
	first := bundle
	if old := os.Getenv("ARES_TEST_OLD_BUNDLE"); old != "" {
		first = old
	}
	for _, d := range devs {
		d.run("app", "install", first)
		d.openAres()
	}
	// Apart: each device is used while the other is off.
	anchor.stop()
	work := filepath.Join(root, "work")
	os.MkdirAll(work, 0o700)
	ids := map[string]string{}
	songs := map[string][]byte{
		"Low Tide":    tone(t, work, "low-tide.flac", "Low Tide", 220, 6),
		"Harbor Bell": tone(t, work, "harbor-bell.flac", "Harbor Bell", 440, 6),
		"Night Song":  tone(t, work, "night-song.flac", "Night Song", 330, 6),
	}
	// Apart. The laptop: two songs, one liked, one liked and then unliked, a play, a pause.
	addSong(t, laptop, "Low Tide", songs["Low Tide"], ids)
	addSong(t, laptop, "Harbor Bell", songs["Harbor Bell"], ids)
	me := laptop.library()["Low Tide"].Artist
	ref := func(title string) map[string]any {
		return map[string]any{"artist": me, "track": ids[title], "draft": sum(songs[title])}
	}
	laptop.do("like", map[string]any{"artist": me, "track": ids["Low Tide"], "liked": true})
	laptop.do("like", map[string]any{"artist": me, "track": ids["Harbor Bell"], "liked": true})
	time.Sleep(20 * time.Millisecond)
	laptop.do("like", map[string]any{"artist": me, "track": ids["Harbor Bell"], "liked": false})
	laptop.do("history_add", ref("Low Tide"))
	laptop.synced()
	laptop.stop()
	anchor.start()
	anchor.openAres()
	// The Anchor: its own song, liked and played.
	addSong(t, anchor, "Night Song", songs["Night Song"], ids)
	aMe := anchor.library()["Night Song"].Artist
	anchor.do("like", map[string]any{"artist": aMe, "track": ids["Night Song"], "liked": true})
	anchor.do("history_add", map[string]any{"artist": aMe, "track": ids["Night Song"], "draft": sum(songs["Night Song"])})
	anchor.synced()
	anchor.stop()
	// The laptop again, still alone: the newest pause.
	laptop.start()
	laptop.openAres()
	laptop.do("session_save", map[string]any{"current": ref("Low Tide"), "position_ms": 3000, "queue": []any{}, "played": []any{}})
	laptop.synced()
	// Together again (updated first, when they were on an older Ares), and the laptop
	// restarts in the middle.
	if first != bundle {
		laptop.run("app", "install", bundle)
		laptop.openAres()
	}
	start := time.Now()
	anchor.start()
	if first != bundle {
		anchor.run("app", "install", bundle)
	}
	anchor.openAres()
	time.Sleep(2 * time.Second)
	laptop.kill()
	laptop.start()
	laptop.openAres()
	type history struct{ Tracks []struct{ Title string } }
	type listening struct {
		Session struct {
			Current *struct{ Title string }
			Pos     int64 `json:"position_ms"`
		}
	}
	for _, d := range devs {
		last := ""
		defer func() {
			if t.Failed() {
				t.Logf("%s last saw: %s", d.who, last)
			}
		}()
		waitLong(t, "everything from both on "+d.who, 4*time.Minute, func() bool {
			d.synced()
			lib := d.library()
			last = fmt.Sprintf("library %v", lib)
			var hh history
			d.decode("history", map[string]any{"limit": 10}, &hh)
			var ll listening
			d.decode("listening", map[string]any{}, &ll)
			last += fmt.Sprintf(" history %+v player %+v", hh, ll)
			if !lib["Low Tide"].Liked || !lib["Night Song"].Liked || lib["Harbor Bell"].Title == "" || lib["Harbor Bell"].Liked {
				return false
			}
			var h history
			d.decode("history", map[string]any{"limit": 10}, &h)
			titles := map[string]bool{}
			for _, x := range h.Tracks {
				titles[x.Title] = true
			}
			var l listening
			d.decode("listening", map[string]any{}, &l)
			return titles["Low Tide"] && titles["Night Song"] && l.Session.Current != nil && l.Session.Current.Title == "Low Tide" && l.Session.Pos == 3000
		})
		t.Logf("%s: all three songs, Low Tide and Night Song liked, Harbor Bell still unliked, both plays, the player at 0:03 (%.0fs after joining)", d.who, time.Since(start).Seconds())
	}
}
