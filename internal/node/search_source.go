package node

import (
	"bufio"
	"bytes"
	"encoding/json"
	"math"
	"net/url"
	"strings"
	"unicode/utf8"
)

// SourceResult is an entry from a requested playlist preview.
type SourceResult struct {
	Title    string  `json:"title"`
	Artist   string  `json:"artist,omitempty"`
	Album    string  `json:"album,omitempty"`
	Duration float64 `json:"duration,omitempty"`
	URL      string  `json:"url"`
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
