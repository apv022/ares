package node

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/apv022/ares/internal/listener"
	"github.com/apv022/sol/sdk/go/sol"
)

// Keeping the library on the Anchor (docs/anchor-offload.md). What is built here is what
// works safely with today's Sol: the Anchor's Ares says which songs it holds, checked
// against its own copies by hash; this device can ask it; and a library song whose file is
// not on this device plays from the Anchor through Sol. Removing local copies is not built:
// see the design note for why.

// anchorProtocol is the version of ares.has_songs; an older Ares on the Anchor lacks it.
const anchorProtocol = 1

const maxHashQuery = 5000

// HasSongs answers, for the hashes asked about, which ones this device's library holds:
// each is found in the library index and its file hashed again now, so a changed or
// missing file doesn't count.
func (n *Node) HasSongs(ctx context.Context, hashes []string) (map[string]any, error) {
	if len(hashes) > maxHashQuery {
		return nil, sol.Errorf("bad_request", "ask about at most 5000 songs at a time")
	}
	// Songs another device put in Sol Drive count once they are indexed here.
	_, _ = n.AdoptLibraryFolder(ctx)
	have := []string{}
	seen := map[string]bool{}
	for _, h := range hashes {
		if seen[h] || ctx.Err() != nil {
			continue
		}
		seen[h] = true
		f, lt, err := n.openLocal(h)
		if err != nil {
			continue
		}
		got, size, err := hashFile(f.Name())
		f.Close()
		if err == nil && got == h && size == lt.Size {
			have = append(have, h)
		}
	}
	return map[string]any{"have": have, "protocol": anchorProtocol}, nil
}

// AnchorCheck asks the Anchor's Ares which of this device's library songs it holds.
func (n *Node) AnchorCheck(ctx context.Context) (map[string]any, error) {
	if n.sol == nil {
		return nil, sol.Errorf("not_configured", "Keeping music on the Anchor needs Ares running in Sol.")
	}
	me, err := n.sol.WhoAmI(ctx)
	if err != nil {
		return nil, sol.Errorf("unavailable", "Sol isn't answering on this device.")
	}
	if me.Device.Anchor {
		return nil, sol.Errorf("conflict", "This device is your Anchor, so it keeps the whole library already.")
	}
	devices, err := n.sol.Devices(ctx)
	if err != nil {
		return nil, sol.Errorf("unavailable", "Sol couldn't list your devices.")
	}
	var anchor *sol.Device
	for i := range devices {
		if devices[i].Anchor && devices[i].ID != me.Device.ID {
			anchor = &devices[i]
			break
		}
	}
	if anchor == nil {
		return nil, sol.Errorf("not_found", "You have no Anchor in Sol. Set one up in Sol to keep your music there.")
	}
	var hashes []string
	for _, l := range n.Locals() {
		hashes = append(hashes, l.Hash)
	}
	have := map[string]bool{}
	for start := 0; start < len(hashes); start += maxHashQuery {
		part := hashes[start:min(len(hashes), start+maxHashQuery)]
		got, err := n.askAnchor(ctx, me.Person.ID, anchor.ID, part)
		if err != nil {
			return nil, err
		}
		for _, h := range got {
			have[h] = true
		}
	}
	confirmed := 0
	for _, h := range hashes {
		if have[h] {
			confirmed++
		}
	}
	return map[string]any{"anchor": anchor.Name, "songs": len(hashes), "on_anchor": confirmed}, nil
}

// askAnchor calls ares.has_songs on the Anchor's Ares over Sol's device-to-device stream.
func (n *Node) askAnchor(ctx context.Context, person, device string, hashes []string) ([]string, error) {
	tr := &http.Transport{DisableKeepAlives: true, ResponseHeaderTimeout: 2 * time.Minute, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return n.sol.Dial(ctx, sol.DialRequest{Person: person, Device: device, App: "ares", Path: listener.Path})
	}}
	defer tr.CloseIdleConnections()
	body, _ := json.Marshal(map[string]any{"hashes": hashes})
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "POST", "http://listener/api/action/ares.has_songs", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Ares", "1")
	res, err := tr.RoundTrip(req)
	if err != nil {
		return nil, sol.Errorf("unavailable", "Your Anchor is offline or isn't running Ares.")
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if res.StatusCode == http.StatusForbidden && !strings.HasPrefix(strings.TrimSpace(string(raw)), "{") {
		return nil, sol.Errorf("unavailable", "Your Anchor runs an older Ares. Update Ares there first.")
	}
	var out struct {
		Have     []string `json:"have"`
		Protocol int      `json:"protocol"`
		Error    *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(raw, &out) != nil {
		return nil, sol.Errorf("unavailable", "Your Anchor sent a reply Ares couldn't read.")
	}
	if out.Error != nil {
		return nil, sol.Errorf("unavailable", "Your Anchor said: "+clip(out.Error.Message, 160))
	}
	if out.Protocol < anchorProtocol {
		return nil, sol.Errorf("unavailable", "Your Anchor runs an older Ares. Update Ares there first.")
	}
	return out.Have, nil
}

// solBlobReader reads one blob through Sol from any of my devices, as an io.ReadSeeker of
// a known size, so http.ServeContent can answer ranges. Each read after a seek asks Sol for
// the rest of the blob from that point.
type solBlobReader struct {
	ctx  context.Context
	api  sol.API
	hash string
	size int64
	pos  int64
	body io.ReadCloser
}

func (b *solBlobReader) Read(p []byte) (int, error) {
	if b.pos >= b.size {
		return 0, io.EOF
	}
	if b.body == nil {
		rc, err := b.api.GetBlob(b.ctx, b.hash, sol.BlobOptions{Offset: b.pos})
		if err != nil {
			return 0, err
		}
		b.body = rc
	}
	k, err := b.body.Read(p)
	b.pos += int64(k)
	if err == io.EOF && b.pos < b.size {
		err = io.ErrUnexpectedEOF
	}
	return k, err
}

func (b *solBlobReader) Seek(off int64, whence int) (int64, error) {
	var to int64
	switch whence {
	case io.SeekStart:
		to = off
	case io.SeekCurrent:
		to = b.pos + off
	case io.SeekEnd:
		to = b.size + off
	}
	if to < 0 {
		return 0, errors.New("negative position")
	}
	if to != b.pos && b.body != nil {
		b.body.Close()
		b.body = nil
	}
	b.pos = to
	return to, nil
}

func (b *solBlobReader) Close() {
	if b.body != nil {
		b.body.Close()
	}
}

// serveFromDevices plays a library song whose file isn't on this device (a folder set to
// online only, or a copy kept on the Anchor) from my other devices through Sol, or says
// plainly why it can't.
func (n *Node) serveFromDevices(w http.ResponseWriter, r *http.Request, lt *LocalTrack) {
	if n.sol == nil {
		writeErr(w, sol.Errorf("not_found", "This song's file isn't in the library folder on this device."))
		return
	}
	// One byte first, so a device that can't send it gets a plain reason, not a broken stream.
	probe, err := n.sol.GetBlob(r.Context(), lt.Hash, sol.BlobOptions{Length: 1})
	if err != nil {
		var se *sol.Error
		if errors.As(err, &se) && se.Code == "not_found" {
			writeErr(w, sol.Errorf("not_found", "This song isn't on this device, and none of your devices has it anymore."))
			return
		}
		writeErr(w, sol.Errorf("unavailable", "This song is kept on your other devices, and none of them is online right now."))
		return
	}
	probe.Close()
	rd := &solBlobReader{ctx: r.Context(), api: n.sol, hash: lt.Hash, size: lt.Size}
	defer rd.Close()
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	serveSeeker(w, r, lt.Type, lt.Size, rd)
}
