package node

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/apv022/ares/internal/media"
	"github.com/apv022/ares/internal/record"
	"github.com/apv022/ares/internal/store"
)

// coverRefetchMark records that saved covers were fetched again (0.1.48): up to 0.1.47 every
// picture lost its flat edges, so a square cover with a plain border, like "Eye in the Sky"'s,
// came out cut on all four sides (APV, Dec 23), and covers-v2 cut the stored copies again.
// The cut pixels are gone from those copies, so each cover comes from its source once more.
const coverRefetchMark = "covers-v3"

// RefetchCovers gives every saved song its whole cover again: from YouTube Music for a song
// saved from YouTube (its cover as YouTube Music shows it, else the video's picture), from the
// file itself for a song you added. The cover inside a saved M4A file is replaced too; the
// audio stays bit for bit the same. Songs whose cover couldn't be fetched (offline) are tried
// again at the next start; the others aren't fetched twice.
func (n *Node) RefetchCovers(ctx context.Context) (fixed int) {
	if _, err := os.Stat(n.path(coverRefetchMark)); err == nil {
		return 0
	}
	progress := n.path(coverRefetchMark + ".json")
	var st struct {
		Done  map[string]bool `json:"done"`
		Tries map[string]int  `json:"tries"`
	}
	_ = store.LoadJSON(progress, &st)
	if st.Done == nil {
		st.Done = map[string]bool{}
	}
	if st.Tries == nil {
		st.Tries = map[string]int{}
	}
	done := st.Done
	root := n.LibraryDir()
	rewrite := n.rewritesSharedFiles(ctx) // else only the library's picture changes here
	pending, misses, rewrote := 0, 0, false
	for _, lt := range n.Locals() {
		if ctx.Err() != nil {
			return fixed
		}
		if done[lt.ID] {
			continue
		}
		p := filepath.Join(root, filepath.FromSlash(lt.Path))
		var pic []byte
		video, fromYT := strings.CutPrefix(lt.Source, "youtube:")
		if fromYT {
			if pic = n.originalYTCover(ctx, video); pic == nil {
				// A video that's gone keeps the cover it has after three starts.
				if st.Tries[lt.ID]++; st.Tries[lt.ID] >= 3 {
					done[lt.ID] = true
				} else {
					pending++
				}
				if misses++; misses >= 5 {
					pending++
					break // offline or refused: the rest waits for the next start
				}
				continue
			}
			misses = 0
		} else if pic = findCover(p, lt.Type); pic == nil {
			done[lt.ID] = true
			continue
		}
		m := n.storeCover(ctx, pic)
		done[lt.ID] = true
		if m == nil || (lt.Artwork != nil && lt.Artwork.Hash == m.Hash) {
			continue
		}
		lf := n.folder()
		lf.mu.Lock()
		for i := range lf.local {
			if lf.local[i].ID == lt.ID {
				lf.local[i].Artwork = m
			}
		}
		_ = store.SaveJSON(n.path("local.json"), lf.local)
		lf.mu.Unlock()
		fixed++
		if rewrite && fromYT && lt.Type == "audio/mp4" {
			rewrote = n.replaceFileCover(ctx, p, m) || rewrote
		}
		_ = store.SaveJSON(progress, st)
	}
	if rewrote {
		n.rehashChanged(root)
		n.shareSources()
	}
	if pending == 0 {
		_ = os.WriteFile(n.path(coverRefetchMark), []byte(n.now().UTC().Format(time.RFC3339)+"\n"), 0o600)
		_ = os.Remove(progress)
	} else {
		_ = store.SaveJSON(progress, st)
	}
	if fixed > 0 {
		n.logf("ares: %d saved covers fetched again whole", fixed)
	}
	return fixed
}

// originalYTCover is a song's cover as YouTube Music shows it (the album's, 1000 px), or the
// video's own picture when YouTube Music has none; nil when neither can be fetched now.
func (n *Node) originalYTCover(ctx context.Context, video string) []byte {
	if !songID.MatchString(video) {
		return nil
	}
	c, cancel := context.WithTimeout(ctx, 15*time.Second)
	songs, err := n.YTMRadio(c, video)
	cancel()
	if err == nil && len(songs) > 0 && songs[0].ID == video && songs[0].Thumb != "" {
		if pic, err := n.ytPicture(ctx, bigCover(songs[0].Thumb)); err == nil {
			return pic
		}
	}
	for _, size := range []string{"maxresdefault", "hqdefault"} {
		if pic, err := n.ytPicture(ctx, "https://i.ytimg.com/vi/"+video+"/"+size+".jpg"); err == nil && len(pic) > 2000 {
			return pic
		}
	}
	return nil
}

// replaceFileCover writes cover m into the M4A file at p, keeping its labels and lyrics. It
// reports a change.
func (n *Node) replaceFileCover(ctx context.Context, p string, m *record.Media) bool {
	info, err := os.Stat(p)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 256<<20 {
		return false // offloaded, or not here
	}
	f, _, err := n.blobs.Open(ctx, m.Hash)
	if err != nil {
		return false
	}
	pic, _ := io.ReadAll(io.LimitReader(f, media.MaxPictureBytes))
	f.Close()
	data, err := os.ReadFile(p)
	if err != nil {
		return false
	}
	t, _ := media.ReadMP4Tags(data)
	if bytes.Equal(t.Cover, pic) {
		return false // already this cover: another device's change came through Sol
	}
	t.Cover = pic
	tagged, err := media.WithMP4Tags(data, t)
	if err != nil {
		return false
	}
	tmp := filepath.Join(filepath.Dir(p), "."+filepath.Base(p)+".tags")
	if os.WriteFile(tmp, tagged, 0o644) != nil {
		return false
	}
	if os.Rename(tmp, p) != nil {
		os.Remove(tmp)
		return false
	}
	return true
}
