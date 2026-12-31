package node

import (
	"path/filepath"
	"regexp"
	"strings"

	"github.com/apv022/ares/internal/store"
)

// Only a pair of explicitly quoted movements qualifies. Underscores are
// the filename-safe form of double quotes. Keep ordinary dashes and editions.
var movementSuffix = regexp.MustCompile(`(?i)^(.+?) [-–—] (Including (?:_[^_]+_|"[^"]+"|“[^”]+”) and (?:_[^_]+_|"[^"]+"|“[^”]+”))$`)

func movementTitle(full string) (string, string) {
	if m := movementSuffix.FindStringSubmatch(full); m != nil {
		return m[1], m[2]
	}
	return full, ""
}

func splitMovement(base, sub, artist, track string) bool {
	return artist == base && strings.ReplaceAll(track, `"`, "_") == strings.ReplaceAll(sub, `"`, "_")
}

// The old Artist/Album/Title layout limited the entire basename to
// 80 runes before splitting on " - ". Restore only this exact truncation,
// never a partial display string or another edition.
func legacyMovement(full string, ms int64) (string, string) {
	const court = "The Court of the Crimson King - Including _The Return of the Fire Witch_ and _The Dance of the Puppets_"
	if ms >= 600000 && ms <= 604000 && full == pathPart(court, "") {
		full = court
	}
	return movementTitle(full)
}

// Two legacy album cuts can have no credit left even in the folder name.
// Match the complete movement signature and the recording length.
func legacySuiteCredit(title, sub string, ms int64) string {
	switch strings.Join(searchWords(title+" "+sub), " ") {
	case "epitaph including march for no reason and tomorrow and tomorrow":
		if ms >= 524000 && ms <= 528000 {
			return "King Crimson"
		}
	case "the court of the crimson king including the return of the fire witch and the dance of the puppets":
		if ms >= 600000 && ms <= 604000 {
			return "King Crimson"
		}
	}
	return ""
}

// A downloader can turn "Title - Including ..." into two tags. An old
// sidecar may still have a subtitle even though the embedded tags won.
func (l *LocalTrack) repairMovement(listing *song) bool {
	youtube := strings.HasPrefix(l.Source, "youtube:")
	if l.Upload || l.LabelsEdited || (!youtube && l.Source != "Sol Drive") || !strings.Contains(strings.ToLower(l.Title), "including ") {
		return false
	}
	if title, sub := legacyMovement(l.Title, l.DurationMS); sub != "" {
		if !youtube && (l.Artist == "" || !strings.EqualFold(l.Artist, legacySuiteCredit(title, sub, l.DurationMS))) {
			return false
		}
		l.Title, l.Subtitle = title, sub
		return true
	}
	if !strings.HasPrefix(strings.ToLower(l.Title), "including ") || l.Artist == "" {
		return false
	}
	title, sub := legacyMovement(l.Artist+" - "+l.Title, l.DurationMS)
	credit := legacySuiteCredit(l.Artist, firstNonEmpty(sub, l.Title), l.DurationMS)
	if sub == "" && credit != "" {
		// Some filename-derived tags lost the final quote.
		title, sub = l.Artist, l.Title
	}
	if sub == "" || (l.Subtitle != "" && searchKey(l.Subtitle) != searchKey(sub)) {
		return false
	}
	artist := l.AlbumArtist
	if strings.EqualFold(artist, title) || strings.EqualFold(artist, "Unknown artist") {
		artist = ""
	}
	// Drive imports have no reliable provenance. Keep ambiguous tags for
	// manual review, including when the album credit disagrees.
	if !youtube && (credit == "" || (artist != "" && !strings.EqualFold(artist, credit))) {
		return false
	}
	if artist == "" && youtube && filepath.IsLocal(l.Path) {
		file, folder, _, _ := guessLabels(".", l.Path, l.Type)
		if folder != "Unknown artist" && !strings.EqualFold(folder, title) && (file == title || file == pathPart(title+" - "+sub, "")) {
			artist = folder
		}
	}
	if artist == "" {
		artist = credit
	}
	if listing != nil {
		if listing.ID == "" || l.Source != "youtube:"+listing.ID || listing.Title != title || listing.Artist == "" {
			return false
		}
		artist = listing.Artist
	}
	switch strings.ToLower(artist) {
	case "", "various artists", "various", "va", "unknown artist":
		return false
	}
	if strings.EqualFold(artist, title) {
		return false
	}
	l.Artist, l.Title, l.Subtitle = artist, title, sub
	if l.AlbumArtist == artist || strings.EqualFold(l.AlbumArtist, title) {
		l.AlbumArtist = ""
	}
	return true
}

// Older saves may have no album artist at all. A matching video in
// radio supplies the missing credit before the UI reuses its saved row.
func (n *Node) radioLabels(rows []song) []song {
	bySource := make(map[string]*song, len(rows))
	for i := range rows {
		s := &rows[i]
		s.Title, s.Subtitle = movementTitle(s.Title)
		bySource["youtube:"+s.ID] = s
	}
	lf := n.folder()
	lf.mu.Lock()
	defer lf.mu.Unlock()
	changed := false
	for i := range lf.local {
		l := &lf.local[i]
		if s := bySource[l.Source]; s != nil && l.repairMovement(s) {
			changed, s.Repaired = true, true
		}
	}
	if changed {
		if err := store.SaveJSON(n.path("local.json"), lf.local); err != nil {
			n.logf("ares: saving radio labels: %v", err)
		}
	}
	return rows
}

func (n *Node) loadLocalTracks(lf *libraryFolder) {
	p := n.path("local.json")
	if store.LoadJSON(p, &lf.local) != nil {
		return
	}
	changed := false
	for i := range lf.local {
		if lf.local[i].repairMovement(nil) {
			changed = true
		}
	}
	if changed {
		if err := store.SaveJSON(p, lf.local); err != nil {
			n.logf("ares: saving corrected song labels: %v", err)
		}
	}
}
