package node

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/apv022/ares/internal/browsertest"
	"github.com/apv022/ares/internal/listener"
	"github.com/apv022/ares/internal/media"
)

func TestDownloadSplitCredit(t *testing.T) {
	for _, tc := range []struct{ albumArtist, wantArtist, wantTitle string }{
		{"North Wind", "North Wind", "Rain - Part One"},
		{"Various Artists", "Rain", "Part One"},
		{"", "Rain", "Part One"},
	} {
		dir := t.TempDir()
		path := filepath.Join(dir, "NA Rain - Part One.m4a")
		if err := os.WriteFile(sidecarStem(path)+".info.json", []byte(`{"title":"Rain - Part One","artist":"Rain","track":"Part One","album":"Storms","album_artist":"`+tc.albumArtist+`"}`), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, mustRead(t, "../../fixtures/audio/youtube-style.m4a"), 0600); err != nil {
			t.Fatal(err)
		}
		n := openTestNode(t)
		fillLabels(dir, "Rain - Part One", "North Wind")
		n.tagDownloaded(t.Context(), dir, "fixture")
		tags, _ := media.ReadMP4Tags(mustRead(t, path))
		if tags.Artist != tc.wantArtist || tags.Title != tc.wantTitle {
			t.Fatal(tags)
		}
	}
}

func TestSplitCreditReview(t *testing.T) {
	n := openTestNode(t)
	data, err := media.WithMP4Tags(mustRead(t, "../../fixtures/audio/youtube-style.m4a"), media.MP4Tags{Title: strings.SplitN(albumTitle, " - ", 2)[1], Artist: "Epitaph", AlbumArtist: "King Crimson", Track: 3})
	if err != nil {
		t.Fatal(err)
	}
	path := albumFixture(t, n, data, ".m4a")
	sync := func() {
		if _, err := n.SyncLibrary(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	sync()
	sync()
	l := n.Locals()[0]
	if l.Artist != "Epitaph" {
		t.Fatal("ambiguous embedded artist changed without confirmation")
	}
	r, err := n.reviewLabels(l.ID, "", "")
	if err != nil || r.FileArtist != "King Crimson" || r.FileTitle != albumTitle || r.Tags != "match library" {
		t.Fatal(r, err)
	}
	if _, err = n.reviewLabels(l.ID, "Wrong", "Guess"); err == nil {
		t.Fatal("accepted stale suggestion")
	}
	if _, err = n.reviewLabels(l.ID, r.FileArtist, r.FileTitle); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Hour)
	if err = os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
	sync()
	got := n.localByID(l.ID)
	if got.Title != albumTitle || got.Artist != "King Crimson" || got.Hash != l.Hash || !bytes.Equal(data, mustRead(t, path)) || n.savedLyrics(*got) == "" {
		t.Fatal(got)
	}
	// Deliberate edits and YouTube uploads must never be reinterpreted.
	for _, upload := range []bool{false, true} {
		n.editLocal(l.ID, func(x *LocalTrack) bool {
			x.Title, x.Artist, x.Upload, x.LabelsEdited = l.Title, l.Artist, upload, !upload
			return true
		})
		sync()
		if r, err = n.reviewLabels(l.ID, "", ""); err != nil || r.FileArtist != "" || r.Artist != l.Artist {
			t.Fatal(r, err)
		}
	}
}

func TestPairedLabelReviewInBrowser(t *testing.T) {
	exe := browsertest.Executable()
	if exe == "" {
		t.Skip("set ARES_CHROMIUM")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
	defer cancel()
	_, n, person, host := anchorPair(t)
	n.lrclibURL = "http://127.0.0.1:9/"
	root := n.LibraryDir()
	var refs []QueueRef
	for i, name := range []string{"Rain", "Sun"} {
		path := filepath.Join(root, "North Wind", "Storms", name+" - Part One.m4a")
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		data, err := media.WithMP4Tags(mustRead(t, "../../fixtures/audio/youtube-style.m4a"), media.MP4Tags{Title: "Part One", Artist: name, AlbumArtist: "North Wind", Album: "Storms", Track: i + 1})
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(sidecarStem(path)+".lrc", []byte("[00:00.00]My test line"), 0600); err != nil {
			t.Fatal(err)
		}
		if got, err := n.AdoptLibraryFolder(ctx); got != 1 || err != nil {
			t.Fatal(got, err)
		}
		l := n.Locals()[i]
		refs = append(refs, QueueRef{Artist: n.ArtistID(), Track: l.ID, Draft: l.Hash})
	}
	if _, err := n.Like(n.ArtistID(), refs[0].Track, true, false); err != nil {
		t.Fatal(err)
	}
	if _, err := n.SavePlaylist("North Wind", []PlaylistTrack{{n.ArtistID(), refs[0].Track}, {n.ArtistID(), refs[1].Track}}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := n.SaveSession(Session{Current: &refs[0], Queue: refs[1:], Speed: 1, Repeat: "off"}, false); err != nil {
		t.Fatal(err)
	}
	login, stop, err := listener.Connect(ctx, person.AddDevice("phone", false).Client("ares"), host.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	b, err := browsertest.Launch(ctx, exe)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	p, err := b.NewPage(ctx, 412, 864, true)
	if err != nil {
		t.Fatal(err)
	}
	if err = p.Go(ctx, login); err != nil {
		t.Fatal(err)
	}
	wait := func(expr string) {
		t.Helper()
		if err := p.WaitFor(ctx, expr, 7*time.Second); err != nil {
			t.Fatal(expr, err, p.Errors)
		}
	}
	js := func(expr string) {
		t.Helper()
		if err := p.Eval(ctx, expr, nil); err != nil {
			t.Fatal(err)
		}
	}
	wait(`document.querySelector('#np-artist').textContent==='Rain' && document.querySelector('#queue-count').textContent==='1'`)
	wait(`!!document.querySelector('[aria-label="Play playlist North Wind"]')`)
	js(`document.querySelector('[aria-label="Play playlist North Wind"]').click()`)
	// Check actual progress on either the streaming or the gapless clock.
	wait(`document.querySelector('#np-from').textContent==='North Wind' && document.querySelector('#np-title').textContent==='Part One' && document.querySelector('#np-artist').textContent==='Rain' && document.body.classList.contains('is-playing') && document.querySelector('#np-cur').textContent==='0:01'`)
	// Another device fixes the queued track while the phone has its old entry.
	if _, err = n.reviewLabels(refs[1].Track, "North Wind", "Sun - Part One"); err != nil {
		t.Fatal(err)
	}
	js(`document.querySelector('#now-playing').showModal(); document.querySelector('#np-more').click(); [...document.querySelectorAll('#menu button')].find(b=>b.textContent.includes('Check track labels')).click()`)
	wait(`document.querySelector('#label-review').open && document.querySelector('#label-choice').textContent.includes('Rain - Part One') && document.querySelector('#label-source').textContent.includes('Anchor')`)
	js(`document.querySelector('#label-apply').click()`)
	wait(`document.querySelector('#np-artist').textContent==='North Wind' && document.querySelector('#np-title').textContent==='Rain - Part One' && document.querySelector('#np-like').getAttribute('aria-pressed')==='true'`)
	js(`document.querySelector('#np-next').click()`)
	wait(`document.querySelector('#np-title').textContent==='Sun - Part One' && document.querySelector('#np-artist').textContent==='North Wind' && document.body.classList.contains('is-playing') && document.querySelector('#np-cur').textContent==='0:01'`)
	js(`document.querySelector('#np-lyrics').click()`)
	wait(`document.querySelector('#now-playing .lyrics-panel')?.textContent.includes('My test line')`)
}

func TestAlbumUpgradeKeepsGoodRow(t *testing.T) {
	n := openTestNode(t)
	data, err := media.WithMP4Tags(mustRead(t, "../../fixtures/audio/youtube-style.m4a"), media.MP4Tags{Title: strings.SplitN(albumTitle, " - ", 2)[1], Artist: "Epitaph"})
	if err != nil {
		t.Fatal(err)
	}
	p := albumFixture(t, n, data, ".m4a")
	scan := func() {
		if _, err := n.SyncLibrary(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	scan()
	scan()
	lt := n.Locals()[0]
	// Prior versions had no edit flag. A file timestamp can change during sync.
	n.editLocal(lt.ID, func(l *LocalTrack) bool { l.Title, l.Artist = albumTitle, "King Crimson"; return true })
	later := time.Now().Add(time.Hour)
	if err = os.Chtimes(p, later, later); err != nil {
		t.Fatal(err)
	}
	scan()
	if got := n.localByID(lt.ID); got.Title != albumTitle || got.Artist != "King Crimson" || got.Hash != lt.Hash {
		t.Fatal(got)
	}
}

func TestLegacyCombinedDisc(t *testing.T) {
	n := openTestNode(t)
	root := n.LibraryDir()
	p := filepath.Join(root, "North Wind - Storms", "CD 1", "Rain - Part One.wav")
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, toneWAV(2), 0600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, err := n.AdoptLibraryFolder(t.Context()); err != nil {
			t.Fatal(err)
		}
		l := n.Locals()[0]
		if l.Artist != "North Wind" || l.Album != "Storms" || l.Title != "Rain - Part One" {
			t.Fatal(l)
		}
		if i == 0 {
			n.editLocal(l.ID, func(x *LocalTrack) bool { x.Artist, x.Album = "North Wind - Storms", "CD 1"; return true })
		}
	}
}
