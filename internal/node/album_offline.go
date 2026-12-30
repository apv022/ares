package node

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/apv022/ares/internal/listener"
	"github.com/apv022/ares/internal/media"
	"github.com/apv022/ares/internal/record"
	"github.com/apv022/sol/sdk/go/sol"
)

// CopyAlbumOffline is invoked only after native Android confirmation. It
// uses the selected sibling's library and the phone's private Music folder.
// It does not start a phone node, change modes, or trigger a Drive sync.
func CopyAlbumOffline(ctx context.Context, api sol.API, device, dir string, hashes []string) (int, error) {
	if !filepath.IsAbs(dir) || len(hashes) == 0 || len(hashes) > saveAllMax {
		return 0, errors.New("invalid selection")
	}
	selected := make(map[string]LibraryView, len(hashes))
	for _, h := range hashes {
		if !record.ValidHash(h) {
			return 0, errors.New("invalid track hash")
		}
		selected[h] = LibraryView{}
	}
	remote, err := listener.OpenSavedFiles(ctx, api, device)
	if err != nil {
		return 0, err
	}
	defer remote.Close()
	body, err := remote.Library(ctx)
	if err != nil {
		return 0, err
	}
	defer body.Close()
	dec := json.NewDecoder(io.LimitReader(body, 64<<20))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('[') {
		return 0, errors.New("invalid library")
	}
	sizes := map[int64]bool{}
	for dec.More() {
		var row LibraryView
		if err := dec.Decode(&row); err != nil {
			return 0, err
		}
		if !row.LocalFile || !row.Available || row.Elsewhere || row.Track == nil {
			continue
		}
		m := row.Track.Media
		if _, ok := selected[m.Hash]; ok && m.Size > 0 && m.Size <= record.MaxMediaBytes {
			selected[m.Hash] = row
			sizes[m.Size] = true
		}
	}
	if tok, err := dec.Token(); err != nil || tok != json.Delim(']') {
		return 0, errors.New("incomplete library")
	}
	for _, row := range selected {
		if row.Track == nil {
			return 0, errors.New("save the album on the Anchor first")
		}
	}
	root, err := openLibraryRoot(dir)
	if err != nil {
		return 0, err
	}
	defer root.Close()
	// An existing copy may have been renamed. Hash only regular files
	// matching a selected size, without following links out of the library.
	present := map[string]bool{}
	err = fs.WalkDir(root.FS(), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if path != "." && strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil || !sizes[info.Size()] {
			return err
		}
		f, err := root.Open(filepath.FromSlash(path))
		if err != nil {
			return err
		}
		defer f.Close()
		h := sha256.New()
		if _, err = io.Copy(h, io.LimitReader(f, info.Size()+1)); err != nil {
			return err
		}
		present[record.HashBytes(h.Sum(nil))] = true
		return nil
	})
	if err != nil {
		return 0, err
	}
	done := 0
	for _, h := range hashes {
		if ctx.Err() != nil {
			return done, ctx.Err()
		}
		if !present[h] {
			if err := copyOfflineTrack(ctx, remote, dir, selected[h]); err != nil {
				return done, err
			}
			present[h] = true
		}
		done++
	}
	return done, nil
}

// Verify before publication. placeFile uses the normal safe path builder,
// Android-compatible atomic placement and collision policy.
func copyOfflineTrack(ctx context.Context, remote *listener.SavedFiles, dir string, row LibraryView) error {
	m := row.Track.Media
	body, err := remote.Open(ctx, m.Hash)
	if err != nil {
		return err
	}
	defer body.Close()
	f, err := os.CreateTemp(dir, ".offline-*.part")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(body, m.Size+1))
	if err != nil {
		return err
	}
	if n != m.Size || record.HashBytes(h.Sum(nil)) != m.Hash {
		return errors.New("saved file changed")
	}
	var head [64]byte
	k, _ := f.ReadAt(head[:], 0)
	typ, err := media.SniffAudio(head[:k])
	if err != nil || typ != m.Type {
		return errors.New("unexpected audio format")
	}
	if err = f.Close(); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	path := libraryPath(row.Name, row.Album, row.TrackNumber, row.Title, typ)
	_, err = placeFile(dir, path, f.Name(), true)
	return err
}
