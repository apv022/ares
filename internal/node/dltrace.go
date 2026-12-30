package node

import (
	"bytes"
	"context"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Download details: when a song won't download, a person can open what happened and send
// a screenshot. YouTube blocks test machines, so this is how a failure on a phone gets
// diagnosed. yt-dlp runs verbose; only lines that say what was tried are kept, and links,
// proxy settings and anything token-like are removed before they are kept.

// dlTrace collects one yt-dlp run's useful stderr lines.
type dlTrace struct {
	note    *startNote
	mu      sync.Mutex
	partial []byte
	lines   []string
	errs    []string
	began   time.Time // each kept line says how long after the start it came
}

const maxTraceLines = 80

var (
	traceKeep = []string{"[debug] yt-dlp version", "[debug] Python", "[debug] Optional libraries", "[debug] JS runtimes",
		"[youtube", "[jsc", "[info]", "[download] Destination", "[download] 100%", "WARNING:", "ERROR:"}
	traceDrop = []string{"Proxy map", "Command-line config", "Invoking", "[debug] [youtube] Extracting URL"}
	urlRe     = regexp.MustCompile(`(https?://)([^/\s'"<>]+)[^\s'"<>]*`)
	tokenRe   = regexp.MustCompile(`[A-Za-z0-9_\-=%]{40,}`)
	homeRe    = regexp.MustCompile(`/data/(?:user/\d+|data|app)/[^\s'"]+`)
)

func cleanTraceLine(s string) string {
	s = urlRe.ReplaceAllString(s, "$1$2/…")
	s = homeRe.ReplaceAllString(s, "(app folder)")
	s = tokenRe.ReplaceAllString(s, "…")
	return clip(strings.TrimSpace(s), 300)
}

func (t *dlTrace) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.partial = append(t.partial, p...)
	for {
		i := bytes.IndexByte(t.partial, '\n')
		if i < 0 {
			if len(t.partial) > 64<<10 {
				t.partial = t.partial[:0]
			}
			break
		}
		t.add(string(t.partial[:i]))
		t.partial = t.partial[i+1:]
	}
	return len(p), nil
}

func (t *dlTrace) add(line string) {
	if t.note != nil {
		t.note.observe(line)
	}
	line = strings.TrimRight(line, "\r")
	if strings.Contains(line, "ERROR:") || strings.Contains(line, "WARNING:") {
		t.errs = append(t.errs, line)
	}
	for _, d := range traceDrop {
		if strings.Contains(line, d) {
			return
		}
	}
	keep := false
	for _, k := range traceKeep {
		if strings.HasPrefix(line, k) || strings.HasPrefix(strings.TrimPrefix(line, "[debug] "), k) {
			keep = true
			break
		}
	}
	if !keep || len(t.lines) >= maxTraceLines {
		return
	}
	line = cleanTraceLine(line)
	if !t.began.IsZero() {
		line = "+" + strconv.FormatFloat(time.Since(t.began).Seconds(), 'f', 1, 64) + "s " + line
	}
	t.lines = append(t.lines, line)
}

// errorLines is the run's warnings and errors, for the short reason shown in the player.
func (t *dlTrace) errorLines() []byte {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.partial) > 0 {
		t.add(string(t.partial))
		t.partial = nil
	}
	return []byte(strings.Join(t.errs, "\n"))
}

// downloadReport is every try at one song.
type downloadReport struct {
	n       *Node
	id      string
	started time.Time
	mu      sync.Mutex
	text    []string
}

func (n *Node) newDownloadReport(id string) *downloadReport {
	r := &downloadReport{n: n, id: id, started: n.now()}
	runtime := "none (yt-dlp is limited to clients that need no JavaScript)"
	switch name := n.JSRuntimeName(); name {
	case "quickjs":
		runtime = "QuickJS, bundled"
	case "none":
	default:
		runtime = name + ", on this computer"
	}
	r.text = append(r.text, n.aboutLine(context.Background()), "Song: youtube "+id, "When: "+r.started.UTC().Format("2006-01-02 15:04 UTC"), "JavaScript runtime: "+runtime)
	n.songs.rm.Lock()
	if n.songs.reports == nil {
		n.songs.reports = map[string]*downloadReport{}
	}
	n.songs.reports[id] = r
	n.songs.lastReport = id
	if len(n.songs.reports) > 30 {
		var oldest string
		for k, v := range n.songs.reports {
			if oldest == "" || v.started.Before(n.songs.reports[oldest].started) {
				oldest = k
			}
		}
		delete(n.songs.reports, oldest)
	}
	n.songs.rm.Unlock()
	return r
}

func (r *downloadReport) try(i int, extra []string) *dlTrace {
	clients := "yt-dlp's defaults"
	if len(extra) == 2 {
		clients = strings.TrimPrefix(extra[1], "youtube:player_client=")
	}
	r.mu.Lock()
	r.text = append(r.text, "", "Try "+string(rune('0'+i))+": "+clients)
	r.mu.Unlock()
	return &dlTrace{began: time.Now()}
}

func (r *downloadReport) result(t *dlTrace, err error) {
	t.errorLines()
	t.mu.Lock()
	lines := append([]string(nil), t.lines...)
	t.mu.Unlock()
	r.mu.Lock()
	defer r.mu.Unlock()
	r.text = append(r.text, lines...)
	if err != nil {
		r.text = append(r.text, "Result: failed: "+cleanTraceLine(err.Error()))
	} else {
		r.text = append(r.text, "Result: downloaded")
	}
}

func (r *downloadReport) String() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.Join(r.text, "\n")
}

// SongReport returns the download details for a song, or for the latest download.
func (n *Node) SongReport(_ context.Context, id string) (map[string]any, error) {
	n.songs.rm.Lock()
	if id == "" {
		id = n.songs.lastReport
	}
	r := n.songs.reports[id]
	n.songs.rm.Unlock()
	if r == nil {
		return map[string]any{"text": "No download has run since Ares started."}, nil
	}
	return map[string]any{"text": r.String()}, nil
}
