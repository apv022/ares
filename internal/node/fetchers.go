package node

import (
	"bytes"
	"context"
	"encoding/base32"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/apv022/ares/internal/record"
	"github.com/apv022/ares/internal/store"
	"github.com/apv022/sol/sdk/go/sol"
)

// Two ways to fill the library folder from outside Ares catalogs, both off until the owner sets
// them up: a Transmission daemon on this machine for torrent lists, and a downloader program
// with yt-dlp's command-line syntax. Ares does not ship or name a downloader, and never runs a
// BitTorrent engine itself. Finished downloads are imported with ImportFolder.

// ---------- Local paths (admin only) ----------

// SetLocalPaths sets the library folder and the downloader program. Only the local CLI (admin
// socket) may call it: either setting lets the caller choose where Ares writes or what it runs.
func (n *Node) SetLocalPaths(libraryDir, downloader *string) (map[string]any, error) {
	n.mu.Lock()
	c := n.cfg
	if libraryDir != nil {
		d := strings.TrimSpace(*libraryDir)
		if d != "" && (!filepath.IsAbs(d) || filepath.Clean(d) != d || d == "/") {
			n.mu.Unlock()
			return nil, sol.Errorf("bad_request", "the library folder is an absolute, clean path (or empty for the default)")
		}
		c.LibraryDir = d
	}
	if downloader != nil {
		p := strings.TrimSpace(*downloader)
		if p != "" {
			if err := checkDownloader(p); err != nil {
				n.mu.Unlock()
				return nil, err
			}
		}
		c.Downloader = p
	}
	n.cfg = c
	err := n.saveConfig()
	n.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return n.LibraryFolderInfo(), nil
}

func checkDownloader(p string) error {
	if !filepath.IsAbs(p) || filepath.Clean(p) != p {
		return sol.Errorf("bad_request", "give the downloader as an absolute path")
	}
	info, err := os.Stat(p)
	if err != nil || !info.Mode().IsRegular() {
		return sol.Errorf("bad_request", "the downloader is not a file")
	}
	if info.Mode().Perm()&0o111 == 0 {
		return sol.Errorf("bad_request", "the downloader is not executable (chmod +x)")
	}
	if info.Mode().Perm()&0o002 != 0 {
		return sol.Errorf("bad_request", "the downloader is writable by everyone; fix its permissions first")
	}
	return nil
}

// ---------- Downloader (yt-dlp syntax) ----------

type limitedWriter struct {
	bytes.Buffer
	max int
}

func (w *limitedWriter) Write(p []byte) (int, error) {
	if room := w.max - w.Len(); room > 0 {
		if len(p) > room {
			w.Buffer.Write(p[:room])
		} else {
			w.Buffer.Write(p)
		}
	}
	return len(p), nil
}

// ---------- Torrent lists through Transmission ----------

// TorrentEntry is one torrent Ares handed to Transmission.
type TorrentEntry struct {
	Hash           string    `json:"hash"`
	Name           string    `json:"name"`
	Dir            string    `json:"dir"`
	Added          time.Time `json:"added"`
	Imported       int       `json:"imported"`
	Done           bool      `json:"done"`
	Progress       float64   `json:"progress"`
	Status         int       `json:"status"`
	SeedingAllowed bool      `json:"seeding_allowed,omitempty"`
	RPC            string    `json:"rpc,omitempty"`
	Error          string    `json:"error,omitempty"`
}

type torrentState struct {
	operations sync.Mutex
	mu         sync.Mutex
	list       []TorrentEntry
	session    string
	loaded     bool
}

func checkTorrentRPC(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.User != nil || !record.IsLoopbackHost(u.Hostname()) {
		return sol.Errorf("bad_request", "torrent_rpc is a loopback Transmission address, like http://127.0.0.1:9091/transmission/rpc")
	}
	return nil
}

func (n *Node) torrentsState() *torrentState {
	n.mu.Lock()
	if n.torrents == nil {
		n.torrents = &torrentState{}
	}
	ts := n.torrents
	n.mu.Unlock()
	ts.mu.Lock()
	if !ts.loaded {
		_ = store.LoadJSON(n.path("torrents.json"), &ts.list)
		ts.loaded = true
	}
	ts.mu.Unlock()
	return ts
}

// transmission calls the Transmission RPC, handling its session-id handshake.
func (n *Node) transmission(ctx context.Context, method string, args any, out any) error {
	n.mu.Lock()
	rpc, user, pass := n.cfg.TorrentRPC, n.cfg.TorrentUser, n.cfg.TorrentPass
	n.mu.Unlock()
	if rpc == "" {
		return sol.Errorf("not_configured", "torrent lists are off: set the Transmission address in Settings → Library")
	}
	if err := checkTorrentRPC(rpc); err != nil {
		return err
	}
	ts := n.torrentsState()
	body, _ := json.Marshal(map[string]any{"method": method, "arguments": args})
	client := &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{Proxy: nil},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for attempt := 0; attempt < 2; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, rpc, bytes.NewReader(body))
		if err != nil {
			return err
		}
		ts.mu.Lock()
		req.Header.Set("X-Transmission-Session-Id", ts.session)
		ts.mu.Unlock()
		req.Header.Set("Content-Type", "application/json")
		if user != "" || pass != "" {
			req.SetBasicAuth(user, pass)
		}
		resp, err := client.Do(req)
		if err != nil {
			return sol.Errorf("unavailable", "Transmission is not answering at "+rpc)
		}
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		resp.Body.Close()
		if resp.StatusCode == http.StatusConflict {
			ts.mu.Lock()
			ts.session = resp.Header.Get("X-Transmission-Session-Id")
			ts.mu.Unlock()
			continue
		}
		if resp.StatusCode == http.StatusUnauthorized {
			return sol.Errorf("unauthorized", "Transmission refused the user name or password")
		}
		if resp.StatusCode != http.StatusOK {
			return sol.Errorf("unavailable", fmt.Sprintf("Transmission answered HTTP %d", resp.StatusCode))
		}
		var r struct {
			Result    string          `json:"result"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if json.Unmarshal(data, &r) != nil {
			return sol.Errorf("unavailable", "Transmission sent a reply Ares could not read")
		}
		if r.Result != "success" {
			return sol.Errorf("bad_request", "Transmission: "+r.Result)
		}
		if out != nil {
			return json.Unmarshal(r.Arguments, out)
		}
		return nil
	}
	return sol.Errorf("unavailable", "Transmission kept asking for a new session")
}

// ParseTorrentList accepts one magnet per line; blank lines and comments are ignored.
func ParseTorrentList(text string) ([]string, []string) {
	var ok, bad []string
	seen := map[string]bool{}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if hash, valid := magnetHash(line); valid {
			if !seen[hash] {
				ok = append(ok, line)
				seen[hash] = true
			}
		} else {
			bad = append(bad, line)
		}
	}
	return ok, bad
}

func magnetHash(raw string) (string, bool) {
	if len(raw) > 8192 {
		return "", false
	}
	u, e := url.Parse(raw)
	if e != nil || u.Scheme != "magnet" || u.Host != "" || u.Path != "" || u.Opaque != "" || u.User != nil || u.Fragment != "" {
		return "", false
	}
	q, e := url.ParseQuery(u.RawQuery)
	if e != nil {
		return "", false
	}
	var hash string
	for _, v := range q["xt"] {
		low := strings.ToLower(v)
		switch {
		case strings.HasPrefix(low, "urn:btih:"):
			h := low[len("urn:btih:"):]
			b, e := hex.DecodeString(h)
			if len(h) == 32 {
				b, e = base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.ToUpper(h))
			}
			if e != nil || len(b) != 20 {
				return "", false
			}
			return hex.EncodeToString(b), true
		case strings.HasPrefix(low, "urn:btmh:1220"):
			h := low[len("urn:btmh:1220"):]
			if b, e := hex.DecodeString(h); e == nil && len(b) == 32 {
				hash = h
			}
		}
	}
	return hash, hash != ""
}

// AddTorrents hands magnet links and .torrent files to Transmission, each downloading into its
// own folder under the incoming folder.
func (n *Node) AddTorrents(ctx context.Context, magnets []string, files [][]byte) (map[string]any, error) {
	if err := n.needCreator(); err != nil {
		return nil, err
	}
	if len(magnets)+len(files) == 0 {
		return nil, sol.Errorf("bad_request", "no magnet links or .torrent files")
	}
	if n.Config().TorrentRPC == "" {
		return nil, sol.Errorf("not_configured", "torrent lists are off: set the Transmission address in Settings → Library")
	}
	if len(magnets)+len(files) > 200 {
		return nil, sol.Errorf("bad_request", "at most 200 torrents at a time")
	}
	ts := n.torrentsState()
	ts.operations.Lock()
	defer ts.operations.Unlock()
	added, failed := []TorrentEntry{}, map[string]string{}
	add := func(label string, args map[string]any) {
		ts.mu.Lock()
		full := len(ts.list) >= 200
		ts.mu.Unlock()
		if full {
			failed[label] = "remove a tracked torrent before adding more (200 max)"
			return
		}
		dir := filepath.Join(n.LibraryDir(), incomingName, "torrents", record.NewTrackID())
		if err := os.MkdirAll(dir, 0o755); err != nil {
			failed[label] = err.Error()
			return
		}
		args["download-dir"] = dir
		args["paused"] = true
		var r struct {
			Added     *struct{ HashString, Name string } `json:"torrent-added"`
			Duplicate *struct{ HashString, Name string } `json:"torrent-duplicate"`
		}
		if err := n.transmission(ctx, "torrent-add", args, &r); err != nil {
			failed[label] = err.Error()
			_ = os.Remove(dir)
			return
		}
		t := r.Added
		if t == nil {
			failed[label] = "already in Transmission"
			_ = os.Remove(dir)
			return
		}
		e := TorrentEntry{Hash: t.HashString, Name: t.Name, Dir: dir, RPC: n.Config().TorrentRPC, Added: n.now().UTC()}
		ts.mu.Lock()
		ts.list = append(ts.list, e)
		_ = store.SaveJSON(n.path("torrents.json"), ts.list)
		ts.mu.Unlock()
		added = append(added, e)
	}
	for _, m := range magnets {
		if _, ok := magnetHash(m); !ok {
			failed[m] = "invalid magnet link"
			continue
		}
		add(m, map[string]any{"filename": m})
	}
	for i, f := range files {
		if err := checkTorrentMetainfo(f); err != nil {
			failed[fmt.Sprintf("file %d", i+1)] = err.Error()
			continue
		}
		add(fmt.Sprintf("file %d", i+1), map[string]any{"metainfo": base64.StdEncoding.EncodeToString(f)})
	}
	return map[string]any{"added": added, "failed": failed}, nil
}

// Torrents refreshes progress from Transmission and imports finished torrents.
func (n *Node) Torrents(ctx context.Context) (map[string]any, error) {
	if err := n.needCreator(); err != nil {
		return nil, err
	}
	ts := n.torrentsState()
	ts.operations.Lock()
	defer ts.operations.Unlock()
	rpc := n.Config().TorrentRPC
	ts.mu.Lock()
	var hashes []string
	for _, e := range ts.list {
		if rpc != "" && (e.RPC == "" || e.RPC == rpc) {
			hashes = append(hashes, e.Hash)
		}
	}
	ts.mu.Unlock()
	status := map[string]struct {
		Name    string
		Percent float64
		Err     string
		State   int
		Dir     string
	}{}
	var errText string
	if len(hashes) > 0 {
		var r struct {
			Torrents []struct {
				HashString  string  `json:"hashString"`
				Name        string  `json:"name"`
				PercentDone float64 `json:"percentDone"`
				ErrorString string  `json:"errorString"`
				Status      int     `json:"status"`
				DownloadDir string  `json:"downloadDir"`
			} `json:"torrents"`
		}
		if err := n.transmission(ctx, "torrent-get", map[string]any{"ids": hashes,
			"fields": []string{"hashString", "name", "percentDone", "errorString", "status", "downloadDir"}}, &r); err != nil {
			errText = err.Error()
		}
		for _, t := range r.Torrents {
			status[t.HashString] = struct {
				Name    string
				Percent float64
				Err     string
				State   int
				Dir     string
			}{t.Name, t.PercentDone, t.ErrorString, t.Status, t.DownloadDir}
		}
	}
	var finished []TorrentEntry
	ts.mu.Lock()
	for i := range ts.list {
		e := &ts.list[i]
		if s, ok := status[e.Hash]; ok && filepath.Clean(s.Dir) == filepath.Clean(e.Dir) {
			e.Name, e.Progress, e.Error, e.Status = s.Name, s.Percent, s.Err, s.State
			if s.Percent >= 1 && !e.Done {
				finished = append(finished, *e)
			}
		}
	}
	ts.mu.Unlock()
	for _, e := range finished {
		res, err := n.importDrafts(ctx, e.Dir, "torrent")
		ts.mu.Lock()
		for i := range ts.list {
			if ts.list[i].Hash == e.Hash {
				ts.list[i].Done = err == nil
				if res != nil {
					ts.list[i].Imported += len(res.Imported)
				}
				if err != nil {
					ts.list[i].Error = err.Error()
				}
			}
		}
		ts.mu.Unlock()
	}
	ts.mu.Lock()
	_ = store.SaveJSON(n.path("torrents.json"), ts.list)
	list := append([]TorrentEntry(nil), ts.list...)
	ts.mu.Unlock()
	out := map[string]any{"torrents": list, "enabled": n.Config().TorrentRPC != ""}
	if errText != "" {
		out["error"] = errText
	}
	return out, nil
}

// ControlTorrent only changes transfers that Ares previously added.
func (n *Node) ControlTorrent(ctx context.Context, hash, action string) (map[string]any, error) {
	if err := n.needCreator(); err != nil {
		return nil, err
	}
	ts := n.torrentsState()
	ts.operations.Lock()
	defer ts.operations.Unlock()
	ts.mu.Lock()
	var entry TorrentEntry
	for _, e := range ts.list {
		if e.Hash == hash {
			entry = e
			break
		}
	}
	ts.mu.Unlock()
	if entry.Hash == "" {
		return nil, sol.Errorf("not_found", "Ares is not tracking that torrent")
	}
	rpc := n.Config().TorrentRPC
	if rpc == "" || entry.RPC != "" && entry.RPC != rpc {
		return nil, sol.Errorf("unavailable", "restore the Transmission configuration used by this transfer")
	}
	args := map[string]any{"ids": []string{entry.Hash}}
	var got struct {
		Torrents []struct {
			HashString, DownloadDir string
			PercentDone             float64
		}
	}
	if e := n.transmission(ctx, "torrent-get", map[string]any{"ids": args["ids"], "fields": []string{"hashString", "downloadDir", "percentDone"}}, &got); e != nil {
		return nil, e
	}
	exists := len(got.Torrents) == 1 && got.Torrents[0].HashString == entry.Hash
	if exists && filepath.Clean(got.Torrents[0].DownloadDir) != filepath.Clean(entry.Dir) {
		return nil, sol.Errorf("forbidden", "this transfer's folder does not match Ares's record")
	}
	if !exists && action != "forget" {
		return nil, sol.Errorf("not_found", "the transfer is no longer present in Transmission")
	}
	switch action {
	case "start", "seed":
		if action == "start" && got.Torrents[0].PercentDone >= 1 {
			return nil, sol.Errorf("bad_request", "the torrent is complete; choose Seed explicitly to share it")
		}
		if action == "seed" && got.Torrents[0].PercentDone < 1 {
			return nil, sol.Errorf("bad_request", "finish downloading before opting into seeding")
		}
		mode := 1 // per-torrent ratio limit; zero prevents continued seeding after completion.
		if action == "seed" {
			mode = 2
		}
		if err := n.transmission(ctx, "torrent-set", map[string]any{"ids": args["ids"], "seedRatioMode": mode, "seedRatioLimit": 0}, nil); err != nil {
			return nil, err
		}
		if err := n.transmission(ctx, "torrent-start", args, nil); err != nil {
			return nil, err
		}
	case "pause":
		if err := n.transmission(ctx, "torrent-stop", args, nil); err != nil {
			return nil, err
		}
	case "forget":
		if exists {
			args["delete-local-data"] = false
			if err := n.transmission(ctx, "torrent-remove", args, nil); err != nil {
				return nil, err
			}
		}
	default:
		return nil, sol.Errorf("bad_request", "torrent action must be start, pause, seed, or forget")
	}
	ts.mu.Lock()
	defer ts.mu.Unlock()
	for i := range ts.list {
		if ts.list[i].Hash != hash {
			continue
		}
		if action == "forget" {
			ts.list = append(ts.list[:i], ts.list[i+1:]...)
		} else {
			ts.list[i].SeedingAllowed = action == "seed"
		}
		break
	}
	if err := store.SaveJSON(n.path("torrents.json"), ts.list); err != nil {
		return nil, err
	}
	return map[string]any{"hash": hash, "action": action}, nil
}

// runTorrentWatch imports finished torrents every half minute while any are pending.
func (n *Node) runTorrentWatch(ctx context.Context) {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			ts := n.torrentsState()
			ts.mu.Lock()
			pending := false
			for _, e := range ts.list {
				pending = pending || !e.Done
			}
			ts.mu.Unlock()
			if pending && n.Config().TorrentRPC != "" {
				_, _ = n.Torrents(ctx)
			}
		}
	}
}
