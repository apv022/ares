// Package node is an Ares node: the creator's drafts and published catalog, follows and library,
// Discover, the optional index, and the HTTP surfaces (the private app, the public media
// listener and the public index listener).
//
// Invariants:
//   - Private and public are separate listeners. The media listener answers only GET and HEAD
//     for the published catalog and the media it names; drafts, uploads, settings and keys are
//     reachable only through the private handler, which Sol (or the standalone session) guards.
//   - Publishing is atomic: drafts never change what the public sees until Publish signs a new
//     catalog and saves it in one write.
//   - Records from anyone else are verified on arrival and kept only if newer than what this node
//     already knows for that artist (follows, cache and index alike), so replays never win.
//   - Follows are keyed by artist key, never by URL.
package node

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/apv022/ares/internal/netx"
	"github.com/apv022/ares/internal/record"
	"github.com/apv022/ares/internal/store"
	"github.com/apv022/sol/sdk/go/sol"
)

// Options configures Open.
type Options struct {
	Bundled string
	// PythonHome is where the Android build unpacks the interpreter's modules; with it,
	// Bundled is the Android launcher. HelperEnv adds environment entries for the helper.
	PythonHome string
	HelperEnv  []string
	// JSRuntime is a QuickJS command line for yt-dlp's YouTube challenge solver.
	JSRuntime string
	// Place names where this Ares runs, for people ("this phone"). Empty means the Sol
	// device's name, or the computer's host name outside Sol.
	Place string
	// Dir is the node's private data directory (0700).
	Dir string
	// Sol is the Sol API when Ares runs as a Sol app; nil when standalone.
	Sol sol.API
	// Logf logs; never passed secrets or request bodies.
	Logf func(format string, args ...any)
	// Now is the clock (tests).
	Now func() time.Time
}

// Node is one Ares node.
type Node struct {
	songs    songSession
	starts   startTimes    // tapped songs' start times (starttime.go)
	prep     prepState     // songs made ready before they're tapped (prepare.go)
	catalog  catalogState  // the Anchor's music catalog (catalog.go)
	fastJS   string        // "node:/usr/bin/node" when the host has a faster runtime than QuickJS (fastjs.go; under starts.mu)
	warmedAt time.Time     // when yt-dlp's cache was last warmed (under starts.mu)
	saveAll  saveAllRuns   // whole albums saved in one tap (saveall.go)
	ytFollow ytFollowState // followed YouTube Music artists' new releases (ytartists.go)
	bundled  string
	mb       mbState
	// pythonHome and helperEnv run the bundled helper on Android.
	pythonHome string
	helperEnv  []string
	jsRuntime  string
	place      string
	placeMu    sync.Mutex
	dir        string
	sol        sol.API
	logf       func(string, ...any)
	now        func() time.Time
	blobs      store.Blobs
	cache      store.Disk // verified copies of other artists' media and artwork

	mu        sync.Mutex
	cfg       Config
	key       *record.Key
	creator   Creator
	follows   map[string]*Follow
	library   []LibraryItem
	playlists []Playlist
	records   map[string]*cachedRecord
	bad       map[string]time.Time // media hashes that failed verification
	hosted    *record.Verified     // newest catalog of mine seen on my Sol feed (another device published)
	index     *Index
	fetching  map[string]chan struct{}
	// bg counts background keeps, so tests and shutdown can wait for them.
	bg       sync.WaitGroup
	libOnce  sync.Once
	syncOnce sync.Once
	// ytmURL replaces YouTube Music's API address (tests point it at a fake or nowhere).
	ytmURL string
	// lrclibURL replaces LRCLIB's address (tests point it at a fake); lrclib spaces requests.
	lrclibURL string
	lrclib    lrclibGate
	// anchorClose ends this computer's bridge to the Anchor's Ares (OpenAnchor); anchorView,
	// while set, gets the page's requests, so the page on Ares's own address is the Anchor's.
	anchorMu    sync.Mutex
	anchorClose func()
	anchorView  http.Handler
	// aliases maps a song's old file hashes to its newest (hashalias.go).
	aliases hashAliases
	// artistPics are Home's artist pictures from YouTube Music (homelisten.go).
	artistPics artistPictures
	// thumbFake stands in for fetching YouTube pictures in tests (no network there).
	thumbFake func(raw string) ([]byte, error)
	// lyricsGap spaces out the one-time lyrics pass for songs saved before 0.1.43.
	lyricsGap time.Duration
	sync      *librarySync
	lib       *libraryFolder
	torrents  *torrentState
	downloads downloadState

	client   *http.Client
	stopping context.CancelFunc
	// runCtx ends with Stop; syncStarted keeps one library sync loop.
	runCtx      context.Context
	syncStarted atomic.Bool
	syncRun     sync.Mutex // one SyncLibrary at a time
	adoptRun    sync.Mutex // one AdoptLibraryFolder at a time
	// audioSources, when set (tests), replace the default sources (yt-dlp).
	audioSources []audioSource
	onConfig     func() // called after settings change (restarts listeners)
	lst          *listeners
	wg           sync.WaitGroup
}

// Open loads (or creates) a node in opts.Dir.
func Open(opts Options) (*Node, error) {
	if opts.Dir == "" {
		return nil, errors.New("node: no data directory")
	}
	if err := os.MkdirAll(opts.Dir, 0o700); err != nil {
		return nil, err
	}
	_ = os.Chmod(opts.Dir, 0o700)
	n := &Node{bundled: opts.Bundled, pythonHome: opts.PythonHome, helperEnv: opts.HelperEnv, jsRuntime: opts.JSRuntime, place: opts.Place, dir: opts.Dir, sol: opts.Sol, logf: opts.Logf, now: opts.Now,
		follows: map[string]*Follow{}, records: map[string]*cachedRecord{}, bad: map[string]time.Time{},
		fetching: map[string]chan struct{}{}, lyricsGap: 5 * time.Second}
	if n.logf == nil {
		n.logf = log.Printf
	}
	if n.now == nil {
		n.now = time.Now
	}
	n.cache = store.Disk{Dir: filepath.Join(n.dir, "cache", "media")}
	if n.sol != nil {
		n.blobs = store.SolBlobs{API: n.sol}
	} else {
		n.blobs = store.Disk{Dir: filepath.Join(n.dir, "media")}
	}
	n.cfg = defaultConfig()
	if err := store.LoadJSON(n.path("config.json"), &n.cfg); err != nil {
		return nil, fmt.Errorf("config.json: %w", err)
	}
	if !validMode(n.cfg.Mode) {
		n.cfg.Mode = ModeListener
	}
	if !n.cfg.DefaultsSeeded {
		n.cfg.Indexes = append(n.cfg.Indexes, defaultIndexes...)
		n.cfg.DefaultsSeeded = true
		if err := store.SaveJSON(n.path("config.json"), n.cfg); err != nil {
			return nil, err
		}
	}
	if err := n.loadKey(); err != nil {
		return nil, err
	}
	for name, v := range map[string]any{"creator.json": &n.creator, "follows.json": &n.follows,
		"library.json": &n.library, "playlists.json": &n.playlists, "cache/records.json": &n.records} {
		if err := store.LoadJSON(n.path(name), v); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
	}
	if n.creator.Catalog == "" {
		n.creator.Catalog = record.NewCatalogID()
		if err := n.saveCreator(); err != nil {
			return nil, err
		}
	}
	idx, err := openIndex(filepath.Join(n.dir, "index"), n.now, n.logf)
	if err != nil {
		return nil, err
	}
	n.index = idx
	n.client = n.policy().Client(60 * time.Second)
	return n, nil
}

func (n *Node) path(name string) string { return filepath.Join(n.dir, name) }

// policy returns the network policy from the current config. Callers hold n.mu or read once.
func (n *Node) policy() netx.Policy {
	return netx.Policy{TorSOCKS: n.cfg.TorSOCKS, AllowLocal: n.cfg.AllowLocal, AllowClearnet: n.cfg.AllowClearnet}
}

func (n *Node) currentPolicy() (netx.Policy, *http.Client) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.policy(), n.client
}

func (n *Node) saveConfig() error {
	n.client = n.policy().Client(60 * time.Second)
	return store.SaveJSON(n.path("config.json"), n.cfg)
}
func (n *Node) saveCreator() error { return store.SaveJSON(n.path("creator.json"), n.creator) }
func (n *Node) saveFollows() error { return store.SaveJSON(n.path("follows.json"), n.follows) }
func (n *Node) saveLibrary() error { return store.SaveJSON(n.path("library.json"), n.library) }
func (n *Node) saveRecords() error { return store.SaveJSON(n.path("cache/records.json"), n.records) }

// Config returns a copy of the settings.
func (n *Node) Config() Config {
	n.mu.Lock()
	defer n.mu.Unlock()
	c := n.cfg
	c.Indexes = append([]IndexRef(nil), n.cfg.Indexes...)
	c.TorrentPassSet, c.TorrentPass = c.TorrentPass != "", ""
	if c.KeepFormat == "" {
		c.KeepFormat = KeepAny
	}
	return c
}

// ArtistID returns this node's artist key ID.
func (n *Node) ArtistID() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.key.ID()
}

// keyFile is the on-disk form of the artist key.
type keyFile struct {
	Type   string `json:"type"`
	V      int    `json:"v"`
	Artist string `json:"artist"`
	Seed   string `json:"seed"`
}

func (n *Node) keyPath() string { return n.path(filepath.Join("keys", "artist.json")) }

func (n *Node) loadKey() error {
	b, err := os.ReadFile(n.keyPath())
	if errors.Is(err, os.ErrNotExist) {
		k, err := record.NewKey()
		if err != nil {
			return err
		}
		n.key = k
		return n.writeKey(n.keyPath(), k, false)
	}
	if err != nil {
		return err
	}
	k, err := parseKeyFile(b)
	if err != nil {
		return err
	}
	n.key = k
	return nil
}

func parseKeyFile(b []byte) (*record.Key, error) {
	var kf keyFile
	if err := json.Unmarshal(b, &kf); err != nil || kf.Type != "ares-artist-key" || kf.V != 1 {
		return nil, errors.New("not an Ares artist key file")
	}
	seed, err := base64.StdEncoding.DecodeString(kf.Seed)
	if err != nil {
		return nil, errors.New("not an Ares artist key file")
	}
	k, err := record.KeyFromSeed(seed)
	if err != nil {
		return nil, err
	}
	if k.ID() != kf.Artist {
		return nil, errors.New("key file artist does not match its key")
	}
	return k, nil
}

func (n *Node) writeKey(path string, k *record.Key, exclusive bool) error {
	kf := keyFile{Type: "ares-artist-key", V: 1, Artist: k.ID(), Seed: base64.StdEncoding.EncodeToString(k.Seed())}
	b, _ := json.MarshalIndent(kf, "", "  ")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if exclusive {
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		if _, err := f.Write(append(b, '\n')); err != nil {
			f.Close()
			return err
		}
		return f.Close()
	}
	return store.WriteFileAtomic(path, append(b, '\n'), 0o600)
}

// Start runs background work: index peer sync and the Sol feed watcher. Stop ends it.
func (n *Node) Start(ctx context.Context) {
	ctx, cancel := context.WithCancel(ctx)
	n.stopping, n.runCtx = cancel, ctx
	n.wg.Add(1)
	go func() { defer n.wg.Done(); n.runPeers(ctx) }()
	n.wg.Add(1)
	go func() { defer n.wg.Done(); n.runTorrentWatch(ctx) }()
	if n.sol != nil {
		n.wg.Add(1)
		go func() { defer n.wg.Done(); n.watchSolFeed(ctx) }()
	}
	if n.sol != nil && !n.libraryInSolDrive() {
		// An Ares from before shared libraries keeps its songs in its own folder. Under Sol,
		// copy them into Sol Drive once, so every device has one library without a trip to
		// Settings. Nothing is moved or deleted; a failure leaves the library where it was.
		n.wg.Add(1)
		go func() {
			defer n.wg.Done()
			if _, err := os.Stat(n.path("auto-shared")); err == nil {
				return
			}
			if _, err := n.ShareLibrary(ctx); err != nil {
				n.logf("ares: library not moved into Sol Drive: %v", err)
				return
			}
			_ = os.WriteFile(n.path("auto-shared"), []byte(n.now().UTC().Format(time.RFC3339)+"\n"), 0o600)
		}()
	}
	n.wg.Add(1)
	go func() {
		defer n.wg.Done()
		n.FillLyrics(ctx)
		n.RetagFiles(ctx)
		n.RefetchCovers(ctx)
		n.timedLyricsLoop(ctx)
	}()
	n.wg.Add(1)
	go func() { defer n.wg.Done(); n.watchFollowed(ctx) }()
	n.StartLibrarySync(ctx)
	n.StartSeedFetch(ctx)
	n.StartCatalogFetch(ctx)
}

// libraryInSolDrive reports whether the library folder is inside Sol Drive, where every
// device sees it.
func (n *Node) libraryInSolDrive() bool {
	root := os.Getenv("SOL_FILES")
	if !filepath.IsAbs(root) {
		return true // nothing to move it to
	}
	rel, err := filepath.Rel(root, n.LibraryDir())
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// StartLibrarySync keeps this device's library in step with the shared Sol Drive folder
// (see librarysync.go) until ctx ends.
func (n *Node) StartLibrarySync(ctx context.Context) {
	if n.sharedDir() == "" || !n.syncStarted.CompareAndSwap(false, true) {
		return // not shared, or already running
	}
	if n.runCtx != nil {
		ctx = n.runCtx // stop with the node, whoever asked
	} else if n.stopping == nil { // called on its own, as phone-only mode does
		ctx, n.stopping = context.WithCancel(ctx)
	}
	n.wg.Add(1)
	// The others' changes show within half a minute of Sol bringing them.
	go func() { defer n.wg.Done(); n.syncLoop(ctx, 30*time.Second) }()
}

// Stop ends background work and waits for it.
func (n *Node) Stop() {
	if n.stopping != nil {
		n.stopping()
	}
	n.stopDownloads()
	n.wg.Wait()
}
