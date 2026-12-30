package node

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/apv022/ares/internal/browsertest"
	"github.com/apv022/ares/internal/listener"
)

func TestOfflineAlbumCopy(t *testing.T) {
	client, host, _, anchor := anchorPair(t)
	a := importFixture(t, host, "Part A.wav", toneWAV(6))
	b := importFixture(t, host, "Part B.wav", toneWAV(7))
	keep := importFixture(t, host, "Unrelated.wav", toneWAV(5))
	dir := client.LibraryDir()
	copyToPhone := func(ctx context.Context, ids ...string) (int, error) {
		return CopyAlbumOffline(ctx, client.sol, anchor.ID, dir, ids)
	}
	for _, id := range []string{"../bad", "sha256:" + strings.Repeat("a", 64)} {
		if count, err := copyToPhone(t.Context(), id); err == nil || count != 0 {
			t.Fatal("unexpected file", id)
		}
	}
	// A same-sized, changed file cannot pass the hash check. A retry must
	// keep finished files, preserve a preexisting collision, and skip them.
	collision := filepath.Join(dir, a.Path)
	if err := os.MkdirAll(filepath.Dir(collision), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(collision, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	broken := filepath.Join(host.LibraryDir(), b.Path)
	if err := os.WriteFile(broken, make([]byte, b.Size), 0600); err != nil {
		t.Fatal(err)
	}
	if count, err := copyToPhone(t.Context(), a.Hash, b.Hash); err == nil || count != 1 {
		t.Fatal("changed file", count, err)
	}
	if err := os.WriteFile(broken, toneWAV(7), 0600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if count, err := copyToPhone(t.Context(), a.Hash, b.Hash); err != nil || count != 2 {
			t.Fatal("retry", count, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if count, err := copyToPhone(ctx, keep.Hash); err == nil || count != 0 {
		t.Fatal("copy after switch", count, err)
	}
	if string(mustRead(t, collision)) != "keep" {
		t.Error("collision overwritten")
	}
	if count, err := client.AdoptLibraryFolder(t.Context()); err != nil || count != 2 {
		t.Fatal("offline adoption", count, err)
	}
	if client.localByHash(a.Hash) == nil || client.localByHash(b.Hash) == nil || client.localByHash(keep.Hash) != nil || len(host.Locals()) != 3 {
		t.Fatal("wrong selection")
	}
	if parts, _ := filepath.Glob(filepath.Join(dir, "*.part")); len(parts) != 0 {
		t.Error("unfinished copies", parts)
	}
}

func albumSignals(t *testing.T, n *Node) func() {
	t.Helper()
	// The real album parser and SaveAll queue, with only the external service
	// and extractor replaced. Both recordings are fresh synthetic signals.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/browse" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, `{"header":{"musicDetailHeaderRenderer":{"title":{"runs":[{"text":"Calibration"}]},"subtitle":{"runs":[{"text":"Album"}]}}},"contents":{"twoColumnBrowseResultsRenderer":{"secondaryContents":{"sectionListRenderer":{"contents":[{"musicShelfRenderer":{"contents":[`)
		for i := 1; i <= 2; i++ {
			if i == 2 {
				fmt.Fprint(w, ",")
			}
			fmt.Fprintf(w, `{"musicResponsiveListItemRenderer":{"playlistItemData":{"videoId":"signal0000%d"},"flexColumns":[{"musicResponsiveListItemFlexColumnRenderer":{"text":{"runs":[{"text":"Signal %d"}]}}},{"musicResponsiveListItemFlexColumnRenderer":{"text":{"runs":[{"text":"Test Lab"}]}}}]}}`, i, i)
		}
		fmt.Fprint(w, `]}}]}}}}}`)
	}))
	t.Cleanup(server.Close)
	n.ytmURL = server.URL + "/"
	n.mbIndex().base = "http://127.0.0.1:9"
	n.lrclibURL = "http://127.0.0.1:9/"
	dir := t.TempDir()
	for i := 1; i <= 2; i++ {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%d.wav", i)), toneWAV(10+i), 0600); err != nil {
			t.Fatal(err)
		}
	}
	n.bundled = filepath.Join(dir, "test-tool")
	script := `#!/bin/sh
set -eu
for last; do if [ "$last" = "--skip-download" ]; then exit 1; fi; done
case "$last" in
 'https://music.youtube.com/watch?v=signal00001') i=1;;
 'https://music.youtube.com/watch?v=signal00002') i=2;;
 *) exit 1;;
esac
base=$(dirname "$0")
echo "$i" >> "$base/count"
mkdir -p "Test Lab - Calibration"
f="Test Lab - Calibration/0$i Signal $i"
echo '{"id":"signal0000'"${i}"'","title":"Signal '"$i"'","artist":"Test Lab","album":"Calibration","ext":"wav"}' > "$f.info.json"
cp "$base/$i.wav" "$f.wav"
echo "signal0000$i"
`
	if err := os.WriteFile(n.bundled, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	return server.Close
}

func TestSaveAlbumDestinationInBrowser(t *testing.T) {
	if browsertest.Executable() == "" || testing.Short() {
		t.Skip("set ARES_CHROMIUM")
	}
	dev, anchor, person, host := anchorPair(t)
	albumSignals(t, dev)
	albumSignals(t, anchor)
	old := importFixture(t, dev, "Unrelated.wav", toneWAV(5))
	srv := httptest.NewServer(dev.PrivateHandler(PrivateOptions{Token: "test"}))
	t.Cleanup(srv.Close)
	login, stop, err := listener.ConnectBack(t.Context(), person.AddDevice("phone", false).Client("ares"), host.ID, srv.URL+"/login?token=test")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	u := browserPlayer(t, login, 412, 864, true)
	const save = `#artist [data-save-title]`
	check := func(n *Node, where, tag string) {
		t.Helper()
		u.js("location.hash='#yt-album/MPREsignals'")
		u.wait(`document.querySelector('#artist [data-save-title]')?.textContent==='Save album to ` + where + `'`)
		u.shot("save-" + tag)
		u.click(save)
		u.wait(`document.querySelector('#artist [data-save-title]')?.textContent==='Saved on ` + where + `'`)
		u.shot("saved-" + tag)
		jobs := n.SaveAllJobs()
		if len(jobs) != 1 || jobs[0].Total != 2 || jobs[0].Saved != 2 || len(jobs[0].Failed) != 0 {
			t.Fatal("wrong save run", jobs)
		}
		if !bytes.Equal(mustRead(t, filepath.Join(filepath.Dir(n.bundled), "count")), []byte("1\n2\n")) {
			t.Fatal("duplicate acquisition")
		}
		u.js(`location.hash='#home'`)
		u.wait(`!document.querySelector('#home').hidden`)
		u.js("location.hash='#yt-album/MPREsignals'")
		u.wait(`document.querySelector('#artist [data-save-title]')?.disabled && document.querySelector('#artist [data-save-title]').textContent==='Saved on ` + where + `'`)
		u.click("#bottom-nav [data-tab=library]")
		u.click("#library-tabs [data-lib=downloads]")
		u.wait(`document.querySelector('#host-label').textContent==='On ` + where + ` only' &&
				document.querySelector('#library-note').textContent.includes('` + where + `') &&
				document.querySelector('#library-list').textContent.includes('Signal 2')`)
		u.shot("downloads-" + tag)
	}
	check(anchor, "My Anchor", "anchor")
	if len(dev.Locals()) != 1 || len(anchor.Locals()) != 2 || len(dev.SaveAllJobs()) != 0 {
		t.Fatal("remote save leaked to device")
	}
	u.click("#open-settings")
	u.wait(`document.querySelector('#s-home-anchor').getAttribute('aria-pressed')==='true'`)
	u.click("#s-home-device")
	u.wait(`location.origin==='` + srv.URL + `' && document.querySelector('#bottom-nav [data-tab=search]')`)
	check(dev, "this device", "device")
	if len(dev.Locals()) != 3 || len(anchor.Locals()) != 2 || dev.localByID(old.ID) == nil {
		t.Fatal("other files changed")
	}
	if len(u.page.Errors) > 0 {
		t.Error(u.page.Errors)
	}
}

// Close the first browser and player before asking for a song that has
// never played. Neither a browser buffer nor a saved queue can satisfy it.
func TestSaveAlbumAfterRestartInBrowser(t *testing.T) {
	if browsertest.Executable() == "" || testing.Short() {
		t.Skip("set ARES_CHROMIUM")
	}
	phone, anchor, person, host := anchorPair(t)
	disableOrigin := albumSignals(t, anchor)
	dir := filepath.Dir(anchor.bundled)
	const album = "#artist [data-save-title]"
	if !t.Run("save", func(t *testing.T) {
		login, stop, err := listener.Connect(t.Context(), phone.sol, host.ID)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(stop)
		u := browserPlayer(t, login, 412, 864, true)
		u.js("location.hash='#yt-album/MPREsignals'")
		u.wait(`document.querySelector('#artist [data-save-title]')?.textContent==='Save album to My Anchor'`)
		u.click(album)
		u.wait(`document.querySelector('#artist [data-save-title]')?.textContent==='Saved on My Anchor'`)
		if len(anchor.Locals()) != 2 || len(phone.Locals()) != 0 {
			t.Fatal("wrong library")
		}
	}) {
		return
	}

	anchor.Stop()
	anchor.WaitBackground()
	disableOrigin()
	// Reject any future origin access. Autoplay may ask for related
	// songs with --skip-download, which is not an audio request.
	if err := os.WriteFile(anchor.bundled, []byte(`#!/bin/sh
for arg; do
  if [ "$arg" = "--skip-download" ]; then skip=1; fi
done
case "${skip:-}:$arg" in
  1:*list=RDAMVM*) exit 1 ;;
esac
echo offline >> "$(dirname "$0")/count"
exit 1
`), 0700); err != nil {
		t.Fatal(err)
	}
	restored, err := Open(Options{Dir: anchor.dir, Sol: host.Client("ares"), Bundled: anchor.bundled, Logf: t.Logf})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(restored.Stop)
	restored.mbIndex().base = "http://127.0.0.1:9"
	restored.ytmURL = anchor.ytmURL
	restored.lrclibURL = anchor.lrclibURL
	verify := func() string {
		t.Helper()
		if restored.LibraryDir() != anchor.LibraryDir() || len(restored.Locals()) != 2 || len(phone.Locals()) != 0 {
			t.Fatal("wrong durable library")
		}
		var second string
		for i := 1; i <= 2; i++ {
			var item LocalTrack
			for _, l := range restored.Locals() {
				if l.Title == fmt.Sprint("Signal ", i) {
					item = l
				}
			}
			before := anchor.localByID(item.ID)
			if before == nil || before.Hash != item.Hash || before.Path != item.Path || !filepath.IsLocal(item.Path) ||
				!bytes.Equal(mustRead(t, filepath.Join(restored.LibraryDir(), item.Path)), toneWAV(10+i)) {
				t.Fatal("missing or changed track", i)
			}
			second = "/api/owned/" + strings.TrimPrefix(item.Hash, "sha256:")
		}
		if files, err := os.ReadDir(phone.LibraryDir()); (err != nil && !os.IsNotExist(err)) || len(files) != 0 {
			t.Fatal("listener has local files")
		}
		if string(mustRead(t, filepath.Join(dir, "count"))) != "1\n2\n" {
			t.Fatal("repeated acquisition")
		}
		return second
	}
	path := verify()
	var opened atomic.Bool
	login := meteredAnchor(t, restored, person, host, func(w http.ResponseWriter, r *http.Request, h http.Handler) {
		if r.URL.Path == path {
			opened.Store(true)
		}
		h.ServeHTTP(w, r)
	})
	u := browserPlayer(t, meterURL(t, login), 412, 864, true)
	u.watchAudio()
	u.click("#bottom-nav [data-tab=library]")
	u.wait(`document.querySelector("#history-on") && !document.querySelector("#library-list .trow")`)
	u.click("[data-lib=saved]")
	u.wait(`document.querySelector('#library-list [aria-label="Play Signal 2 by Test Lab"]')`)
	u.click("#library-tabs [data-lib=albums]")
	u.wait(`document.querySelector('.album-head')?.textContent.includes("Saved on My Anchor")`)
	u.js(`begin();document.querySelector('#library-list [aria-label="Play Signal 2 by Test Lab"]').click()`)
	u.wait(`marks.pcm>0 && document.querySelector('#np-title').textContent==='Signal 2' && framesCaptured()>36000`)
	u.shot("anchor-restart")
	if !opened.Load() || verify() != path {
		t.Fatal("unheard song did not use the Anchor file")
	}
	t.Log("Anchor restart with origin off: both files byte-identical, unheard Signal 2 rendered via owned path, two original acquisitions, zero phone files")
}
