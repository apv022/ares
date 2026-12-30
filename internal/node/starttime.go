package node

import (
	"context"
	"os"
	"strings"
	"sync"
	"time"
)

// How long a tapped song takes to start (APV, Dec 25: "as soon as I click, I want to be
// able to hear something"). YouTube can't be reached from the machines that test Ares, so
// each start is measured where it happens: the page reports how long it waited to find the
// song's upload, for the host to start the download and for the first sound, and the host
// adds how long yt-dlp took to the first audio bytes. The last few are kept in memory and
// shown in Settings, and each is logged.

// StartTime is one tapped song's wait, in milliseconds from the tap.
type StartTime struct {
	At      time.Time `json:"at"`
	Title   string    `json:"title"`
	Find    int64     `json:"find_ms,omitempty"`  // the song's upload found (index songs)
	Ready   int64     `json:"ready_ms,omitempty"` // the host had audio bytes to send
	Sound   int64     `json:"sound_ms"`           // the first sound in the player
	YTDLP   int64     `json:"ytdlp_ms,omitempty"` // yt-dlp started to the first audio bytes, on the host
	Saved   bool      `json:"saved,omitempty"`    // played from a saved copy
	Warm    bool      `json:"warm,omitempty"`     // yt-dlp's cache of YouTube's player was filled
	Ahead   bool      `json:"ahead,omitempty"`    // looked up ahead: its opening seconds were ready (prepare.go)
	Nudged  bool      `json:"nudged,omitempty"`   // it loaded but didn't start until the page started it
	Through string    `json:"through,omitempty"`  // "anchor" when played through My Anchor
}

type startTimes struct {
	mu   sync.Mutex
	list []StartTime
	// ytdlp: the last yt-dlp start-to-first-bytes time for each video, for the page's report.
	ytdlp map[string]startNote
	found map[string]foundAt // index songs' uploads found lately
}

type foundAt struct {
	y  YTSong
	at time.Time
}

// keepFoundVideo and foundVideo remember an index song's upload for an hour.
func (n *Node) keepFoundVideo(recording string, y YTSong) {
	n.starts.mu.Lock()
	defer n.starts.mu.Unlock()
	if n.starts.found == nil || len(n.starts.found) > 500 {
		n.starts.found = map[string]foundAt{}
	}
	n.starts.found[recording] = foundAt{y, n.now()}
}

func (n *Node) foundVideo(recording string) (YTSong, bool) {
	n.starts.mu.Lock()
	defer n.starts.mu.Unlock()
	f, ok := n.starts.found[recording]
	return f.y, ok && n.now().Sub(f.at) < time.Hour
}

type startNote struct {
	ms   int64
	warm bool
}

func (n *Node) noteYTDLPStart(video string, d time.Duration, warm bool) {
	n.starts.mu.Lock()
	defer n.starts.mu.Unlock()
	if n.starts.ytdlp == nil {
		n.starts.ytdlp = map[string]startNote{}
	}
	if len(n.starts.ytdlp) > 200 {
		n.starts.ytdlp = map[string]startNote{}
	}
	n.starts.ytdlp[video] = startNote{d.Milliseconds(), warm}
	n.logf("ares: %s: yt-dlp had audio %.1fs after it started (player cache %s)", video, d.Seconds(), map[bool]string{true: "warm", false: "cold"}[warm])
}

// AddStartTime keeps one start the page measured.
func (n *Node) AddStartTime(t StartTime, video string) StartTime {
	clamp := func(v int64) int64 { return max(0, min(v, 10*60*1000)) }
	t.Find, t.Ready, t.Sound = clamp(t.Find), clamp(t.Ready), clamp(t.Sound)
	t.Title = clip(strings.TrimSpace(t.Title), 120)
	if t.Through != "anchor" {
		t.Through = ""
	}
	t.At = n.now().UTC()
	n.starts.mu.Lock()
	// An earlier acquisition is unrelated to the latency of a saved play.
	t.YTDLP, t.Warm = 0, false
	if s, ok := n.starts.ytdlp[video]; ok && video != "" && !t.Saved {
		t.YTDLP, t.Warm = s.ms, s.warm
	}
	n.starts.list = append(n.starts.list, t)
	if len(n.starts.list) > 20 {
		n.starts.list = n.starts.list[len(n.starts.list)-20:]
	}
	n.starts.mu.Unlock()
	how := "from its download"
	if t.Saved {
		how = "saved"
	}
	if t.Ahead {
		how += ", ready ahead"
	}
	if t.Nudged {
		how += ", started by the page after it loaded"
	}
	n.logf("ares: %q started %.1fs after the tap (%s; found %.1fs, host ready %.1fs, yt-dlp %.1fs)", t.Title, float64(t.Sound)/1000, how,
		float64(t.Find)/1000, float64(t.Ready)/1000, float64(t.YTDLP)/1000)
	return t
}

// StartTimes lists the last starts, newest first.
func (n *Node) StartTimes() []StartTime {
	n.starts.mu.Lock()
	defer n.starts.mu.Unlock()
	out := make([]StartTime, 0, len(n.starts.list))
	for i := len(n.starts.list) - 1; i >= 0; i-- {
		out = append(out, n.starts.list[i])
	}
	return out
}

// ytCacheDir is yt-dlp's cache, private to Ares: YouTube's player script and the answers to
// its JavaScript challenges, which yt-dlp otherwise fetched and solved again for every song
// (seconds each with QuickJS).
func (n *Node) ytCacheDir() string { return n.path("yt-dlp-cache") }

// ytCacheWarm reports whether yt-dlp has YouTube's player cached already.
func (n *Node) ytCacheWarm() bool {
	entries, err := os.ReadDir(n.ytCacheDir())
	return err == nil && len(entries) > 0
}

// warmYTDLP fills yt-dlp's cache once, in the background, by looking a song up without
// downloading it: the first song someone taps then skips fetching and solving YouTube's
// player script. It runs at most once every 6 hours (YouTube changes the script about
// daily), and only when the cache is empty or stale.
func (n *Node) warmYTDLP(video string) {
	if n.bundled == "" || !songID.MatchString(video) || fixtureMediaURL != "" {
		return
	}
	n.starts.mu.Lock()
	if n.now().Sub(n.warmedAt) < 6*time.Hour {
		n.starts.mu.Unlock()
		return
	}
	n.warmedAt = n.now()
	n.starts.mu.Unlock()
	if info, err := os.Stat(n.ytCacheDir()); err == nil && n.ytCacheWarm() && n.now().Sub(info.ModTime()) < 6*time.Hour {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		dir, err := os.MkdirTemp(n.dir, ".warm-")
		if err != nil {
			return
		}
		defer os.RemoveAll(dir)
		began := n.now()
		_, err = n.songToolTrace(ctx, dir, nil, "--simulate", "--skip-download", "--no-playlist", "-f", "bestaudio[ext!=webm]/best[vcodec=none][ext!=webm]",
			"--", "https://music.youtube.com/watch?v="+video)
		if err != nil {
			n.logf("ares: warming yt-dlp's cache: %v", err)
			return
		}
		n.logf("ares: yt-dlp's cache of YouTube's player is warm (%.1fs)", n.now().Sub(began).Seconds())
	}()
}
