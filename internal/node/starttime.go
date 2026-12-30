package node

import (
	"context"
	"os"
	"strings"
	"sync"
	"time"
)

// StartTime reports the page's milestones from a tap and, separately,
// progress from the serving node. The page sees playback events, not
// samples leaving a speaker. These private rows live only in memory.
type StartTime struct {
	At       time.Time       `json:"at"`
	Title    string          `json:"title"`
	Find     int64           `json:"find_ms,omitempty"`  // the song's upload found (index songs)
	Ready    int64           `json:"ready_ms,omitempty"` // the page selected a progressive source
	Sound    int64           `json:"sound_ms"`           // first player playing event
	YTDLP    int64           `json:"ytdlp_ms,omitempty"` // first nonempty file observed (legacy clients)
	Saved    bool            `json:"saved,omitempty"`    // played from a saved copy
	Warm     bool            `json:"warm,omitempty"`     // the helper cache directory was nonempty
	Ahead    bool            `json:"ahead,omitempty"`    // looked up ahead: its opening seconds were ready (prepare.go)
	Nudged   bool            `json:"nudged,omitempty"`   // it loaded but didn't start until the page started it
	Through  string          `json:"through,omitempty"`  // "anchor" when played through My Anchor
	Download *downloadStages `json:"download,omitempty"`
	live     *startNote
}

type startTimes struct {
	mu    sync.Mutex
	list  []StartTime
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

// Times on the node doing the save. Join measures a wait before launch.
// Other times run from the start of this helper attempt, which can be
// earlier than the tap when a song is next in the queue.
type downloadStages struct {
	Attempt  int   `json:"attempt"`
	Reused   bool  `json:"reused,omitempty"`
	Join     int64 `json:"join_ms,omitempty"`
	Spawn    int64 `json:"spawn_ms,omitempty"`
	Helper   int64 `json:"helper_ms,omitempty"`
	Format   int64 `json:"format_ms,omitempty"`
	Transfer int64 `json:"transfer_ms,omitempty"`
	Bytes    int64 `json:"bytes_ms,omitempty"`
	Complete int64 `json:"complete_ms,omitempty"`
	Imported int64 `json:"imported_ms,omitempty"`
	Failed   bool  `json:"failed,omitempty"`
}

// Each retained row holds only numeric progress for its own save, never
// the job's file, request, prepared bytes, private URL or command output.
type startNote struct {
	mu     sync.Mutex
	began  time.Time
	warm   bool
	stages downloadStages
}

func (s *startNote) begin(at time.Time, warm bool, stages downloadStages) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.began, s.warm = at, warm
	s.stages = stages
}

func (s *startNote) mark(field *int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if *field == 0 && !s.began.IsZero() {
		*field = max(1, time.Since(s.began).Milliseconds())
	}
}

// Output markers describe the tool's progress, not exact network times.
// Recognize only known events, even for lines discarded by the log filter.
func (s *startNote) observe(line string) {
	switch {
	case strings.HasPrefix(line, "[debug] yt-dlp version "):
		s.mark(&s.stages.Helper)
	case strings.HasPrefix(line, "[info] ") && strings.Contains(line, " format(s):"):
		s.mark(&s.stages.Format)
	case strings.HasPrefix(line, "[debug] Invoking ") && strings.Contains(line, " downloader on "):
		s.mark(&s.stages.Transfer)
	}
}

func (t StartTime) snapshot() StartTime {
	if s := t.live; s != nil {
		s.mu.Lock()
		stages := s.stages
		if stages.Attempt > 0 {
			t.Download = &stages
			t.YTDLP, t.Warm = stages.Bytes, s.warm
		}
		s.mu.Unlock()
		t.live = nil
	}
	return t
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
	// Ignore client-supplied helper data. A saved play never inherits
	// an old extraction, even if the earlier stream is still open.
	t.YTDLP, t.Warm, t.Download, t.live = 0, false, nil, nil
	if video != "" && !t.Saved {
		n.songs.jm.Lock()
		j := n.songs.jobs[video]
		if j == nil {
			j = n.songs.streams[video]
		}
		if j != nil {
			t.live = j.note
		}
		n.songs.jm.Unlock()
	}
	n.starts.mu.Lock()
	n.starts.list = append(n.starts.list, t)
	if len(n.starts.list) > 20 {
		n.starts.list = n.starts.list[len(n.starts.list)-20:]
	}
	n.starts.mu.Unlock()
	return t.snapshot()
}

// StartTimes lists the last starts, newest first.
func (n *Node) StartTimes() []StartTime {
	n.starts.mu.Lock()
	defer n.starts.mu.Unlock()
	out := make([]StartTime, 0, len(n.starts.list))
	for i := len(n.starts.list) - 1; i >= 0; i-- {
		out = append(out, n.starts.list[i].snapshot())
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
