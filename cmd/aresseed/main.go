// Command aresseed builds the music index that Ares searches on the device while you type
// (music-seed.json.gz), from MetaBrainz's public data (CC0):
//
//	aresseed -canonical canonical_musicbrainz_data.csv[.gz] [-popularity recordings.csv[.gz]] [-songs 200000] -out music-seed.json.gz
//
// -canonical is MusicBrainz's canonical data (one row per canonical recording, with its
// artist credit and release). Columns are found by name: recording_mbid, recording_name,
// artist_credit_name, artist_mbids, release_mbid, release_name.
// -popularity is optional: a CSV with recording_mbid and a listen count (total_listen_count,
// listen_count or count), such as ListenBrainz's popularity data; the most played songs are
// kept.
// -redirects is optional: MusicBrainz's canonical_recording_redirect.csv (recording_mbid,
// canonical_recording_mbid), also CC0. How many recordings point at a canonical recording
// (re-releases, compilations, remasters) stands in for popularity when there are no listen
// counts: songs people keep re-releasing are the ones people look for.
// Without either, songs are kept in file order.
// The output has the same shape as Ares's own music-index.json.
package main

import (
	"bufio"
	"compress/gzip"
	"container/heap"
	"encoding/csv"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"
)

type artist struct {
	Name string `json:"name"`
}

type album struct {
	Title    string `json:"title"`
	Artist   string `json:"artist"`
	ArtistID string `json:"artist_id"`
}

type song struct {
	Title    string `json:"title"`
	Artist   string `json:"artist"`
	ArtistID string `json:"artist_id"`
	Album    string `json:"album,omitempty"`
	AlbumID  string `json:"album_id,omitempty"`
	Releases int    `json:"releases,omitempty"` // a 0-99 popularity hint Ares ranks by
}

type seed struct {
	Artists map[string]*artist `json:"artists"`
	Albums  map[string]*album  `json:"albums"`
	Songs   map[string]*song   `json:"songs"`
}

func open(path string) (io.ReadCloser, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	if !strings.HasSuffix(path, ".gz") {
		return f, nil
	}
	zr, err := gzip.NewReader(bufio.NewReaderSize(f, 1<<20))
	if err != nil {
		f.Close()
		return nil, err
	}
	return struct {
		io.Reader
		io.Closer
	}{zr, f}, nil
}

// table reads a CSV with a header row and calls row with a lookup by column name.
func table(path string, row func(get func(names ...string) string) error) error {
	rc, err := open(path)
	if err != nil {
		return err
	}
	defer rc.Close()
	r := csv.NewReader(bufio.NewReaderSize(rc, 1<<20))
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	r.ReuseRecord = true
	head, err := r.Read()
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	col := map[string]int{}
	for i, h := range head {
		col[strings.ToLower(strings.TrimSpace(h))] = i
	}
	for {
		rec, err := r.Read()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		get := func(names ...string) string {
			for _, n := range names {
				if i, ok := col[n]; ok && i < len(rec) {
					return strings.TrimSpace(rec[i])
				}
			}
			return ""
		}
		if err := row(get); err != nil {
			return err
		}
	}
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

func firstMBID(s string) string {
	s = strings.Trim(s, "{}[]\" ")
	if i := strings.IndexAny(s, ",;"); i >= 0 {
		s = s[:i]
	}
	return strings.Trim(s, "\" ")
}

func main() {
	canonical := flag.String("canonical", "", "MusicBrainz canonical recordings CSV (.csv or .csv.gz)")
	popularity := flag.String("popularity", "", "optional CSV of recording_mbid and listen counts")
	redirects := flag.String("redirects", "", "optional canonical_recording_redirect.csv: recordings per canonical recording, as popularity")
	keep := flag.Int("songs", 200000, "how many songs to keep")
	out := flag.String("out", "music-seed.json.gz", "output file")
	flag.Parse()
	if *canonical == "" {
		flag.Usage()
		os.Exit(2)
	}
	plays := map[string]int64{}
	if *popularity != "" {
		err := table(*popularity, func(get func(...string) string) error {
			id := get("recording_mbid", "mbid", "recording_id")
			n, _ := strconv.ParseInt(get("total_listen_count", "listen_count", "count", "total_user_count"), 10, 64)
			if id != "" && n > 0 {
				plays[id] += n
			}
			return nil
		})
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	if *popularity == "" && *redirects != "" {
		err := table(*redirects, func(get func(...string) string) error {
			if id := get("canonical_recording_mbid"); id != "" {
				plays[id]++
			}
			return nil
		})
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Printf("%d canonical recordings have other recordings pointing at them\n", len(plays))
	}
	ranked := *popularity != "" || *redirects != ""
	type cand struct {
		id    string
		s     song
		plays int64
		order int
	}
	// The canonical file has tens of millions of rows: keep only the best *keep as it is read,
	// in a heap whose top is the weakest kept song.
	var all []cand
	h := &candHeap{less: func(a, b int) bool {
		return all[a].plays < all[b].plays || all[a].plays == all[b].plays && all[a].order > all[b].order
	}}
	rows := 0
	err := table(*canonical, func(get func(...string) string) error {
		rows++
		id, title, name := get("recording_mbid"), get("recording_name"), get("artist_credit_name")
		if id == "" || title == "" || name == "" {
			return nil
		}
		if ranked && plays[id] == 0 {
			return nil // nobody played or re-released it: not worth a place in a small index
		}
		if len(all) >= *keep && (!ranked || plays[id] <= all[h.idx[0]].plays) {
			return nil
		}
		c := cand{id: id, plays: plays[id], order: rows, s: song{
			Title: clip(title, 200), Artist: clip(name, 200), ArtistID: firstMBID(get("artist_mbids", "artist_mbid")),
			Album: clip(get("release_name"), 200), AlbumID: get("release_mbid"),
		}}
		if len(all) < *keep {
			all = append(all, c)
			heap.Push(h, len(all)-1)
			return nil
		}
		all[h.idx[0]] = c
		heap.Fix(h, 0)
		return nil
	})
	fmt.Printf("read %d canonical rows\n", rows)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].plays != all[j].plays {
			return all[i].plays > all[j].plays
		}
		return all[i].order < all[j].order
	})
	if len(all) > *keep {
		all = all[:*keep]
	}
	s := seed{Artists: map[string]*artist{}, Albums: map[string]*album{}, Songs: map[string]*song{}}
	for rank, c := range all {
		// Ares ranks matches by this 0-99 hint; the most played songs get the most.
		c.s.Releases = 99 - rank*99/max(len(all), 1)
		s.Songs[c.id] = &c.s
		if c.s.ArtistID != "" && s.Artists[c.s.ArtistID] == nil {
			s.Artists[c.s.ArtistID] = &artist{Name: c.s.Artist}
		}
		if c.s.AlbumID != "" && s.Albums[c.s.AlbumID] == nil {
			s.Albums[c.s.AlbumID] = &album{Title: c.s.Album, Artist: c.s.Artist, ArtistID: c.s.ArtistID}
		}
	}
	f, err := os.Create(*out + ".part")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	zw, _ := gzip.NewWriterLevel(f, gzip.BestCompression)
	if err := json.NewEncoder(zw).Encode(s); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if zw.Close() != nil || f.Close() != nil || os.Rename(*out+".part", *out) != nil {
		fmt.Fprintln(os.Stderr, "could not write", *out)
		os.Exit(1)
	}
	info, _ := os.Stat(*out)
	fmt.Printf("%d songs, %d artists, %d albums, %.1f MB\n", len(s.Songs), len(s.Artists), len(s.Albums), float64(info.Size())/1e6)
}

// candHeap orders indexes into the kept songs, weakest first.
type candHeap struct {
	idx  []int
	less func(a, b int) bool
}

func (h *candHeap) Len() int           { return len(h.idx) }
func (h *candHeap) Less(i, j int) bool { return h.less(h.idx[i], h.idx[j]) }
func (h *candHeap) Swap(i, j int)      { h.idx[i], h.idx[j] = h.idx[j], h.idx[i] }
func (h *candHeap) Push(x any)         { h.idx = append(h.idx, x.(int)) }
func (h *candHeap) Pop() any           { x := h.idx[len(h.idx)-1]; h.idx = h.idx[:len(h.idx)-1]; return x }
