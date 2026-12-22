package node

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/apv022/ares/internal/record"
)

// Mode names. A node always plays and follows; the mode says which public listeners it runs.
const (
	ModeListener = "listener" // no public listener
	ModeCreator  = "creator"  // the media listener (my catalog and its media)
	ModeIndex    = "index"    // the index listener (search over opt-in records)
	ModeBoth     = "both"     // creator and index
)

// IndexRef is one index this node asks when searching.
type IndexRef struct {
	URL  string `json:"url"`
	Name string `json:"name,omitempty"`
	// Default marks an entry that came from the shipped default list. It carries no authority:
	// it is removable like any other and results from it are verified the same way.
	Default bool `json:"default,omitempty"`
}

// Config is the node's settings (config.json).
type Config struct {
	Mode string `json:"mode"`
	// MediaAddr and IndexAddr are the loopback addresses of the public listeners. They are
	// published to Tor by Sol's public onion services, never by Ares itself.
	MediaAddr string `json:"media_addr"`
	IndexAddr string `json:"index_addr"`
	// Discovery off means: no index is ever contacted; direct links and follows still work.
	Discovery bool       `json:"discovery"`
	Indexes   []IndexRef `json:"indexes"`
	// DefaultsSeeded records that the default list was offered once, so removing every default
	// index sticks across restarts.
	DefaultsSeeded bool   `json:"defaults_seeded"`
	TorSOCKS       string `json:"tor_socks"`
	AllowLocal     bool   `json:"allow_local"`
	AllowClearnet  bool   `json:"allow_clearnet"`
	CacheMB        int    `json:"cache_mb"`
	MaxUploadMB    int    `json:"max_upload_mb"`
	// KeepPlayed saves a verified copy of every played track in the library folder.
	KeepPlayed bool `json:"keep_played"`
	// KeepFormat is any or lossless (FLAC and WAV only), for kept and imported audio.
	KeepFormat string `json:"keep_format"`
	// LibraryDir overrides the library folder (default <data dir>/library).
	LibraryDir string `json:"library_dir,omitempty"`
	// TorrentRPC is a loopback Transmission RPC URL; empty means torrent lists are off.
	TorrentRPC  string `json:"torrent_rpc,omitempty"`
	TorrentUser string `json:"torrent_user,omitempty"`
	TorrentPass string `json:"torrent_pass,omitempty"`
	// TorrentPassSet is shown instead of the password.
	TorrentPassSet bool `json:"torrent_pass_set,omitempty"`
	// Downloader is an executable with yt-dlp's command-line syntax. It can only be set from the
	// local CLI (admin socket), never from the browser or Sol actions.
	Downloader string `json:"downloader,omitempty"`
	// Preserve old settings when saving config. No search program is executed.
	SearchSource string `json:"search_source,omitempty"`
	SearchKey    string `json:"search_key,omitempty"`
	// Playback preferences, shared by every device that opens this host.
	CrossfadeS int  `json:"crossfade_s"`
	Gapless    bool `json:"gapless"`
	Normalize  bool `json:"normalize"`
	Autoplay   bool `json:"autoplay"`
	// NoCovers stops fetching album covers for the music index from the Cover Art Archive.
	NoCovers bool `json:"no_covers,omitempty"`
}

func defaultConfig() Config {
	return Config{Mode: ModeListener, MediaAddr: "127.0.0.1:8791", IndexAddr: "127.0.0.1:8792", Discovery: true,
		TorSOCKS: "socks5h://127.0.0.1:9050", CacheMB: 512, MaxUploadMB: 200,
		KeepPlayed: true, KeepFormat: KeepAny, Gapless: true, Normalize: true, Autoplay: true}
}

func (c Config) creator() bool { return c.Mode == ModeCreator || c.Mode == ModeBoth }
func (c Config) index() bool   { return c.Mode == ModeIndex || c.Mode == ModeBoth }

func validMode(m string) bool {
	switch m {
	case ModeListener, ModeCreator, ModeIndex, ModeBoth:
		return true
	}
	return false
}

// DefaultIndexes is the shipped default index list. It is empty until an official index exists:
// Ares never invents an address. A build or a test may replace it (SetDefaultIndexes).
var defaultIndexes []IndexRef

// SetDefaultIndexes replaces the shipped default list (for packagers and tests). It only affects
// nodes that have not been seeded yet, and "reset defaults".
func SetDefaultIndexes(list []IndexRef) { defaultIndexes = append([]IndexRef(nil), list...) }

// ParseDefaultIndexes reads a JSON array of {"url","name"} objects.
func ParseDefaultIndexes(data []byte) ([]IndexRef, error) {
	var list []IndexRef
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, err
	}
	for i := range list {
		u, err := normalizeIndexURL(list[i].URL)
		if err != nil {
			return nil, err
		}
		list[i].URL, list[i].Default = u, true
	}
	return list, nil
}

func normalizeIndexURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	raw = record.NormalizeEndpoint(raw)
	if err := record.ValidateEndpoint(raw); err != nil {
		return "", fmt.Errorf("bad index address: %w", err)
	}
	return raw, nil
}
