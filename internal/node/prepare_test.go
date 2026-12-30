package node

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// prepFixture is a node whose stand-in yt-dlp takes lookup seconds to look a song up.
func prepFixture(t *testing.T, lookup string, prefix http.HandlerFunc) (*Node, string) {
	t.Helper()
	t.Setenv("SOL_FILES", t.TempDir())
	n := openTestNode(t)
	prepareAllowLocal = true
	t.Cleanup(func() { prepareAllowLocal = false })
	media, _ := filepath.Abs("../../fixtures/audio/harbor-drift.mp3")
	if prefix == nil {
		prefix = func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, media) }
	}
	yt := httptest.NewServer(prefix)
	t.Cleanup(yt.Close)
	calls := filepath.Join(t.TempDir(), "calls")
	n.bundled = filepath.Join(t.TempDir(), "yt-dlp")
	script := `#!/bin/sh
set -eu
info=""; skip=""; prev=""
for a; do
 case "$prev" in --load-info-json) info="$a" ;; esac
 case "$a" in --skip-download) skip=1 ;; esac
 prev="$a"
done
for last; do :; done
id=$(echo "$last$info" | sed -n 's/.*\(song[ab]aaaaaa\).*/\1/p')
[ -n "$id" ] || id=$(sed -n 's/.*"id":"\([^"]*\)".*/\1/p' "$info")
if [ -z "$info" ]; then echo "lookup $id" >> ` + calls + `; sleep ` + lookup + `; fi
mkdir -p 'B - A'
printf '{"id":"%s","title":"T %s","ext":"mp3","url":"` + yt.URL + `/a.mp3","http_headers":{}}' "$id" "$id" > "B - A/NA $id.info.json"
if [ -n "$skip" ]; then exit 0; fi
echo "download $id" >> ` + calls + `
while [ -f '` + calls + `.before' ]; do sleep .05; done
cp ` + media + ` "B - A/NA $id.mp3"
while [ -f '` + calls + `.after' ]; do sleep .05; done
echo $id
`
	if err := os.WriteFile(n.bundled, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	n.ytmSongs([]YTSong{{ID: "songaaaaaaa", Title: "T songaaaaaaa", Artist: "B"}, {ID: "songbaaaaaa", Title: "T songbaaaaaa", Artist: "B"}})
	return n, calls
}

// A song tapped while it is being looked up ahead uses that lookup, however far along it is,
// and plays its opening seconds as soon as the lookup is done: it never starts over.
func TestTapJoinsItsLookupAhead(t *testing.T) {
	n, calls := prepFixture(t, "2", nil)
	// Hold the actual download so it cannot beat the prefix by copying
	// a whole local file in less time than a single HTTP round trip.
	if err := os.WriteFile(calls+".before", nil, 0600); err != nil {
		t.Fatal(err)
	}
	release := sync.OnceFunc(func() {
		if err := os.Remove(calls + ".before"); err != nil {
			t.Error(err)
		}
	})
	defer release()
	ctx := context.Background()
	n.PrepareSongs(ctx, []string{"songaaaaaaa"}, 0)
	time.Sleep(500 * time.Millisecond)
	began := time.Now()
	res, err := n.StreamSong(ctx, "songaaaaaaa")
	if err != nil || res["url"] == "" || res["ahead"] != "1" {
		t.Fatalf("%v %v", res, err)
	}
	if took := time.Since(began); took > 2500*time.Millisecond {
		t.Fatalf("the tap waited %v", took)
	}
	n.AddStartTime(StartTime{Ahead: true}, "songaaaaaaa")
	release()
	if _, err := n.saveSong(ctx, "songaaaaaaa"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(calls)
	if got := strings.Fields(string(b)); strings.Count(string(b), "lookup") != 1 {
		t.Fatalf("looked up more than once: %v", got)
	}
	if d := n.StartTimes()[0].Download; d == nil || !d.Reused || d.Join == 0 || d.Imported == 0 {
		t.Fatalf("missing preparation or library timing %+v", d)
	}
}

// A song tapped while another is being looked up ahead goes first: that lookup stops, so on
// a one-core Anchor it doesn't take the processor from the tap.
func TestTapStopsOtherLookupsAhead(t *testing.T) {
	n, _ := prepFixture(t, "5", nil)
	ctx := context.Background()
	n.PrepareSongs(ctx, []string{"songaaaaaaa"}, 0)
	time.Sleep(500 * time.Millisecond)
	if n.lookupsRunning() != 1 {
		t.Fatal("the lookup ahead isn't running")
	}
	n.tapPriority("songbaaaaaa")
	for i := 0; i < 40 && n.lookupsRunning() > 0; i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if n.lookupsRunning() != 0 {
		t.Fatal("the other song's lookup ahead kept running")
	}
	if n.preparedInfo("songaaaaaaa") != nil {
		t.Fatal("a stopped lookup counts as done")
	}
}

// Metadata is ready but its speculative prefix request has stalled. The
// player also starts a normal save. Only that file can provide audio.
func TestStreamUsesGrowingFileDuringStalledPreparation(t *testing.T) {
	const id = "songaaaaaaa"
	stalled := make(chan struct{})
	canceled := make(chan struct{})
	release := make(chan struct{})
	defer close(release)
	n, calls := prepFixture(t, "0", func(w http.ResponseWriter, r *http.Request) {
		close(stalled)
		select {
		case <-release:
		case <-r.Context().Done():
			close(canceled)
		}
	})
	if err := os.WriteFile(calls+".after", nil, 0600); err != nil {
		t.Fatal(err)
	}
	n.PrepareSongs(t.Context(), []string{id}, 0)
	select {
	case <-stalled:
	case <-time.After(4 * time.Second):
		t.Fatal("missing prefix request")
	}
	j := n.songJobFor(id, false)
	defer func() {
		if err := os.Remove(calls + ".after"); err != nil {
			t.Fatal(err)
		}
		<-j.done
		if j.err != nil {
			t.Error(j.err)
		}
		if got := string(mustRead(t, calls)); got != "lookup "+id+"\ndownload "+id+"\n" {
			t.Errorf("duplicated work: %s", got)
		}
	}()
	select {
	case <-j.ready:
	case <-time.After(4 * time.Second):
		t.Fatal("file never started")
	}
	began := time.Now()
	res, err := n.StreamSong(t.Context(), id)
	if err != nil || res["url"] != "/api/partial/"+id || res["ahead"] != "" {
		t.Fatal(res, err)
	}
	t.Log("ready file to stream URL", time.Since(began))
	if time.Since(began) > time.Second {
		t.Error("ready file waited for the speculative prefix")
	}
	select {
	case <-canceled:
	case <-time.After(2 * time.Second):
		t.Error("redundant speculative request kept running")
	}
}
