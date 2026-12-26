package node

import (
	"regexp"
	"slices"
	"strings"

	"github.com/apv022/ares/internal/store"
)

// Song versions (APV, Dec 25: Mr. Blue Sky and its 2012 version, a song and its re-recording,
// remasters: "it just goes to whichever one I downloaded first"). Titles name the version in
// a note: "Mr. Blue Sky (2012 Version)", "Love Story (Taylor's Version)", "Come Together -
// Remastered 2009", "Song (Live)". Two titles are the same song only when their versions
// agree; notes that only describe an upload ("Official Video", "feat. Someone", "Lyrics")
// still don't count. The app has the same rule in app.js (songVersion).

var (
	versionNote   = regexp.MustCompile(`[\(\[]([^\)\]]*)[\)\]]`)
	versionDashes = []string{" - ", " – ", " — "}
	// A note with any of these words names a version.
	versionMarker = map[string]bool{
		"version": true, "versions": true, "remaster": true, "remastered": true, "remix": true, "remixed": true,
		"mix": true, "edit": true, "live": true, "acoustic": true, "demo": true, "mono": true, "stereo": true,
		"instrumental": true, "rerecorded": true, "recorded": true, "rerecording": true, "unplugged": true,
		"extended": true, "acapella": true, "cappella": true, "sped": true, "slowed": true, "reverb": true,
		"session": true, "sessions": true, "take": true, "rehearsal": true, "orchestral": true, "reprise": true,
		"stripped": true, "rework": true, "reworked": true, "redux": true, "anniversary": true,
	}
	// Words that say nothing about which version it is.
	versionFiller = map[string]bool{"version": true, "versions": true, "original": true, "album": true, "the": true, "a": true, "re": true}
)

func isYear(w string) bool {
	return len(w) == 4 && (strings.HasPrefix(w, "19") || strings.HasPrefix(w, "20")) && strings.Trim(w, "0123456789") == ""
}

// versionWordsOf returns a note's version words, or nil when the note doesn't name a version.
func versionWordsOf(note string) []string {
	words := searchWords(note)
	named := false
	for _, w := range words {
		if versionMarker[w] || isYear(w) {
			named = true
		}
	}
	if !named {
		return nil
	}
	var out []string
	for _, w := range words {
		switch w {
		case "remastered":
			w = "remaster"
		case "remixed":
			w = "remix"
		case "recorded", "rerecording":
			w = "rerecorded"
		case "acapella":
			w = "cappella"
		}
		if !versionFiller[w] {
			out = append(out, w)
		}
	}
	if out == nil {
		out = []string{} // "(Original Version)": a version note that names the plain song
	}
	return out
}

// splitVersion separates a title from the notes that name its version, returning the title
// without them and the version ("" for the plain song), sorted so the order of the words
// doesn't matter: "Remastered 2009" and "2009 Remaster" are one version.
func splitVersion(title string) (string, string) {
	var words []string
	base := versionNote.ReplaceAllStringFunc(title, func(m string) string {
		if v := versionWordsOf(m[1 : len(m)-1]); v != nil {
			words = append(words, v...)
			return " "
		}
		return m
	})
	for _, d := range versionDashes {
		if i := strings.LastIndex(base, d); i > 0 {
			if v := versionWordsOf(base[i+len(d):]); v != nil {
				words = append(words, v...)
				base = base[:i]
			}
		}
	}
	slices.Sort(words)
	return strings.Join(strings.Fields(base), " "), strings.Join(slices.Compact(words), " ")
}

// songVersion is the version a title names, "" for the plain song.
func songVersion(title string) string {
	_, v := splitVersion(title)
	return v
}

// onlyRemaster says a version is a remaster (with or without its year): the same recording,
// which may stand in when a music index song is found on YouTube.
func onlyRemaster(v string) bool {
	words := strings.Fields(v)
	if !slices.Contains(words, "remaster") {
		return false // "2012 Version" is a recording of its own
	}
	for _, w := range words {
		if w != "remaster" && !isYear(w) {
			return false
		}
	}
	return true
}

// sameVersion says a saved copy is the version this title (and album, when both are known)
// names.
func sameVersion(l LocalTrack, title, album string) bool {
	if songVersion(cleanVideoTitle(l.Title, l.Artist)) != songVersion(cleanVideoTitle(title, l.Artist)) {
		return false
	}
	return album == "" || l.Album == "" || songVersion(album) == songVersion(l.Album)
}

// indexSongLocal finds the saved copy linked to a music index song. A link to another
// version (made before 0.1.55, when versions were matched as one song) is undone, so the
// right version is found and saved instead.
func (n *Node) indexSongLocal(s *IndexSong) (string, bool) {
	for _, l := range n.Locals() {
		if l.Recording != s.ID && (s.Local == "" || l.ID != s.Local) {
			continue
		}
		if sameVersion(l, s.Title, "") {
			return l.ID, true
		}
		n.unlinkVersion(l.ID, s.ID)
	}
	return "", false
}

// unlinkVersion forgets that a saved copy is a music index song's.
func (n *Node) unlinkVersion(local, recording string) {
	lf := n.folder()
	lf.mu.Lock()
	for i := range lf.local {
		if lf.local[i].ID == local && lf.local[i].Recording == recording {
			lf.local[i].Recording = ""
			_ = store.SaveJSON(n.path("local.json"), lf.local)
		}
	}
	lf.mu.Unlock()
	m := n.mbIndex()
	m.mu.Lock()
	if s := m.data.Songs[recording]; s != nil && s.Local == local {
		s.Local = ""
		_ = n.saveIndexLocked(m)
	}
	m.mu.Unlock()
	n.logf("ares: %s was linked to another version of its song; unlinked", local)
}

// dropWrongAliases forgets that a YouTube song plays as a saved copy of another version (an
// alias made before 0.1.55), so it is saved as itself.
func (n *Node) dropWrongAliases(source, title, album string) {
	lf := n.folder()
	lf.mu.Lock()
	defer lf.mu.Unlock()
	changed := false
	for i := range lf.local {
		lt := &lf.local[i]
		if j := slices.Index(lt.Aliases, source); j >= 0 && !sameVersion(*lt, title, album) {
			lt.Aliases = slices.Delete(lt.Aliases, j, j+1)
			changed = true
			n.logf("ares: %s played as another version of its song; now its own song", source)
		}
	}
	if changed {
		_ = store.SaveJSON(n.path("local.json"), lf.local)
	}
}
