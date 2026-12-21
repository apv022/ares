package node

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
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

// DownloadJob is one downloader run.
type DownloadJob struct {
	ID       string        `json:"id"`
	URL      string        `json:"url"`
	State    string        `json:"state"` // running, done, failed
	Started  time.Time     `json:"started"`
	Finished time.Time     `json:"finished,omitempty"`
	Error    string        `json:"error,omitempty"`
	Log      string        `json:"log,omitempty"`
	Result   *ImportResult `json:"result,omitempty"`
}

var (
	jobsMu sync.Mutex
	jobs   = map[*Node][]*DownloadJob{}
)

// downloaderArgs builds the yt-dlp style command line: audio only, the format setting, an
// output template inside the job's own folder, and the link after "--" so it is never read as
// an option.
func downloaderArgs(format, out, link string) []string {
	af := "best"
	if format == KeepLossless {
		af = "flac"
	}
	return []string{"-x", "--audio-format", af, "--no-playlist", "--no-progress",
		"-o", filepath.Join(out, "%(artist,uploader)s - %(album,playlist_title)s", "%(track_number)02d %(title)s.%(ext)s"), "--", link}
}

// Download runs the configured downloader for one link and imports what it writes. It returns
// at once with the job; Jobs reports progress.
func (n *Node) Download(link string) (*DownloadJob, error) {
	c := n.Config()
	if c.Downloader == "" {
		return nil, sol.Errorf("not_configured", "no downloader is set up: run `ares downloader set /path/to/program` on this machine")
	}
	u, err := url.Parse(strings.TrimSpace(link))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || len(link) > 2000 {
		return nil, sol.Errorf("bad_request", "give an http or https link")
	}
	if err := checkDownloader(c.Downloader); err != nil {
		return nil, err
	}
	jobsMu.Lock()
	running := 0
	for _, j := range jobs[n] {
		if j.State == "running" {
			running++
		}
	}
	if running >= 2 {
		jobsMu.Unlock()
		return nil, sol.Errorf("busy", "two downloads are already running")
	}
	job := &DownloadJob{ID: record.NewTrackID(), URL: u.String(), State: "running", Started: n.now().UTC()}
	list := append(jobs[n], job)
	if len(list) > 50 {
		list = list[len(list)-50:]
	}
	jobs[n] = list
	jobsMu.Unlock()
	dir := filepath.Join(n.LibraryDir(), incomingName, "downloads", job.ID)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		res, logText, err := n.runDownloader(ctx, c.Downloader, downloaderArgs(c.KeepFormat, dir, u.String()), dir)
		jobsMu.Lock()
		defer jobsMu.Unlock()
		job.Finished, job.Log, job.Result = n.now().UTC(), logText, res
		if err != nil {
			job.State, job.Error = "failed", err.Error()
		} else {
			job.State = "done"
		}
	}()
	return job, nil
}

func (n *Node) runDownloader(ctx context.Context, prog string, args []string, dir string) (*ImportResult, string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, "", err
	}
	cmd := exec.CommandContext(ctx, prog, args...)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME"), "LANG=C.UTF-8"}
	var buf limitedWriter
	buf.max = 16 << 10
	cmd.Stdout, cmd.Stderr = &buf, &buf
	runErr := cmd.Run()
	res, err := n.ImportFolder(ctx, dir, "downloader")
	_ = os.RemoveAll(dir) // only skipped (non-audio or filtered) files remain
	if runErr != nil {
		if res != nil && len(res.Imported) > 0 {
			return res, buf.String(), nil
		}
		return res, buf.String(), fmt.Errorf("the downloader failed: %v", runErr)
	}
	if err != nil {
		return res, buf.String(), err
	}
	if len(res.Imported) == 0 {
		return res, buf.String(), errors.New("the downloader finished but wrote no audio Ares could import")
	}
	return res, buf.String(), nil
}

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

// Jobs lists recent downloader runs, newest first.
func (n *Node) Jobs() []DownloadJob {
	jobsMu.Lock()
	defer jobsMu.Unlock()
	out := []DownloadJob{}
	for i := len(jobs[n]) - 1; i >= 0; i-- {
		out = append(out, *jobs[n][i])
	}
	return out
}

// ---------- Torrent lists through Transmission ----------

// TorrentEntry is one torrent Ares handed to Transmission.
type TorrentEntry struct {
	Hash     string    `json:"hash"`
	Name     string    `json:"name"`
	Dir      string    `json:"dir"`
	Added    time.Time `json:"added"`
	Imported int       `json:"imported"`
	Done     bool      `json:"done"`
	Progress float64   `json:"progress"`
	Error    string    `json:"error,omitempty"`
}

type torrentState struct {
	mu      sync.Mutex
	list    []TorrentEntry
	session string
	loaded  bool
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

// ParseTorrentList reads magnet links, one per line; blank lines and # comments are skipped.
func ParseTorrentList(text string) ([]string, []string) {
	var ok, bad []string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(strings.ToLower(line), "magnet:?") && strings.Contains(strings.ToLower(line), "xt=urn:btih:") && len(line) < 8192 {
			ok = append(ok, line)
		} else {
			bad = append(bad, line)
		}
	}
	return ok, bad
}

// AddTorrents hands magnet links and .torrent files to Transmission, each downloading into its
// own folder under the incoming folder.
func (n *Node) AddTorrents(ctx context.Context, magnets []string, files [][]byte) (map[string]any, error) {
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
	added, failed := []TorrentEntry{}, map[string]string{}
	add := func(label string, args map[string]any) {
		dir := filepath.Join(n.LibraryDir(), incomingName, "torrents", record.NewTrackID())
		if err := os.MkdirAll(dir, 0o755); err != nil {
			failed[label] = err.Error()
			return
		}
		args["download-dir"] = dir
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
		e := TorrentEntry{Hash: t.HashString, Name: t.Name, Dir: dir, Added: n.now().UTC()}
		ts.mu.Lock()
		ts.list = append(ts.list, e)
		_ = store.SaveJSON(n.path("torrents.json"), ts.list)
		ts.mu.Unlock()
		added = append(added, e)
	}
	for _, m := range magnets {
		add(m, map[string]any{"filename": m})
	}
	for i, f := range files {
		if len(f) == 0 || len(f) > 4<<20 || f[0] != 'd' {
			failed[fmt.Sprintf("file %d", i+1)] = "not a .torrent file"
			continue
		}
		add(fmt.Sprintf("file %d", i+1), map[string]any{"metainfo": base64.StdEncoding.EncodeToString(f)})
	}
	return map[string]any{"added": added, "failed": failed}, nil
}

// Torrents refreshes progress from Transmission and imports finished torrents.
func (n *Node) Torrents(ctx context.Context) (map[string]any, error) {
	ts := n.torrentsState()
	ts.mu.Lock()
	var hashes []string
	for _, e := range ts.list {
		if !e.Done {
			hashes = append(hashes, e.Hash)
		}
	}
	ts.mu.Unlock()
	status := map[string]struct {
		Name    string
		Percent float64
		Err     string
	}{}
	var errText string
	if len(hashes) > 0 {
		var r struct {
			Torrents []struct {
				HashString  string  `json:"hashString"`
				Name        string  `json:"name"`
				PercentDone float64 `json:"percentDone"`
				ErrorString string  `json:"errorString"`
			} `json:"torrents"`
		}
		if err := n.transmission(ctx, "torrent-get", map[string]any{"ids": hashes,
			"fields": []string{"hashString", "name", "percentDone", "errorString"}}, &r); err != nil {
			errText = err.Error()
		}
		for _, t := range r.Torrents {
			status[t.HashString] = struct {
				Name    string
				Percent float64
				Err     string
			}{t.Name, t.PercentDone, t.ErrorString}
		}
	}
	var finished []TorrentEntry
	ts.mu.Lock()
	for i := range ts.list {
		e := &ts.list[i]
		if s, ok := status[e.Hash]; ok {
			e.Name, e.Progress, e.Error = s.Name, s.Percent, s.Err
			if s.Percent >= 1 && !e.Done {
				finished = append(finished, *e)
			}
		}
	}
	ts.mu.Unlock()
	for _, e := range finished {
		res, err := n.ImportFolder(ctx, e.Dir, "torrent: "+e.Name)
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
