package node

import (
	"bytes"
	"context"
	"image"
	_ "image/jpeg"
	"io"
	"os"
	"time"

	"github.com/apv022/ares/internal/media"
	"github.com/apv022/ares/internal/record"
	"github.com/apv022/ares/internal/store"
)

// coverRepairMark records that saved covers were checked for video bars (0.1.42).
const coverRepairMark = "covers-v2"

// RepairCovers redoes the saved songs' covers once, so a cover kept from a YouTube video
// picture (black bars above and below, grey at the sides: APV's "hope", Dec 23) fills the
// square like new downloads do. Only covers that change are replaced; the old picture stays in
// storage, unused.
func (n *Node) RepairCovers(ctx context.Context) (fixed int) {
	if _, err := os.Stat(n.path(coverRepairMark)); err == nil {
		return 0
	}
	done := map[string]*record.Media{} // old hash -> new cover (nil: unchanged)
	for _, lt := range n.Locals() {
		if ctx.Err() != nil {
			return fixed
		}
		if lt.Artwork == nil {
			continue
		}
		if _, seen := done[lt.Artwork.Hash]; seen {
			continue
		}
		done[lt.Artwork.Hash] = nil
		f, _, err := n.blobs.Open(ctx, lt.Artwork.Hash)
		if err != nil {
			continue
		}
		old, err := io.ReadAll(io.LimitReader(f, media.MaxPictureBytes))
		f.Close()
		if err != nil {
			continue
		}
		cfg, _, err := image.DecodeConfig(bytes.NewReader(old))
		if err != nil {
			continue
		}
		sq, err := media.SquareCover(old, 1000)
		if err != nil {
			continue
		}
		now, _, err := image.DecodeConfig(bytes.NewReader(sq))
		if err != nil || now.Width >= cfg.Width-4 {
			continue // no bars: leave it
		}
		if m := n.storeCover(ctx, old); m != nil {
			done[lt.Artwork.Hash] = m
		}
	}
	lf := n.folder()
	lf.mu.Lock()
	for i := range lf.local {
		if a := lf.local[i].Artwork; a != nil && done[a.Hash] != nil {
			lf.local[i].Artwork = done[a.Hash]
			fixed++
		}
	}
	var err error
	if fixed > 0 {
		err = store.SaveJSON(n.path("local.json"), lf.local)
	}
	lf.mu.Unlock()
	if err == nil {
		_ = os.WriteFile(n.path(coverRepairMark), []byte(n.now().UTC().Format(time.RFC3339)+"\n"), 0o600)
	}
	if fixed > 0 {
		n.logf("ares: %d saved covers now fill the square (video bars removed)", fixed)
	}
	return fixed
}
