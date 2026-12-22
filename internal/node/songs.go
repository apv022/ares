package node

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/apv022/ares/internal/netx"
	"github.com/apv022/ares/internal/record"
	"github.com/apv022/sol/sdk/go/sol"
)

// One foreground user operation. No persisted query, public record or background sync.
// The embedded mutex serialises downloads. Searches take their own lock, so a song
// can be saved while the next search runs; om guards offered.
type songSession struct {
	sync.Mutex
	search  sync.Mutex
	om      sync.Mutex
	offered map[string]time.Time
}

type song struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Artist string `json:"artist,omitempty"`
}

var songID = regexp.MustCompile("^[A-Za-z0-9_-]{11}$")

func (n *Node) songTool(ctx context.Context, dir string, args ...string) ([]byte, error) {
	if n.bundled == "" {
		return nil, sol.Errorf("not_configured", "YouTube Music needs a Linux x86-64 host with the bundled audio helper.")
	}
	proxy, closeProxy, err := netx.OpenImportProxy(ctx, record.NewTrackID(), false)
	if err != nil {
		return nil, sol.Errorf("source_failed", "Host network unavailable.")
	}
	defer closeProxy()
	base := []string{
		"--ignore-config", "--no-plugin-dirs", "--no-js-runtimes", "--no-cache-dir", "--no-warnings",
		"--fixup", "never", "--proxy", proxy, "--retries", "0", "--extractor-retries", "0", "--socket-timeout", "8",
	}
	cmd := n.audioCommand(ctx, n.bundled, append(base, args...)...)
	buf := limitedWriter{max: 1 << 20}
	cmd.Dir, cmd.Env, cmd.Stdout, cmd.WaitDelay = dir, n.importEnvironment(dir, proxy), &buf, 2*time.Second
	err = cmd.Run()
	if ctx.Err() != nil {
		return nil, sol.Errorf("source_failed", "YouTube Music timed out. Try again.")
	}
	if err != nil || buf.Len() >= buf.max {
		return nil, sol.Errorf("source_failed", "YouTube Music unavailable or no supported audio. Open in YouTube.")
	}
	return buf.Bytes(), nil
}

func (n *Node) searchSongs(ctx context.Context, q string) ([]song, error) {
	q = strings.TrimSpace(q)
	if q == "" || record.ValidateText("query", q, 1, maxQueryLen, false) != nil {
		return nil, sol.Errorf("bad_request", "Enter a song or artist.")
	}
	n.songs.search.Lock()
	defer n.songs.search.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	dir, err := os.MkdirTemp(n.dir, ".songs-")
	if err != nil {
		return nil, sol.Errorf("source_failed", "Host storage unavailable.")
	}
	defer os.RemoveAll(dir)
	data, err := n.songTool(ctx, dir, "--flat-playlist", "--skip-download", "--dump-single-json", "--playlist-end", "20", "--", "https://music.youtube.com/search?q="+url.QueryEscape(q)+"#songs")
	if err != nil {
		return nil, err
	}
	var page struct {
		Entries []struct{ ID, Title, Track, Artist, Uploader, Channel string }
	}
	if json.Unmarshal(data, &page) != nil || page.Entries == nil {
		return nil, sol.Errorf("source_failed", "No valid Songs response.")
	}
	now := n.now()
	n.songs.om.Lock()
	defer n.songs.om.Unlock()
	for id, expires := range n.songs.offered {
		if !now.Before(expires) {
			delete(n.songs.offered, id)
		}
	}
	if n.songs.offered == nil || len(n.songs.offered) > 2000 {
		n.songs.offered = make(map[string]time.Time)
	}
	seen := map[string]bool{}
	out := []song{}
	for _, e := range page.Entries {
		title := clip(firstSet(e.Track, e.Title), 200)
		if !songID.MatchString(e.ID) || seen[e.ID] || title == "" {
			continue
		}
		seen[e.ID] = true
		n.songs.offered[e.ID] = now.Add(24 * time.Hour) // a queue built from results can play much later
		out = append(out, song{e.ID, title, clip(firstSet(e.Artist, e.Uploader, e.Channel), 120)})
		if len(out) == 20 {
			break
		}
	}
	return out, nil
}

func (n *Node) saveSong(ctx context.Context, id string) (map[string]string, error) {
	if !songID.MatchString(id) {
		return nil, sol.Errorf("bad_request", "Not a Songs result.")
	}
	if !n.songs.TryLock() {
		return nil, sol.Errorf("busy", "Another song request is running.")
	}
	defer n.songs.Unlock()
	n.songs.om.Lock()
	offered := n.songs.offered[id]
	n.songs.om.Unlock()
	if !n.now().Before(offered) {
		return nil, sol.Errorf("forbidden", "Search again before saving a song.")
	}
	source := "youtube:" + id
	result := func(track string) map[string]string { return map[string]string{"artist": n.ArtistID(), "track": track} }
	for _, l := range n.Locals() {
		if l.Source != source {
			continue
		}
		f, _, err := n.openLocal(l.Hash)
		if err == nil {
			h := sha256.New()
			size, e := io.Copy(h, io.LimitReader(f, l.Size+1))
			f.Close()
			if e == nil && size == l.Size && record.HashBytes(h.Sum(nil)) == l.Hash {
				return result(l.ID), nil
			}
		}
		return nil, sol.Errorf("conflict", "Saved audio changed. Check the host library before importing again.")
	}
	ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	dir, err := os.MkdirTemp(n.dir, ".song-")
	if err != nil {
		return nil, sol.Errorf("source_failed", "Host storage unavailable.")
	}
	defer os.RemoveAll(dir)
	args := audioOutputArgs(n.Config().KeepFormat, dir, "https://music.youtube.com/watch?v="+id)
	data, err := n.songTool(ctx, dir, append([]string{"--no-playlist", "--no-simulate", "--no-progress", "--print", "after_move:%(id)s"}, args...)...)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(string(data)) != id {
		return nil, sol.Errorf("source_failed", "Source identity changed. Nothing imported.")
	}
	r, err := n.ImportFolder(ctx, dir, source)
	if err != nil || len(r.Imported) != 1 {
		return nil, sol.Errorf("source_failed", "No new supported audio. Check the Library or open in YouTube.")
	}
	return result(r.Imported[0].ID), nil
}

// songRadio lists songs YouTube Music plays after the given one (its "radio" mix),
// found through yt-dlp. With no video id, the song is first looked up by title and
// artist. The results can be saved like search results.
func (n *Node) songRadio(ctx context.Context, video, title, artist string) ([]song, error) {
	if video != "" && !songID.MatchString(video) {
		return nil, sol.Errorf("bad_request", "Not a YouTube song.")
	}
	if video == "" {
		q := strings.TrimSpace(artist + " " + title)
		if q == "" {
			return nil, sol.Errorf("bad_request", "Name a song.")
		}
		found, err := n.searchSongs(ctx, q)
		if err != nil {
			return nil, err
		}
		if len(found) == 0 {
			return []song{}, nil
		}
		video = found[0].ID
	}
	n.songs.search.Lock()
	defer n.songs.search.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	dir, err := os.MkdirTemp(n.dir, ".songs-")
	if err != nil {
		return nil, sol.Errorf("source_failed", "Host storage unavailable.")
	}
	defer os.RemoveAll(dir)
	data, err := n.songTool(ctx, dir, "--flat-playlist", "--skip-download", "--dump-single-json", "--playlist-end", "30", "--",
		"https://music.youtube.com/watch?v="+video+"&list=RDAMVM"+video)
	if err != nil {
		return nil, err
	}
	var page struct {
		Entries []struct{ ID, Title, Track, Artist, Uploader, Channel string }
	}
	if json.Unmarshal(data, &page) != nil || page.Entries == nil {
		return nil, sol.Errorf("source_failed", "No valid radio response.")
	}
	now := n.now()
	n.songs.om.Lock()
	defer n.songs.om.Unlock()
	if n.songs.offered == nil || len(n.songs.offered) > 2000 {
		n.songs.offered = make(map[string]time.Time)
	}
	seen := map[string]bool{video: true}
	out := []song{}
	for _, e := range page.Entries {
		title := clip(firstSet(e.Track, e.Title), 200)
		if !songID.MatchString(e.ID) || seen[e.ID] || title == "" {
			continue
		}
		seen[e.ID] = true
		n.songs.offered[e.ID] = now.Add(24 * time.Hour)
		out = append(out, song{e.ID, title, clip(strings.TrimSuffix(firstSet(e.Artist, e.Uploader, e.Channel), " - Topic"), 120)})
		if len(out) == 25 {
			break
		}
	}
	return out, nil
}
