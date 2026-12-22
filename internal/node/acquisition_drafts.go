package node

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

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
		if d.IsDir() || !d.Type().IsRegular() || strings.HasSuffix(strings.ToLower(path), ".part") {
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
			result.Imported = append(result.Imported, t)
		}
		return nil
	})
	return result, err
}
