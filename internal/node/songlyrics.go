package node

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/apv022/ares/internal/media"
	"github.com/apv022/ares/internal/store"
)

// Lyrics for saved songs (APV, Dec 23: "add lyrics to song downloads and link lyrics to songs
// you don't need to sync them yet"). A song saved from YouTube gets the lyrics YouTube Music
// shows for it, kept beside the audio as "<name>.lrc" in the library folder, so they travel
// with the file through Sol Drive and other players find them. Songs saved earlier get theirs
// when lyrics are first opened, and a slow pass fills in the rest once. Lyrics embedded in a
// file still come first.

// ytmLyrics asks YouTube Music for a song's lyrics: the watch page names a lyrics tab, which
// holds the text and where it came from. "" when the song has none.
func (n *Node) ytmLyrics(ctx context.Context, video string) (text, source string, err error) {
	m, err := n.ytmCall(ctx, "next", map[string]any{"videoId": video, "isAudioOnly": true})
	if err != nil {
		return "", "", err
	}
	browse := ""
	for _, tab := range navList(m, "contents", "singleColumnMusicWatchNextResultsRenderer", "tabbedRenderer", "watchNextTabbedResultsRenderer", "tabs") {
		if id := navStr(tab, "tabRenderer", "endpoint", "browseEndpoint", "browseId"); strings.HasPrefix(id, "MPLY") {
			browse = id
		}
	}
	if browse == "" {
		return "", "", nil
	}
	page, err := n.ytmCall(ctx, "browse", map[string]any{"browseId": browse})
	if err != nil {
		return "", "", err
	}
	for _, sec := range navList(page, "contents", "sectionListRenderer", "contents") {
		shelf := nav(sec, "musicDescriptionShelfRenderer")
		if shelf == nil {
			continue
		}
		var b strings.Builder
		for _, r := range navList(shelf, "description", "runs") {
			b.WriteString(navStr(r, "text"))
		}
		var f strings.Builder
		for _, r := range navList(shelf, "footer", "runs") {
			f.WriteString(navStr(r, "text"))
		}
		return strings.TrimSpace(b.String()), strings.TrimSpace(f.String()), nil
	}
	return "", "", nil
}

// lyricsPath is where a saved song's lyrics are kept: beside the audio, as name.lrc.
func (n *Node) lyricsPath(lt LocalTrack) string {
	if lt.Path == "" {
		return ""
	}
	return filepath.Join(n.LibraryDir(), sidecarStem(lt.Path)+".lrc")
}

// savedLyrics reads the lyrics kept beside a saved song.
func (n *Node) savedLyrics(lt LocalTrack) string {
	p := n.lyricsPath(lt)
	if p == "" {
		return ""
	}
	info, err := os.Stat(p)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 256<<10 {
		return ""
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// Timed upgrades retain plain text privately. A synced or reindexed M4A
// may have only its embedded copy. Read it only on a sidecar miss, within
// the same bounds as import, without modifying the audio.
func (n *Node) fallbackLyrics(lt LocalTrack) string {
	if b, err := os.ReadFile(n.lrclibMark(lt.ID, "plain")); err == nil && strings.TrimSpace(string(b)) != "" {
		return strings.TrimSpace(string(b))
	}
	if lt.Type != "audio/mp4" || lt.Size > 64<<20 {
		return ""
	}
	f, current, err := n.openLocal(lt.Hash)
	if err != nil {
		return ""
	}
	defer f.Close()
	if current.ID != lt.ID {
		return ""
	}
	return strings.TrimSpace(media.MP4Lyrics(f, lt.Size))
}

func (n *Node) privateTiming(lt LocalTrack, saved string) string {
	if lt.Source != "Sol Drive" || lt.Subtitle == "" || len(parseLRC(saved)) > 0 {
		return ""
	}
	if b, err := os.ReadFile(n.providerCopy(lt, "timed")); err == nil && len(parseLRC(string(b))) > 0 {
		return strings.TrimSpace(string(b))
	}
	return ""
}

// noLyricsMark records songs YouTube Music has no lyrics for, so nobody asks again soon.
func (n *Node) noLyricsMark(id string) string { return n.path(filepath.Join("lyrics-none", id)) }

// fetchLyrics gets and keeps a saved YouTube song's lyrics. It returns the text, or "".
//
// Timed lyrics come first (0.1.56): lyrics kept beside the song that are already timed stay;
// otherwise LRCLIB is asked once for this version's timed lyrics (lrclib.go), which replace
// Ares's own copy of YouTube Music's untimed text but never a person's own .lrc. When LRCLIB
// has none, or can't be reached, the untimed text stays.
func (n *Node) fetchLyrics(ctx context.Context, lt LocalTrack) string {
	saved := n.savedLyrics(lt)
	if saved != "" && len(parseLRC(saved)) > 0 {
		return saved
	}
	if t := n.privateTiming(lt, saved); t != "" {
		return t
	}
	if n.mayReplaceLyrics(lt) || (lt.Source == "Sol Drive" && lt.Subtitle != "") {
		if t := n.lrclibFor(ctx, lt); t != "" {
			return t
		}
	}
	if saved == "" {
		saved = n.fallbackLyrics(lt)
	}
	if saved == "" && lt.Subtitle != "" {
		if b, err := os.ReadFile(n.providerCopy(lt, "untimed")); err == nil {
			saved = strings.TrimSpace(string(b))
		}
	}
	video, ok := strings.CutPrefix(lt.Source, "youtube:")
	if !ok || !songID.MatchString(video) {
		return saved
	}
	if saved != "" {
		return saved
	}
	if info, err := os.Stat(n.noLyricsMark(lt.ID)); err == nil && time.Since(info.ModTime()) < 30*24*time.Hour {
		if lt.Subtitle == "" {
			return ""
		}
		if b, err := os.ReadFile(n.noLyricsMark(lt.ID)); err == nil && string(b) == lyricQuery(lt) {
			return ""
		}
	}
	p := n.lyricsPath(lt)
	if p == "" {
		return ""
	}
	if _, err := os.Stat(filepath.Join(n.LibraryDir(), lt.Path)); err != nil {
		return "" // the audio isn't on this device (offloaded): its lyrics come with it
	}
	text, _, err := n.ytmLyrics(ctx, video)
	if err != nil {
		return ""
	}
	if text == "" {
		_ = os.MkdirAll(filepath.Dir(n.noLyricsMark(lt.ID)), 0o700)
		_ = os.WriteFile(n.noLyricsMark(lt.ID), []byte(lyricQuery(lt)), 0o600)
		return ""
	}
	n.keepLyrics(lt, text)
	return text
}

// keepLyrics writes a saved song's lyrics beside it.
//
// A timing fix the person set ("[offset:...]") stays when lyrics are written again.
func (n *Node) keepLyrics(lt LocalTrack, text string) {
	if off := lrcOffset(n.savedLyrics(lt)); off != 0 && lrcOffset(text) == 0 && len(parseLRC(text)) > 0 {
		text = withOffset(text, off)
	}
	if p := n.lyricsPath(lt); p != "" && strings.TrimSpace(text) != "" {
		if err := store.WriteFileAtomic(p, []byte(strings.TrimSpace(text)+"\n"), 0o644); err != nil {
			n.logf("ares: saving lyrics for %s: %v", lt.Title, err)
		}
	}
}

// lyricsLater gets the lyrics of a song just saved, in the background.
func (n *Node) lyricsLater(track string) {
	n.bg.Add(1)
	go func() {
		defer n.bg.Done()
		if lt := n.localByID(track); lt != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			n.fetchLyrics(ctx, *lt)
		}
	}()
}

// lyricsMark records that saved songs were given lyrics once (0.1.43).
const lyricsMark = "lyrics-v1"

// FillLyrics gives songs saved before 0.1.43 their lyrics, once, a few seconds apart so
// YouTube Music isn't asked for many at once.
func (n *Node) FillLyrics(ctx context.Context) int {
	if _, err := os.Stat(n.path(lyricsMark)); err == nil {
		return 0
	}
	got := 0
	for _, lt := range n.Locals() {
		if !strings.HasPrefix(lt.Source, "youtube:") || n.savedLyrics(lt) != "" {
			continue
		}
		select {
		case <-ctx.Done():
			return got
		case <-time.After(n.lyricsGap):
		}
		c, cancel := context.WithTimeout(ctx, 30*time.Second)
		if n.fetchLyrics(c, lt) != "" {
			got++
		}
		cancel()
	}
	_ = os.WriteFile(n.path(lyricsMark), []byte(n.now().UTC().Format(time.RFC3339)+"\n"), 0o600)
	return got
}
