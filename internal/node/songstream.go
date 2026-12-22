package node

import (
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/apv022/sol/sdk/go/sol"
)

// Playing while a song downloads (APV, Dec 22, 2026: "mid dl play if it works and doesn't
// corrupt or break"). The download is the same one that saves the song: yt-dlp writes the
// file into a private temporary folder, and /api/partial/<id> serves the bytes written so
// far, waiting for more when the player reads ahead. Nothing reaches the library or Sol
// Drive until the download has finished and been imported, exactly as before; a download
// that fails or is cut off leaves nothing behind. When the size of the file isn't known
// up front, the player waits for the saved copy as it always did.

// songJob is one song's download, shared by everyone waiting for that song.
type songJob struct {
	id    string
	done  chan struct{} // closed when the download and import have ended
	ready chan struct{} // closed when the file is being written and its size is known
	res   map[string]string
	err   error

	mu       sync.Mutex
	file     *os.File // the file yt-dlp writes; kept open, so it stays readable after renames
	size     int64    // the whole file's size, from yt-dlp's info file
	mime     string
	ended    time.Time
	readyOne sync.Once
}

const keepStreams = 30 * time.Minute

// songJobFor returns the running or recent download for a song, starting one if needed.
func (n *Node) songJobFor(id string) *songJob {
	n.songs.jm.Lock()
	defer n.songs.jm.Unlock()
	if n.songs.jobs == nil {
		n.songs.jobs = map[string]*songJob{}
	}
	n.pruneSongJobsLocked()
	if j := n.songs.jobs[id]; j != nil {
		return j
	}
	j := &songJob{id: id, done: make(chan struct{}), ready: make(chan struct{})}
	n.songs.jobs[id] = j
	go n.runSongJob(j)
	return j
}

// pruneSongJobsLocked forgets failed downloads at once and finished ones after a while,
// keeping the few newest so a song playing from its stream can finish.
func (n *Node) pruneSongJobsLocked() {
	var finished []*songJob
	for id, j := range n.songs.jobs {
		select {
		case <-j.done:
		default:
			continue
		}
		j.mu.Lock()
		old := j.err != nil || n.now().Sub(j.ended) > keepStreams
		j.mu.Unlock()
		if old {
			j.close()
			delete(n.songs.jobs, id)
			continue
		}
		finished = append(finished, j)
	}
	sort.Slice(finished, func(a, b int) bool { return finished[a].ended.After(finished[b].ended) })
	for _, j := range finished[min(len(finished), 6):] {
		j.close()
		delete(n.songs.jobs, j.id)
	}
}

func (j *songJob) close() {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.file != nil {
		_ = j.file.Close()
		j.file = nil
	}
}

func (n *Node) runSongJob(j *songJob) {
	res, err := n.downloadSong(context.Background(), j.id, func(dir string) func() {
		// A new try (after YouTube refused a link) starts from an empty folder: forget the
		// file of the try before, so a stream never mixes two downloads.
		j.close()
		stop := make(chan struct{})
		go j.watch(dir, stop)
		return func() { close(stop) }
	})
	j.mu.Lock()
	j.res, j.err, j.ended = res, err, n.now()
	if err != nil && j.file != nil {
		_ = j.file.Close()
		j.file = nil
	}
	j.mu.Unlock()
	j.readyOne.Do(func() { close(j.ready) })
	close(j.done)
	if err != nil {
		n.songs.jm.Lock()
		if n.songs.jobs[j.id] == j {
			delete(n.songs.jobs, j.id)
		}
		n.songs.jm.Unlock()
	}
}

var streamTypes = map[string]string{".m4a": "audio/mp4", ".mp4": "audio/mp4", ".aac": "audio/aac", ".mp3": "audio/mpeg",
	".webm": "audio/webm", ".opus": "audio/ogg", ".ogg": "audio/ogg", ".oga": "audio/ogg", ".flac": "audio/flac", ".wav": "audio/wav"}

// watch waits for yt-dlp's info file and the audio file it writes, then opens the audio.
func (j *songJob) watch(dir string, stop <-chan struct{}) {
	t := time.NewTicker(100 * time.Millisecond)
	defer t.Stop()
	var size int64
	for {
		select {
		case <-stop:
			return
		case <-t.C:
		}
		var media string
		_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			name := d.Name()
			switch {
			case strings.HasSuffix(name, ".info.json") && size == 0:
				size = infoFileSize(p)
			case streamTypes[filepath.Ext(strings.TrimSuffix(name, ".part"))] != "" && !strings.HasSuffix(name, ".ytdl"):
				media = p
			}
			return nil
		})
		if size <= 0 || media == "" {
			continue
		}
		f, err := os.Open(media)
		if err != nil {
			continue
		}
		j.mu.Lock()
		j.file, j.size, j.mime = f, size, streamTypes[filepath.Ext(strings.TrimSuffix(media, ".part"))]
		j.mu.Unlock()
		j.readyOne.Do(func() { close(j.ready) })
		return
	}
}

// infoFileSize reads the exact size of the chosen format; an estimate doesn't count.
func infoFileSize(path string) int64 {
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) > 8<<20 {
		return 0
	}
	var info struct {
		Filesize int64 `json:"filesize"`
	}
	if json.Unmarshal(raw, &info) != nil || info.Filesize <= 0 || info.Filesize > 256<<20 {
		return 0
	}
	return info.Filesize
}

// StreamSong starts saving a recent result and returns an address that plays it while it
// downloads, or no address when the player should wait for the saved copy instead.
func (n *Node) StreamSong(ctx context.Context, id string) (map[string]string, error) {
	if !songID.MatchString(id) {
		return nil, sol.Errorf("bad_request", "Not a Songs result.")
	}
	j := n.songJobFor(id)
	wait := time.NewTimer(25 * time.Second)
	defer wait.Stop()
	select {
	case <-j.ready:
	case <-wait.C:
		return map[string]string{}, nil
	case <-ctx.Done():
		return map[string]string{}, nil
	}
	select {
	case <-j.done:
		if j.err != nil {
			return nil, j.err
		}
		return map[string]string{}, nil // already saved: play the library copy
	default:
	}
	j.mu.Lock()
	ok := j.file != nil && j.size > 0
	j.mu.Unlock()
	if !ok {
		return map[string]string{}, nil
	}
	return map[string]string{"url": "/api/partial/" + id}, nil
}

// servePartial serves a downloading song's bytes, waiting for bytes not yet written. A download that fails ends the response early, so the player stops instead of
// playing a cut-off file.
func (n *Node) servePartial(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/api/partial/")
	n.songs.jm.Lock()
	j := n.songs.jobs[id]
	n.songs.jm.Unlock()
	if !songID.MatchString(id) || j == nil {
		writeErr(w, sol.Errorf("not_found", "This song is no longer downloading. Play it again."))
		return
	}
	j.mu.Lock()
	f, total, mime := j.file, j.size, j.mime
	j.mu.Unlock()
	if f == nil || total <= 0 {
		writeErr(w, sol.Errorf("not_found", "This song is no longer downloading. Play it again."))
		return
	}
	// Until the download has finished, the file is served whole and without ranges. A
	// player that knows it can seek reads the end of an MP4 first, and those bytes arrive
	// last, so it would wait for the whole download; without ranges it plays from the start
	// as bytes come. A seek past what has arrived plays the saved copy instead (app.js).
	finished := false
	select {
	case <-j.done:
		finished = true
	default:
	}
	start, end := int64(0), total-1
	if h := r.Header.Get("Range"); h != "" && finished {
		a, b, ok := strings.Cut(strings.TrimPrefix(h, "bytes="), "-")
		s, err1 := strconv.ParseInt(a, 10, 64)
		if !strings.HasPrefix(h, "bytes=") || !ok || strings.Contains(b, ",") || err1 != nil || s < 0 || s >= total {
			w.Header().Set("Content-Range", "bytes */"+strconv.FormatInt(total, 10))
			http.Error(w, "range not satisfiable", http.StatusRequestedRangeNotSatisfiable)
			return
		}
		start = s
		if b != "" {
			e, err := strconv.ParseInt(b, 10, 64)
			if err != nil || e < start {
				http.Error(w, "bad range", http.StatusRequestedRangeNotSatisfiable)
				return
			}
			end = min(e, total-1)
		}
	}
	w.Header().Set("Content-Type", mime)
	if finished {
		w.Header().Set("Accept-Ranges", "bytes")
	} else {
		w.Header().Set("Accept-Ranges", "none")
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", strconv.FormatInt(end-start+1, 10))
	if finished && r.Header.Get("Range") != "" {
		w.Header().Set("Content-Range", "bytes "+strconv.FormatInt(start, 10)+"-"+strconv.FormatInt(end, 10)+"/"+strconv.FormatInt(total, 10))
		w.WriteHeader(http.StatusPartialContent)
	}
	if r.Method == http.MethodHead {
		return
	}
	flusher, _ := w.(http.Flusher)
	buf := make([]byte, 64<<10)
	off, idle := start, time.Now()
	for off <= end {
		j.mu.Lock()
		same := j.file == f
		j.mu.Unlock()
		if !same {
			return // the download failed, was dropped, or started over: never mix two files
		}
		st, err := f.Stat()
		if err != nil {
			return
		}
		if avail := st.Size(); avail > off {
			k, err := f.ReadAt(buf[:min(int64(len(buf)), avail-off, end-off+1)], off)
			if k > 0 {
				if _, werr := w.Write(buf[:k]); werr != nil {
					return
				}
				if flusher != nil {
					flusher.Flush()
				}
				off += int64(k)
				idle = time.Now()
			}
			if err != nil && err != io.EOF {
				return
			}
			continue
		}
		select {
		case <-j.done:
			if st2, err := f.Stat(); err != nil || st2.Size() <= off {
				return // finished short of the promised size: end here
			}
			continue
		case <-r.Context().Done():
			return
		case <-time.After(100 * time.Millisecond):
		}
		if time.Since(idle) > 90*time.Second {
			return
		}
	}
}
