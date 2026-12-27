package node

import (
	"io"
	"path/filepath"
	"strings"

	"github.com/apv022/ares/internal/media"
	"github.com/apv022/ares/internal/store"
	"github.com/apv022/sol/sdk/go/sol"
)

func splitPair(full, artist, title string) bool {
	a, t, ok := splitCredit(strings.TrimSpace(full))
	return ok && a == artist && t == title
}

// A filename and embedded tags can disagree even when both look plausible
// (for example, a guest on a compilation). Offer the alternative on the
// selected track only. Never return a path, source URL, or other tracks.
type labelReview struct {
	Artist     string `json:"artist"`
	Title      string `json:"title"`
	FileArtist string `json:"file_artist,omitempty"`
	FileTitle  string `json:"file_title,omitempty"`
	Tags       string `json:"tags"`
	Edited     bool   `json:"edited,omitempty"`
	Upload     bool   `json:"upload,omitempty"`
}

func (n *Node) reviewLabels(id, acceptArtist, acceptTitle string) (labelReview, error) {
	var r labelReview
	lt := n.localByID(id)
	if lt == nil {
		return r, sol.Errorf("not_found", "That song isn't saved here.")
	}
	r.Artist, r.Title, r.Edited, r.Upload = lt.Artist, lt.Title, lt.LabelsEdited, lt.Upload
	r.Tags = "unavailable"
	if acceptArtist == "" && acceptTitle == "" {
		r.Tags = n.compareMP4Labels(*lt)
	}
	root := n.LibraryDir()
	title, artist, _, _ := guessLabels(root, filepath.Join(root, lt.Path), lt.Type)
	if !lt.Upload && !lt.LabelsEdited && artist != "Unknown artist" && artist != lt.Artist {
		// Ares replaces quotes and other unsafe characters in filenames.
		// Preserve the original punctuation and the untruncated subtitle when possible.
		if splitPair(title, lt.Artist, lt.Title) {
			r.FileArtist, r.FileTitle = artist, title
		} else if full := lt.Artist + " - " + lt.Title; pathPart(full, "") == title && len([]rune(title)) > len([]rune(lt.Artist))+3 {
			r.FileArtist, r.FileTitle = artist, full
		}
	}
	if acceptArtist == "" && acceptTitle == "" {
		return r, nil
	}
	if r.FileArtist == "" || acceptArtist != r.FileArtist || acceptTitle != r.FileTitle {
		return r, sol.Errorf("conflict", "Check this song's labels again.")
	}
	lf := n.folder()
	lf.mu.Lock()
	defer lf.mu.Unlock()
	for i := range lf.local {
		l := &lf.local[i]
		if l.ID != id || l.Hash != lt.Hash || l.Path != lt.Path || l.Artist != lt.Artist || l.Title != lt.Title || l.LabelsEdited || l.Upload {
			continue
		}
		before := *l
		l.Artist, l.Title, l.LabelsEdited = r.FileArtist, r.FileTitle, true
		if err := store.SaveJSON(n.path("local.json"), lf.local); err != nil {
			*l = before
			return r, err
		}
		return labelReview{Artist: l.Artist, Title: l.Title, Edited: true, Tags: "library override"}, nil
	}
	return r, sol.Errorf("conflict", "The song changed. Check its labels again.")
}

// Compare just the selected track. The listener does not need file paths
// or raw tag contents. Use the same size limit as initial indexing.
func (n *Node) compareMP4Labels(lt LocalTrack) string {
	if lt.Type != "audio/mp4" || lt.Size > 64<<20 {
		return "unavailable"
	}
	f, _, err := n.openLocal(lt.Hash)
	if err != nil {
		return "unavailable"
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 64<<20))
	if err != nil {
		return "unavailable"
	}
	tags, _ := media.ReadMP4Tags(data)
	switch {
	case tags.Artist == "" && tags.Title == "":
		return "no title or artist"
	case tags.Artist == lt.Artist && tags.Title == lt.Title:
		return "match library"
	default:
		return "differ from library"
	}
}
