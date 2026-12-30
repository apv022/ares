package listener

import (
	"context"
	"fmt"
	"io"
	"net/http"

	"github.com/apv022/ares/internal/record"
	"github.com/apv022/sol/sdk/go/sol"
)

// SavedFiles is the native phone's read-only view for an explicitly
// confirmed offline copy. Never accept a URL or a path from WebView.
type SavedFiles struct{ tr *http.Transport }

func OpenSavedFiles(ctx context.Context, api sol.API, device string) (*SavedFiles, error) {
	tr, err := transport(ctx, api, device)
	if err != nil {
		return nil, err
	}
	return &SavedFiles{tr}, nil
}
func (s *SavedFiles) Close() { s.tr.CloseIdleConnections() }

func (s *SavedFiles) read(ctx context.Context, method, path string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, method, "http://listener"+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Ares", "1")
	res, err := s.tr.RoundTrip(req) // authenticated sibling only, no redirects
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		res.Body.Close()
		return nil, fmt.Errorf("Anchor returned %d", res.StatusCode)
	}
	return res.Body, nil
}
func (s *SavedFiles) Library(ctx context.Context) (io.ReadCloser, error) {
	return s.read(ctx, http.MethodPost, "/api/action/ares.library")
}
func (s *SavedFiles) Open(ctx context.Context, hash string) (io.ReadCloser, error) {
	if !record.ValidHash(hash) {
		return nil, fmt.Errorf("invalid track hash")
	}
	return s.read(ctx, http.MethodGet, "/api/owned/"+record.HashHex(hash))
}
