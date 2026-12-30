package node

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/apv022/ares/internal/media"
	"github.com/apv022/ares/internal/record"
	"github.com/apv022/sol/sdk/go/sol"
)

// sidecarInfo is the part of a downloader's .info.json Ares reads (yt-dlp --write-info-json).
// Like tags, it only suggests labels.
type sidecarInfo struct {
	Subtitle    string   `json:"ares_subtitle"`
	Title       string   `json:"title"`
	Track       string   `json:"track"`
	Artist      string   `json:"artist"`
	Artists     []string `json:"artists"`
	Creator     string   `json:"creator"`
	Uploader    string   `json:"uploader"`
	Channel     string   `json:"channel"`
	Album       string   `json:"album"`
	TrackNumber int      `json:"track_number"`
	ReleaseYear int      `json:"release_year"`
	ReleaseDate string   `json:"release_date"`
	// AlbumArtist is a compilation's "Various Artists", or the album's lead artist.
	AlbumArtist  string   `json:"album_artist"`
	AlbumArtists []string `json:"album_artists"`
}

// albumArtist is who the album is filed under, when the downloader says.
func (s sidecarInfo) albumArtist() string {
	if s.AlbumArtist != "" {
		return clip(s.AlbumArtist, 120)
	}
	if len(s.AlbumArtists) > 0 {
		return clip(s.AlbumArtists[0], 120)
	}
	return ""
}

// year is the release year, when the downloader says.
func (s sidecarInfo) year() int {
	switch {
	case s.ReleaseYear > 1000 && s.ReleaseYear < 3000:
		return s.ReleaseYear
	case len(s.ReleaseDate) >= 4:
		if y, err := strconv.Atoi(s.ReleaseDate[:4]); err == nil && y > 1000 && y < 3000 {
			return y
		}
	}
	return 0
}

// sidecarStem is the path without its audio extension; yt-dlp names .info.json and thumbnail
// files after it.
func sidecarStem(p string) string { return strings.TrimSuffix(p, filepath.Ext(p)) }

// isSidecar reports files a downloader writes next to audio, which an import leaves quietly.
func isSidecar(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".json", ".jpg", ".jpeg", ".png", ".webp", ".lrc":
		return true
	}
	return false
}

func readSidecarInfo(p string) (sidecarInfo, bool) {
	var info sidecarInfo
	f, err := os.Open(sidecarStem(p) + ".info.json")
	if err != nil {
		return info, false
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 16<<20))
	if err != nil || json.Unmarshal(data, &info) != nil {
		return sidecarInfo{}, false
	}
	return info, true
}

// labels turns the sidecar into title, artist and album suggestions. A YouTube channel named
// "Artist - Topic" is that artist's auto-generated channel.
func (s sidecarInfo) labels() (title, artist, album string, number int) {
	title = clip(firstSet(s.Track, s.Title), 200)
	artist = firstSet(s.Artist, s.Creator)
	if artist == "" && len(s.Artists) > 0 {
		artist = strings.Join(s.Artists, ", ")
	}
	if artist == "" {
		if c := firstSet(s.Channel, s.Uploader); strings.HasSuffix(c, " - Topic") {
			artist = strings.TrimSuffix(c, " - Topic")
		}
	}
	// Some sources list every credited artist in "artist"; the first leads the folder.
	if a, _, ok := strings.Cut(artist, ", "); ok && len(s.Artists) > 1 {
		artist = a
	}
	artist = clip(artist, 120)
	album = clip(s.Album, 120)
	if s.TrackNumber > 0 && s.TrackNumber < 1000 {
		number = s.TrackNumber
	}
	return
}

// findCover returns picture bytes for an audio file: embedded art first, then an image the
// downloader wrote beside it, then cover/folder art in the same folder.
func findCover(p, typ string) []byte {
	if f, err := os.Open(p); err == nil {
		pic := media.ReadPicture(typ, f)
		f.Close()
		if len(pic) > 0 {
			return pic
		}
	}
	dir := filepath.Dir(p)
	var candidates []string
	for _, ext := range []string{".jpg", ".jpeg", ".png", ".webp"} {
		candidates = append(candidates, sidecarStem(p)+ext)
	}
	for _, name := range []string{"cover", "folder", "Cover", "Folder", "front", "album"} {
		for _, ext := range []string{".jpg", ".jpeg", ".png", ".webp"} {
			candidates = append(candidates, filepath.Join(dir, name+ext))
		}
	}
	for _, c := range candidates {
		info, err := os.Lstat(c)
		if err != nil || !info.Mode().IsRegular() || info.Size() > media.MaxPictureBytes {
			continue
		}
		if data, err := os.ReadFile(c); err == nil {
			return data
		}
	}
	return nil
}

// storeCover makes a square JPEG from picture bytes and keeps it privately by hash.
func (n *Node) storeCover(ctx context.Context, pic []byte) *record.Media {
	if len(pic) == 0 {
		return nil
	}
	data, err := media.SquareCover(pic, 1000)
	if err != nil || len(data) > record.MaxArtBytes {
		return nil
	}
	hash, size, err := n.blobs.Put(ctx, bytes.NewReader(data), "cover.jpg", record.MaxArtBytes)
	if err != nil {
		return nil
	}
	return &record.Media{Hash: hash, Type: "image/jpeg", Size: size}
}

// localArt finds cover art of an imported file by hash.
func (n *Node) localArt(hash string) *record.Media {
	for _, lt := range n.Locals() {
		if lt.Artwork != nil && lt.Artwork.Hash == hash {
			m := *lt.Artwork
			return &m
		}
	}
	return nil
}

func (n *Node) serveLocalArt(w http.ResponseWriter, r *http.Request, m *record.Media) {
	f, size, err := n.blobs.Open(r.Context(), m.Hash)
	if err != nil {
		writeErr(w, sol.Errorf("not_found", "artwork missing"))
		return
	}
	defer f.Close()
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "private, max-age=86400")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	serveSeeker(w, r, m.Type, size, f)
}
