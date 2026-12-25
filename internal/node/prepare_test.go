package node

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// prepFixture is a node whose stand-in yt-dlp takes lookup seconds to look a song up.
func prepFixture(t *testing.T, lookup string) (*Node, string) {
	t.Helper()
	t.Setenv("SOL_FILES", t.TempDir())
	n := openTestNode(t)
	prepareAllowLocal = true
	t.Cleanup(func() { prepareAllowLocal = false })
	media, _ := filepath.Abs("../../fixtures/audio/harbor-drift.mp3")
	yt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, media) }))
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
cp ` + media + ` "B - A/NA $id.mp3"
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
	n, calls := prepFixture(t, "2")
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
	if _, err := n.saveSong(ctx, "songaaaaaaa"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(calls)
	if got := strings.Fields(string(b)); strings.Count(string(b), "lookup") != 1 {
		t.Fatalf("looked up more than once: %v", got)
	}
}

// A song tapped while another is being looked up ahead goes first: that lookup stops, so on
// a one-core Anchor it doesn't take the processor from the tap.
func TestTapStopsOtherLookupsAhead(t *testing.T) {
	n, _ := prepFixture(t, "5")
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
