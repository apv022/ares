package node

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/apv022/ares/internal/store"
	"github.com/apv022/sol/sdk/go/sol"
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
	for _, a := range artists {
		outA = append(outA, HomeArtist{Name: a.name, IndexID: a.index, Plays: a.plays, Last: a.last})
	}
	sort.Slice(outA, func(i, j int) bool { return outA[i].Last.After(outA[j].Last) })
	if len(outA) > 12 {
		outA = outA[:12]
	}
	// Pictures for the artists shown, looked up together in the background (APV, Dec 25:
	// they "don't load as quickly"); the page asks again shortly while some are on the way.
	var missing []string
	pics.mu.Lock()
	for i := range outA {
		key := leadArtistKey(outA[i].Name)
		p, ok := pics.m[key]
		if ok {
			outA[i].YTID, outA[i].Thumb = p.YTID, tileSize(p.Thumb)
		}
		if outA[i].Thumb == "" && (!ok || n.now().Sub(p.Tried) > 7*24*time.Hour) {
			missing = append(missing, outA[i].Name)
		}
	}
	pics.mu.Unlock()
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
	return map[string]any{"artists": outA, "albums": outAl, "pictures_pending": len(missing) > 0}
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
	if len(names) > 12 {
		names = names[:12]
	}
	go func() {
		defer func() { p.mu.Lock(); p.running = false; p.mu.Unlock() }()
		var wg sync.WaitGroup
		gate := make(chan struct{}, 4) // four at a time
		for _, name := range names {
			wg.Add(1)
			gate <- struct{}{}
			go func(name string) {
				defer func() { <-gate; wg.Done() }()
				n.findArtistPicture(name)
			}(name)
		}
		wg.Wait()
	}()
}

func (n *Node) findArtistPicture(name string) {
	p := n.pictures()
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

// tileSize asks YouTube Music for an artist picture the size of a Home tile: search lists
// give a small one, blurry on a phone.
func tileSize(raw string) string {
	if i := strings.Index(raw, "=w"); i > 0 && strings.Contains(raw, "googleusercontent.com") {
		return raw[:i] + "=w320-h320-l90-rj"
	}
	return raw
}

// FindYTArtist gives the YouTube Music artist with this name, from the pictures already
// looked up (Home's) or with one YouTube Music artist search, kept like Home's. An index
// artist page uses it to open from YouTube Music when the music index is slow or down.
func (n *Node) FindYTArtist(ctx context.Context, name string) (map[string]string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 200 {
		return nil, sol.Errorf("bad_request", "Name an artist.")
	}
	p := n.pictures()
	key := leadArtistKey(name)
	p.mu.Lock()
	pic, ok := p.m[key]
	p.mu.Unlock()
	if !ok || pic.YTID == "" && n.now().Sub(pic.Tried) > time.Hour {
		n.findArtistPicture(name)
		p.mu.Lock()
		pic = p.m[key]
		p.mu.Unlock()
	}
	if pic.YTID == "" {
		return map[string]string{}, nil
	}
	return map[string]string{"id": pic.YTID, "name": pic.Name, "thumb": tileSize(pic.Thumb)}, nil
}
