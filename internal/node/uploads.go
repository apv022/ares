package node

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/apv022/ares/internal/media"
	"github.com/apv022/ares/internal/record"
	"github.com/apv022/ares/internal/store"
	"github.com/apv022/sol/sdk/go/sol"
)

// Searching all of YouTube (APV, Dec 23: "the ability to just search YouTube itself", for
// obscure uploads the music index doesn't have). It runs only when someone taps the YouTube
// pill or submits with it chosen, never while typing. What plays from it is saved under the
// upload's own name: its title, and its channel as the artist, with no matching to an artist
// or album ("Just send it, bro"), and later lookups leave those songs alone.

// Upload is one YouTube video in the results.
type Upload struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Channel    string `json:"channel,omitempty"`
	DurationMS int64  `json:"duration_ms,omitempty"`
	Thumb      string `json:"thumb,omitempty"`
	// Note says why it can't be saved (a live stream, too long); it isn't offered then.
	Note string `json:"note,omitempty"`
}

// maxUploadMS is the longest upload saved: a full album fits, a 10-hour loop doesn't.
const maxUploadMS = 3 * 60 * 60 * 1000

// youTubeLinkID returns the video ID of a pasted YouTube link, or "".
func youTubeLinkID(s string) string {
	s = strings.TrimSpace(s)
	if !strings.Contains(s, "://") {
		if strings.HasPrefix(s, "youtu") || strings.HasPrefix(s, "www.youtu") || strings.HasPrefix(s, "m.youtu") || strings.HasPrefix(s, "music.youtu") {
			s = "https://" + s
		} else {
			return ""
		}
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return ""
	}
	host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	var id string
	switch host {
	case "youtu.be":
		id = strings.Trim(u.Path, "/")
	case "youtube.com", "m.youtube.com", "music.youtube.com":
		switch {
		case u.Path == "/watch":
			id = u.Query().Get("v")
		case strings.HasPrefix(u.Path, "/shorts/"), strings.HasPrefix(u.Path, "/live/"), strings.HasPrefix(u.Path, "/embed/"):
			parts := strings.Split(strings.Trim(u.Path, "/"), "/")
			if len(parts) >= 2 {
				id = parts[1]
			}
		}
	}
	if songID.MatchString(id) {
		return id
	}
	return ""
}

type ytVideo struct {
	ID         string  `json:"id"`
	Title      string  `json:"title"`
	Duration   float64 `json:"duration"`
	Channel    string  `json:"channel"`
	Uploader   string  `json:"uploader"`
	LiveStatus string  `json:"live_status"`
	IsLive     bool    `json:"is_live"`
}

// YouTubeUploads searches all of YouTube (or opens a pasted link) and offers the results.
func (n *Node) YouTubeUploads(ctx context.Context, q string) ([]Upload, error) {
	q = strings.TrimSpace(q)
	if q == "" || record.ValidateText("query", q, 1, 300, false) != nil {
		return nil, sol.Errorf("bad_request", "Enter what to look for on YouTube, or paste a YouTube link.")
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
	var list []ytVideo
	if id := youTubeLinkID(q); id != "" {
		data, err := n.songTool(ctx, dir, "--flat-playlist", "--skip-download", "--dump-single-json", "--no-playlist", "--", "https://www.youtube.com/watch?v="+id)
		var v ytVideo
		if err == nil && json.Unmarshal(data, &v) == nil && v.ID == id {
			list = []ytVideo{v}
		} else {
			// The details couldn't be read (YouTube may ask this host to sign in); the upload
			// can still be tried, and saving names it from what yt-dlp gets then.
			list = []ytVideo{{ID: id}}
		}
	} else {
		data, err := n.songTool(ctx, dir, "--flat-playlist", "--skip-download", "--dump-single-json", "--", "ytsearch20:"+q)
		if err != nil {
			return nil, err
		}
		var page struct{ Entries []ytVideo }
		if json.Unmarshal(data, &page) != nil {
			return nil, sol.Errorf("source_failed", "YouTube sent no results this time. Try again.")
		}
		list = page.Entries
	}
	now := n.now()
	out := []Upload{}
	seen := map[string]bool{}
	n.songs.om.Lock()
	defer n.songs.om.Unlock()
	if n.songs.offered == nil || len(n.songs.offered) > 2000 {
		n.songs.offered = make(map[string]offer)
	}
	for _, v := range list {
		if !songID.MatchString(v.ID) || seen[v.ID] {
			continue
		}
		seen[v.ID] = true
		u := Upload{ID: v.ID, Title: clip(strings.TrimSpace(v.Title), 200), Channel: clip(strings.TrimSpace(firstSet(v.Channel, v.Uploader)), 120),
			DurationMS: int64(v.Duration * 1000), Thumb: "https://i.ytimg.com/vi/" + v.ID + "/hqdefault.jpg"}
		switch {
		case v.IsLive || v.LiveStatus == "is_live" || v.LiveStatus == "is_upcoming":
			u.Note = "Live streams can’t be saved."
		case u.DurationMS > maxUploadMS:
			u.Note = "Longer than 3 hours, too long to save."
		default:
			n.songs.offered[v.ID] = offer{until: now.Add(24 * time.Hour), title: u.Title, artist: strings.TrimSuffix(u.Channel, " - Topic"), durationMS: u.DurationMS, upload: true}
		}
		out = append(out, u)
		if len(out) == 20 {
			break
		}
	}
	return out, nil
}

// uploadLabels names a downloaded upload by itself: its title, and its channel as the artist,
// with no album, whatever yt-dlp guessed.
func uploadLabels(dir string, o offer) {
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".info.json") {
			return nil
		}
		var got ytVideo
		if b, err := os.ReadFile(p); err == nil {
			_ = json.Unmarshal(b, &got)
		}
		title := firstSet(o.title, strings.TrimSpace(got.Title), "YouTube upload")
		artist := strings.TrimSuffix(firstSet(o.artist, strings.TrimSpace(firstSet(got.Channel, got.Uploader))), " - Topic")
		labels := map[string]any{"title": title, "track": title, "artist": artist}
		if b, err := json.Marshal(labels); err == nil {
			_ = os.WriteFile(p, b, 0o600)
		}
		return nil
	})
}

// markUpload records that a saved song was saved under its upload's own name.
func (n *Node) markUpload(id string) {
	n.editLocal(id, func(lt *LocalTrack) bool {
		if lt.Upload {
			return false
		}
		lt.Upload = true
		return true
	})
}

// editLocal changes one saved song and saves the library when change says it changed.
func (n *Node) editLocal(id string, change func(*LocalTrack) bool) bool {
	lf := n.folder()
	lf.mu.Lock()
	defer lf.mu.Unlock()
	for i := range lf.local {
		if lf.local[i].ID == id {
			if !change(&lf.local[i]) {
				return false
			}
			if err := store.SaveJSON(n.path("local.json"), lf.local); err != nil {
				n.logf("ares: saving library: %v", err)
			}
			return true
		}
	}
	return false
}

// RenameSong changes a saved song's title and artist, in the library and inside its file, so
// other players and Ares on the other devices show the new names.
func (n *Node) RenameSong(ctx context.Context, id, title, artist string) (*LocalTrack, error) {
	title, artist = clip(strings.TrimSpace(title), 200), clip(strings.TrimSpace(artist), 120)
	if title == "" {
		return nil, sol.Errorf("bad_request", "Give the song a title.")
	}
	lt := n.localByID(id)
	if lt == nil {
		return nil, sol.Errorf("not_found", "That song isn't saved here.")
	}
	n.editLocal(id, func(l *LocalTrack) bool { l.Title, l.Artist, l.LabelsEdited = title, artist, true; return true })
	n.rewriteFileTags(id)
	return n.localByID(id), nil
}

// rewriteFileTags writes a saved M4A song's current labels into its file, keeping the cover
// and lyrics already there, and takes the file's new hash.
func (n *Node) rewriteFileTags(id string) {
	lt := n.localByID(id)
	if lt == nil || lt.Type != "audio/mp4" {
		return
	}
	root := n.LibraryDir()
	p := filepath.Join(root, filepath.FromSlash(lt.Path))
	data, err := os.ReadFile(p)
	if err != nil || len(data) > 256<<20 {
		return
	}
	t, _ := media.ReadMP4Tags(data)
	t.Title, t.Artist, t.Album, t.Track = lt.Title, lt.Artist, lt.Album, lt.TrackNumber
	t.AlbumArtist = ""
	if lt.Album != "" {
		t.AlbumArtist = firstNonEmpty(lt.AlbumArtist, lt.Artist)
	}
	if t.Track == 0 {
		t.Tracks = 0
	}
	tagged, err := media.WithMP4Tags(data, t)
	if err != nil {
		return
	}
	tmp := filepath.Join(filepath.Dir(p), "."+filepath.Base(p)+".tags")
	if os.WriteFile(tmp, tagged, 0o644) != nil {
		return
	}
	if os.Rename(tmp, p) != nil {
		os.Remove(tmp)
		return
	}
	n.rehashChanged(root)
	n.shareSources()
}
