package node

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	ares "github.com/apv022/ares"
	"github.com/apv022/ares/internal/listener"
	"github.com/apv022/ares/internal/store"
	"github.com/apv022/sol/sdk/go/sol"
)

// The same listening on every device of a Sol (laptop, phone, Anchor).
//
// History, listening stats, private sessions and the player (the song, where it was, Up
// next) travel the same way likes and playlists do (librarysync.go): each device appends
// its own changes to its own log in Sol Drive/Ares/.ares/devices, and reads the others'.
//
//   - "play": a song went into history. For each song the newest play wins, so applying
//     the same play twice changes nothing.
//   - "listen": seconds heard, for stats. Each counts once: a device remembers, per other
//     device, the newest listen it has added (sync-marks.json).
//   - "history": history turned off, on or erased. Erasing drops every play from before it,
//     on every device.
//   - "private": a private session started or ended.
//
// The player is not a log: each device keeps one small file (<device>.session.json) with
// its last session, rewritten at most every 15 seconds unless the song or Up next changed,
// so a playing song doesn't keep Sol's file sync busy. Opening Ares picks up the newest
// session of any device (Listening). Nothing here starts, stops or moves a song already
// playing on this device.
//
// Each device also leaves <device>.device.json (its name and Ares version), so Settings
// can say which devices share the library and when each last changed something.

const sessionShareEvery = 15 * time.Second

// sharedSession is the player as other devices understand it: saved songs by their audio
// hash, catalog tracks by artist and track.
type sharedSession struct {
	// QueueEpoch changes when the listener replaces or clears Up next.
	// Zero keeps sessions from older clients readable.
	QueueEpoch int64     `json:"queue_epoch,omitempty"`
	Radio      bool      `json:"radio,omitempty"`
	Automatic  []bool    `json:"automatic,omitempty"`
	Saved      time.Time `json:"saved"`
	Dev        string    `json:"dev"`
	Name       string    `json:"name,omitempty"`
	Current    *syncRef  `json:"current,omitempty"`
	Queue      []syncRef `json:"queue"`
	Played     []syncRef `json:"played"`
	PositionMS int64     `json:"position_ms"`
	Shuffle    bool      `json:"shuffle"`
	Repeat     string    `json:"repeat"`
	Speed      float64   `json:"speed"`
}

type deviceMeta struct {
	Dev     string    `json:"dev"`
	Name    string    `json:"name"`
	Version string    `json:"version"`
	Updated time.Time `json:"updated"`
}

// syncRefOf names a track for other devices; false for one only this device can play
// (a Studio draft) or a saved song whose file is gone. The app names a saved song by this
// device's artist key, the song's ID here and its audio hash as "draft".
func (n *Node) syncRefOf(artist, track, draft string) (syncRef, bool) {
	if draft != "" {
		// The file's hash names the song; its ID can change when the folder is read again.
		if lt := n.localByHash(draft); lt != nil {
			return syncRef{Hash: lt.Hash}, true
		}
		return syncRef{}, false
	}
	if artist == n.key.ID() {
		if lt := n.localByID(track); lt != nil {
			return syncRef{Hash: lt.Hash}, true
		}
		return syncRef{}, false
	}
	if artist == "" || track == "" {
		return syncRef{}, false
	}
	return syncRef{Artist: artist, Track: track}, true
}

// localRef turns another device's reference into this device's, if this device has it.
func (n *Node) localRef(r syncRef, byHash map[string]string) (QueueRef, bool) {
	switch {
	case r.Hash != "":
		if id := byHash[r.Hash]; id != "" {
			return QueueRef{Artist: n.key.ID(), Track: id, Draft: r.Hash}, true
		}
	case r.Artist != "" && r.Track != "":
		q := QueueRef{Artist: r.Artist, Track: r.Track}
		return q, q.valid()
	}
	return QueueRef{}, false
}

func (r syncRef) key() string {
	if r.Hash != "" {
		return r.Hash
	}
	return r.Artist + "/" + r.Track
}

func (n *Node) hashIndex() map[string]string {
	byHash := map[string]string{}
	lf := n.folder()
	lf.mu.Lock()
	for _, lt := range lf.local {
		byHash[lt.Hash] = lt.ID
	}
	lf.mu.Unlock()
	n.aliasesInto(byHash)
	return byHash
}

// sharePlay, shareListen, shareHistorySetting and sharePrivate tell the other devices.
// Callers may hold n.mu: the work (sharedDir included, which reads the config) happens on
// its own goroutine; share does nothing when the library isn't shared.
func (n *Node) sharePlay(ref QueueRef, at time.Time) {
	go func() {
		if r, ok := n.syncRefOf(ref.Artist, ref.Track, ref.Draft); ok {
			n.share(syncEvent{Op: "play", Ref: &r, T: at.UTC()})
		}
	}()
}

func (n *Node) shareListen(ref QueueRef, at time.Time, secs int, counted bool) {
	go func() {
		if r, ok := n.syncRefOf(ref.Artist, ref.Track, ref.Draft); ok {
			n.share(syncEvent{Op: "listen", Ref: &r, T: at.UTC(), Secs: secs, Counted: counted})
		}
	}()
}

func (n *Node) shareHistorySetting(off, erase bool, at time.Time) {
	go n.share(syncEvent{Op: "history", Off: off, Erase: erase, T: at.UTC()})
}

func (n *Node) sharePrivate(until time.Time, at time.Time) {
	u := until.UTC()
	go n.share(syncEvent{Op: "private", Until: &u, T: at.UTC()})
}

// applyListening applies other devices' plays, history settings and private sessions
// (the newest change of each, from applyShared). It returns the plays whose song hasn't
// reached this device yet, to try again on the next sync.
func (n *Node) applyListening(fresh []syncEvent, byHash map[string]string) (waiting []syncEvent) {
	n.mu.Lock()
	defer n.mu.Unlock()
	h := n.loadHistory()
	hchanged := false
	for _, e := range fresh {
		switch e.Op {
		case "history":
			if !e.T.After(h.Changed) {
				continue
			}
			h.Changed, h.Off, hchanged = e.T, e.Off, true
			if e.Off || e.Erase {
				h.ClearedAt = e.T
				kept := h.Entries[:0]
				for _, x := range h.Entries {
					if x.Played.After(e.T) {
						kept = append(kept, x)
					}
				}
				h.Entries = kept
				n.erasePlaysBeforeLocked(e.T)
			}
		case "private":
			if e.Until == nil {
				continue
			}
			l := n.loadPlays()
			if !e.T.After(l.PrivateSet) {
				continue
			}
			l.PrivateUntil, l.PrivateSet = *e.Until, e.T
			_ = store.SaveJSON(n.path("plays.json"), l)
		}
	}
	for _, e := range fresh {
		if e.Op != "play" || e.Ref == nil || h.Off || !e.T.After(h.ClearedAt) {
			continue
		}
		ref, ok := n.localRef(*e.Ref, byHash)
		if !ok {
			if e.Ref.Hash != "" {
				waiting = append(waiting, e)
			}
			continue
		}
		idx := -1
		for i, x := range h.Entries {
			if x.Artist == ref.Artist && x.Track == ref.Track {
				idx = i
			}
		}
		if idx >= 0 {
			if !e.T.After(h.Entries[idx].Played) {
				continue
			}
			h.Entries = append(h.Entries[:idx:idx], h.Entries[idx+1:]...)
		}
		h.Entries = append(h.Entries, HistoryEntry{Artist: ref.Artist, Track: ref.Track, Draft: ref.Draft, Played: e.T})
		hchanged = true
	}
	if !hchanged {
		return waiting
	}
	sort.SliceStable(h.Entries, func(i, j int) bool { return h.Entries[i].Played.Before(h.Entries[j].Played) })
	if len(h.Entries) > maxHistory {
		h.Entries = h.Entries[len(h.Entries)-maxHistory:]
	}
	_ = store.SaveJSON(n.path("history.json"), h)
	return waiting
}

// applyListens adds other devices' listens to this device's stats, each once.
func (n *Node) applyListens(dir string, byHash map[string]string) {
	s := n.libsync()
	marks := map[string]time.Time{}
	_ = store.LoadJSON(n.path("sync-marks.json"), &marks)
	paths, _ := filepath.Glob(filepath.Join(dir, "*.jsonl"))
	changed := false
	now := n.now()
	n.mu.Lock()
	defer n.mu.Unlock()
	h := n.loadHistory()
	l := n.loadPlays()
	added := false
	for _, p := range paths {
		dev := strings.TrimSuffix(filepath.Base(p), ".jsonl")
		if dev == s.dev {
			continue
		}
		var listens []syncEvent
		for _, e := range readLog(p) {
			if e.Op == "listen" && e.Ref != nil && e.T.After(marks[dev]) {
				listens = append(listens, e)
			}
		}
		sort.Slice(listens, func(i, j int) bool { return listens[i].T.Before(listens[j].T) })
		for _, e := range listens {
			ref, ok := n.localRef(*e.Ref, byHash)
			if !ok {
				// The song's file hasn't reached this device yet: wait for it a day, then
				// let the listen go rather than block the ones after it.
				if now.Sub(e.T) < 24*time.Hour {
					break
				}
				marks[dev], changed = e.T, true
				continue
			}
			marks[dev], changed = e.T, true
			if h.Off || !e.T.After(h.ClearedAt) || e.Secs <= 0 || e.Secs > 6*3600 {
				continue
			}
			addPlay(&l, PlayEvent{Artist: ref.Artist, Track: ref.Track, Draft: ref.Draft, At: e.T.Unix(), Secs: e.Secs, Play: e.Counted}, now)
			added = true
		}
	}
	if added {
		_ = store.SaveJSON(n.path("plays.json"), l)
	}
	if changed {
		_ = store.SaveJSON(n.path("sync-marks.json"), marks)
	}
}

// shareSession writes this device's player for the others, at most every 15 seconds
// unless the song or Up next changed.
func (n *Node) shareSession(sess Session) {
	dir := n.sharedDir()
	if dir == "" {
		return
	}
	s := n.libsync()
	out := n.portableSession(sess)
	shape, _ := json.Marshal([]any{out.Current, out.Queue, out.QueueEpoch, out.Radio, out.Automatic})
	s.mu.Lock()
	defer s.mu.Unlock()
	// portableSession may finish after a later radio start has been
	// shared. Never let the older goroutine put that queue back.
	if sess.Saved.Before(s.sessionAt) {
		return
	}
	if string(shape) == s.sessionShape && n.now().Sub(s.sessionAt) < sessionShareEvery {
		return
	}
	if os.MkdirAll(dir, 0o700) != nil {
		return
	}
	if store.SaveJSON(filepath.Join(dir, s.dev+".session.json"), out) == nil {
		s.sessionShape, s.sessionAt = string(shape), sess.Saved
	}
}

// portableSession is a player session in terms every device understands: saved songs by
// their audio file's hash, the rest by catalog ID.
func (n *Node) portableSession(sess Session) sharedSession {
	conv := func(q QueueRef) (syncRef, bool) { return n.syncRefOf(q.Artist, q.Track, q.Draft) }
	out := sharedSession{Saved: sess.Saved, QueueEpoch: sess.QueueEpoch, Radio: sess.Radio, Dev: n.libsync().dev, Name: n.sharedName(context.Background()), Queue: []syncRef{}, Played: []syncRef{},
		PositionMS: sess.PositionMS, Shuffle: sess.Shuffle, Repeat: sess.Repeat, Speed: sess.Speed}
	if sess.Current != nil {
		if r, ok := conv(*sess.Current); ok {
			out.Current = &r
		}
	}
	for i, q := range sess.Queue {
		if r, ok := conv(q); ok {
			out.Queue = append(out.Queue, r)
			if len(sess.Automatic) != 0 {
				out.Automatic = append(out.Automatic, i < len(sess.Automatic) && sess.Automatic[i])
			}
		}
	}
	for _, q := range sess.Played {
		if r, ok := conv(q); ok {
			out.Played = append(out.Played, r)
		}
	}
	return out
}

// A replaced queue wins over an old player's later periodic position
// update. Before any replacement, keep legacy timestamp-only ordering.
func newerSession(epoch int64, at time.Time, prior int64, saved time.Time) bool {
	if epoch != prior && max(epoch, prior) > 1 {
		return epoch > prior
	}
	return at.After(saved)
}

// newestSharedSession picks the newest player in this device's terms.
func (n *Node) newestSharedSession(mine Session) (*Session, string) {
	dir := n.sharedDir()
	if dir == "" {
		return nil, ""
	}
	s := n.libsync()
	paths, _ := filepath.Glob(filepath.Join(dir, "*.session.json"))
	var best *sharedSession
	for _, p := range paths {
		var ss sharedSession
		if store.LoadJSON(p, &ss) != nil || ss.Dev == s.dev || ss.Dev+".session.json" != filepath.Base(p) {
			continue
		}
		if ss.QueueEpoch < 0 || ss.QueueEpoch > 1<<52 {
			continue
		}
		if newerSession(ss.QueueEpoch, ss.Saved, mine.QueueEpoch, mine.Saved) &&
			(best == nil || newerSession(ss.QueueEpoch, ss.Saved, best.QueueEpoch, best.Saved)) {
			c := ss
			best = &c
		}
	}
	if best == nil {
		return nil, ""
	}
	sess := n.localSession(*best)
	return &sess, firstNonEmpty(best.Name, "another device")
}

// localSession turns another device's player into this device's terms. A song that isn't
// here is left out; when that is the current song, the next one starts from its beginning.
func (n *Node) localSession(ss sharedSession) Session {
	best := &ss
	byHash := n.hashIndex()
	conv := func(rs []syncRef) []QueueRef {
		out := []QueueRef{}
		for _, r := range rs {
			if q, ok := n.localRef(r, byHash); ok && len(out) < maxSessionQueue {
				out = append(out, q)
			}
		}
		return out
	}
	sess := Session{Radio: best.Radio, QueueEpoch: best.QueueEpoch, Played: conv(best.Played), PositionMS: best.PositionMS, Shuffle: best.Shuffle,
		Repeat: best.Repeat, Speed: best.Speed, Saved: best.Saved}
	for i, r := range best.Queue {
		if len(sess.Queue) == maxSessionQueue {
			break
		}
		if q, ok := n.localRef(r, byHash); ok {
			sess.Queue = append(sess.Queue, q)
			if len(best.Automatic) > 0 {
				sess.Automatic = append(sess.Automatic, i < len(best.Automatic) && best.Automatic[i])
			}
		}
	}
	if best.Current != nil {
		if q, ok := n.localRef(*best.Current, byHash); ok {
			sess.Current = &q
		} else {
			sess.PositionMS = 0 // its song hasn't reached this device: start the next one from its beginning
			if len(sess.Queue) > 0 {
				sess.Current, sess.Queue = &sess.Queue[0], sess.Queue[1:]
				if len(sess.Automatic) > 0 {
					sess.Automatic = sess.Automatic[1:]
				}
			}
		}
	}
	if sess.Repeat == "" {
		sess.Repeat = "off"
	}
	if sess.Speed < 0.5 || sess.Speed > 2 {
		sess.Speed = 1
	}
	if sess.PositionMS < 0 || sess.PositionMS > 48*3600*1000 {
		sess.PositionMS = 0
	}
	return sess
}

// Switching mid-song between My Anchor and This device (APV, Dec 24: "i want there to be
// this ability to switch"). The page about to switch saves its player, asks its Ares for
// it in portable terms (Handoff) and gives it to the Ares it switches to (TakeHandoff), so
// the same song carries on from the same place with the same Up next, without waiting for
// Sol Drive to copy the player across. The newer player wins: one played since on the
// other side is kept.
func (n *Node) Handoff() sharedSession {
	n.mu.Lock()
	var sess Session
	_ = store.LoadJSON(n.path("session.json"), &sess)
	n.mu.Unlock()
	return n.portableSession(sess)
}

func (n *Node) localSessionMissedCurrent(ss sharedSession) bool {
	_, ok := n.localRef(*ss.Current, n.hashIndex())
	return !ok
}

func (n *Node) TakeHandoff(ss sharedSession) (map[string]any, error) {
	if ss.Current == nil && len(ss.Queue) == 0 {
		return map[string]any{"taken": false, "why": "empty"}, nil
	}
	n.mu.Lock()
	var mine Session
	_ = store.LoadJSON(n.path("session.json"), &mine)
	n.mu.Unlock()
	if mine.Current != nil && !newerSession(ss.QueueEpoch, ss.Saved, mine.QueueEpoch, mine.Saved) {
		return map[string]any{"taken": false, "why": "older"}, nil
	}
	if len(ss.Queue) > maxSessionQueue {
		ss.Queue = ss.Queue[:maxSessionQueue]
	}
	if len(ss.Played) > maxSessionQueue {
		ss.Played = ss.Played[len(ss.Played)-maxSessionQueue:]
	}
	sess := n.localSession(ss)
	if sess.Current == nil || ss.Current == nil || n.localSessionMissedCurrent(ss) {
		// The song playing there isn't here yet (still on its way through Sol Drive): this
		// Ares keeps its own player rather than starting something else.
		return map[string]any{"taken": false, "why": "song_not_here"}, nil
	}
	if _, err := n.SaveSession(sess, false); err != nil {
		return nil, err
	}
	return map[string]any{"taken": true}, nil
}

// backfillShared tells the other devices, once, about the likes, playlists, history and
// listens this device had before it shared them, so nothing from before is left behind.
// backfillShared2 (0.1.49) tells the others again what this device has, by each song's file as
// it is now: likes, playlists, history and opened index artists and albums. Up to 0.1.48 a
// like that reached a device before its song was lost there, and rewritten files left older
// notes naming hashes no device had any more (APV, Dec 24: three different Homes). Each note
// keeps its own time, so a newer change made elsewhere still wins; listens aren't sent again,
// so nothing is counted twice.
func (n *Node) backfillShared2() {
	if n.sharedDir() == "" {
		return
	}
	mark := n.path("sync-backfill-v2")
	if _, err := os.Stat(mark); err == nil {
		return
	}
	for _, lt := range n.Locals() {
		if lt.Liked {
			at := lt.LikedAt
			if at.IsZero() {
				at = lt.Added
			}
			n.share(syncEvent{Op: "like", Hash: lt.Hash, Liked: true, T: at.UTC()})
		}
	}
	n.mu.Lock()
	pls := append([]Playlist(nil), n.playlists...)
	n.mu.Unlock()
	for _, p := range pls {
		if p.Updated.IsZero() {
			p.Updated = n.now().UTC()
		}
		n.sharePlaylist(p, false)
	}
	n.mu.Lock()
	h := n.loadHistory()
	n.mu.Unlock()
	if !h.Off {
		for _, e := range h.Entries {
			if r, ok := n.syncRefOf(e.Artist, e.Track, e.Draft); ok {
				n.share(syncEvent{Op: "play", Ref: &r, T: e.Played.UTC()})
			}
		}
	}
	m := n.mbIndex()
	m.mu.Lock()
	var used []syncEvent
	for _, a := range m.data.Artists {
		if !a.Used.IsZero() {
			c := *a
			c.Albums, c.Fetched = nil, time.Time{}
			used = append(used, syncEvent{Op: "idx_used", IdxArtist: &c, T: c.Used})
		}
	}
	for _, a := range m.data.Albums {
		if !a.Used.IsZero() {
			c := *a
			c.Songs, c.Fetched = nil, time.Time{}
			used = append(used, syncEvent{Op: "idx_used", IdxAlbum: &c, T: c.Used})
		}
	}
	m.mu.Unlock()
	for _, e := range used {
		n.share(e)
	}
	_ = os.WriteFile(mark, []byte(n.now().UTC().Format(time.RFC3339)+"\n"), 0o600)
}

func (n *Node) backfillShared() {
	if n.sharedDir() == "" {
		return
	}
	mark := n.path("sync-backfill")
	if _, err := os.Stat(mark); err == nil {
		return
	}
	for _, lt := range n.Locals() {
		if lt.Liked {
			at := lt.LikedAt
			if at.IsZero() {
				at = lt.Added
			}
			n.share(syncEvent{Op: "like", Hash: lt.Hash, Liked: true, T: at.UTC()})
		}
	}
	n.mu.Lock()
	pls := append([]Playlist(nil), n.playlists...)
	n.mu.Unlock()
	for _, p := range pls {
		if p.Updated.IsZero() {
			p.Updated = n.now().UTC()
		}
		n.sharePlaylist(p, false)
	}
	// Listens this device already shared as they happened aren't shared twice.
	sharedListens := map[string]bool{}
	for _, e := range readLog(filepath.Join(n.sharedDir(), n.libsync().dev+".jsonl")) {
		if e.Op == "listen" && e.Ref != nil {
			sharedListens[fmt.Sprint(e.Ref.key(), e.T.Unix(), e.Secs)] = true
		}
	}
	h := n.loadHistory()
	if !h.Off {
		for _, e := range h.Entries {
			if r, ok := n.syncRefOf(e.Artist, e.Track, e.Draft); ok {
				n.share(syncEvent{Op: "play", Ref: &r, T: e.Played.UTC()})
			}
		}
		for _, e := range n.loadPlays().Events {
			if r, ok := n.syncRefOf(e.Artist, e.Track, e.Draft); ok && !sharedListens[fmt.Sprint(r.key(), e.At, e.Secs)] {
				n.share(syncEvent{Op: "listen", Ref: &r, T: time.Unix(e.At, 0).UTC(), Secs: e.Secs, Counted: e.Play})
			}
		}
	}
	var sess Session
	if store.LoadJSON(n.path("session.json"), &sess) == nil && !sess.Saved.IsZero() {
		n.shareSession(sess)
	}
	_ = os.WriteFile(mark, []byte(n.now().UTC().Format(time.RFC3339)+"\n"), 0o600)
}

// shareDeviceMeta leaves this device's name and version for the others' Settings.
func (n *Node) shareDeviceMeta(ctx context.Context) {
	dir := n.sharedDir()
	if dir == "" {
		return
	}
	s := n.libsync()
	p := filepath.Join(dir, s.dev+".device.json")
	var old deviceMeta
	_ = store.LoadJSON(p, &old)
	m := deviceMeta{Dev: s.dev, Name: n.sharedName(ctx), Version: ares.Version, Updated: n.now().UTC()}
	if old.Name == m.Name && old.Version == m.Version && n.now().Sub(old.Updated) < 6*time.Hour {
		return
	}
	if os.MkdirAll(dir, 0o700) == nil {
		_ = store.SaveJSON(p, m)
	}
}

// SyncDevice is one device sharing the library, for Settings.
type SyncDevice struct {
	Name       string     `json:"name"`
	Version    string     `json:"version,omitempty"`
	LastChange *time.Time `json:"last_change,omitempty"`
	Seen       *time.Time `json:"seen,omitempty"` // when it last told the others its name
	This       bool       `json:"this,omitempty"`
}

// SyncStatus says whether this device shares its library and listening with the others,
// through which folder, and when each device last changed something.
func (n *Node) SyncStatus(ctx context.Context) map[string]any {
	dir := n.sharedDir()
	if !n.libraryInSolDrive() {
		dir = "" // a folder named Music outside Sol Drive is still this device's own
	}
	out := map[string]any{"library": n.LibraryDir(), "this": n.where(ctx), "version": ares.Version}
	if n.sol != nil {
		// Alone in its Sol: Sol Drive has no other device to share the library with.
		if devs, err := n.sol.Devices(ctx); err == nil && len(devs) <= 1 {
			out["alone"] = true
		}
	}
	if dir == "" {
		out["shared"] = false
		out["reason"] = "This device's library folder isn't one Sol Drive shares, so its likes, playlists and history stay here."
		if root := os.Getenv("SOL_FILES"); n.sol != nil && filepath.IsAbs(root) {
			out["fix_folder"] = filepath.Join(root, "Ares", "Music")
		}
		return out
	}
	out["shared"] = true
	out["folder"] = filepath.Dir(filepath.Dir(dir))
	s := n.libsync()
	devs := map[string]*SyncDevice{}
	get := func(dev string) *SyncDevice {
		if devs[dev] == nil {
			devs[dev] = &SyncDevice{Name: "A device", This: dev == s.dev}
		}
		return devs[dev]
	}
	seen := func(dev string, t time.Time) {
		d := get(dev)
		if !t.IsZero() && (d.LastChange == nil || t.After(*d.LastChange)) {
			tt := t
			d.LastChange = &tt
		}
	}
	metas, _ := filepath.Glob(filepath.Join(dir, "*.device.json"))
	for _, p := range metas {
		var m deviceMeta
		if store.LoadJSON(p, &m) == nil && m.Dev+".device.json" == filepath.Base(p) {
			d := get(m.Dev)
			d.Name, d.Version = firstNonEmpty(m.Name, d.Name), m.Version
			if !m.Updated.IsZero() {
				u := m.Updated
				d.Seen = &u
			}
		}
	}
	logs, _ := filepath.Glob(filepath.Join(dir, "*.jsonl"))
	for _, p := range logs {
		dev := strings.TrimSuffix(filepath.Base(p), ".jsonl")
		for _, e := range readLog(p) {
			seen(dev, e.T)
		}
	}
	sessions, _ := filepath.Glob(filepath.Join(dir, "*.session.json"))
	for _, p := range sessions {
		var ss sharedSession
		if store.LoadJSON(p, &ss) == nil && ss.Dev+".session.json" == filepath.Base(p) {
			seen(ss.Dev, ss.Saved)
		}
	}
	me := get(s.dev)
	me.Name, me.Version = n.where(ctx), ares.Version
	list := make([]SyncDevice, 0, len(devs))
	for _, d := range devs {
		list = append(list, *d)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].This != list[j].This {
			return list[i].This
		}
		return list[i].Name < list[j].Name
	})
	out["devices"] = list
	if t := s.lastSync(); !t.IsZero() {
		out["last_sync"] = t
	}
	return out
}

// ShareLibrary moves this device's library into Sol Drive's Ares folder, so it is shared
// with the other devices: every saved song is copied there (same folders and names) and
// checked by hash, and only once all are there does the library switch to it. Nothing is
// deleted: the old folder keeps its copies.
func (n *Node) ShareLibrary(ctx context.Context) (map[string]any, error) {
	root := os.Getenv("SOL_FILES")
	if n.sol == nil || !filepath.IsAbs(root) {
		return nil, sol.Errorf("not_configured", "Sol Drive isn't available to this Ares. Start Ares from Sol to share its library.")
	}
	target := filepath.Join(root, "Ares", "Music")
	old := n.LibraryDir()
	if filepath.Clean(old) == target {
		return n.SyncStatus(ctx), nil
	}
	if err := os.MkdirAll(target, 0o700); err != nil {
		return nil, sol.Errorf("unavailable", "Sol Drive's Ares folder can't be written.")
	}
	// Say where this device's YouTube songs came from before their files reach the others.
	n.shareSourcesIn(filepath.Join(filepath.Dir(target), ".ares", "devices"))
	copied, missing := 0, []string{}
	moved := map[string]string{} // song ID -> its new path, when the name was taken
	for _, lt := range n.Locals() {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		src, rel := filepath.Join(old, lt.Path), lt.Path
		if _, err := os.Stat(src); err != nil {
			continue // offloaded or already gone here: nothing to copy
		}
		// Another device may have put a different song under the same name: this one takes
		// the next free name, "Title (2).flac".
		for i := 2; ; i++ {
			dst := filepath.Join(target, rel)
			if h, _, err := hashFile(dst); err == nil && h == lt.Hash {
				break
			}
			if _, err := os.Stat(dst); err != nil {
				break
			}
			ext := filepath.Ext(lt.Path)
			rel = strings.TrimSuffix(lt.Path, ext) + fmt.Sprintf(" (%d)", i) + ext
		}
		dst := filepath.Join(target, rel)
		if h, _, err := hashFile(dst); err != nil || h != lt.Hash {
			if err := copyChecked(src, dst, lt.Hash); err != nil {
				missing = append(missing, lt.Title)
				continue
			}
			copied++
		}
		if rel != lt.Path {
			moved[lt.ID] = rel
		}
	}
	if len(missing) > 0 {
		return nil, sol.Errorf("conflict", fmt.Sprintf("%d songs couldn't be copied to Sol Drive (%s), so the library stays where it is. Nothing was deleted.",
			len(missing), clip(strings.Join(missing, ", "), 120)))
	}
	if len(moved) > 0 {
		lf := n.folder()
		lf.mu.Lock()
		for i := range lf.local {
			if rel, ok := moved[lf.local[i].ID]; ok {
				lf.local[i].Path = rel
			}
		}
		_ = store.SaveJSON(n.path("local.json"), lf.local)
		lf.mu.Unlock()
	}
	if _, err := n.SetLocalPaths(&target, nil); err != nil {
		return nil, err
	}
	n.logf("ares: library now in Sol Drive (%d songs copied; the old folder %s keeps its copies)", copied, old)
	n.StartLibrarySync(context.Background())
	_, _ = n.SyncLibrary(ctx)
	out := n.SyncStatus(ctx)
	out["copied"] = copied
	return out, nil
}

// copyChecked copies a file and checks the copy's hash before keeping it.
func copyChecked(src, dst, hash string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	tmp := dst + ".part"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if e := out.Close(); err == nil {
		err = e
	}
	if err == nil {
		var h string
		if h, _, err = hashFile(tmp); err == nil && h != hash {
			err = fmt.Errorf("copy differs")
		}
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}

// AnchorInfo says whether this person has an Anchor, its name, whether it is online, and
// whether this device is it.
func (n *Node) AnchorInfo(ctx context.Context) map[string]any {
	out := map[string]any{"sol": n.sol != nil}
	if n.sol == nil {
		return out
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	me, err := n.sol.WhoAmI(ctx)
	if err != nil {
		out["error"] = "Sol isn't answering on this device."
		return out
	}
	if me.Device.Anchor {
		out["this_is_anchor"], out["name"] = true, me.Device.Name
		return out
	}
	devices, err := n.sol.Devices(ctx)
	if err != nil {
		out["error"] = "Sol couldn't list your devices."
		return out
	}
	for _, d := range devices {
		if d.Anchor && d.ID != me.Device.ID {
			out["name"], out["online"], out["id"] = d.Name, d.Online, d.ID
			return out
		}
	}
	out["none"] = true
	return out
}

// OpenAnchor connects this computer to the Anchor's Ares through Sol and returns a page
// on this computer that shows it, so the laptop plays the Anchor's library ("My Anchor").
// back is this computer's own page, for "This device".
func (n *Node) OpenAnchor(ctx context.Context, back string) (map[string]any, error) {
	info := n.AnchorInfo(ctx)
	switch {
	case info["sol"] != true:
		return nil, sol.Errorf("not_configured", "Playing from your Anchor needs Ares running in Sol on this computer.")
	case info["this_is_anchor"] == true:
		return nil, sol.Errorf("conflict", "This computer is your Anchor, so its music already lives here.")
	case info["none"] == true:
		return nil, sol.Errorf("not_found", "You don't have an Anchor yet. In Sol, make an always-on computer your Anchor.")
	case info["error"] != nil:
		return nil, sol.Errorf("unavailable", info["error"].(string))
	case info["online"] != true:
		return nil, sol.Errorf("unavailable", "Your Anchor, "+fmt.Sprint(info["name"])+", is offline. Turn it on, then try again.")
	}
	n.anchorMu.Lock()
	defer n.anchorMu.Unlock()
	if n.anchorClose != nil {
		n.anchorClose()
		n.anchorClose = nil
	}
	n.anchorView = nil
	var view http.Handler
	var closeFn func()
	var err error
	for try := 0; try < 2; try++ {
		c, cancel := context.WithTimeout(ctx, 30*time.Second)
		view, closeFn, err = listener.Bridge(c, n.sol, info["id"].(string), n.anchorFailed)
		cancel()
		if state, _ := listener.AnchorProblem(err); err == nil || (state != "anchor_slow" && state != "anchor_unreachable") {
			break
		}
	}
	if err != nil {
		n.logf("ares: My Anchor: connecting to %v: %v", info["name"], err)
		name := fmt.Sprint(info["name"])
		switch state, detail := listener.AnchorProblem(err); state {
		case "anchor_no_ares":
			return nil, sol.Errorf("unavailable", "Your Anchor, "+name+", is on, but Ares isn't running there. On it, run sol update --app ares, then check sol inbox for an update waiting for your OK.")
		case "anchor_old":
			return nil, sol.Errorf("unavailable", "Your Anchor, "+name+", has an Ares too old to play here. On it, run sol update --app ares.")
		case "anchor_slow":
			return nil, sol.Errorf("unavailable", "Reaching your Anchor, "+name+", took too long, twice. The connection may be slow right now; try again.")
		default:
			return nil, sol.Errorf("unavailable", "Your Anchor, "+name+", is on, but Ares there didn't answer. Sol said: "+detail+".")
		}
	}
	n.anchorClose, n.anchorView = closeFn, view
	// The same address: this page reloads as the Anchor's (back is no longer needed, the
	// computer's Ares takes /__ares_back itself).
	_ = back
	return map[string]any{"url": "/", "name": info["name"]}, nil
}

// anchorPage is the Anchor's Ares while this computer shows it (My Anchor), or nil.
func (n *Node) anchorPage() http.Handler {
	n.anchorMu.Lock()
	defer n.anchorMu.Unlock()
	return n.anchorView
}

// LeaveAnchor goes back to This device: the page on this address is this computer's again.
func (n *Node) LeaveAnchor() {
	n.anchorMu.Lock()
	defer n.anchorMu.Unlock()
	n.anchorView = nil
	if n.anchorClose != nil {
		n.anchorClose()
		n.anchorClose = nil
	}
}

// anchorFailed answers a request the Anchor couldn't take. The page itself comes back as
// this computer's, which says the Anchor isn't available (not a bare error, and no loop of
// reconnecting); any other request fails plainly.
func (n *Node) anchorFailed(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet && r.URL.Path == "/" {
		n.LeaveAnchor()
		http.Redirect(w, r, "/?anchor=unavailable", http.StatusSeeOther)
		return
	}
	http.Error(w, "Your Anchor isn't answering", http.StatusServiceUnavailable)
}
