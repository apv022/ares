package node

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/apv022/ares/internal/media"
	"github.com/apv022/ares/internal/record"
	"github.com/apv022/ares/internal/store"
	"github.com/apv022/sol/sdk/go/sol"
)

// The music library folder: verified copies of what you play ("keep what you play") and audio
// imported from the incoming folder or a torrent client, laid out as
// Artist/Album/NN Title.ext. Unlike the media cache it is never evicted. It is private host
// state: nothing in it is published, sent to indexes or served on the public listeners.

const (
	maxImportFiles = 2000
	incomingName   = ".incoming"
)

// Keep formats.
const (
	KeepAny      = "any"
	KeepLossless = "lossless"
)

// KeptFile is a verified copy of a published track in the library folder.
type KeptFile struct {
	Quality media.Quality `json:"quality,omitzero"`
	Artist  string        `json:"artist"`
	Track   string        `json:"track"`
	Path    string        `json:"path"` // relative to the library folder
	Hash    string        `json:"hash"`
	Size    int64         `json:"size"`
	Kept    time.Time     `json:"kept"`
}

// LocalTrack is an audio file imported into the library folder from outside Ares (the incoming
// folder or a torrent). It has no artist key or signature: it is labelled from its tags or
// folder names, which are unverified.
type LocalTrack struct {
	Quality     media.Quality `json:"quality,omitzero"`
	ID          string        `json:"id"`
	Title       string        `json:"title"`
	Subtitle    string        `json:"subtitle,omitempty"`
	Artist      string        `json:"artist"`
	Album       string        `json:"album,omitempty"`
	TrackNumber int           `json:"track_number,omitempty"`
	// AlbumArtist files a compilation together ("Various Artists"); Year is its release year.
	AlbumArtist string `json:"album_artist,omitempty"`
	Year        int    `json:"year,omitempty"`
	// LabelsEdited protects a deliberate library choice from filename inference.
	LabelsEdited bool `json:"labels_edited,omitempty"`
	// Upload marks a song saved from the YouTube pill under the upload's own name.
	Upload     bool      `json:"upload,omitempty"`
	Path       string    `json:"path"`
	Hash       string    `json:"hash"`
	Type       string    `json:"type"`
	Size       int64     `json:"size"`
	DurationMS int64     `json:"duration_ms,omitempty"`
	Source     string    `json:"source,omitempty"`
	Added      time.Time `json:"added"`
	// Artwork is cover art found in or beside the file, kept as a square JPEG.
	Artwork *record.Media `json:"artwork,omitempty"`
	// Recording is the music index song (MusicBrainz recording ID) this file was saved for.
	Recording string `json:"recording,omitempty"`
	// Liked is the same private mark saved tracks carry.
	Liked   bool      `json:"liked,omitempty"`
	LikedAt time.Time `json:"liked_at,omitempty"`
	// Aliases are other sources ("youtube:<id>") that played as this saved file, such as
	// another upload of the same song. The app treats them as this song for its heart,
	// the playing mark and duplicates, so a like follows the song.
	Aliases []string `json:"aliases,omitempty"`
	// Mod is the file's modification time when its hash was taken, so a file changed in
	// place (retagged, replaced) is hashed again.
	Mod int64 `json:"mod,omitempty"`
}

// addAlias remembers that source plays as the saved file id.
func (n *Node) addAlias(id, source string) {
	lf := n.folder()
	lf.mu.Lock()
	defer lf.mu.Unlock()
	for i := range lf.local {
		lt := &lf.local[i]
		if lt.ID != id {
			continue
		}
		if lt.Source == source || slices.Contains(lt.Aliases, source) || len(lt.Aliases) >= 20 {
			return
		}
		lt.Aliases = append(lt.Aliases, source)
		if err := store.SaveJSON(n.path("local.json"), lf.local); err != nil {
			lt.Aliases = lt.Aliases[:len(lt.Aliases)-1]
			n.logf("ares: saving library: %v", err)
		}
		return
	}
}

// likeLocal sets the like mark on an imported file. ok is false when id is not one.
func (n *Node) likeLocal(id string, liked, dry bool) (*LibraryItem, bool, error) {
	lf := n.folder()
	lf.mu.Lock()
	defer lf.mu.Unlock()
	for i := range lf.local {
		lt := &lf.local[i]
		if lt.ID != id {
			continue
		}
		old := *lt
		updated := old
		updated.Liked, updated.LikedAt = liked, time.Time{}
		if liked {
			updated.LikedAt = n.now().UTC()
			if old.Liked {
				updated.LikedAt = old.LikedAt
			}
		}
		item := &LibraryItem{Artist: n.ArtistID(), Track: id, Title: updated.Title, Name: updated.Artist, Added: updated.Added,
			Album: updated.Album, TrackNumber: updated.TrackNumber, LocalImport: true, Liked: updated.Liked, LikedAt: updated.LikedAt}
		if dry {
			return item, true, nil
		}
		*lt = updated
		if err := store.SaveJSON(n.path("local.json"), lf.local); err != nil {
			*lt = old
			return nil, true, err
		}
		// Outside the folder lock: sharing reads settings, which take n.mu.
		go n.share(syncEvent{Op: "like", Hash: lt.Hash, Liked: liked, T: n.now().UTC()})
		return item, true, nil
	}
	return nil, false, nil
}

type libraryFolder struct {
	mu       sync.Mutex
	kept     map[string]*KeptFile // by media hash
	local    []LocalTrack
	inflight map[string]bool
	verified map[string]time.Time // kept paths whose bytes matched their hash, by mtime
	keepSem  chan struct{}
}

func (n *Node) folder() *libraryFolder {
	n.libOnce.Do(func() {
		lf := &libraryFolder{kept: map[string]*KeptFile{}, inflight: map[string]bool{},
			verified: map[string]time.Time{}, keepSem: make(chan struct{}, 1)}
		_ = store.LoadJSON(n.path("kept.json"), &lf.kept)
		n.loadLocalTracks(lf)
		if lf.kept == nil {
			lf.kept = map[string]*KeptFile{}
		}
		n.lib = lf
	})
	return n.lib
}

// LibraryDir is the music library folder. Under Sol it is always Sol Drive/Ares/Music, on
// every device, so all of a person's devices share one library (APV, Dec 23: "one folder,
// Sol Drive root, called Ares. That's it."). A folder chosen in an older version and the old
// "Areēs" spelling are not used any more; nothing in them is moved or deleted. Without Sol it
// is the configured folder, or the data folder's library.
func (n *Node) LibraryDir() string {
	if root := os.Getenv("SOL_FILES"); n.sol != nil && filepath.IsAbs(root) {
		return filepath.Join(root, "Ares", "Music")
	}
	if c := n.Config(); c.LibraryDir != "" {
		return c.LibraryDir
	}
	return filepath.Join(n.dir, "library")
}

var unsafeName = regexp.MustCompile(`[/\\:*?"<>|]`)

// pathPart makes one folder or file name safe on Linux, macOS, Windows and Android storage.
func pathPart(s, fallback string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) {
			return -1
		}
		return r
	}, s)
	s = unsafeName.ReplaceAllString(s, "_")
	s = strings.Trim(strings.TrimSpace(s), ". ")
	if r := []rune(s); len(r) > 80 {
		s = strings.TrimSpace(string(r[:80]))
	}
	if s == "" || s == "." || s == ".." {
		return fallback
	}
	return s
}

// libraryPath is Artist/Album/NN Title.ext, relative to the library folder.
func libraryPath(artist, album string, number int, title, typ string) string {
	name := pathPart(title, "Untitled")
	if number > 0 {
		name = fmt.Sprintf("%02d %s", number, name)
	}
	return filepath.Join(pathPart(artist, "Unknown artist"), pathPart(album, "Singles"), name+media.Extension(typ))
}

// Keep automatic SolDrive roots confined even if a synced folder is a symlink.
func openLibraryRoot(path string) (*os.Root, error) {
	drive := os.Getenv("SOL_FILES")
	if filepath.IsAbs(drive) {
		for _, name := range []string{"Ares"} {
			rel := filepath.Join(name, "Music")
			if path != filepath.Join(drive, rel) {
				continue
			}
			base, err := os.OpenRoot(drive)
			if err != nil {
				return nil, err
			}
			defer base.Close()
			if err = base.MkdirAll(rel, 0700); err != nil {
				return nil, err
			}
			return base.OpenRoot(rel)
		}
	}
	if err := os.MkdirAll(path, 0700); err != nil {
		return nil, err
	}
	return os.OpenRoot(path)
}

// placeFile moves or copies src to a free path under the library folder, never overwriting a
// different file. It returns the relative path used.
// linkFile makes a hard link; tests replace it to act like Android, which refuses links.
var linkFile = func(dir *os.Root, from, to string) error { return dir.Link(from, to) }

// noHardLinks is set once a link has been refused, so later files skip straight to the
// claim-and-rename way.
var noHardLinks atomic.Bool

func placeFile(root, rel, src string, move bool) (string, error) {
	if !filepath.IsLocal(rel) {
		return "", errors.New("invalid library path")
	}
	dir, err := openLibraryRoot(root)
	if err != nil {
		return "", err
	}
	defer dir.Close()
	if err := dir.MkdirAll(filepath.Dir(rel), 0700); err != nil {
		return "", err
	}
	in, err := os.Open(src)
	if err != nil {
		return "", err
	}
	defer in.Close()
	tmp := ".ares-" + record.NewTrackID() + ".part"
	out, err := dir.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", err
	}
	defer dir.Remove(tmp)
	_, err = io.Copy(out, in)
	if err == nil {
		err = out.Sync()
	}
	if e := out.Close(); err == nil {
		err = e
	}
	if err != nil {
		return "", err
	}
	ext := filepath.Ext(rel)
	for i := 1; i < 1000; i++ {
		cand := rel
		if i > 1 {
			cand = fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(rel, ext), i, ext)
		}
		// Link is atomic and unlike Rename cannot replace a competing writer's file.
		// Android doesn't let apps make hard links (SELinux), so there the name is claimed
		// with an exclusive create first and the file renamed over that empty claim.
		err := errors.ErrUnsupported
		if !noHardLinks.Load() {
			err = linkFile(dir, tmp, cand)
			if err != nil && !errors.Is(err, os.ErrExist) {
				noHardLinks.Store(true)
			}
		}
		if err != nil && !errors.Is(err, os.ErrExist) {
			var claim *os.File
			claim, err = dir.OpenFile(cand, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
			if err == nil {
				_ = claim.Close()
				if err = dir.Rename(tmp, cand); err != nil {
					_ = dir.Remove(cand)
					return "", err
				}
			}
		}
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		if move {
			in.Close()
			_ = os.Remove(src)
		}
		return cand, nil
	}
	return "", errors.New("too many files with the same name")
}

func inspectFile(path, typ string, size int64) (media.Quality, error) {
	f, err := os.Open(path)
	if err != nil {
		return media.Quality{}, err
	}
	defer f.Close()
	return media.Inspect(typ, f, size)
}

func hashFile(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	size, err := io.Copy(h, io.LimitReader(f, record.MaxMediaBytes+1))
	if err != nil {
		return "", 0, err
	}
	if size > record.MaxMediaBytes {
		return "", 0, errors.New("file too large")
	}
	return record.HashBytes(h.Sum(nil)), size, nil
}

func keepFormatOK(format, typ string) bool {
	return format != KeepLossless || typ == "audio/flac" || typ == "audio/wav"
}

// maybeKeep starts keeping a played track in the background when "keep what you play" is on.
func (n *Node) maybeKeep(artist, track string) {
	c := n.Config()
	if !c.KeepPlayed || artist == n.ArtistID() {
		return
	}
	n.bg.Add(1)
	go func() {
		defer n.bg.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
		defer cancel()
		if _, err := n.Keep(ctx, artist, track, false); err != nil && !errors.Is(err, errSkipped) {
			n.logf("ares: keep %s: %v", track, err)
		}
	}()
}

var errSkipped = errors.New("skipped")

// WaitBackground waits for background keeps to finish.
func (n *Node) WaitBackground() { n.bg.Wait() }

// Keep saves a verified copy of a published track in the library folder and the track in the
// Library. explicit is a listener's own request (Download), which ignores the automatic switch
// but still honours the format setting.
func (n *Node) Keep(ctx context.Context, artist, track string, explicit bool) (*KeptFile, error) {
	v, t, err := n.locate(artist, track)
	if err != nil {
		return nil, err
	}
	if artist == n.ArtistID() {
		return nil, fmt.Errorf("%w: your own source track", errSkipped)
	}
	c := n.Config()
	if !keepFormatOK(c.KeepFormat, t.Media.Type) {
		return nil, fmt.Errorf("%w: only lossless tracks are kept (Settings → Library)", errSkipped)
	}
	if t.Media.Size > int64(c.CacheMB)<<20 {
		return nil, sol.Errorf("too_large", "track exceeds this host's cache limit")
	}
	lf := n.folder()
	lf.mu.Lock()
	if k := lf.kept[t.Media.Hash]; k != nil {
		cp := *k
		lf.mu.Unlock()
		if _, err := os.Stat(filepath.Join(n.LibraryDir(), k.Path)); err == nil {
			return &cp, nil
		}
		lf.mu.Lock()
		delete(lf.kept, t.Media.Hash)
	}
	if lf.inflight[t.Media.Hash] {
		lf.mu.Unlock()
		return nil, fmt.Errorf("%w: already being kept", errSkipped)
	}
	lf.inflight[t.Media.Hash] = true
	lf.mu.Unlock()
	defer func() { lf.mu.Lock(); delete(lf.inflight, t.Media.Hash); lf.mu.Unlock() }()
	select {
	case lf.keepSem <- struct{}{}:
		defer func() { <-lf.keepSem }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	// Share the player's background download of the same file rather than racing it.
	if !n.cacheHasMedia(t.Media) {
		n.startFetch(v.Catalog, t.Media)
		n.WaitFetch(ctx, t.Media.Hash)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	if n.isBad(t.Media.Hash) || !n.cacheHasMedia(t.Media) {
		return nil, sol.Errorf("bad_media", "no verified copy to keep")
	}
	if _, err := n.SaveTrack(artist, track); err != nil && !strings.Contains(err.Error(), "private local") {
		return nil, err
	}
	album, number := "", 0
	n.mu.Lock()
	for _, it := range n.library {
		if it.Artist == artist && it.Track == track {
			album, number = it.Album, it.TrackNumber
		}
	}
	n.mu.Unlock()
	quality, err := inspectFile(n.cachePath(t.Media.Hash), t.Media.Type, t.Media.Size)
	if err != nil {
		return nil, err
	}
	rel, err := placeFile(n.LibraryDir(), libraryPath(v.Catalog.Name, album, number, t.Title, t.Media.Type), n.cachePath(t.Media.Hash), false)
	if err != nil {
		return nil, err
	}
	k := &KeptFile{Quality: quality, Artist: artist, Track: track, Path: rel, Hash: t.Media.Hash, Size: t.Media.Size, Kept: n.now().UTC()}
	lf.mu.Lock()
	lf.kept[t.Media.Hash] = k
	err = store.SaveJSON(n.path("kept.json"), lf.kept)
	lf.mu.Unlock()
	return k, err
}

// openKept opens the library copy of a track's media when its bytes still match the signed
// hash. It checks the hash once per file version.
func (n *Node) openKept(m record.Media) (*os.File, bool) {
	lf := n.folder()
	lf.mu.Lock()
	k := lf.kept[m.Hash]
	lf.mu.Unlock()
	if k == nil || k.Size != m.Size {
		return nil, false
	}
	p := filepath.Join(n.LibraryDir(), k.Path)
	info, err := os.Lstat(p)
	if err != nil || !info.Mode().IsRegular() || info.Size() != m.Size {
		return nil, false
	}
	lf.mu.Lock()
	ok := lf.verified[p].Equal(info.ModTime())
	lf.mu.Unlock()
	if !ok {
		if h, _, err := hashFile(p); err != nil || h != m.Hash {
			return nil, false
		}
		lf.mu.Lock()
		lf.verified[p] = info.ModTime()
		lf.mu.Unlock()
	}
	f, err := os.OpenInRoot(n.LibraryDir(), k.Path)
	if err != nil {
		return nil, false
	}
	return f, true
}

// keptPath returns where a track's media is kept, if it is.
func (n *Node) keptPath(hash string) string {
	lf := n.folder()
	lf.mu.Lock()
	defer lf.mu.Unlock()
	if k := lf.kept[hash]; k != nil {
		return k.Path
	}
	return ""
}

// Locals lists imported local tracks.
func (n *Node) Locals() []LocalTrack {
	lf := n.folder()
	lf.mu.Lock()
	defer lf.mu.Unlock()
	return append([]LocalTrack(nil), lf.local...)
}

func (n *Node) localByID(id string) *LocalTrack {
	lf := n.folder()
	lf.mu.Lock()
	defer lf.mu.Unlock()
	for i := range lf.local {
		if lf.local[i].ID == id {
			lt := lf.local[i]
			return &lt
		}
	}
	return nil
}

func (n *Node) localByHash(hash string) *LocalTrack {
	// A hash the song had before its file was rewritten (labels, cover) still finds it.
	cur := n.currentHash(hash)
	lf := n.folder()
	lf.mu.Lock()
	defer lf.mu.Unlock()
	for _, h := range []string{hash, cur} {
		for i := range lf.local {
			if lf.local[i].Hash == h {
				lt := lf.local[i]
				return &lt
			}
		}
	}
	return nil
}

// openLocal opens an imported file by hash, checking its size (the hash was checked on import).
func (n *Node) openLocal(hash string) (*os.File, *LocalTrack, error) {
	lt := n.localByHash(hash)
	if lt == nil {
		return nil, nil, sol.Errorf("not_found", "not in the library folder")
	}
	p := filepath.Join(n.LibraryDir(), lt.Path)
	info, err := os.Lstat(p)
	if err != nil || !info.Mode().IsRegular() || info.Size() != lt.Size {
		return nil, nil, sol.Errorf("not_found", "the file was moved or changed in the library folder")
	}
	f, err := os.OpenInRoot(n.LibraryDir(), lt.Path)
	return f, lt, err
}

// RemoveLocal forgets an imported track. The file stays in the library folder.
func (n *Node) RemoveLocal(id string) error {
	lf := n.folder()
	lf.mu.Lock()
	defer lf.mu.Unlock()
	for i := range lf.local {
		if lf.local[i].ID == id {
			lf.local = append(lf.local[:i], lf.local[i+1:]...)
			return store.SaveJSON(n.path("local.json"), lf.local)
		}
	}
	return sol.Errorf("not_found", "not in library")
}

var leadingNumber = regexp.MustCompile(`^\s*(\d{1,3})\s*[-._)\s]\s*(.+)$`)

// ImportResult says what an import did.
type ImportResult struct {
	Imported []LocalTrack `json:"imported"`
	Skipped  []string     `json:"skipped,omitempty"`
	// Existing lists library songs whose audio matched a file skipped as already there.
	Existing []LocalTrack `json:"existing,omitempty"`
}

// ImportFolder moves audio files from dir (the incoming folder or a finished torrent) into the
// library folder, organised by tags (FLAC) or folder and file names, and lists them in the
// Library. Files that are not audio, too large, duplicates or filtered by the format setting
// stay where they are. source names where they came from.
func (n *Node) ImportFolder(ctx context.Context, dir, source string) (*ImportResult, error) {

	root := n.LibraryDir()
	res := &ImportResult{Imported: []LocalTrack{}}
	c := n.Config()
	var files []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if source == "incoming folder" && p != dir && (p == filepath.Join(dir, "torrents") || p == filepath.Join(dir, "downloads")) {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type().IsRegular() && !strings.HasSuffix(strings.ToLower(d.Name()), ".part") && len(files) < maxImportFiles {
			files = append(files, p)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	for _, p := range files {
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		rel, _ := filepath.Rel(dir, p)
		skip := func(why string) { res.Skipped = append(res.Skipped, rel+": "+why) }
		f, err := os.Open(p)
		if err != nil {
			skip("unreadable")
			continue
		}
		head := make([]byte, 64)
		nr, _ := io.ReadFull(f, head)
		typ, err := media.SniffAudio(head[:nr])
		f.Close()
		if err != nil {
			if !isSidecar(p) {
				skip("not audio")
			}
			continue
		}
		if !keepFormatOK(c.KeepFormat, typ) {
			skip("not lossless (Settings → Library keeps lossless only)")
			continue
		}
		hash, size, err := hashFile(p)
		if err != nil {
			skip(err.Error())
			continue
		}
		if l := n.localByHash(hash); l != nil {
			res.Existing = append(res.Existing, *l)
			skip("already in the library")
			continue
		}
		if n.keptPath(hash) != "" {
			skip("already in the library")
			continue
		}
		lb := readFileLabels(dir, p, typ)
		title, artist, album, number := lb.title, lb.artist, lb.album, lb.number
		quality, err := inspectFile(p, typ, size)
		if err != nil {
			skip("unsupported audio or video container")
			continue
		}
		cover := n.storeCover(ctx, findCover(p, typ))
		placed, err := placeFile(root, libraryPath(lb.folderArtist(), album, number, title, typ), p, true)
		if err != nil {
			skip(err.Error())
			continue
		}
		if source == "incoming folder" {
			copyIncomingLyrics(root, p, placed)
		}
		lt := LocalTrack{Subtitle: lb.subtitle, Artwork: cover, ID: record.NewTrackID(), Title: title, Artist: artist, Album: album, TrackNumber: number, AlbumArtist: lb.albumArtist, Year: lb.year,
			Path: placed, Hash: hash, Type: typ, Size: size, Quality: quality, DurationMS: quality.Duration, Source: source, Added: n.now().UTC()}
		lf := n.folder()
		lf.mu.Lock()
		if len(lf.local) >= 20000 {
			lf.mu.Unlock()
			skip("the library holds at most 20000 imported files")
			continue
		}
		lf.local = append(lf.local, lt)
		err = store.SaveJSON(n.path("local.json"), lf.local)
		lf.mu.Unlock()
		if err != nil {
			return res, err
		}
		res.Imported = append(res.Imported, lt)
	}
	return res, nil
}

func firstNonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return strings.TrimSpace(a)
	}
	return b
}

var discFolder = regexp.MustCompile(`(?i)^(cd|disc|disk)[ _-]*[0-9]+$`)
var creditSeparator = regexp.MustCompile(` [-–—] `)

func splitCredit(name string) (string, string, bool) {
	loc := creditSeparator.FindStringIndex(name)
	if loc == nil {
		return "", "", false
	}
	a, t := strings.TrimSpace(name[:loc[0]]), strings.TrimSpace(name[loc[1]:])
	return a, t, a != "" && t != ""
}

// guessLabels reads "Artist - Album/NN Title.ext" style names. Unverified, like tags.
func guessLabels(root, p, typ string) (title, artist, album string, number int) {
	name := strings.TrimSuffix(filepath.Base(p), filepath.Ext(p))
	// yt-dlp style downloaders write "NA" for a field they don't know.
	name = strings.TrimPrefix(name, "NA ")
	if m := leadingNumber.FindStringSubmatch(name); m != nil {
		if v, err := strconv.Atoi(m[1]); err == nil && v > 0 && v < 1000 {
			number, name = v, m[2]
		}
	}
	title = strings.TrimSpace(name)
	// Ares itself writes Artist/Album/Title. Only infer a credit from
	// the basename when there is no specific artist, or it repeats that credit.
	if rel, err := filepath.Rel(root, p); err == nil && filepath.IsLocal(rel) {
		dirs := strings.Split(filepath.ToSlash(filepath.Dir(rel)), "/")
		if len(dirs) >= 2 && discFolder.MatchString(dirs[len(dirs)-1]) && (len(dirs) >= 3 || creditSeparator.MatchString(dirs[0])) {
			dirs = dirs[:len(dirs)-1]
		}
		switch {
		case len(dirs) >= 2:
			artist, album = dirs[len(dirs)-2], dirs[len(dirs)-1]
		case dirs[0] != ".":
			album = dirs[0]
			if a, al, ok := splitCredit(album); ok {
				artist, album = a, al
			}
		}
	}
	if album == "NA" {
		album = ""
	}
	compilation := false
	switch strings.ToLower(artist) {
	case "various artists", "various", "va", "compilations":
		compilation = true
		artist = ""
	case "na", "unknown artist", "music":
		artist = ""
	}
	if a, t, ok := splitCredit(title); ok {
		switch {
		case artist == "" && (number == 0 || compilation):
			artist, title = a, t
		case strings.EqualFold(a, artist):
			title = t
		}
	}
	if artist == "" {
		artist = "Unknown artist"
	}
	_ = typ
	return
}

// Keep a matching lyric file beside the actual destination (possibly
// shortened or numbered for a collision). Leave the original and any
// existing destination alone.
func copyIncomingLyrics(root, src, placed string) {
	p := sidecarStem(src) + ".lrc"
	info, err := os.Lstat(p)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 256<<10 {
		return
	}
	in, err := os.Open(p)
	if err != nil {
		return
	}
	defer in.Close()
	if st, err := in.Stat(); err != nil || !os.SameFile(info, st) {
		return
	}
	dir, err := openLibraryRoot(root)
	if err != nil {
		return
	}
	defer dir.Close()
	dst := sidecarStem(placed) + ".lrc"
	out, err := dir.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return
	}
	_, err = io.CopyN(out, in, info.Size())
	if out.Close() != nil || err != nil {
		_ = dir.Remove(dst)
	}
}

// ImportIncoming imports everything in the library's incoming folder.
func (n *Node) ImportIncoming(ctx context.Context) (*ImportResult, error) {
	dir := filepath.Join(n.LibraryDir(), incomingName)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	return n.ImportFolder(ctx, dir, "incoming folder")
}

// LibraryFolderInfo describes the folder for the UI and CLI.
func (n *Node) LibraryFolderInfo() map[string]any {
	lf := n.folder()
	lf.mu.Lock()
	kept, local := len(lf.kept), len(lf.local)
	lf.mu.Unlock()
	c := n.Config()
	return map[string]any{"dir": n.LibraryDir(), "incoming": filepath.Join(n.LibraryDir(), incomingName),
		"keep_played": c.KeepPlayed, "keep_format": c.KeepFormat, "kept": kept, "imported": local,
		"downloader":  firstNonEmpty(c.Downloader, n.bundled),
		"torrents_on": c.TorrentRPC != ""}
}

// ImportUpload files one audio file sent from the browser into the library folder. The name
// only guides labelling; it never chooses where the file is written.
func (n *Node) ImportUpload(ctx context.Context, body io.Reader, name string) (*ImportResult, error) {
	base := pathPart(strings.TrimSuffix(filepath.Base(strings.ReplaceAll(name, "\\", "/")), filepath.Ext(name)), "Untitled")
	dir := filepath.Join(n.dir, "uploads", record.NewTrackID())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	limit := int64(n.Config().MaxUploadMB) << 20
	f, err := os.CreateTemp(dir, ".upload-*")
	if err != nil {
		return nil, err
	}
	written, err := io.Copy(f, io.LimitReader(body, limit+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, err
	}
	if written > limit {
		return nil, sol.Errorf("too_large", "the file is larger than this host's upload limit")
	}
	head := make([]byte, 64)
	if r, err := os.Open(f.Name()); err == nil {
		k, _ := io.ReadFull(r, head)
		r.Close()
		head = head[:k]
	}
	typ, err := media.SniffAudio(head)
	if err != nil {
		return nil, sol.Errorf("bad_request", "that file is not audio Ares can play (FLAC, WAV, MP3, Ogg or M4A)")
	}
	if err := os.Rename(f.Name(), filepath.Join(dir, base+media.Extension(typ))); err != nil {
		return nil, err
	}
	res, err := n.ImportFolder(ctx, dir, "added in the browser")
	if err != nil {
		return nil, err
	}
	if len(res.Imported) == 0 {
		msg := "the file was not imported"
		if len(res.Skipped) > 0 {
			msg = res.Skipped[0]
		}
		return res, sol.Errorf("skipped", msg)
	}
	return res, nil
}
