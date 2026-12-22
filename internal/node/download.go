package node

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/apv022/ares/internal/netx"
	"github.com/apv022/ares/internal/record"
	"github.com/apv022/sol/sdk/go/sol"
)

const (
	maxDownloadActive  = 2
	maxDownloadPending = 25
	maxDownloadHistory = 50
	maxImportPreview   = 24
)

type DownloadJob struct {
	ID       string             `json:"id"`
	URL      string             `json:"url"`
	State    string             `json:"state"`
	Progress *float64           `json:"progress,omitempty"`
	Started  time.Time          `json:"started"`
	Finished time.Time          `json:"finished,omitempty"`
	Error    string             `json:"error,omitempty"`
	Log      string             `json:"-"`
	Result   *DraftImportResult `json:"result,omitempty"`
}

type downloadItem struct {
	DownloadJob
	link   string
	cancel context.CancelFunc
}

type downloadState struct {
	mu      sync.Mutex
	wg      sync.WaitGroup
	list    []*downloadItem
	running int
	closed  bool
}

func normalizeDownloadURL(raw string, allowLocal bool) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 2000 || u.Hostname() == "" || u.User != nil || u.Opaque != "" || u.Scheme != "https" && u.Scheme != "http" {
		return nil, sol.Errorf("bad_request", "give an http or https link without embedded credentials")
	}
	h := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if strings.HasSuffix(h, ".onion") {
		return nil, sol.Errorf("bad_request", "link import does not use Tor")
	}
	if !allowLocal && (!strings.Contains(h, ".") && !strings.Contains(h, ":") || strings.HasSuffix(h, ".local") || strings.HasSuffix(h, ".localhost") || h == "localhost") {
		return nil, sol.Errorf("bad_request", "link import only accepts public destinations")
	}
	if addr, e := netip.ParseAddr(h); e == nil && !allowLocal && !netx.PublicImportIP(addr) {
		return nil, sol.Errorf("bad_request", "link import only accepts public destinations")
	}
	u.Fragment, u.RawFragment = "", ""
	return u, nil
}

func downloaderArgs(format, out, link string) []string {
	args := []string{"--ignore-config", "--no-plugin-dirs", "--no-js-runtimes", "--fixup", "never", "--no-playlist", "--no-cache-dir", "--no-warnings", "--newline", "--progress", "--progress-template", "download:ares-progress:%(progress._percent_str)s"}
	return append(args, audioOutputArgs(format, out, link)...)
}

func audioOutputArgs(format, out, link string) []string {
	var args []string
	if format == KeepLossless {
		// Do not claim a converted lossy stream is lossless. Keep original FLAC or WAV.
		args = append(args, "-f", "bestaudio[ext=flac]/bestaudio[ext=wav]/best[vcodec=none][ext=flac]/best[vcodec=none][ext=wav]")
	} else {
		args = append(args, "-f", "bestaudio[ext!=webm]/best[vcodec=none][ext!=webm]")
	}
	// The thumbnail becomes cover art and the info file supplies artist, album and track
	// labels; both are read at import, so no converter program is needed.
	args = append(args, "--write-thumbnail", "--write-info-json")
	return append(args, "--max-filesize", "256M", "-o", filepath.Join(out, "%(artist,uploader)s - %(album,playlist_title)s", "%(track_number)02d %(title)s.%(ext)s"), "--", link)
}

func (n *Node) Download(link string) (*DownloadJob, error) {
	result, err := n.DownloadBatch([]string{link})
	if err != nil {
		return nil, err
	}
	return &result[0], nil
}

func (n *Node) DownloadBatch(links []string) ([]DownloadJob, error) {
	if err := n.needCreator(); err != nil {
		return nil, err
	}
	c := n.Config()
	if c.Downloader == "" {
		c.Downloader = n.bundled
	}
	if c.Downloader == "" {
		return nil, sol.Errorf("not_configured", "Bundled link imports require a staged Linux x86-64 build with glibc, OpenSSL 3 and zlib. On other hosts, run `ares downloader set /path/to/program` on this machine")
	}
	if err := checkDownloader(c.Downloader); err != nil {
		return nil, err
	}
	if len(links) == 0 || len(links) > maxImportPreview {
		return nil, sol.Errorf("bad_request", fmt.Sprintf("select 1 to %d links", maxImportPreview))
	}
	urls := make([]*url.URL, 0, len(links))
	seen := map[string]bool{}
	for _, link := range links {
		u, err := normalizeDownloadURL(link, c.AllowLocal)
		if err != nil {
			return nil, err
		}
		if !seen[u.String()] {
			seen[u.String()] = true
			urls = append(urls, u)
		}
	}
	d := &n.downloads
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return nil, sol.Errorf("unavailable", "Ares is shutting down")
	}
	active := map[string]*downloadItem{}
	pending := 0
	for _, j := range d.list {
		if j.State == "queued" || j.State == "running" || j.State == "cancelling" {
			active[j.link] = j
			if j.State == "queued" {
				pending++
			}
		}
	}
	newCount := 0
	for _, u := range urls {
		if active[u.String()] == nil {
			newCount++
		}
	}
	if pending+newCount > maxDownloadPending {
		return nil, sol.Errorf("busy", fmt.Sprintf("at most %d downloads may be queued", maxDownloadPending))
	}
	jobs := make([]*downloadItem, 0, len(urls))
	for _, u := range urls {
		j := active[u.String()]
		if j == nil {
			safe := *u
			safe.RawQuery, safe.ForceQuery = "", false
			j = &downloadItem{DownloadJob: DownloadJob{ID: record.NewTrackID(), URL: safe.String(), State: "queued"}, link: u.String()}
			d.list = append(d.list, j)
		}
		jobs = append(jobs, j)
	}
	n.startDownloadsLocked(d, c)
	d.trimHistoryLocked()
	out := make([]DownloadJob, 0, len(jobs))
	for _, j := range jobs {
		out = append(out, j.DownloadJob)
	}
	return out, nil
}

func (d *downloadState) trimHistoryLocked() {
	for len(d.list) > maxDownloadHistory {
		i := 0
		for i < len(d.list) {
			state := d.list[i].State
			if state == "done" || state == "failed" || state == "cancelled" {
				break
			}
			i++
		}
		if i == len(d.list) {
			return
		}
		copy(d.list[i:], d.list[i+1:])
		d.list[len(d.list)-1] = nil
		d.list = d.list[:len(d.list)-1]
	}
}

func (n *Node) startDownloadsLocked(d *downloadState, c Config) {
	for !d.closed && d.running < maxDownloadActive {
		var j *downloadItem
		for _, q := range d.list {
			if q.State == "queued" {
				j = q
				break
			}
		}
		if j == nil {
			break
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		j.State, j.Started, j.cancel = "running", n.now().UTC(), cancel
		d.running++
		d.wg.Add(1)
		go func(j *downloadItem) {
			defer d.wg.Done()
			defer cancel()
			var res *DraftImportResult
			var log string
			var err error
			if err = checkDownloader(c.Downloader); err == nil {
				var dir string
				dir, err = os.MkdirTemp(n.dir, "download-")
				if err == nil {
					defer os.RemoveAll(dir)
					res, log, err = n.runDownloader(ctx, c, dir, j.link, func(p float64) { d.mu.Lock(); j.Progress = &p; d.mu.Unlock() })
				}
			}
			next := n.Config()
			if next.Downloader == "" {
				next.Downloader = n.bundled
			}
			d.mu.Lock()
			defer d.mu.Unlock()
			d.running--
			j.Finished, j.Log, j.Result, j.cancel = n.now().UTC(), log, res, nil
			switch {
			case errors.Is(ctx.Err(), context.Canceled):
				j.State = "cancelled"
			case errors.Is(ctx.Err(), context.DeadlineExceeded):
				j.State, j.Error = "failed", "the import timed out"
			case err != nil:
				j.State, j.Error = "failed", err.Error()
			default:
				j.State = "done"
			}
			d.trimHistoryLocked()
			n.startDownloadsLocked(d, next)
		}(j)
	}
}

func (n *Node) stopDownloads() {
	d := &n.downloads
	d.mu.Lock()
	d.closed = true
	for _, j := range d.list {
		if j.cancel != nil {
			j.cancel()
		} else if j.State == "queued" {
			j.State = "cancelled"
		}
	}
	d.mu.Unlock()
	d.wg.Wait()
}

func (n *Node) ControlDownload(id, action string) (*DownloadJob, error) {
	d := &n.downloads
	d.mu.Lock()
	var job *downloadItem
	for _, j := range d.list {
		if j.ID == id {
			job = j
			break
		}
	}
	if job == nil {
		d.mu.Unlock()
		return nil, sol.Errorf("not_found", "no matching download")
	}
	switch action {
	case "cancel":
		if job.State == "running" {
			job.State = "cancelling"
			job.cancel()
		}
		if job.State == "queued" {
			job.State, job.Finished = "cancelled", n.now().UTC()
		}
		out := job.DownloadJob
		d.mu.Unlock()
		return &out, nil
	case "retry":
		if job.State != "failed" && job.State != "cancelled" {
			d.mu.Unlock()
			return nil, sol.Errorf("bad_request", "only failed or cancelled jobs can be retried")
		}
		link := job.link
		d.mu.Unlock()
		return n.Download(link)
	default:
		d.mu.Unlock()
		return nil, sol.Errorf("bad_request", "download action must be cancel or retry")
	}
}

func (n *Node) Jobs() []DownloadJob {
	d := &n.downloads
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]DownloadJob, 0, len(d.list))
	for i := len(d.list) - 1; i >= 0; i-- {
		out = append(out, d.list[i].DownloadJob)
	}
	return out
}

type downloadProgress struct {
	log    limitedWriter
	line   string
	notify func(float64)
}

func (w *downloadProgress) Write(p []byte) (int, error) {
	_, _ = w.log.Write(p)
	for _, b := range p {
		if b == '\n' || b == '\r' {
			if v, ok := strings.CutPrefix(w.line, "ares-progress:"); ok {
				v = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(v), "%"))
				if f, e := strconv.ParseFloat(v, 64); e == nil && f >= 0 && f <= 100 {
					w.notify(f / 100)
				}
			}
			w.line = ""
		} else if len(w.line) < 512 {
			w.line += string(b)
		}
	}
	return len(p), nil
}

func (n *Node) runDownloader(ctx context.Context, c Config, dir, link string, progress func(float64)) (*DraftImportResult, string, error) {
	proxy, closeProxy, err := netx.OpenImportProxy(ctx, record.NewTrackID(), c.AllowLocal)
	if err != nil {
		return nil, "", err
	}
	defer closeProxy()
	args := append([]string{"--proxy", proxy}, downloaderArgs(c.KeepFormat, dir, link)...)
	cmd := n.audioCommand(ctx, c.Downloader, args...)
	cmd.Dir = dir
	cmd.Env = n.importEnvironment(dir, proxy)
	cmd.WaitDelay = 3 * time.Second
	w := &downloadProgress{log: limitedWriter{max: 16 << 10}, notify: progress}
	cmd.Stdout, cmd.Stderr = w, w
	if err := cmd.Run(); err != nil {
		if c.KeepFormat == KeepLossless {
			return nil, w.log.String(), fmt.Errorf("could not import an original FLAC or WAV: %w", err)
		}
		return nil, w.log.String(), fmt.Errorf("No supported audio-only stream or download failed. Check the link and network (%w)", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, w.log.String(), err
	}
	res, err := n.importDrafts(ctx, dir, "link")
	if err == nil && len(res.Imported) == 0 && len(res.Skipped) == 0 {
		err = errors.New("the downloader finished but wrote no audio Ares could import")
	}
	return res, w.log.String(), err
}

func (n *Node) importEnvironment(dir, proxy string) []string {
	return append([]string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "XDG_CONFIG_HOME=" + dir, "LANG=C.UTF-8", "http_proxy=" + proxy, "https_proxy=" + proxy, "HTTP_PROXY=" + proxy, "HTTPS_PROXY=" + proxy}, n.helperEnv...)
}

// PreviewDownload returns a bounded, user-requested review of a pasted link; it saves nothing.
func (n *Node) PreviewDownload(ctx context.Context, link string) ([]SourceResult, error) {
	if err := n.needCreator(); err != nil {
		return nil, err
	}
	c := n.Config()
	if c.Downloader == "" {
		c.Downloader = n.bundled
	}
	if c.Downloader == "" {
		return nil, sol.Errorf("not_configured", "Use a Linux x86-64 glibc Ares host for bundled link previews")
	}
	if err := checkDownloader(c.Downloader); err != nil {
		return nil, err
	}
	u, err := normalizeDownloadURL(link, c.AllowLocal)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	dir, err := os.MkdirTemp(n.dir, "preview-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	proxy, closeProxy, err := netx.OpenImportProxy(ctx, record.NewTrackID(), c.AllowLocal)
	if err != nil {
		return nil, err
	}
	defer closeProxy()
	cmd := n.audioCommand(ctx, c.Downloader, "--ignore-config", "--no-plugin-dirs", "--no-js-runtimes", "--fixup", "never", "--no-cache-dir", "--proxy", proxy, "--flat-playlist", "--skip-download", "--dump-single-json", "--playlist-end", strconv.Itoa(maxImportPreview), "--", u.String())
	cmd.Dir, cmd.Env = dir, n.importEnvironment(dir, proxy)
	cmd.WaitDelay = 3 * time.Second
	buf := limitedWriter{max: 2 << 20}
	cmd.Stdout = &buf
	if err := cmd.Run(); err != nil {
		return nil, sol.Errorf("source_failed", "no preview from this downloader; a single link can still be queued directly")
	}
	results := []SourceResult{}
	for _, entry := range parseSourceResults(buf.Bytes(), maxImportPreview) {
		if _, e := normalizeDownloadURL(entry.URL, c.AllowLocal); e == nil {
			results = append(results, entry)
		}
	}
	if len(results) == 0 {
		return nil, sol.Errorf("source_failed", "this source supplied no links for review")
	}
	return results, nil
}

// The packaged runtime has a private python._pth containing only modules.zip.
// Keep CLI overrides compatible with external executables.
func (n *Node) audioCommand(ctx context.Context, tool string, args ...string) *exec.Cmd {
	if tool != "" && tool == n.bundled {
		args = append([]string{"-I", "-S", "-B", "-m", "yt_dlp"}, args...)
		if n.pythonHome != "" {
			// Android's launcher takes the unpacked Python files' folder first.
			args = append([]string{"--ares-home", n.pythonHome}, args...)
		}
	}
	return exec.CommandContext(ctx, tool, args...)
}

// HelperTLSCheck has the bundled Python fetch one HTTPS page with certificate checks on,
// the way yt-dlp does: a self-check that the phone's trusted roots reach the interpreter.
// It returns "ok" or a short reason.
func (n *Node) HelperTLSCheck(ctx context.Context, url string) string {
	if n.bundled == "" {
		return "this build carries no yt-dlp"
	}
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	dir, err := os.MkdirTemp(n.dir, ".helper-")
	if err != nil {
		return err.Error()
	}
	defer os.RemoveAll(dir)
	code := "import sys,ssl,urllib.request\n" +
		"try:\n urllib.request.urlopen(sys.argv[1],timeout=20,context=ssl.create_default_context()).read(1); print('ok')\n" +
		"except Exception as e:\n print(type(e).__name__+': '+str(e)[:300])"
	args := []string{"-I", "-S", "-B", "-c", code, url}
	if n.pythonHome != "" {
		args = append([]string{"--ares-home", n.pythonHome}, args...)
	}
	cmd := exec.CommandContext(ctx, n.bundled, args...)
	cmd.Dir, cmd.Env = dir, append([]string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "LANG=C.UTF-8"}, n.helperEnv...)
	out, err := cmd.CombinedOutput()
	if err != nil && len(out) == 0 {
		return "did not run: " + err.Error()
	}
	return strings.TrimSpace(clip(string(out), 400))
}

// HelperJSCheck checks the JavaScript side of YouTube downloads on a build that bundles
// QuickJS: that QuickJS runs a script, that yt-dlp's challenge solver scripts load, and
// that yt-dlp finds QuickJS. It returns "ok" and what was found, or a short reason.
func (n *Node) HelperJSCheck(ctx context.Context) string {
	if n.bundled == "" {
		return "this build carries no yt-dlp"
	}
	if n.jsRuntime == "" {
		return "no JavaScript runtime in this build"
	}
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	dir, err := os.MkdirTemp(n.dir, ".helper-")
	if err != nil {
		return err.Error()
	}
	defer os.RemoveAll(dir)
	code := "import sys,subprocess,pathlib\n" +
		"p=pathlib.Path(sys.argv[2])/'t.js'; p.write_text('console.log(6*7)')\n" +
		"out=subprocess.run([sys.argv[1],'--script',str(p)],capture_output=True,text=True,timeout=20).stdout.strip()\n" +
		"assert out=='42', 'QuickJS printed '+repr(out)\n" +
		"import yt_dlp_ejs, yt_dlp_ejs.yt.solver as s\n" +
		"assert len(s.core())>1000 and len(s.lib())>1000, 'solver scripts missing'\n" +
		"from yt_dlp import YoutubeDL\n" +
		"y=YoutubeDL({'quiet':True,'js_runtimes':{'quickjs':{'path':sys.argv[1]}}})\n" +
		"info=y._js_runtimes['quickjs'].info\n" +
		"assert info and info.supported, 'yt-dlp did not accept QuickJS'\n" +
		"print('ok', info.name+'-'+info.version, 'solver', yt_dlp_ejs.version)"
	args := []string{"-I", "-S", "-B", "-c", code, n.jsRuntime, dir}
	if n.pythonHome != "" {
		args = append([]string{"--ares-home", n.pythonHome}, args...)
	}
	cmd := exec.CommandContext(ctx, n.bundled, args...)
	cmd.Dir, cmd.Env = dir, append([]string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "LANG=C.UTF-8", "TMPDIR=" + dir}, n.helperEnv...)
	out, err := cmd.CombinedOutput()
	text := strings.TrimSpace(string(out))
	if err != nil {
		lines := strings.Split(text, "\n")
		return "failed: " + clip(strings.TrimSpace(lines[len(lines)-1]), 300)
	}
	return clip(text, 300)
}

// HelperVersion runs the bundled yt-dlp with --version: a self-check for builds that carry it.
func (n *Node) HelperVersion(ctx context.Context) (string, error) {
	if n.bundled == "" {
		return "", sol.Errorf("not_configured", "this build carries no yt-dlp")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	dir, err := os.MkdirTemp(n.dir, ".helper-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	cmd := n.audioCommand(ctx, n.bundled, "--ignore-config", "--version")
	cmd.Dir, cmd.Env = dir, append([]string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "LANG=C.UTF-8"}, n.helperEnv...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("yt-dlp did not start: %v: %s", err, strings.TrimSpace(clip(string(out), 400)))
	}
	return strings.TrimSpace(string(out)), nil
}
