package node

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/apv022/ares/internal/media"
	"github.com/apv022/ares/internal/record"
	"github.com/apv022/ares/internal/store"
)

// One library across devices.
//
// The music files live in one folder that Sol Drive keeps the same on every device
// (Sol Drive/Ares/Music). Each device indexes files it finds there in place, so a song
// saved on the phone shows up on the laptop once Sol has copied it.
//
// Likes and playlists travel beside the files, in Sol Drive/Ares/.ares/devices: every
// device appends its own changes to its own file (<device>.jsonl) and reads everyone
// else's. No two devices ever write the same file, so Sol's file sync never has to pick
// a winner; for each song or playlist the newest change wins. Songs are named by the
// hash of their audio, which is the same on every device.

type syncEvent struct {
	T         time.Time     `json:"t"`
	Dev       string        `json:"dev"`
	Op        string        `json:"op"` // "like", "playlist", "playlist_delete", or (historysync.go) "play", "listen", "history", "private"
	Hash      string        `json:"hash,omitempty"`
	Liked     bool          `json:"liked,omitempty"`
	Playlist  *syncPlaylist `json:"playlist,omitempty"`
	Ref       *syncRef      `json:"ref,omitempty"`        // play, listen
	Secs      int           `json:"secs,omitempty"`       // listen
	Counted   bool          `json:"counted,omitempty"`    // listen: long enough to count as a play
	Off       bool          `json:"off,omitempty"`        // history
	Erase     bool          `json:"erase,omitempty"`      // history
	Until     *time.Time    `json:"until,omitempty"`      // private
	Source    string        `json:"source,omitempty"`     // source: where a saved file came from ("youtube:<id>")
	Artist    *YTArtist     `json:"artist,omitempty"`     // yt_follow: the artist followed (Off: unfollowed)
	Old       string        `json:"old,omitempty"`        // alias: the hash Hash had before its file was rewritten
	IdxArtist *IndexArtist  `json:"idx_artist,omitempty"` // idx_used: an index artist opened or played
	IdxAlbum  *IndexAlbum   `json:"idx_album,omitempty"`  // idx_used: an index album opened or played
	Accent    string        `json:"accent,omitempty"`     // accent: the colour chosen ("" for the default)
}

type syncPlaylist struct {
	ID     string    `json:"id"`
	Name   string    `json:"name"`
	Tracks []syncRef `json:"tracks"`
}

// syncRef names a playlist entry in a way every device understands: a local file by its
// audio hash, a catalog track by its artist key and track ID (the same everywhere).
type syncRef struct {
	Hash   string `json:"hash,omitempty"`
	Artist string `json:"artist,omitempty"`
	Track  string `json:"track,omitempty"`
}

type librarySync struct {
	mu      sync.Mutex // own log file
	dev     string
	applied map[string]time.Time // newest change applied per key ("like:<hash>", "pl:<id>")

	sessionShape string // the song and Up next last written to <device>.session.json
	sessionAt    time.Time
	synced       time.Time // when this device last read the others' changes
}

func (s *librarySync) lastSync() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.synced
}

func (n *Node) libsync() *librarySync {
	n.syncOnce.Do(func() {
		s := &librarySync{applied: map[string]time.Time{}}
		raw, err := os.ReadFile(n.path("device-id"))
		if id := strings.TrimSpace(string(raw)); err == nil && len(id) == 16 {
			s.dev = id
		} else {
			b := make([]byte, 8)
			_, _ = rand.Read(b)
			s.dev = hex.EncodeToString(b)
			_ = store.WriteFileAtomic(n.path("device-id"), []byte(s.dev+"\n"), 0o600)
		}
		n.sync = s
	})
	return n.sync
}

// sharedDir is where devices leave their changes for each other, or "" when the
// library is a private folder that no other device sees.
func (n *Node) sharedDir() string {
	lib := n.LibraryDir()
	if filepath.Base(lib) != "Music" {
		return ""
	}
	return filepath.Join(filepath.Dir(lib), ".ares", "devices")
}

// share appends one change to this device's log.
func (n *Node) share(e syncEvent) { n.shareIn(n.sharedDir(), e) }

// shareIn appends one change to this device's log in dir.
func (n *Node) shareIn(dir string, e syncEvent) {
	if dir == "" {
		return
	}
	s := n.libsync()
	e.Dev = s.dev
	if e.T.IsZero() {
		e.T = n.now().UTC()
	}
	line, err := json.Marshal(e)
	if err != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if os.MkdirAll(dir, 0o700) != nil {
		return
	}
	path := filepath.Join(dir, s.dev+".jsonl")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	_, _ = f.Write(append(line, '\n'))
	info, _ := f.Stat()
	f.Close()
	if info != nil && info.Size() > 1<<20 {
		compactLog(path)
	}
	s.applied[eventKey(e)] = e.T
}

// compactLog keeps only the newest change per song and playlist in one device's log.
func compactLog(path string) {
	events := readLog(path)
	latest := map[string]syncEvent{}
	old := time.Now().Add(-playEventMaxAge)
	for _, e := range events {
		if e.Op == "listen" && e.T.Before(old) {
			continue
		}
		latest[eventKey(e)] = e
	}
	keep := make([]syncEvent, 0, len(latest))
	for _, e := range latest {
		keep = append(keep, e)
	}
	sort.Slice(keep, func(i, j int) bool { return keep[i].T.Before(keep[j].T) })
	var b strings.Builder
	for _, e := range keep {
		line, _ := json.Marshal(e)
		b.Write(line)
		b.WriteByte('\n')
	}
	_ = store.WriteFileAtomic(path, []byte(b.String()), 0o600)
}

func eventKey(e syncEvent) string {
	switch e.Op {
	case "playlist", "playlist_delete":
		if e.Playlist != nil {
			return "pl:" + e.Playlist.ID
		}
	case "play":
		if e.Ref != nil {
			return "play:" + e.Ref.key()
		}
	case "listen": // every listen is its own
		return "listen:" + e.Dev + ":" + e.T.Format(time.RFC3339Nano)
	case "history", "private", "accent":
		return e.Op
	case "source":
		return "source:" + e.Hash
	case "yt_follow":
		if e.Artist != nil {
			return "ytf:" + e.Artist.ID
		}
	case "alias":
		return "alias:" + e.Old
	case "idx_used":
		if e.IdxArtist != nil {
			return "idx:artist:" + e.IdxArtist.ID
		}
		if e.IdxAlbum != nil {
			return "idx:album:" + e.IdxAlbum.ID
		}
	}
	return "like:" + e.Hash
}

func readLog(path string) []syncEvent {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []syncEvent
	sc := bufio.NewScanner(io.LimitReader(f, 8<<20))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		var e syncEvent
		if json.Unmarshal(sc.Bytes(), &e) == nil && !e.T.IsZero() {
			out = append(out, e)
		}
	}
	return out
}

// SyncLibrary indexes files other devices put in the shared folder and applies their
// likes and playlists. It is cheap when nothing changed.
func (n *Node) SyncLibrary(ctx context.Context) (adopted int, err error) {
	if n.sharedDir() == "" {
		return 0, nil
	}
	// One at a time: the sync loop, Settings and a library just moved into Sol Drive can ask
	// together, and two scans at once would each add the same new file.
	n.syncRun.Lock()
	defer n.syncRun.Unlock()
	n.shareSources()
	adopted, err = n.AdoptLibraryFolder(ctx)
	n.backfillShared()
	n.backfillShared2()
	n.applyShared()
	n.shareDeviceMeta(ctx)
	s := n.libsync()
	s.mu.Lock()
	s.synced = n.now().UTC()
	s.mu.Unlock()
	return adopted, err
}

func (n *Node) applyShared() {
	dir := n.sharedDir()
	if dir == "" {
		return
	}
	s := n.libsync()
	n.learnAliases(dir)
	paths, _ := filepath.Glob(filepath.Join(dir, "*.jsonl"))
	latest := map[string]syncEvent{}
	for _, p := range paths {
		for _, e := range readLog(p) {
			k := eventKey(e)
			if old, ok := latest[k]; !ok || e.T.After(old.T) || e.T.Equal(old.T) && e.Dev > old.Dev {
				latest[k] = e
			}
		}
	}
	s.mu.Lock()
	var fresh []syncEvent
	for k, e := range latest {
		if e.Dev == s.dev || !e.T.After(s.applied[k]) {
			continue
		}
		s.applied[k] = e.T
		fresh = append(fresh, e)
	}
	s.mu.Unlock()
	defer func() { n.applyListens(dir, n.hashIndex()) }()
	if len(fresh) == 0 {
		return
	}
	sort.Slice(fresh, func(i, j int) bool { return fresh[i].T.Before(fresh[j].T) })
	n.applyIndexUsed(fresh)
	n.applyAppearance(fresh)
	// Likes on files. A like whose song hasn't reached this device yet (Sol copies the small
	// log before the song) waits and is tried again at the next sync.
	byHash := n.hashIndex()
	var waiting []syncEvent
	lf := n.folder()
	lf.mu.Lock()
	changed := false
	at := map[string]int{}
	for i := range lf.local {
		at[lf.local[i].ID] = i
	}
	for _, e := range fresh {
		if e.Op != "like" {
			continue
		}
		i, ok := at[byHash[e.Hash]]
		if !ok {
			waiting = append(waiting, e)
			continue
		}
		if lt := &lf.local[i]; e.T.After(lt.LikedAt) {
			lt.Liked, lt.LikedAt, changed = e.Liked, e.T, true
		}
	}
	if changed {
		_ = store.SaveJSON(n.path("local.json"), lf.local)
	}
	lf.mu.Unlock()
	waiting = append(waiting, n.applyListening(fresh, byHash)...)
	defer func() {
		if len(waiting) == 0 {
			return
		}
		s.mu.Lock()
		for _, e := range waiting {
			delete(s.applied, eventKey(e))
		}
		s.mu.Unlock()
	}()
	// Playlists, newest version wins.
	me := n.key.ID()
	n.mu.Lock()
	defer n.mu.Unlock()
	pchanged := false
	for _, e := range fresh {
		if e.Playlist == nil {
			continue
		}
		idx := -1
		for i, p := range n.playlists {
			if p.ID == e.Playlist.ID {
				idx = i
			}
		}
		if idx >= 0 && e.T.Before(n.playlists[idx].Updated) || idx >= 0 && e.T.Equal(n.playlists[idx].Updated) && e.Op == "playlist_delete" {
			continue
		}
		if e.Op == "playlist_delete" {
			if idx >= 0 {
				n.playlists = append(n.playlists[:idx:idx], n.playlists[idx+1:]...)
				pchanged = true
			}
			continue
		}
		var tracks []PlaylistTrack
		missing := false
		for _, r := range e.Playlist.Tracks {
			switch {
			case r.Hash != "" && byHash[r.Hash] != "":
				tracks = append(tracks, PlaylistTrack{Artist: me, Track: byHash[r.Hash]})
			case r.Artist != "" && r.Track != "":
				tracks = append(tracks, PlaylistTrack{Artist: r.Artist, Track: r.Track})
			default:
				missing = true
			}
		}
		if missing {
			// Some of its songs haven't reached this device: what is here now, the rest when
			// they come.
			waiting = append(waiting, e)
			if idx >= 0 && slices.Equal(n.playlists[idx].Tracks, tracks) {
				continue
			}
		}
		if len(tracks) > 100 {
			tracks = tracks[:100]
		}
		if !mbIDLike(e.Playlist.ID) || record.ValidateText("playlist name", e.Playlist.Name, 1, 80, false) != nil {
			continue
		}
		p := Playlist{ID: e.Playlist.ID, Name: e.Playlist.Name, Tracks: tracks, Updated: e.T}
		if idx >= 0 {
			p.Revision = n.playlists[idx].Revision + 1
			n.playlists[idx] = p
		} else if len(n.playlists) < 50 {
			p.Revision = 1
			n.playlists = append(n.playlists, p)
		}
		pchanged = true
	}
	if pchanged {
		_ = store.SaveJSON(n.path("playlists.json"), n.playlists)
	}
}

// mbIDLike accepts the IDs Ares makes for playlists (record track IDs).
func mbIDLike(id string) bool {
	return record.ValidTrackID(id)
}

// sharePlaylistLocked tells other devices about a playlist's new version. Callers hold
// n.mu, so the work happens on its own goroutine, after the caller lets go.
func (n *Node) sharePlaylistLocked(p Playlist, deleted bool) {
	p.Tracks = append([]PlaylistTrack(nil), p.Tracks...)
	if p.Updated.IsZero() {
		p.Updated = n.now().UTC()
	}
	go n.sharePlaylist(p, deleted)
}

func (n *Node) sharePlaylist(p Playlist, deleted bool) {
	if n.sharedDir() == "" {
		return
	}
	me := n.key.ID()
	hashes := map[string]string{}
	lf := n.folder()
	lf.mu.Lock()
	for _, lt := range lf.local {
		hashes[lt.ID] = lt.Hash
	}
	lf.mu.Unlock()
	sp := &syncPlaylist{ID: p.ID, Name: p.Name, Tracks: []syncRef{}}
	for _, t := range p.Tracks {
		if t.Artist == me && hashes[t.Track] != "" {
			sp.Tracks = append(sp.Tracks, syncRef{Hash: hashes[t.Track]})
		} else if t.Artist != me {
			sp.Tracks = append(sp.Tracks, syncRef{Artist: t.Artist, Track: t.Track})
		}
	}
	op := "playlist"
	if deleted {
		op = "playlist_delete"
	}
	n.share(syncEvent{Op: op, Playlist: sp, T: p.Updated})
}

// shareSources tells the other devices where each saved YouTube song's file came from, once.
func (n *Node) shareSources() { n.shareSourcesIn(n.sharedDir()) }

func (n *Node) shareSourcesIn(dir string) {
	if dir == "" {
		return
	}
	s := n.libsync()
	told := map[string]bool{}
	for _, e := range readLog(filepath.Join(dir, s.dev+".jsonl")) {
		if e.Op == "source" {
			told[e.Hash] = true
		}
	}
	for _, lt := range n.Locals() {
		if strings.HasPrefix(lt.Source, "youtube:") && !told[lt.Hash] {
			n.shareIn(dir, syncEvent{Op: "source", Hash: lt.Hash, Source: lt.Source})
			told[lt.Hash] = true
		}
	}
}

// sharedSources maps file hashes to the source any device said they came from.
func (n *Node) sharedSources() map[string]string {
	out := map[string]string{}
	dir := n.sharedDir()
	if dir == "" {
		return out
	}
	paths, _ := filepath.Glob(filepath.Join(dir, "*.jsonl"))
	for _, p := range paths {
		for _, e := range readLog(p) {
			if e.Op == "source" && strings.HasPrefix(e.Source, "youtube:") && e.Hash != "" {
				out[e.Hash] = e.Source
			}
		}
	}
	return out
}

// rehashChanged takes the hash again of saved files changed in place since they were indexed
// (a new size or modification time), so the song plays, syncs and offloads as what is on
// disk now. It keeps the song's place, like and ID; a like follows it to the new content.
func (n *Node) rehashChanged(root string) {
	lf := n.folder()
	lf.mu.Lock()
	type stale struct {
		i         int
		path, old string
	}
	var todo []stale
	marked := false
	for i := range lf.local {
		lt := &lf.local[i]
		info, err := os.Stat(filepath.Join(root, lt.Path))
		if err != nil || !info.Mode().IsRegular() {
			continue // offloaded, or not here yet
		}
		mod := info.ModTime().UnixNano()
		switch {
		case info.Size() != lt.Size || lt.Mod != 0 && mod != lt.Mod:
			todo = append(todo, stale{i, filepath.Join(root, lt.Path), lt.Hash})
		case lt.Mod == 0:
			lt.Mod, marked = mod, true
		}
	}
	lf.mu.Unlock()
	var likes []string
	var moved [][2]string // old hash, new hash
	for _, st := range todo {
		info, err := os.Stat(st.path)
		if err != nil {
			continue
		}
		hash, size, err := hashFile(st.path)
		if err != nil {
			continue
		}
		head := make([]byte, 64)
		f, err := os.Open(st.path)
		if err != nil {
			continue
		}
		nr, _ := io.ReadFull(f, head)
		f.Close()
		typ, err := media.SniffAudio(head[:nr])
		if err != nil {
			continue
		}
		quality, _ := inspectFile(st.path, typ, size)
		// Labels inside the file win: a song renamed on another device comes back renamed.
		var tags media.MP4Tags
		if typ == "audio/mp4" && size <= 64<<20 {
			if data, err := os.ReadFile(st.path); err == nil {
				tags, _ = media.ReadMP4Tags(data)
			}
		}
		lf.mu.Lock()
		if st.i < len(lf.local) && lf.local[st.i].Hash == st.old {
			lt := &lf.local[st.i]
			lt.Hash, lt.Size, lt.Type, lt.Mod = hash, size, typ, info.ModTime().UnixNano()
			// A timestamp-only sync must not undo library edits. A changed
			// file whose tags just split our existing title is ambiguous,
			// so retain the complete title until the listener decides.
			if hash != st.old && strings.TrimSpace(tags.Title) != "" && !splitPair(lt.Title, tags.Artist, tags.Title) && !lt.LabelsEdited &&
				!(lt.Subtitle != "" && splitMovement(lt.Title, lt.Subtitle, tags.Artist, tags.Title)) {
				lt.Title = clip(strings.TrimSpace(tags.Title), 200)
				lt.Artist = firstNonEmpty(clip(tags.Artist, 120), lt.Artist)
				lt.Subtitle = ""
				lt.repairMovement(nil)
			}
			if quality.Duration > 0 {
				lt.Quality, lt.DurationMS = quality, quality.Duration
			}
			if lt.Liked && hash != st.old {
				likes = append(likes, hash)
			}
			if hash != st.old {
				moved = append(moved, [2]string{st.old, hash})
			}
			marked = true
		}
		lf.mu.Unlock()
	}
	if marked {
		lf.mu.Lock()
		_ = store.SaveJSON(n.path("local.json"), lf.local)
		lf.mu.Unlock()
	}
	for _, a := range moved {
		if n.addHashAlias(a[0], a[1]) {
			n.share(syncEvent{Op: "alias", Old: a[0], Hash: a[1]})
		}
	}
	for _, h := range likes {
		n.share(syncEvent{Op: "like", Hash: h, Liked: true, T: n.now().UTC()})
	}
}

// Recognize only the exact pairs inferred by old scans, never partial
// matches, explicit edits or uploads. A tagged number need not occur in
// the filename. Version 0.1.59 also took Artist - Album/CD 1 literally.
func legacyLabels(lt LocalTrack) bool {
	if lt.Upload || lt.LabelsEdited || lt.Artist == "" || lt.Title == "" {
		return false
	}
	name := strings.TrimPrefix(sidecarStem(filepath.Base(lt.Path)), "NA ")
	return splitPair(name, lt.Artist, lt.Title) || legacyDisc(lt)
}

func legacyDisc(lt LocalTrack) bool {
	d := filepath.Dir(lt.Path)
	return discFolder.MatchString(lt.Album) && filepath.Base(d) == lt.Album &&
		filepath.Dir(d) == lt.Artist && creditSeparator.MatchString(lt.Artist)
}

// AdoptLibraryFolder indexes audio files in the library folder that this device has not
// seen yet, where they are: files another device saved and Sol Drive copied here, or files
// someone dropped in by hand. Nothing is moved, copied or deleted.
func (n *Node) AdoptLibraryFolder(ctx context.Context) (int, error) {
	n.adoptRun.Lock() // two scans at once would each add the same new file
	defer n.adoptRun.Unlock()
	root := n.LibraryDir()
	if _, err := os.Stat(root); err != nil {
		return 0, nil
	}
	lf := n.folder()
	lf.mu.Lock()
	known := make(map[string]bool, len(lf.local))
	candidates := map[string]LocalTrack{}
	hashes := make(map[string]bool, len(lf.local))
	for _, lt := range lf.local {
		known[filepath.ToSlash(lt.Path)] = true
		if legacyLabels(lt) {
			candidates[filepath.ToSlash(lt.Path)] = lt
		}
		hashes[lt.Hash] = true
	}
	lf.mu.Unlock()
	n.rehashChanged(root)
	// What other devices said their files came from, so the same song saved on two devices
	// (two different files of one YouTube video) shows once.
	srcOf := n.sharedSources()
	have := map[string]bool{}
	for _, lt := range n.Locals() {
		if lt.Source != "" {
			have[lt.Source] = true
		}
		for _, a := range lt.Aliases {
			have[a] = true
		}
	}
	repairs := map[string]fileLabels{}
	var files []string
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		name := d.Name()
		if p != root && strings.HasPrefix(name, ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() || !d.Type().IsRegular() || isSidecar(p) || strings.HasSuffix(strings.ToLower(name), ".part") {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		if lt, ok := candidates[filepath.ToSlash(rel)]; ok && ctx.Err() == nil {
			title, artist, _, _ := guessLabels(root, p, lt.Type)
			if artist != lt.Artist && artist != "Unknown artist" && (title != lt.Title || legacyDisc(lt)) {
				l := readFileLabels(root, p, lt.Type)
				if l.title != lt.Title || l.artist != lt.Artist {
					if legacyDisc(lt) && l.title != lt.Title {
						return nil
					}
					repairs[lt.ID] = l
				}
			}
		}
		if !known[filepath.ToSlash(rel)] && len(files) < 2000 {
			files = append(files, p)
		}
		return nil
	})
	if len(repairs) > 0 {
		lf.mu.Lock()
		updated := slices.Clone(lf.local)
		for i := range updated {
			lt := &updated[i]
			old := candidates[filepath.ToSlash(lt.Path)]
			if l, ok := repairs[lt.ID]; ok && old.ID == lt.ID && old.Hash == lt.Hash && legacyLabels(*lt) {
				lt.Title, lt.Artist = l.title, l.artist
				lt.repairMovement(nil)
				if discFolder.MatchString(lt.Album) && lt.Album == filepath.Base(filepath.Dir(lt.Path)) {
					lt.Album = l.album
				}
			}
		}
		err := store.SaveJSON(n.path("local.json"), updated)
		if err == nil {
			lf.local = updated
		}
		lf.mu.Unlock()
		if err != nil {
			return 0, err
		}
	}
	sort.Strings(files)
	c := n.Config()
	added := 0
	for _, p := range files {
		if ctx.Err() != nil {
			return added, ctx.Err()
		}
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		head := make([]byte, 64)
		nr, _ := io.ReadFull(f, head)
		f.Close()
		typ, err := media.SniffAudio(head[:nr])
		if err != nil || !keepFormatOK(c.KeepFormat, typ) {
			continue
		}
		hash, size, err := hashFile(p)
		if err != nil || hashes[hash] {
			continue
		}
		source := "Sol Drive"
		if src := srcOf[hash]; src != "" {
			if have[src] {
				continue // this library already has that song in its own file
			}
			source = src
		}
		lb := readFileLabels(root, p, typ)
		title, artist, album, number := lb.title, lb.artist, lb.album, lb.number
		quality, err := inspectFile(p, typ, size)
		if err != nil {
			continue
		}
		rel, _ := filepath.Rel(root, p)
		lt := LocalTrack{Artwork: n.storeCover(ctx, findCover(p, typ)), ID: record.NewTrackID(), Title: title, Artist: artist,
			Album: album, TrackNumber: number, AlbumArtist: lb.albumArtist, Year: lb.year, Path: rel, Hash: hash, Type: typ, Size: size, Quality: quality,
			DurationMS: quality.Duration, Source: source, Added: n.now().UTC()}
		lt.repairMovement(nil)
		lf.mu.Lock()
		if len(lf.local) < 20000 {
			lf.local = append(lf.local, lt)
			_ = store.SaveJSON(n.path("local.json"), lf.local)
			hashes[hash] = true
			if source != "Sol Drive" {
				have[source] = true
			}
			added++
		}
		lf.mu.Unlock()
	}
	return added, nil
}

// syncLoop keeps the library in step with the shared folder while the node runs.
func (n *Node) syncLoop(ctx context.Context, every time.Duration) {
	_, _ = n.SyncLibrary(ctx)
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			_, _ = n.SyncLibrary(ctx)
		}
	}
}
