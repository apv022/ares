package node

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Made-up songs only. Each pair is one song in two versions, as YouTube Music lists them.
var versionPairs = []struct {
	name         string
	a, b         string // titles
	albumA       string
	albumB       string
	lenA, lenB   int64 // ms
	oneSongEarly bool  // the old matching (0.1.54) also took them for one song
}{
	// Lengths within 4 s: before 0.1.55 these always played the first one saved.
	{"year version, same length", "Blue Horizon", "Blue Horizon (2012 Version)", "Out of Reach", "The Best of the Band", 303000, 305000, true},
	{"re-recording, same length", "Paper Moon", "Paper Moon (Ana's Version)", "Paper Moon", "Paper Moon (Ana's Version)", 235000, 236000, true},
	{"remaster in brackets, same length", "Night Drive", "Night Drive (Remastered 2009)", "Roads", "Roads (Remastered)", 241000, 241000, true},
	{"live, same length", "Lantern", "Lantern (Live)", "Lights", "Lights", 200000, 202000, true},
	// A version written after a dash wasn't stripped, and a length 4 s or more apart was
	// already another song: these always worked, which is why the bug came and went.
	{"remaster after a dash", "Glass Hours", "Glass Hours - Remastered 2011", "Hours", "Hours", 210000, 210000, false},
	{"re-recording, other length", "Summer Fields", "Summer Fields (Ana's Version)", "Fields", "Fields (Ana's Version)", 230000, 251000, false},
}

func TestVersionNotes(t *testing.T) {
	for _, c := range []struct{ title, base, version string }{
		{"Blue Horizon", "Blue Horizon", ""},
		{"Blue Horizon (2012 Version)", "Blue Horizon", "2012"},
		{"Paper Moon (Ana’s Version)", "Paper Moon", "ana s"},
		{"Paper Moon (Ana's Version) [From The Vault]", "Paper Moon [From The Vault]", "ana s"},
		{"Night Drive - Remastered 2009", "Night Drive", "2009 remaster"},
		{"Night Drive (2009 Remaster)", "Night Drive", "2009 remaster"},
		{"Lantern (Official Video)", "Lantern (Official Video)", ""},
		{"Lantern (feat. Someone)", "Lantern (feat. Someone)", ""},
		{"Lantern (Original Version)", "Lantern", ""},
		{"Lantern - Live at the Hall", "Lantern", "at hall live"},
		{"Part One - The Beginning", "Part One - The Beginning", ""},
	} {
		base, v := splitVersion(c.title)
		if base != c.base || v != c.version {
			t.Errorf("%q: base %q version %q, want %q %q", c.title, base, v, c.base, c.version)
		}
	}
	// Upload notes still don't make another song: an official video is the song.
	if songTitleKey("Lantern (Official Video)") != songTitleKey("Lantern") || songTitleKey("Lantern (feat. Someone)") != songTitleKey("Lantern") {
		t.Error("upload notes split one song")
	}
	if songTitleKey("Lantern (Live)") == songTitleKey("Lantern") {
		t.Error("a live version matched the studio song")
	}
}

// versionNode is a node whose stand-in yt-dlp saves any video it's asked for and notes it.
func versionNode(t *testing.T) (*Node, string) {
	t.Helper()
	t.Setenv("SOL_FILES", t.TempDir())
	n := openTestNode(t)
	lib := t.TempDir()
	if _, err := n.SetLocalPaths(&lib, nil); err != nil {
		t.Fatal(err)
	}
	trace := filepath.Join(t.TempDir(), "trace")
	src, _ := filepath.Abs("../../fixtures/audio/low-tide.flac")
	n.bundled = filepath.Join(t.TempDir(), "fixture")
	script := fmt.Sprintf(`#!/bin/sh
set -eu
for a; do
  case "$a" in
  *watch\?v=*) id=${a#*watch?v=}; id=${id%%%%&*}
    echo "$id" >> %q
    mkdir -p 'NA - NA'; cp %q "NA - NA/NA $id.flac"; printf '%%s' "$id" >> "NA - NA/NA $id.flac"
    echo '{"title":"x"}' > "NA - NA/NA $id.info.json"
    echo "$id"; exit 0 ;;
  esac
done
exit 2
`, trace, src)
	if err := os.WriteFile(n.bundled, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return n, trace
}

// saveAs saves an offered song and gives the saved copy the length YouTube Music listed (the
// stand-in file is a few seconds long), as a real download would have.
func saveAs(t *testing.T, n *Node, s song) string {
	t.Helper()
	r, err := n.saveSongAs(context.Background(), s.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	lf := n.folder()
	lf.mu.Lock()
	for i := range lf.local {
		if lf.local[i].ID == r["track"] && lf.local[i].Source == "youtube:"+s.ID {
			lf.local[i].DurationMS = s.DurationMS
		}
	}
	lf.mu.Unlock()
	return r["track"]
}

func downloads(trace string) []string {
	b, _ := os.ReadFile(trace)
	return strings.Fields(string(b))
}

// Picking a version plays and saves that version, whichever was saved first, and both stay in
// the library side by side.
func TestEachVersionIsItsOwnSong(t *testing.T) {
	ctx := context.Background()
	for i, p := range versionPairs {
		for _, order := range []string{"plain first", "version first"} {
			t.Run(p.name+", "+order, func(t *testing.T) {
				n, trace := versionNode(t)
				ida, idb := fmt.Sprintf("aaaaaaaa%03d", i), fmt.Sprintf("bbbbbbbb%03d", i)
				first, second := song{ID: ida, Title: p.a, Artist: "The Band", Album: p.albumA, DurationMS: p.lenA}, song{ID: idb, Title: p.b, Artist: "The Band", Album: p.albumB, DurationMS: p.lenB}
				if order == "version first" {
					first, second = second, first
				}
				n.offerSongs([]song{first, second})
				r1 := map[string]string{"track": saveAs(t, n, first)}
				r2 := map[string]string{"track": saveAs(t, n, second)}
				if r1["track"] == r2["track"] {
					t.Fatalf("%q played the saved %q", second.Title, first.Title)
				}
				if got := downloads(trace); len(got) != 2 || got[1] != second.ID {
					t.Fatalf("downloads %v", got)
				}
				if l := n.localByID(r2["track"]); l == nil || l.Source != "youtube:"+second.ID {
					t.Fatalf("second saved as %+v", l)
				}
				// Each again: no new download.
				for _, s := range []song{first, second} {
					if _, err := n.saveSongAs(ctx, s.ID, false); err != nil {
						t.Fatal(err)
					}
				}
				if got := downloads(trace); len(got) != 2 {
					t.Fatalf("a version downloaded twice: %v", got)
				}
			})
		}
	}
}

// The same version from another upload (an official video, a Topic track, the song found
// from an artist page or a playlist) is still one song, saved once.
func TestSameVersionFromAnotherUploadIsSavedOnce(t *testing.T) {
	n, trace := versionNode(t)
	list := []song{
		{ID: "topic000001", Title: "Paper Moon (Ana's Version)", Artist: "The Band", Album: "Paper Moon (Ana's Version)", DurationMS: 236000},
		{ID: "video000001", Title: "The Band - Paper Moon (Ana's Version) (Official Video)", Artist: "The Band", DurationMS: 237000},
		{ID: "lyric000001", Title: "Paper Moon (Ana’s Version) [Lyrics]", Artist: "The Band feat. Someone", Album: "Paper Moon (Ana's Version)", DurationMS: 235500},
	}
	n.offerSongs(list)
	var tracks []string
	for _, s := range list {
		tracks = append(tracks, saveAs(t, n, s))
	}
	if tracks[0] != tracks[1] || tracks[0] != tracks[2] || len(downloads(trace)) != 1 {
		t.Fatalf("one song saved %d times: %v", len(downloads(trace)), tracks)
	}
}

// A library from before 0.1.55 can hold a YouTube song linked to the saved copy of another
// version (that's how it kept playing the first one). Tapping it now saves it as itself and
// undoes the link; the saved copy still plays as its own version.
func TestOldWrongVersionLinksAreUndone(t *testing.T) {
	ctx := context.Background()
	n, trace := versionNode(t)
	plain := song{ID: "plain000001", Title: "Blue Horizon", Artist: "The Band", Album: "Out of Reach", DurationMS: 303000}
	v2012 := song{ID: "v2012000001", Title: "Blue Horizon (2012 Version)", Artist: "The Band", Album: "The Best of the Band", DurationMS: 305000}
	n.offerSongs([]song{plain, v2012})
	r := map[string]string{"track": saveAs(t, n, v2012)}
	n.addAlias(r["track"], "youtube:plain000001") // what 0.1.54 recorded
	r2, err := n.saveSongAs(ctx, "plain000001", false)
	if err != nil {
		t.Fatal(err)
	}
	if r2["track"] == r["track"] || len(downloads(trace)) != 2 {
		t.Fatal("the old link still played the 2012 version")
	}
	if l := n.localByID(r["track"]); l == nil || len(l.Aliases) != 0 {
		t.Fatalf("the wrong link stayed: %+v", l)
	}
	if again, _ := n.saveSongAs(ctx, "v2012000001", false); again["track"] != r["track"] {
		t.Fatal("the saved 2012 version no longer plays")
	}
}

// From an artist page or an album (music index songs): the plain song never takes a saved
// re-recording or a year version, a wrong link from before 0.1.55 is undone, and YouTube's
// "(2012 Version)" upload isn't picked for the plain song (a remaster still may be: it's the
// same recording).
func TestIndexSongsKeepVersionsApart(t *testing.T) {
	n, _ := versionNode(t)
	ana := song{ID: "anaver00001", Title: "Paper Moon (Ana's Version)", Artist: "The Band", Album: "Paper Moon (Ana's Version)", DurationMS: 236000}
	n.offerSongs([]song{ana})
	saved := saveAs(t, n, ana)
	const plainID, anaID = "dddddddd-0000-4000-8000-000000000001", "dddddddd-0000-4000-8000-000000000002"
	m := n.mbIndex()
	m.mu.Lock()
	m.data.Songs[plainID] = &IndexSong{ID: plainID, Title: "Paper Moon", Artist: "The Band", Album: "Paper Moon", LengthMS: 235000}
	m.data.Songs[anaID] = &IndexSong{ID: anaID, Title: "Paper Moon (Ana’s Version)", Artist: "The Band", Album: "Paper Moon (Ana’s Version)", LengthMS: 236000}
	m.mu.Unlock()
	if l, ok := n.localSong("Paper Moon", "The Band", "Paper Moon", 0); ok {
		t.Fatalf("the plain song took the saved re-recording %s", l)
	}
	if l, ok := n.localSong("Paper Moon (Ana’s Version)", "The Band", "", 0); !ok || l != saved {
		t.Fatal("the re-recording from the index should be the saved copy")
	}
	// A link 0.1.54 made from the plain song to the re-recording.
	n.linkLocalRecording(saved, plainID)
	if _, ok := n.indexSongLocal(n.indexSong(plainID)); ok {
		t.Fatal("the wrong link still answers for the plain song")
	}
	if l := n.localByID(saved); l == nil || l.Recording != "" {
		t.Fatalf("link not undone: %+v", l)
	}
	n.linkLocalRecording(saved, anaID)
	if l, ok := n.indexSongLocal(n.indexSong(anaID)); !ok || l != saved {
		t.Fatal("the right link should hold")
	}
	plain := n.indexSong(plainID)
	for _, c := range []struct {
		title string
		ok    bool
	}{
		{"Paper Moon (2012 Version)", false},
		{"Paper Moon (Ana's Version)", false},
		{"Paper Moon (Live)", false},
		{"Paper Moon (Remastered 2009)", true},
		{"Paper Moon", true},
	} {
		sc, why := matchScore(plain, ytCandidate{ID: "eeeeeeeeeee", Title: c.title, Channel: "The Band - Topic", Duration: 235})
		if (sc > 0) != c.ok {
			t.Errorf("%q for the plain song: score %d (%s)", c.title, sc, why)
		}
	}
}

// The app's songVersion (app.js) agrees with versions.go, so the app doesn't play a saved
// copy of another version through an old link. Needs node; skipped without it.
func TestAppSongVersionMatches(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no node")
	}
	titles := []string{"Blue Horizon", "Blue Horizon (2012 Version)", "Paper Moon (Ana’s Version)", "Paper Moon (Ana's Version) [From The Vault]",
		"Night Drive - Remastered 2009", "Night Drive (2009 Remaster)", "Lantern (Official Video)", "Lantern (feat. Someone)", "Lantern (Original Version)",
		"Lantern - Live at the Hall", "Part One - The Beginning", "Lantern (Live)", "Song (Acoustic) - 2015 Remaster", "Canción (Versión 2020)", "Song [Radio Edit]"}
	want := map[string]string{}
	for _, s := range titles {
		want[s] = songVersion(s)
	}
	in, _ := json.Marshal(titles)
	script := `const s=require("fs").readFileSync(process.argv[1],"utf8");
const a=s.indexOf("  const versionMarker"), b=s.indexOf("  const aliasFits");
const f=new Function(s.slice(a,b)+"; return songVersion;")();
const out={}; for (const t of JSON.parse(process.argv[2])) out[t]=f(t);
console.log(JSON.stringify(out));`
	b, err := exec.Command(node, "-e", script, "../web/static/app.js", string(in)).CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	var got map[string]string
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	for _, s := range titles {
		if got[s] != want[s] {
			t.Errorf("%q: app %q, node %q", s, got[s], want[s])
		}
	}
}

// The app's search joins a YouTube Music result to a saved copy or an index song by songKey:
// another version must not join (Dec 25: the 2012 version's row played the saved original).
func TestAppSongKeyKeepsVersionsApart(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no node")
	}
	script := `const s=require("fs").readFileSync(process.argv[1],"utf8");
const cut=(from,to)=>{const a=s.indexOf(from), b=s.indexOf(to,a); if(a<0||b<0) throw new Error("missing "+from); return s.slice(a,b);};
const src=cut("  const versionMarker","  const aliasFits")+cut("  const fold = ","\n")+"\n"+cut("  const songKey = ","  const hue =");
const songKey=new Function(src+"; return songKey;")();
const k=(t,a)=>songKey(t,a||"The Band");
const pairs=[
 ["Blue Horizon","Blue Horizon (2012 Version)",false],
 ["Paper Moon","Paper Moon (Ana's Version)",false],
 ["Night Drive","Night Drive - Remastered 2009",false],
 ["Night Drive (Remastered 2009)","Night Drive - 2009 Remaster",true],
 ["Lantern","Lantern (Official Video)",true],
 ["Lantern","Lantern (feat. Someone)",true],
 ["Lantern","Lantern (Live)",false],
];
const bad=pairs.filter(([a,b,same])=>(k(a)===k(b))!==same);
console.log(JSON.stringify(bad));`
	b, err := exec.Command(node, "-e", script, "../web/static/app.js").CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	if strings.TrimSpace(string(b)) != "[]" {
		t.Fatalf("songKey got these pairs wrong: %s", b)
	}
}
