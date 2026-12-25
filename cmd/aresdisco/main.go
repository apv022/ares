// Command aresdisco measures a bigger local music catalog for the Anchor: whole discographies
// (albums, EPs and singles, with years and kinds) for many more artists than the phone's
// search index has (APV, Dec 25: "Can I not just download music brains?").
//
// It reads tables of MusicBrainz's core data dump (mbdump.tar.bz2, CC0:
// https://musicbrainz.org/doc/MusicBrainz_Database/Download), which has what the canonical
// data lacks: release groups with their kind, and every release's date, from which a release
// group's year is its earliest release. It runs on GitHub (music-index-measure.yml), never on
// anyone's machine, and writes one candidate catalog for each cut so their real sizes can be
// compared before one is chosen. Nothing here ships in the app yet.
//
// Each catalog is gzipped text, one artist per line:
//
//	artist-mbid TAB name TAB rg-mbid|kind|year|title TAB ...
//
// with kind A (album), E (EP) or S (single), newest first.
package main

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

type rg struct {
	gid    string
	name   string
	kind   byte
	year   int16
	credit int32
}

func main() {
	dump := flag.String("dump", "mbdump", "folder with the dump's tables")
	seed := flag.String("seed", "", "the phone's search index (ares-music-index.json.gz), to measure its artists' whole discographies")
	out := flag.String("out", "catalogs", "folder for the candidate catalogs")
	only := flag.String("cut", "", "write only this cut, to -file (the Anchor's catalog: seed-or-5)")
	file := flag.String("file", "", "with -cut, the catalog file to write")
	flag.Parse()
	began := time.Now()
	if err := os.MkdirAll(*out, 0o755); err != nil {
		log.Fatal(err)
	}
	table := func(name string, cols int, fn func(f []string)) {
		t := time.Now()
		f, err := os.Open(filepath.Join(*dump, name))
		if err != nil {
			log.Fatal(err)
		}
		defer f.Close()
		st, _ := f.Stat()
		r := bufio.NewReaderSize(f, 1<<20)
		rows := 0
		for {
			line, err := r.ReadString('\n')
			if len(line) > 0 {
				fields := strings.Split(strings.TrimSuffix(line, "\n"), "\t")
				if len(fields) >= cols {
					fn(fields)
					rows++
				}
			}
			if err == io.EOF {
				break
			}
			if err != nil {
				log.Fatal(err)
			}
		}
		log.Printf("%s: %d rows, %.0f MB, %.0fs", name, rows, float64(st.Size())/1e6, time.Since(t).Seconds())
	}
	atoi := func(s string) int32 { v, _ := strconv.Atoi(s); return int32(v) }
	// Kinds: 1 Album, 2 Single, 3 EP. Release groups with a secondary type (live,
	// compilation, remix, soundtrack...) are left out, as on Ares's artist pages.
	kinds := map[string]byte{"1": 'A', "2": 'S', "3": 'E'}
	groups := map[int32]*rg{}
	table("release_group", 5, func(f []string) {
		if k, ok := kinds[f[4]]; ok {
			groups[atoi(f[0])] = &rg{gid: f[1], name: unescape(f[2]), kind: k, credit: atoi(f[3])}
		}
	})
	table("release_group_secondary_type_join", 2, func(f []string) { delete(groups, atoi(f[0])) })
	relGroup := map[int32]int32{}
	table("release", 5, func(f []string) {
		if _, ok := groups[atoi(f[4])]; ok {
			relGroup[atoi(f[0])] = atoi(f[4])
		}
	})
	date := func(release, year string) {
		if year == `\N` {
			return
		}
		g := groups[relGroup[atoi(release)]]
		y := int16(atoi(year))
		if g != nil && y > 1800 && (g.year == 0 || y < g.year) {
			g.year = y
		}
	}
	table("release_country", 3, func(f []string) { date(f[0], f[2]) })
	table("release_unknown_country", 2, func(f []string) { date(f[0], f[1]) })
	relGroup = nil
	// Credits: every artist named on a release group's credit gets it on their page.
	creditArtists := map[int32][]int32{}
	table("artist_credit_name", 3, func(f []string) {
		c := atoi(f[0])
		creditArtists[c] = append(creditArtists[c], atoi(f[2]))
	})
	type artist struct {
		gid, name string
		groups    []*rg
	}
	artists := map[int32]*artist{}
	table("artist", 3, func(f []string) { artists[atoi(f[0])] = &artist{gid: f[1], name: unescape(f[2])} })
	for _, g := range groups {
		for _, a := range creditArtists[g.credit] {
			if x := artists[a]; x != nil {
				x.groups = append(x.groups, g)
			}
		}
	}
	creditArtists = nil
	var withAny []*artist
	for _, a := range artists {
		if len(a.groups) > 0 && a.gid != "89ad4ac3-39f7-470e-963a-56509c546377" { // not "Various Artists"
			sort.Slice(a.groups, func(i, j int) bool { return a.groups[i].year > a.groups[j].year })
			withAny = append(withAny, a)
		}
	}
	sort.Slice(withAny, func(i, j int) bool { return len(withAny[i].groups) > len(withAny[j].groups) })
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	log.Printf("%d release groups (albums, EPs, singles), %d artists with at least one; %.0f MB heap", len(groups), len(withAny), float64(m.HeapAlloc)/1e6)
	seeded := map[string]bool{}
	if *seed != "" {
		f, err := os.Open(*seed)
		if err != nil {
			log.Fatal(err)
		}
		zr, err := gzip.NewReader(f)
		if err != nil {
			log.Fatal(err)
		}
		var s struct {
			Artists map[string]json.RawMessage `json:"artists"`
		}
		if err := json.NewDecoder(zr).Decode(&s); err != nil {
			log.Fatal(err)
		}
		f.Close()
		for id := range s.Artists {
			seeded[id] = true
		}
		log.Printf("the phone's search index has %d artists", len(seeded))
	}
	type cut struct {
		name string
		keep func(a *artist) bool
	}
	cuts := []cut{
		{"seed-artists", func(a *artist) bool { return seeded[a.gid] }},
		{"10-or-more", func(a *artist) bool { return len(a.groups) >= 10 }},
		{"5-or-more", func(a *artist) bool { return len(a.groups) >= 5 }},
		{"3-or-more", func(a *artist) bool { return len(a.groups) >= 3 }},
		{"seed-or-5", func(a *artist) bool { return seeded[a.gid] || len(a.groups) >= 5 }},
		{"all", func(a *artist) bool { return true }},
	}
	type result struct {
		Cut      string  `json:"cut"`
		Artists  int     `json:"artists"`
		Releases int     `json:"release_groups"`
		WithYear float64 `json:"with_year"`
		RawMB    float64 `json:"raw_mb"`
		GzipMB   float64 `json:"gzip_mb"`
	}
	var results []result
	for _, c := range cuts {
		if c.name == "seed-artists" && len(seeded) == 0 || *only != "" && c.name != *only {
			continue
		}
		path := filepath.Join(*out, "anchor-catalog-"+c.name+".tsv.gz")
		if *only != "" && *file != "" {
			path = *file
		}
		f, err := os.Create(path)
		if err != nil {
			log.Fatal(err)
		}
		zw, _ := gzip.NewWriterLevel(f, gzip.BestCompression)
		cw := &counter{w: zw}
		w := bufio.NewWriterSize(cw, 1<<20)
		r := result{Cut: c.name}
		dated := 0
		for _, a := range withAny {
			if !c.keep(a) {
				continue
			}
			r.Artists++
			w.WriteString(a.gid + "\t" + clean(a.name))
			for _, g := range a.groups {
				r.Releases++
				if g.year > 0 {
					dated++
				}
				fmt.Fprintf(w, "\t%s|%c|%d|%s", g.gid, g.kind, g.year, clean(g.name))
			}
			w.WriteByte('\n')
		}
		w.Flush()
		zw.Close()
		f.Close()
		st, _ := os.Stat(path)
		r.RawMB, r.GzipMB = float64(cw.n)/1e6, float64(st.Size())/1e6
		if r.Releases > 0 {
			r.WithYear = float64(dated) / float64(r.Releases)
		}
		results = append(results, r)
		log.Printf("cut %-13s %8d artists %9d release groups (%.0f%% with a year), %7.1f MB raw, %6.1f MB gzip", c.name, r.Artists, r.Releases, 100*r.WithYear, r.RawMB, r.GzipMB)
	}
	b, _ := json.MarshalIndent(results, "", "  ")
	_ = os.WriteFile(filepath.Join(*out, "sizes.json"), b, 0o644)
	fmt.Println(string(b))
	log.Printf("done in %.0fs", time.Since(began).Seconds())
}

type counter struct {
	w io.Writer
	n int64
}

func (c *counter) Write(p []byte) (int, error) {
	k, err := c.w.Write(p)
	c.n += int64(k)
	return k, err
}

// unescape reads PostgreSQL's COPY text escapes.
func unescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	r := strings.NewReplacer(`\\`, `\`, `\t`, " ", `\n`, " ", `\r`, " ")
	return r.Replace(s)
}

func clean(s string) string {
	return strings.NewReplacer("\t", " ", "\n", " ", "|", "/").Replace(s)
}
