package node

import (
	"context"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/apv022/ares/internal/media"
)

// People own their library (APV, Dec 23: "make it easy for users to own their libraries"):
// a song saved from YouTube is an ordinary M4A file with its title, artist, album, track
// number, year, cover and lyrics written into it, so any music player reads them. They are
// written before the song enters the library, so its hash is final from the start.

// tagDownloaded writes labels into the M4A files yt-dlp saved in dir, from the .info.json and
// thumbnail beside each (relabelled from the music index when the song came from it), the
// cover without video bars and YouTube Music's lyrics. It returns the lyrics it found, to
// keep beside the song too. A file it can't change safely is left as it was.
func (n *Node) tagDownloaded(ctx context.Context, dir, source string) (lyrics string) {
	if video, ok := strings.CutPrefix(source, "youtube:"); ok && songID.MatchString(video) {
		c, cancel := context.WithTimeout(ctx, 8*time.Second)
		lyrics, _, _ = n.ytmLyrics(c, video)
		cancel()
	}
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.EqualFold(filepath.Ext(p), ".m4a") {
			return nil
		}
		info, _ := readSidecarInfo(p)
		title, artist, album, number := info.labels()
		t := media.MP4Tags{Title: title, Artist: artist, Album: album, Track: number, Lyrics: lyrics}
		if album != "" {
			t.AlbumArtist = firstNonEmpty(info.albumArtist(), artist)
		}
		if y := info.year(); y > 0 {
			t.Year = strconv.Itoa(y)
		}
		if pic := findCover(p, "audio/mp4"); len(pic) > 0 {
			if sq, err := media.SquareCover(pic, 1000); err == nil {
				t.Cover = sq
			}
		}
		data, err := os.ReadFile(p)
		if err != nil || len(data) > 256<<20 {
			return nil
		}
		tagged, err := media.WithMP4Tags(data, t)
		if err != nil {
			n.logf("ares: labels not written into %s: %v", filepath.Base(p), err)
			return nil
		}
		tmp := filepath.Join(filepath.Dir(p), "."+filepath.Base(p)+".tags")
		if err := os.WriteFile(tmp, tagged, 0o600); err != nil {
			return nil
		}
		if err := os.Rename(tmp, p); err != nil {
			os.Remove(tmp)
		}
		return nil
	})
	return lyrics
}

const tagsMark = "tags-v1"

// RetagFiles writes labels, cover and lyrics into songs saved from YouTube before Ares did
// it at download, once. Only M4A files Ares saved itself are changed, only when they carry
// no labels yet, and only their metadata: the audio stays bit for bit the same. Each song
// keeps its place, like and ID; the library takes the new file's hash (rehashChanged).
func (n *Node) RetagFiles(ctx context.Context) (done int) {
	if _, err := os.Stat(n.path(tagsMark)); err == nil {
		return 0
	}
	if !n.rewritesSharedFiles(ctx) {
		return 0 // the Anchor labels the shared files; Sol brings them here
	}
	root := n.LibraryDir()
	for _, lt := range n.Locals() {
		if ctx.Err() != nil {
			return done
		}
		if !strings.HasPrefix(lt.Source, "youtube:") || lt.Type != "audio/mp4" {
			continue
		}
		if n.writeTags(ctx, root, lt) {
			done++
		}
	}
	if done > 0 {
		n.rehashChanged(root)
		n.shareSources()
	}
	_ = os.WriteFile(n.path(tagsMark), []byte(n.now().UTC().Format(time.RFC3339)+"\n"), 0o600)
	return done
}

// writeTags writes lt's labels into its file when the file has none. It reports a change.
func (n *Node) writeTags(ctx context.Context, root string, lt LocalTrack) bool {
	p := filepath.Join(root, filepath.FromSlash(lt.Path))
	info, err := os.Stat(p)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 256<<20 {
		return false // offloaded, or not here
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return false
	}
	if old, ok := media.ReadMP4Tags(data); ok && (old.Title != "" || old.Artist != "") {
		return false // already labelled, by Ares or by hand
	}
	t := media.MP4Tags{Title: lt.Title, Artist: lt.Artist, Album: lt.Album, Track: lt.TrackNumber, Lyrics: n.savedLyrics(lt)}
	if lt.Album != "" {
		t.AlbumArtist = firstNonEmpty(lt.AlbumArtist, lt.Artist)
	}
	if lt.Year > 0 {
		t.Year = strconv.Itoa(lt.Year)
	}
	if lt.Artwork != nil {
		if f, _, err := n.blobs.Open(ctx, lt.Artwork.Hash); err == nil {
			pic, _ := io.ReadAll(io.LimitReader(f, media.MaxPictureBytes))
			f.Close()
			t.Cover = pic
		}
	}
	tagged, err := media.WithMP4Tags(data, t)
	if err != nil {
		n.logf("ares: labels not written into %s: %v", filepath.Base(p), err)
		return false
	}
	tmp := filepath.Join(filepath.Dir(p), "."+filepath.Base(p)+".tags")
	if err := os.WriteFile(tmp, tagged, 0o644); err != nil {
		return false
	}
	if err := os.Rename(tmp, p); err != nil {
		os.Remove(tmp)
		return false
	}
	return true
}

// fileLabels are a file's labels for the library: guessed from its name and folders, then
// the downloader's info file beside it, then the labels inside the file, which win.
type fileLabels struct {
	title, subtitle, artist, album, albumArtist string
	number, year                                int
}

func readFileLabels(root, p, typ string) fileLabels {
	var l fileLabels
	l.title, l.artist, l.album, l.number = guessLabels(root, p, typ)
	if info, ok := readSidecarInfo(p); ok {
		t, a, al, num := info.labels()
		l.title, l.artist, l.album = firstNonEmpty(t, l.title), firstNonEmpty(a, l.artist), firstNonEmpty(al, l.album)
		if num > 0 {
			l.number = num
		}
		l.albumArtist, l.year = info.albumArtist(), info.year()
		l.subtitle = info.Subtitle
	}
	switch typ {
	case "audio/flac", "audio/ogg", "audio/mpeg":
		if fh, err := os.Open(p); err == nil {
			if tags, err := media.ReadTags(typ, fh); err == nil {
				l.title, l.artist, l.album = firstNonEmpty(tags.Title, l.title), firstNonEmpty(tags.Artist, l.artist), firstNonEmpty(tags.Album, l.album)
				if tags.TrackNumber > 0 {
					l.number = tags.TrackNumber
				}
			}
			fh.Close()
		}
	case "audio/mp4":
		if info, err := os.Stat(p); err == nil && info.Size() <= 64<<20 {
			if data, err := os.ReadFile(p); err == nil {
				if t, ok := media.ReadMP4Tags(data); ok {
					l.title, l.artist, l.album = firstNonEmpty(t.Title, l.title), firstNonEmpty(t.Artist, l.artist), firstNonEmpty(t.Album, l.album)
					l.albumArtist = firstNonEmpty(t.AlbumArtist, l.albumArtist)
					if t.Track > 0 && t.Track < 1000 {
						l.number = t.Track
					}
					if y, err := strconv.Atoi(strings.TrimSpace(t.Year)); err == nil && y > 1000 && y < 3000 {
						l.year = y
					}
				}
			}
		}
	}
	if l.albumArtist != "" && strings.EqualFold(l.albumArtist, l.artist) {
		l.albumArtist = ""
	}
	return l
}

// folderArtist is the folder a song's album is filed in: a compilation's album artist keeps
// its songs together; otherwise the song's artist.
func (l fileLabels) folderArtist() string {
	if l.albumArtist != "" && l.album != "" {
		return l.albumArtist
	}
	return l.artist
}
