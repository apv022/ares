package node

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/apv022/ares/internal/store"
)

// Home led by what you play (APV, Dec 24: "i want that to be relavant"): the artists and
// albums of the songs in your listening history, newest first, the same on every device
// because history is shared. Each artist gets its picture from YouTube Music, looked up once
// by name and kept (artist-pictures.json), and opens its YouTube Music page, or the music
// index's when that is all there is.

// HomeArtist is one artist on Home.
type HomeArtist struct {
	Name    string    `json:"name"`
	IndexID string    `json:"index_id,omitempty"`
	YTID    string    `json:"yt_id,omitempty"`
	Thumb   string    `json:"thumb,omitempty"`
	Plays   int       `json:"plays"`
	Last    time.Time `json:"last"`
}

// HomeAlbum is one album on Home: its saved songs play from the library.
type HomeAlbum struct {
	Title  string    `json:"title"`
	Artist string    `json:"artist"`
	Plays  int       `json:"plays"`
	Last   time.Time `json:"last"`
}

type artistPicture struct {
	Name  string    `json:"name"`
	YTID  string    `json:"yt_id,omitempty"`
	Thumb string    `json:"thumb,omitempty"`
	Tried time.Time `json:"tried"`
}

type artistPictures struct {
	once    sync.Once
	mu      sync.Mutex
	m       map[string]artistPicture // leadArtistKey -> picture
	running bool
}

func (n *Node) pictures() *artistPictures {
	p := &n.artistPics
	p.once.Do(func() {
		p.m = map[string]artistPicture{}
		_ = store.LoadJSON(n.path("artist-pictures.json"), &p.m)
	})
	return p
}

// HomeListening is Home's artists and albums from the listening history.
func (n *Node) HomeListening() map[string]any {
	n.mu.Lock()
	h := n.loadHistory()
	n.mu.Unlock()
	type acc struct {
		name, index string
		plays       int
		last        time.Time
	}
	artists := map[string]*acc{}
	albums := map[string]*HomeAlbum{}
	m := n.mbIndex()
	for i := len(h.Entries) - 1; i >= 0; i-- {
		e := h.Entries[i]
		if e.Artist != n.ArtistID() {
			continue
		}
		lt := n.localByID(e.Track)
		if lt == nil {
			continue
		}
		name := firstNonEmpty(lt.AlbumArtist, lt.Artist)
		key := leadArtistKey(name)
		if key == "" || strings.EqualFold(name, "Unknown artist") {
			continue
		}
		a := artists[key]
		if a == nil {
			a = &acc{name: strings.TrimSuffix(strings.TrimSpace(name), " - Topic")}
			artists[key] = a
		}
		a.plays++
		if e.Played.After(a.last) {
			a.last = e.Played
		}
		if a.index == "" && lt.Recording != "" {
			m.mu.Lock()
			if s := m.data.Songs[lt.Recording]; s != nil {
				a.index = s.ArtistID
			}
			m.mu.Unlock()
		}
		if lt.Album != "" {
			k := searchKey(lt.Album) + "\x00" + key
			al := albums[k]
			if al == nil {
				al = &HomeAlbum{Title: lt.Album, Artist: name}
				albums[k] = al
			}
			al.Plays++
			if e.Played.After(al.Last) {
				al.Last = e.Played
			}
		}
	}
	pics := n.pictures()
	var outA []HomeArtist
	var missing []string
	pics.mu.Lock()
	for key, a := range artists {
		ha := HomeArtist{Name: a.name, IndexID: a.index, Plays: a.plays, Last: a.last}
		if p, ok := pics.m[key]; ok {
			ha.YTID, ha.Thumb = p.YTID, p.Thumb
		}
		if ha.Thumb == "" && (pics.m[key].Tried.IsZero() || n.now().Sub(pics.m[key].Tried) > 7*24*time.Hour) {
			missing = append(missing, a.name)
		}
		outA = append(outA, ha)
	}
	pics.mu.Unlock()
	sort.Slice(outA, func(i, j int) bool { return outA[i].Last.After(outA[j].Last) })
	if len(outA) > 12 {
		outA = outA[:12]
	}
	outAl := make([]HomeAlbum, 0, len(albums))
	for _, al := range albums {
		outAl = append(outAl, *al)
	}
	sort.Slice(outAl, func(i, j int) bool { return outAl[i].Last.After(outAl[j].Last) })
	if len(outAl) > 12 {
		outAl = outAl[:12]
	}
	if len(missing) > 0 {
		n.findArtistPictures(missing)
	}
	if outA == nil {
		outA = []HomeArtist{}
	}
	return map[string]any{"artists": outA, "albums": outAl}
}

// findArtistPictures looks artists up on YouTube Music, a few at a time, in the background;
// Home shows the pictures the next time it is drawn.
func (n *Node) findArtistPictures(names []string) {
	p := n.pictures()
	p.mu.Lock()
	if p.running {
		p.mu.Unlock()
		return
	}
	p.running = true
	p.mu.Unlock()
	if len(names) > 8 {
		names = names[:8]
	}
	go func() {
		defer func() { p.mu.Lock(); p.running = false; p.mu.Unlock() }()
		for _, name := range names {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			found, err := n.YTMSearchArtists(ctx, name)
			cancel()
			pic := artistPicture{Name: name, Tried: n.now().UTC()}
			if err == nil {
				for _, a := range found {
					if leadArtistKey(a.Name) == leadArtistKey(name) {
						pic.YTID, pic.Thumb = a.ID, a.Thumb
						break
					}
				}
			}
			p.mu.Lock()
			p.m[leadArtistKey(name)] = pic
			_ = store.SaveJSON(n.path("artist-pictures.json"), p.m)
			p.mu.Unlock()
		}
	}()
}
