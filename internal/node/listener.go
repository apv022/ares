package node

import (
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/apv022/ares/internal/listener"
	"github.com/apv022/sol/sdk/go/sol"
)

// A stream carries the HTTP requests of one connection from the phone, one after another:
// opening a Sol stream costs a round trip to the Anchor, so the phone keeps a few open
// (Dec 25: every request opened its own, and a tapped song waited on several). Never forward
// it back through Sol's private router, or trust caller headers inside the stream.
type singleStream struct {
	net.Conn
	accepted bool
}

func (s *singleStream) Accept() (net.Conn, error) {
	if s.accepted {
		return nil, net.ErrClosed
	}
	s.accepted = true
	return s.Conn, nil
}
func (s *singleStream) Addr() net.Addr { return s.LocalAddr() }
func (s *singleStream) Close() error   { return nil }

func (n *Node) acceptListener(w http.ResponseWriter, r *http.Request) {
	c := sol.CallerOf(r)
	if r.URL.Path != listener.Path || !c.Self || c.Device == "" || c.IsAgent() {
		http.Error(w, "Forbidden", 403)
		return
	}
	conn, _, err := sol.AcceptStream(w, r)
	if err != nil {
		return
	}
	n.serveListenerStream(conn)
}

// listenerIdle is how long the Anchor keeps a phone's stream open between requests; the
// phone lets its own go sooner (listener.idle), so it never sends on one being closed.
const listenerIdle = 90 * time.Second

func (n *Node) serveListenerStream(conn net.Conn) {
	srv := &http.Server{Handler: n.PrivateHandler(PrivateOptions{Listener: true}), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 45 * time.Second, WriteTimeout: 30 * time.Minute,
		IdleTimeout: listenerIdle}
	_ = srv.Serve(&singleStream{Conn: conn})
}

func listenerAction(name string, args []byte) bool {
	switch strings.TrimPrefix(name, "ares.") {
	case "home_listening", "yt_artist_find", "songs", "song_radio", "song_save", "song_stream", "song_prepare", "has_songs", "index_find", "yt_uploads", "yt_discography", "yt_follow", "yt_follows", "song_rename", "song_labels", "save_all", "save_runs", "save_retry", "save_stop", "sync_status", "song_report", "yt_search", "yt_album", "yt_artist", "index_search", "index_home", "index_artist", "index_album", "index_radio", "index_play", "play_log", "library", "history", "history_add", "history_set", "listening", "session_save", "session_handoff", "session_take", "start_time", "start_times", "lookups", "catalog_status", "lyrics_lrclib", "lyrics_offset", "accent_set", "private_session", "stats", "playlists", "playlist_make", "playlist_append", "playlist_edit", "playlist_remove", "playlist_save", "radio", "open", "search", "follow", "follows", "unfollow", "refresh", "like", "save", "unsave", "library_edit":
		return true
	case "lyrics", "set":
		var m map[string]json.RawMessage
		if json.Unmarshal(args, &m) != nil {
			return false
		}
		for key := range m {
			if name == "ares.lyrics" {
				if key != "artist" && key != "track" && key != "draft" {
					return false
				}
				continue
			}
			switch key {
			case "gapless", "crossfade_s", "normalize", "autoplay", "covers", "keep_played", "keep_format":
			default:
				return false
			}
		}
		return true
	}
	return false
}
