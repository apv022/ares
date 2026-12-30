package node

import (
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

// A downloader can turn "Title - Including ..." into two tags. Never
// infer the real artist from the subtitle or change a listener's own labels.
func (l *LocalTrack) repairMovement(listing *song) bool {
	if l.Upload || l.LabelsEdited || !strings.HasPrefix(l.Source, "youtube:") || l.Subtitle != "" {
		return false
	}
	if title, sub := movementTitle(l.Title); sub != "" {
		l.Title, l.Subtitle = title, sub
		return true
	}
	if !strings.HasPrefix(strings.ToLower(l.Title), "including ") || l.Artist == "" {
		return false
	}
	title, sub := movementTitle(l.Artist + " - " + l.Title)
	if sub == "" {
		return false
	}
	artist := l.AlbumArtist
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
	if l.AlbumArtist == artist {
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
