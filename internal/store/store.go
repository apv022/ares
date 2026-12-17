// Package store keeps Ares's local state: small JSON documents written atomically, and media
// addressed by SHA-256 in a Blobs store (a directory on disk, or Sol blobs when Ares runs as a
// Sol app).
//
// Invariants: every write of a state file is atomic (temp file, fsync, rename) with mode 0600
// in a 0700 directory; media is stored under its hash only after the hash was computed from the
// bytes actually written, so a blob's name always matches its content.
package store

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/apv022/ares/internal/record"
)

// ErrTooLarge means the bytes exceeded the size limit given to Put.
var ErrTooLarge = errors.New("file too large")

// ErrNotFound means no blob with that hash is stored.
var ErrNotFound = errors.New("not found")

// WriteFileAtomic writes data to path through a temporary file and a rename.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp, perm); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// SaveJSON writes v as indented JSON to path atomically (0600).
func SaveJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return WriteFileAtomic(path, append(b, '\n'), 0o600)
}

// LoadJSON reads path into v. A missing file leaves v untouched and returns nil.
func LoadJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// ReadSeekCloser is what a stored blob opens as, so http.ServeContent can serve ranges.
type ReadSeekCloser interface {
	io.ReadSeeker
	io.Closer
}

// Blobs stores media by hash.
type Blobs interface {
	// Put stores the bytes of r (at most max bytes) and returns their "sha256:" hash and size.
	Put(ctx context.Context, r io.Reader, name string, max int64) (string, int64, error)
	// Open returns the blob and its size, or ErrNotFound.
	Open(ctx context.Context, hash string) (ReadSeekCloser, int64, error)
	// Has reports whether the blob is available.
	Has(ctx context.Context, hash string) bool
}

// Disk is a Blobs store in a directory: <dir>/<first two hex>/<hex>.
type Disk struct{ Dir string }

func (d Disk) path(hash string) (string, error) {
	if !record.ValidHash(hash) {
		return "", fmt.Errorf("bad hash")
	}
	h := record.HashHex(hash)
	return filepath.Join(d.Dir, h[:2], h), nil
}

// Put implements Blobs.
func (d Disk) Put(_ context.Context, r io.Reader, _ string, max int64) (string, int64, error) {
	if err := os.MkdirAll(d.Dir, 0o700); err != nil {
		return "", 0, err
	}
	f, err := os.CreateTemp(d.Dir, ".up-*")
	if err != nil {
		return "", 0, err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(r, max+1))
	if err == nil && n > max {
		err = ErrTooLarge
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", 0, err
	}
	hash := record.HashBytes(h.Sum(nil))
	p, _ := d.path(hash)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return "", 0, err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		return "", 0, err
	}
	if err := os.Rename(tmp, p); err != nil {
		return "", 0, err
	}
	return hash, n, nil
}

// Open implements Blobs.
func (d Disk) Open(_ context.Context, hash string) (ReadSeekCloser, int64, error) {
	p, err := d.path(hash)
	if err != nil {
		return nil, 0, ErrNotFound
	}
	f, err := os.Open(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, 0, ErrNotFound
	}
	if err != nil {
		return nil, 0, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, 0, err
	}
	return f, st.Size(), nil
}

// Has implements Blobs.
func (d Disk) Has(_ context.Context, hash string) bool {
	p, err := d.path(hash)
	if err != nil {
		return false
	}
	_, err = os.Stat(p)
	return err == nil
}

// Delete removes a blob from disk (missing is fine).
func (d Disk) Delete(hash string) error {
	p, err := d.path(hash)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// SafeName strips a client-supplied file name to a short display hint.
func SafeName(name string) string {
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	var b strings.Builder
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			continue
		}
		b.WriteRune(r)
		if b.Len() > 120 {
			break
		}
	}
	return b.String()
}
