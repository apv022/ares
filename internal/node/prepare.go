package node

import (
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/apv022/ares/internal/netx"
	"github.com/apv022/sol/sdk/go/sol"
)

// Songs made ready before they're tapped (APV, Dec 25: "as soon as I click, I want to be
// able to hear something"; 8 to 9 seconds from a tap on My Anchor). Most of a tapped song's
// wait was yt-dlp asking YouTube where the audio is: its pages, its player and the player's
// challenge. For the few songs someone is most likely to tap (the first search results, the
// first songs of an artist or album page, a row being pressed), the page asks the host to
// do that lookup ahead: yt-dlp writes the song's details without downloading (its info
// file, with the audio's address, valid for hours) and the host fetches the song's opening
// seconds from that address. A tap then plays those seconds at once while yt-dlp downloads
// the song from the same address (--load-info-json, no second lookup), and the rest of the
// song follows on from them.
//
// The opening seconds only ever go to the player. What reaches the library is yt-dlp's
// whole download, checked against them on the way; a download that differs or breaks off
// stops the stream, and the player waits for the saved copy, as before.
//
// YouTube is asked as little as can be: a song is looked up ahead at most once an hour, one
// at a time, at most prepareBurst songs in prepareWindow, newest requests first (rows that
// scrolled away are dropped), and a tap never waits behind a lookup for another song.

const (
	prepareKeep   = time.Hour // the info file's addresses last about six
	prepareBurst  = 12
	prepareWindow = 10 * time.Minute
	prepareQueue  = 3
	headBytes     = 192 << 10 // about twelve seconds of YouTube's 128 kbps audio
	// prepareTapWait: how long a tap waits for its song's lookup that is under way.
	prepareTapWait = 1500 * time.Millisecond
)

// prepareAllowLocal lets tests serve the stand-in's audio from this machine.
var prepareAllowLocal bool

type prepEntry struct {
	done chan struct{}
	stop context.CancelFunc // set while yt-dlp looks it up
	err  error
	at   time.Time
	dir  string // yt-dlp's output: the info file and the thumbnail, as a download would name them
	info string // the info file
	head []byte // the song's opening bytes, from the address in the info file
	mime string
}

type prepState struct {
	mu      sync.Mutex
	entries map[string]*prepEntry
	queue   []string
	running bool
	starts  []time.Time
}

func (n *Node) prepDir() string { return n.path("prepared") }

// PrepareSongs asks for songs to be made ready ahead and waits up to wait for them. It
// returns the ones ready now; asking again later is free.
func (n *Node) PrepareSongs(ctx context.Context, ids []string, wait time.Duration) []string {
	if n.bundled == "" || fixtureMediaURL != "" { // the phone checks' fixture server counts every request
		return []string{}
	}
	var waiting []*prepEntry
	var waitIDs []string
	p := &n.prep
	p.mu.Lock()
	if p.entries == nil {
		p.entries = map[string]*prepEntry{}
	}
	n.prunePrepLocked()
	for i := len(ids) - 1; i >= 0; i-- { // the first asked is the likeliest: it goes first
		id := ids[i]
		if !songID.MatchString(id) || len(waitIDs) >= 6 {
			continue
		}
		if e := p.entries[id]; e != nil {
			waiting, waitIDs = append(waiting, e), append(waitIDs, id)
			continue
		}
		if !n.offeredNow(id) || n.savedSource("youtube:"+id) || n.downloading(id) {
			continue
		}
		e := &prepEntry{done: make(chan struct{})}
		p.entries[id] = e
		p.queue = append([]string{id}, removeString(p.queue, id)...)
		waiting, waitIDs = append(waiting, e), append(waitIDs, id)
	}
	// Rows that scrolled away: only the newest few wait their turn.
	for len(p.queue) > prepareQueue {
		old := p.queue[len(p.queue)-1]
		p.queue = p.queue[:len(p.queue)-1]
		if e := p.entries[old]; e != nil && e.at.IsZero() {
			e.err = sol.Errorf("busy", "dropped for newer songs")
			close(e.done)
			delete(p.entries, old)
		}
	}
	if !p.running && len(p.queue) > 0 {
		p.running = true
		go n.prepareLoop()
	}
	p.mu.Unlock()
	timer := time.NewTimer(wait)
	defer timer.Stop()
	ready := []string{}
	expired := false
	for i, e := range waiting {
		select {
		case <-e.done: // done already: never lose it to the timer
		default:
			if expired {
				continue
			}
			select {
			case <-e.done:
			case <-timer.C:
				expired = true
				continue
			case <-ctx.Done():
				expired = true
				continue
			}
		}
		if e.err == nil && e.info != "" {
			ready = append(ready, waitIDs[i])
		}
	}
	return ready
}

func removeString(list []string, s string) []string {
	out := list[:0:0]
	for _, x := range list {
		if x != s {
			out = append(out, x)
		}
	}
	return out
}

// downloading reports whether the song is downloading already (tapped, or next in Up next).
func (n *Node) downloading(id string) bool {
	n.songs.jm.Lock()
	defer n.songs.jm.Unlock()
	return n.songs.jobs[id] != nil
}

func (n *Node) offeredNow(id string) bool {
	n.songs.om.Lock()
	defer n.songs.om.Unlock()
	return n.now().Before(n.songs.offered[id].until)
}

func (n *Node) savedSource(source string) bool {
	for _, l := range n.Locals() {
		if l.Source == source {
			return true
		}
		for _, a := range l.Aliases {
			if a == source {
				return true
			}
		}
	}
	return false
}

// prunePrepLocked forgets songs made ready over an hour ago, and failures after a while.
func (n *Node) prunePrepLocked() {
	p := &n.prep
	for id, e := range p.entries {
		select {
		case <-e.done:
		default:
			continue
		}
		if age := n.now().Sub(e.at); e.err != nil && age > 5*time.Minute || age > prepareKeep {
			if e.dir != "" {
				_ = os.RemoveAll(e.dir)
			}
			delete(p.entries, id)
		}
	}
}

func (n *Node) prepareLoop() {
	p := &n.prep
	for {
		p.mu.Lock()
		now := n.now()
		kept := p.starts[:0]
		for _, t := range p.starts {
			if now.Sub(t) < prepareWindow {
				kept = append(kept, t)
			}
		}
		p.starts = kept
		if len(p.queue) == 0 || len(p.starts) >= prepareBurst {
			// Over the limit: what is queued is dropped, not kept for later.
			for _, id := range p.queue {
				if e := p.entries[id]; e != nil {
					e.err, e.at = sol.Errorf("busy", "looked up enough songs ahead for now"), now
					close(e.done)
				}
			}
			p.queue, p.running = nil, false
			p.mu.Unlock()
			return
		}
		id := p.queue[0]
		p.queue = p.queue[1:]
		e := p.entries[id]
		p.starts = append(p.starts, now)
		p.mu.Unlock()
		if e == nil {
			continue
		}
		began := n.now()
		err := n.prepareSong(id, e)
		p.mu.Lock()
		e.err, e.at = err, n.now()
		close(e.done)
		p.mu.Unlock()
		if err != nil {
			n.logf("ares: %s: couldn't look it up ahead: %v", id, err)
		} else {
			n.logf("ares: %s: ready ahead in %.1fs (%d opening bytes)", id, n.now().Sub(began).Seconds(), len(e.head))
			n.starts.mu.Lock()
			n.warmedAt = n.now() // the lookup filled yt-dlp's cache too
			n.starts.mu.Unlock()
		}
	}
}

// prepareSong runs yt-dlp's lookup for one song, without downloading it, then fetches the
// song's opening bytes.
func (n *Node) prepareSong(id string, e *prepEntry) error {
	n.songs.om.Lock()
	offered := n.songs.offered[id]
	n.songs.om.Unlock()
	if err := os.MkdirAll(n.prepDir(), 0o700); err != nil {
		return err
	}
	dir, err := os.MkdirTemp(n.prepDir(), id+"-")
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	n.prep.mu.Lock()
	e.stop = cancel
	n.prep.mu.Unlock()
	link := "https://music.youtube.com/watch?v=" + id
	if offered.upload {
		link = "https://www.youtube.com/watch?v=" + id
	}
	if fixtureMediaURL != "" {
		link = fixtureMediaURL + id + ".m4a"
	}
	args := append([]string{"--no-playlist", "--skip-download"}, audioOutputArgs(n.Config().KeepFormat, dir, link)...)
	if _, err := n.songToolTrace(ctx, dir, nil, args...); err != nil {
		_ = os.RemoveAll(dir)
		return err
	}
	var info string
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(d.Name(), ".info.json") {
			info = p
		}
		return nil
	})
	if info == "" {
		_ = os.RemoveAll(dir)
		return sol.Errorf("source_failed", "yt-dlp wrote no details")
	}
	e.dir, e.info = dir, info
	// The opening bytes: a failure here leaves the song looked up, which is most of the wait.
	var meta struct {
		ID      string            `json:"id"`
		URL     string            `json:"url"`
		Ext     string            `json:"ext"`
		Headers map[string]string `json:"http_headers"`
	}
	raw, err := os.ReadFile(info)
	if err != nil || json.Unmarshal(raw, &meta) != nil || meta.ID != id || meta.URL == "" {
		return nil
	}
	mime := streamTypes["."+meta.Ext]
	if mime == "" {
		return nil
	}
	head, err := fetchHead(ctx, meta.URL, meta.Headers)
	if err != nil {
		n.logf("ares: %s: opening seconds: %v", id, err)
		return nil
	}
	e.head, e.mime = head, mime
	return nil
}

func fetchHead(ctx context.Context, u string, headers map[string]string) ([]byte, error) {
	policy := netx.Policy{AllowClearnet: true, AllowLocal: prepareAllowLocal}
	if err := policy.Check(u); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	req.Header.Set("Range", "bytes=0-"+itoa(headBytes-1))
	resp, err := policy.Client(20 * time.Second).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent && resp.StatusCode != http.StatusOK {
		return nil, sol.Errorf("source_failed", "YouTube answered "+resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, headBytes))
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b [20]byte
	k := len(b)
	for i > 0 {
		k--
		b[k] = byte('0' + i%10)
		i /= 10
	}
	return string(b[k:])
}

// preparedSong gives a song made ready ahead and not yet used, if there is one.
func (n *Node) preparedSong(id string) *prepEntry {
	p := &n.prep
	p.mu.Lock()
	e := p.entries[id]
	p.mu.Unlock()
	if e == nil {
		return nil
	}
	select {
	case <-e.done:
	default:
		return nil
	}
	if e.err != nil || e.info == "" || n.now().Sub(e.at) > prepareKeep {
		return nil
	}
	return e
}

// waitPrepared waits a little for a song being looked up ahead, for a tap that came while
// its lookup was nearly done. A lookup that isn't done by then is stopped, and the tap's own
// download starts as it always did: a tap never waits long behind a lookup.
func (n *Node) waitPrepared(ctx context.Context, id string, wait time.Duration) *prepEntry {
	p := &n.prep
	p.mu.Lock()
	e := p.entries[id]
	running := e != nil && e.at.IsZero() && !inQueue(p.queue, id)
	p.mu.Unlock()
	if !running {
		return n.preparedSong(id)
	}
	select {
	case <-e.done:
	case <-time.After(wait):
		p.mu.Lock()
		if e.stop != nil {
			e.stop()
		}
		p.mu.Unlock()
		n.logf("ares: %s: tapped while it was being looked up ahead; downloading it the usual way", id)
	case <-ctx.Done():
	}
	return n.preparedSong(id)
}

func inQueue(q []string, id string) bool {
	for _, x := range q {
		if x == id {
			return true
		}
	}
	return false
}

// usePrepared copies a song's looked-up details into a download's folder and gives the
// info file to load: yt-dlp downloads from it without looking the song up again, and
// finds the thumbnail already there.
func (n *Node) usePrepared(id, dir string) string {
	e := n.preparedSong(id)
	if e == nil {
		return ""
	}
	var info string
	err := filepath.WalkDir(e.dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(e.dir, p)
		to := filepath.Join(dir, rel)
		if d.IsDir() {
			return os.MkdirAll(to, 0o700)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if p == e.info {
			info = to
		}
		return os.WriteFile(to, b, 0o600)
	})
	if err != nil {
		return ""
	}
	return info
}
