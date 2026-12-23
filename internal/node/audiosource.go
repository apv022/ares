package node

import (
	"context"
	"encoding/json"
	"os"
	"time"

	"github.com/apv022/sol/sdk/go/sol"
)

// audioSource finds and saves the audio for one music index song. Search and the player only
// know index songs and saved tracks; where the audio comes from is a source's business, so a
// peer source can be added beside yt-dlp without touching either (docs/HANDOFF.md, "Search").
type audioSource interface {
	// Name is the source's word in a saved file's Source ("youtube" in "youtube:<id>").
	Name() string
	// Find names this source's item for the song: a reference, or "" with a short reason
	// for a person when nothing here matches. err is for a source that couldn't look.
	Find(ctx context.Context, s *IndexSong) (ref, why string, err error)
	// Save puts the item into the library and returns the saved track's ID. The caller
	// holds a download place (see takeSlot).
	Save(ctx context.Context, ref string, s *IndexSong) (string, error)
}

// sources are tried in order for a song not saved yet.
func (n *Node) sources() []audioSource {
	if n.audioSources != nil {
		return n.audioSources
	}
	return []audioSource{youtubeSource{n}}
}

// youtubeSource finds a song with a yt-dlp YouTube search and saves it with yt-dlp.
type youtubeSource struct{ n *Node }

func (youtubeSource) Name() string { return "youtube" }

func (y youtubeSource) Find(ctx context.Context, s *IndexSong) (string, string, error) {
	if s.Video != "" {
		return s.Video, "", nil // matched before, on this device or another
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	dir, err := os.MkdirTemp(y.n.dir, ".songs-")
	if err != nil {
		return "", "", sol.Errorf("source_failed", "Host storage unavailable.")
	}
	defer os.RemoveAll(dir)
	data, err := y.n.songTool(ctx, dir, "--flat-playlist", "--skip-download", "--dump-single-json", "--", "ytsearch8:"+s.Artist+" - "+s.Title)
	if err != nil {
		return "", "", err
	}
	var page struct{ Entries []ytCandidate }
	if json.Unmarshal(data, &page) != nil {
		return "", "", sol.Errorf("source_failed", "No valid search response.")
	}
	vid, why := bestCandidate(s, page.Entries)
	return vid, why, nil
}

func (y youtubeSource) Save(ctx context.Context, ref string, s *IndexSong) (string, error) {
	return y.n.downloadVideo(ctx, ref, s)
}
