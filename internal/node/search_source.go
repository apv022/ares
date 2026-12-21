package node

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"math"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/apv022/sol/sdk/go/sol"
)

// A search source is a program the owner points Ares at that answers searches in yt-dlp's
// syntax: `PROGRAM --flat-playlist --dump-json --no-warnings -- "KEYN:query"`, printing one
// JSON object per result. Ares ships no source and names no site; picking a result hands its
// link to the downloader.

var searchKeyRE = regexp.MustCompile(`^[a-z][a-z0-9]{0,31}$`)

// SetSearchSource sets the search program and its key. Admin socket only.
func (n *Node) SetSearchSource(prog, key *string) (map[string]any, error) {
	n.mu.Lock()
	c := n.cfg
	if prog != nil {
		p := strings.TrimSpace(*prog)
		if p != "" {
			if err := checkDownloader(p); err != nil {
				n.mu.Unlock()
				return nil, err
			}
		}
		c.SearchSource = p
	}
	if key != nil {
		k := strings.TrimSpace(*key)
		if k != "" && !searchKeyRE.MatchString(k) {
			n.mu.Unlock()
			return nil, sol.Errorf("bad_request", "the search key is lowercase letters and digits, like the part before the number in KEY10:query")
		}
		c.SearchKey = k
	}
	if c.SearchSource == "" {
		c.SearchKey = ""
	}
	n.cfg = c
	err := n.saveConfig()
	n.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return n.LibraryFolderInfo(), nil
}

// SourceResult is one result from the search source, in yt-dlp's field names reduced to what
// the UI shows. No thumbnails are fetched: that would contact a third party from the browser.
type SourceResult struct {
	Title    string  `json:"title"`
	Artist   string  `json:"artist,omitempty"`
	Album    string  `json:"album,omitempty"`
	Duration float64 `json:"duration,omitempty"`
	URL      string  `json:"url"`
}

// SourceSearch runs the search source for one query.
func (n *Node) SourceSearch(ctx context.Context, query string, limit int) ([]SourceResult, error) {
	c := n.Config()
	if c.SearchSource == "" || c.SearchKey == "" {
		return nil, sol.Errorf("not_configured", "no search source is set up: run `ares search-source set /path/to/program --key KEY` on this machine")
	}
	query = strings.Join(strings.Fields(query), " ")
	if query == "" || len(query) > 200 {
		return nil, sol.Errorf("bad_request", "give a search of 1 to 200 characters")
	}
	if limit <= 0 || limit > 25 {
		limit = 10
	}
	if err := checkDownloader(c.SearchSource); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	arg := c.SearchKey + strconv.Itoa(limit) + ":" + query
	cmd := exec.CommandContext(ctx, c.SearchSource, "--flat-playlist", "--dump-json", "--no-warnings", "--", arg)
	cmd.Dir = os.TempDir()
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME"), "LANG=C.UTF-8"}
	var out limitedWriter
	out.max = 1 << 20
	var errBuf limitedWriter
	errBuf.max = 4 << 10
	cmd.Stdout, cmd.Stderr = &out, &errBuf
	runErr := cmd.Run()
	res := parseSourceResults(out.Bytes(), limit)
	if runErr != nil && len(res) == 0 {
		msg := strings.TrimSpace(errBuf.String())
		if len(msg) > 300 {
			msg = msg[:300]
		}
		if msg == "" {
			msg = runErr.Error()
		}
		return nil, sol.Errorf("source_failed", "the search source failed: "+msg)
	}
	return res, nil
}

// parseSourceResults reads yt-dlp --dump-json output: one object per line. A single object
// with an "entries" array (yt-dlp -J) is accepted too.
func parseSourceResults(b []byte, limit int) []SourceResult {
	type entry struct {
		Title       string          `json:"title"`
		Track       string          `json:"track"`
		Artist      string          `json:"artist"`
		Creator     string          `json:"creator"`
		Uploader    string          `json:"uploader"`
		Channel     string          `json:"channel"`
		Album       string          `json:"album"`
		Duration    json.RawMessage `json:"duration"`
		WebpageURL  string          `json:"webpage_url"`
		URL         string          `json:"url"`
		OriginalURL string          `json:"original_url"`
		Entries     []json.RawMessage
	}
	var out []SourceResult
	seen := map[string]bool{}
	var add func(raw []byte)
	add = func(raw []byte) {
		if len(out) >= limit {
			return
		}
		var e entry
		if json.Unmarshal(raw, &e) != nil {
			return
		}
		if len(e.Entries) > 0 {
			for _, r := range e.Entries {
				add(r)
			}
			return
		}
		link := ""
		for _, cand := range []string{e.WebpageURL, e.OriginalURL, e.URL} {
			if u, err := url.Parse(cand); err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" && len(cand) <= 2000 {
				link = u.String()
				break
			}
		}
		if link == "" || seen[link] {
			return
		}
		title := firstSet(e.Track, e.Title)
		if title == "" {
			return
		}
		r := SourceResult{Title: clip(title, 200), Artist: clip(firstSet(e.Artist, e.Creator, e.Uploader, e.Channel), 120),
			Album: clip(e.Album, 120), URL: link}
		var d float64
		if json.Unmarshal(e.Duration, &d) == nil && d > 0 && d < 24*3600 && !math.IsNaN(d) {
			r.Duration = math.Round(d)
		}
		seen[link] = true
		out = append(out, r)
	}
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) > 0 && line[0] == '{' {
			add(line)
		}
	}
	return out
}

func firstSet(v ...string) string {
	for _, s := range v {
		if s = strings.TrimSpace(s); s != "" && s != "NA" {
			return s
		}
	}
	return ""
}

func clip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > n {
		s = s[:n]
		for len(s) > 0 && !utf8.ValidString(s) {
			s = s[:len(s)-1]
		}
	}
	return s
}
