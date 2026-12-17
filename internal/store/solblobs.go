package store

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"

	"github.com/apv022/ares/internal/record"
	"github.com/apv022/sol/sdk/go/sol"
)

// SolBlobs stores media as Sol blobs and pins them, so Sol copies them to the person's anchors
// (API.md §4). Ranges are read from the daemon on demand, so a listener can seek without the
// whole file being local.
type SolBlobs struct{ API sol.API }

// Put implements Blobs. The bytes are hashed here as well, so the hash Ares records is the one it
// computed, and checked against the daemon's answer.
func (s SolBlobs) Put(ctx context.Context, r io.Reader, name string, max int64) (string, int64, error) {
	h := sha256.New()
	lr := &limitCount{r: io.TeeReader(io.LimitReader(r, max+1), h)}
	info, err := s.API.PutBlob(ctx, lr, name)
	if err != nil {
		return "", 0, err
	}
	if lr.n > max {
		return "", 0, ErrTooLarge
	}
	got := record.HashBytes(h.Sum(nil))
	if info.Hash != got {
		return "", 0, fmt.Errorf("sol stored %s but the bytes hash to %s", info.Hash, got)
	}
	if err := s.API.Pin(ctx, []string{got}); err != nil {
		return "", 0, err
	}
	return got, lr.n, nil
}

type limitCount struct {
	r io.Reader
	n int64
}

func (l *limitCount) Read(p []byte) (int, error) {
	n, err := l.r.Read(p)
	l.n += int64(n)
	return n, err
}

// Open implements Blobs.
func (s SolBlobs) Open(ctx context.Context, hash string) (ReadSeekCloser, int64, error) {
	if !record.ValidHash(hash) {
		return nil, 0, ErrNotFound
	}
	st, err := s.API.StatBlob(ctx, hash, sol.BlobOptions{})
	if err != nil {
		if errors.Is(err, sol.ErrNotFound) {
			return nil, 0, ErrNotFound
		}
		return nil, 0, err
	}
	return &solReader{ctx: ctx, api: s.API, hash: hash, size: st.Size}, st.Size, nil
}

// Has implements Blobs.
func (s SolBlobs) Has(ctx context.Context, hash string) bool {
	_, err := s.API.StatBlob(ctx, hash, sol.BlobOptions{})
	return err == nil
}

// solReader is a ReadSeeker over a Sol blob: each Seek drops the open stream and the next Read
// asks the daemon for the range from the new offset.
type solReader struct {
	ctx  context.Context
	api  sol.API
	hash string
	size int64
	off  int64
	rc   io.ReadCloser
}

func (r *solReader) Read(p []byte) (int, error) {
	if r.off >= r.size {
		return 0, io.EOF
	}
	if r.rc == nil {
		rc, err := r.api.GetBlob(r.ctx, r.hash, sol.BlobOptions{Offset: r.off})
		if err != nil {
			return 0, err
		}
		r.rc = rc
	}
	n, err := r.rc.Read(p)
	r.off += int64(n)
	return n, err
}

func (r *solReader) Seek(offset int64, whence int) (int64, error) {
	var abs int64
	switch whence {
	case io.SeekStart:
		abs = offset
	case io.SeekCurrent:
		abs = r.off + offset
	case io.SeekEnd:
		abs = r.size + offset
	}
	if abs < 0 {
		return 0, errors.New("negative position")
	}
	if abs != r.off && r.rc != nil {
		r.rc.Close()
		r.rc = nil
	}
	r.off = abs
	return abs, nil
}

func (r *solReader) Close() error {
	if r.rc != nil {
		return r.rc.Close()
	}
	return nil
}
