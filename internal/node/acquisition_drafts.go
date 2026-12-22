package node

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/apv022/ares/internal/media"

	"github.com/apv022/sol/sdk/go/sol"
)

type DraftImportResult struct {
	Imported []*Track `json:"imported"`
	Skipped  []string `json:"skipped,omitempty"`
}

// Acquisitions never join the public record. Put verified container types in
// private Studio drafts, leaving torrent files in place for the external daemon.
func (n *Node) importDrafts(ctx context.Context, dir, source string) (*DraftImportResult, error) {
	if err := n.needCreator(); err != nil {
		return nil, err
	}
	result := &DraftImportResult{Imported: []*Track{}}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	total := 0
	err = fs.WalkDir(root.FS(), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if d.IsDir() || !d.Type().IsRegular() || strings.HasSuffix(strings.ToLower(path), ".part") || isSidecar(path) {
			return nil
		}
		total++
		if total > maxImportFiles {
			return sol.Errorf("bad_request", "too many files in this import")
		}
		f, e := root.Open(path)
		if e != nil {
			return e
		}
		info, e := f.Stat()
		if e != nil || !info.Mode().IsRegular() {
			_ = f.Close()
			return nil
		}
		t, e := n.uploadAudio(ctx, f, filepath.Base(path), source)
		_ = f.Close()
		if e != nil {
			var se *sol.Error
			if errors.As(e, &se) && se.Code == "bad_request" {
				result.Skipped = append(result.Skipped, filepath.Base(path)+": "+e.Error())
			} else {
				return e
			}
		} else if t == nil {
			result.Skipped = append(result.Skipped, filepath.Base(path)+": already in Studio")
		} else {
			result.Imported = append(result.Imported, n.labelDraft(ctx, dir, path, t))
		}
		return nil
	})
	return result, err
}

// labelDraft applies the downloader's sidecar title and thumbnail to a new draft, when present.
func (n *Node) labelDraft(ctx context.Context, dir, rel string, t *Track) *Track {
	p := filepath.Join(dir, filepath.FromSlash(rel))
	in := TrackInput{ID: t.ID}
	if info, ok := readSidecarInfo(p); ok {
		if title, _, _, _ := info.labels(); title != "" {
			in.Title = &title
		}
	}
	if pic := findCover(p, t.Media.Type); len(pic) > 0 {
		if data, err := media.SquareCover(pic, 1000); err == nil {
			if m, err := n.UploadArtwork(ctx, bytes.NewReader(data), "cover.jpg"); err == nil {
				in.Artwork = &m.Hash
			}
		}
	}
	if in.Title == nil && in.Artwork == nil {
		return t
	}
	if updated, err := n.UpdateTrack(in); err == nil && updated != nil {
		return updated
	}
	return t
}
