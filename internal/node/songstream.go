package node

import (
	"context"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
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
	ctx   context.Context
	stop  context.CancelFunc
	ahead bool          // fetched ahead for Up next, not asked for by someone waiting (under songs.jm)
	done  chan struct{} // closed when the download and import have ended
	ready chan struct{} // closed when the file is being written and its size is known
	res   map[string]string
	err   error

	mu       sync.Mutex
	file     *os.File // the file yt-dlp writes; kept open, so it stays readable after renames
	mime     string
	head     []byte // the song's opening bytes, fetched ahead (prepare.go); played before the file
	headMime string
	ended    time.Time
	readyOne sync.Once
}

const keepStreams = 30 * time.Minute

// songJobFor returns the running download for a song, starting one if none is running.
// A finished download is never reused: a new request checks the library again.
//
// A song someone is waiting for goes first: it puts off downloads fetched ahead for Up
// next (they are stopped, and fetched again when their turn comes), so tapping a song
// never waits behind the song after the one playing. A song fetched ahead that is then
// played becomes one someone is waiting for.
func (n *Node) songJobFor(id string, ahead bool) *songJob {
	n.songs.jm.Lock()
	defer n.songs.jm.Unlock()
	if n.songs.jobs == nil {
		n.songs.jobs, n.songs.streams = map[string]*songJob{}, map[string]*songJob{}
	}
	n.pruneStreamsLocked()
	if !ahead {
		for other, j := range n.songs.jobs {
			if other != id && j.ahead {
				j.stop()
			}
		}
	}
	if j := n.songs.jobs[id]; j != nil {
		if !ahead {
			j.ahead = false
		}
		return j
	}
	ctx, stop := context.WithCancel(context.Background())
	j := &songJob{id: id, ctx: ctx, stop: stop, ahead: ahead, done: make(chan struct{}), ready: make(chan struct{})}
	n.songs.jobs[id] = j
	go n.runSongJob(j)
	return j
}

// isAhead reports whether the job is still only fetched ahead.
func (n *Node) isAhead(j *songJob) bool {
	n.songs.jm.Lock()
	defer n.songs.jm.Unlock()
	return j.ahead
}

// pruneStreamsLocked closes the files of streams whose download failed at once, and of
// finished ones after a while, keeping the few newest so a song playing from its stream
// can finish.
func (n *Node) pruneStreamsLocked() {
	var finished []*songJob
	for id, j := range n.songs.streams {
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
			delete(n.songs.streams, id)
			continue
		}
		finished = append(finished, j)
	}
	sort.Slice(finished, func(a, b int) bool { return finished[a].ended.After(finished[b].ended) })
	for _, j := range finished[min(len(finished), 6):] {
		j.close()
		delete(n.songs.streams, j.id)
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
	defer j.stop()
	res, err := n.downloadSong(j.ctx, j.id, func() bool { return n.isAhead(j) }, func(dir string) func() {
		// A new try (after YouTube refused a link) starts from an empty folder: forget the
		// file of the try before, so a stream never mixes two downloads.
		j.close()
		n.songs.jm.Lock()
		n.songs.streams[j.id] = j
		n.songs.jm.Unlock()
		stop := make(chan struct{})
		began, warm := n.now(), n.ytCacheWarm()
		go j.watch(dir, stop, func() { n.noteYTDLPStart(j.id, n.now().Sub(began), warm) })
		return func() { close(stop) }
	})
	if err != nil && j.ctx.Err() != nil {
		err = sol.Errorf("busy", "Put off for the song you picked; it downloads when its turn comes.")
	}
	j.mu.Lock()
	j.res, j.err, j.ended = res, err, n.now()
	if err != nil && j.file != nil {
		_ = j.file.Close()
		j.file = nil
	}
	j.mu.Unlock()
	j.readyOne.Do(func() { close(j.ready) })
	close(j.done)
	n.songs.jm.Lock()
	if n.songs.jobs[j.id] == j {
		delete(n.songs.jobs, j.id)
	}
	n.songs.jm.Unlock()
}

var streamTypes = map[string]string{".m4a": "audio/mp4", ".mp4": "audio/mp4", ".aac": "audio/aac", ".mp3": "audio/mpeg",
	".webm": "audio/webm", ".opus": "audio/ogg", ".ogg": "audio/ogg", ".oga": "audio/ogg", ".flac": "audio/flac", ".wav": "audio/wav"}

// watch waits for the audio file yt-dlp writes, then opens it. The file is kept open, so
// it stays readable when yt-dlp renames it at the end and Ares moves it into the library.
func (j *songJob) watch(dir string, stop <-chan struct{}, found func()) {
	t := time.NewTicker(50 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
		}
		var media string
		_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() && streamTypes[filepath.Ext(strings.TrimSuffix(d.Name(), ".part"))] != "" {
				media = p
			}
			return nil
		})
		if media == "" {
			continue
		}
		f, err := os.Open(media)
		if err != nil {
			continue
		}
		j.mu.Lock()
		j.file, j.mime = f, streamTypes[filepath.Ext(strings.TrimSuffix(media, ".part"))]
		j.mu.Unlock()
		j.readyOne.Do(func() { close(j.ready) })
		if found != nil {
			found()
		}
		return
	}
}

// StreamSong starts saving a recent result and returns an address that plays it while it
// downloads, or no address when the player should wait for the saved copy instead.
func (n *Node) StreamSong(ctx context.Context, id string) (map[string]string, error) {
	if !songID.MatchString(id) {
		return nil, sol.Errorf("bad_request", "Not a Songs result.")
	}
	// A song looked up ahead plays its opening seconds at once, while yt-dlp downloads the
	// rest from the same address (prepare.go). A lookup still running for it is waited for
	// a moment: it is further on than a new one would be.
	n.tapPriority(id)
	e := n.waitPrepared(ctx, id, prepareTapWait)
	if e != nil {
		select { // its opening seconds come a moment after its details
		case <-e.done:
		case <-time.After(2 * time.Second):
		}
	}
	if e != nil && len(e.head) > 0 {
		j := n.songJobFor(id, false)
		j.mu.Lock()
		if j.head == nil && j.file == nil {
			j.head, j.headMime = e.head, e.mime
		}
		ok := j.head != nil || j.file != nil
		j.mu.Unlock()
		select {
		case <-j.done:
			ok = false
		default:
		}
		if ok {
			n.songs.jm.Lock()
			n.songs.streams[id] = j
			n.songs.jm.Unlock()
			return map[string]string{"url": "/api/partial/" + id, "ahead": "1"}, nil
		}
	}
	j := n.songJobFor(id, false)
	wait := time.NewTimer(25 * time.Second)
	defer wait.Stop()
	select {
	case <-j.ready:
	case <-wait.C:
		// Keep each response inside the paired listener's header timeout.
		// A cold extractor may still be starting. It has no audio yet,
		// which is different from a finished job with no need to stream.
		return map[string]string{"pending": "1"}, nil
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
	ok := j.file != nil
	j.mu.Unlock()
	if !ok {
		return map[string]string{}, nil
	}
	return map[string]string{"url": "/api/partial/" + id}, nil
}

// servePartial serves a downloading song's bytes. Until the download has finished, the
// file is sent whole from the start, as it grows, without ranges or a length: a player
// that knows it can seek reads the end of an MP4 first, and those bytes come last. A
// download that fails, or starts over after YouTube refused a link, breaks the response
// off, so the player stops and waits for the saved copy instead of taking a cut-off file
// as the whole song. Once finished, it is an ordinary file with ranges.
func (n *Node) servePartial(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/api/partial/")
	n.songs.jm.Lock()
	j := n.songs.streams[id]
	n.songs.jm.Unlock()
	gone := func() { writeErr(w, sol.Errorf("not_found", "This song is no longer downloading. Play it again.")) }
	if !songID.MatchString(id) {
		gone()
		return
	}
	// The page asks for a song looked up ahead at the same moment as it asks for the song to
	// start (one round trip to the Anchor, not two): wait a moment for the start to arrive.
	if j == nil && n.preparedSong(id) != nil {
		for i := 0; i < 80 && j == nil; i++ {
			select {
			case <-r.Context().Done():
				return
			case <-time.After(50 * time.Millisecond):
			}
			n.songs.jm.Lock()
			j = n.songs.streams[id]
			n.songs.jm.Unlock()
		}
	}
	if j == nil {
		gone()
		return
	}
	j.mu.Lock()
	f, head := j.file, j.head
	j.mu.Unlock()
	if f == nil && head == nil { // started a moment ago: its audio is on the way
		select {
		case <-j.ready:
		case <-r.Context().Done():
			return
		case <-time.After(25 * time.Second):
		}
	}
	j.mu.Lock()
	f, mime, head := j.file, j.mime, j.head
	if mime == "" {
		mime = j.headMime
	}
	j.mu.Unlock()
	if f == nil && head == nil {
		gone()
		return
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Cache-Control", "no-store")
	select {
	case <-j.done:
		if j.err != nil || f == nil {
			gone()
			return
		}
		st, err := f.Stat()
		if err != nil {
			gone()
			return
		}
		serveSeeker(w, r, mime, st.Size(), io.NewSectionReader(f, 0, st.Size()))
		return
	default:
	}
	w.Header().Set("Accept-Ranges", "none")
	if r.Method == http.MethodHead {
		return
	}
	flusher, _ := w.(http.Flusher)
	flush := func() {
		if flusher != nil {
			flusher.Flush()
		}
	}
	var off int64
	checked := head == nil
	if head != nil {
		// The opening seconds go out at once; the rest follows from yt-dlp's file, which
		// must start with the same bytes.
		if _, err := w.Write(head); err != nil {
			return
		}
		flush()
		off = int64(len(head))
		for f == nil {
			select {
			case <-j.done:
				j.mu.Lock()
				f = j.file
				j.mu.Unlock()
				if j.err != nil || f == nil {
					panic(http.ErrAbortHandler)
				}
			case <-r.Context().Done():
				return
			case <-time.After(50 * time.Millisecond):
				j.mu.Lock()
				f = j.file
				j.mu.Unlock()
			}
		}
	}
	buf := make([]byte, 64<<10)
	idle := time.Now()
	for {
		j.mu.Lock()
		same := j.file == f
		j.mu.Unlock()
		if !same {
			panic(http.ErrAbortHandler)
		}
		st, err := f.Stat()
		if err != nil {
			panic(http.ErrAbortHandler)
		}
		if !checked && st.Size() >= int64(len(head)) {
			got := make([]byte, len(head))
			if _, err := f.ReadAt(got, 0); err != nil || string(got) != string(head) {
				n.logf("ares: %s: the download doesn't start like the opening seconds played; stopping the stream", id)
				panic(http.ErrAbortHandler)
			}
			checked = true
		}
		if avail := st.Size(); checked && avail > off {
			k, err := f.ReadAt(buf[:min(int64(len(buf)), avail-off)], off)
			if k > 0 {
				if _, werr := w.Write(buf[:k]); werr != nil {
					return
				}
				flush()
				off += int64(k)
				idle = time.Now()
			}
			if err != nil && err != io.EOF {
				panic(http.ErrAbortHandler)
			}
			continue
		}
		select {
		case <-j.done:
			if j.err != nil {
				panic(http.ErrAbortHandler)
			}
			if st2, err := f.Stat(); err == nil && (st2.Size() > off || !checked && st2.Size() >= int64(len(head))) {
				continue
			}
			if !checked {
				panic(http.ErrAbortHandler) // the whole song is shorter than what was played
			}
			return // the whole song has been sent
		case <-r.Context().Done():
			return
		case <-time.After(100 * time.Millisecond):
		}
		if time.Since(idle) > 90*time.Second {
			panic(http.ErrAbortHandler)
		}
	}
}
