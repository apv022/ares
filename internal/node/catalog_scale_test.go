package node

import (
	"bufio"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"runtime"
	"testing"
	"time"
)

// TestCatalogScale builds a made-up catalog the size of the real one (212,000 artists, about
// 200 MB) and checks how long the Anchor takes to read it and how much memory it keeps.
// It runs only with ARES_CATALOG_SCALE=1.
func TestCatalogScale(t *testing.T) {
	if os.Getenv("ARES_CATALOG_SCALE") == "" {
		t.Skip("set ARES_CATALOG_SCALE=1")
	}
	n := openTestNode(t)
	f, err := os.Create(n.catalogPath())
	if err != nil {
		t.Fatal(err)
	}
	w := bufio.NewWriter(f)
	for i := 0; i < 212000; i++ {
		fmt.Fprintf(w, "%08x-1111-4111-8111-111111111111\tMade Up Artist Number %d", i, i)
		for j := 0; j < 14; j++ {
			fmt.Fprintf(w, "\t%08x-2222-4222-8222-%012d|A|2001|An Invented Album Title %d", i, j, j)
		}
		w.WriteString("\n")
	}
	w.Flush()
	st, _ := f.Stat()
	f.Close()
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	began := time.Now()
	k := n.loadCatalog()
	took := time.Since(began)
	runtime.GC()
	runtime.ReadMemStats(&after)
	t.Logf("%d artists, %.0f MB file: read in %v, %.0f MB kept in memory", k, float64(st.Size())/1e6, took.Round(time.Millisecond), float64(after.HeapAlloc-before.HeapAlloc)/1e6)
	began = time.Now()
	for i := 0; i < 100; i++ {
		if _, al, ok := n.catalogArtist(fmt.Sprintf("%08x-1111-4111-8111-111111111111", i*2000)); !ok || len(al) != 14 {
			t.Fatal("lookup")
		}
	}
	t.Logf("artist lookup: %v each", time.Since(began)/100)
	began = time.Now()
	res := n.searchCatalog("artist number 4242", 10)
	t.Logf("search: %v, %d hits", time.Since(began), len(res))
}

// TestCatalogFile reads a built catalog (ARES_CATALOG_FILE, gzipped), as an Anchor would:
// the Anchor catalog workflow runs it before attaching the file, so a file the app can't read
// is never published.
func TestCatalogFile(t *testing.T) {
	path := os.Getenv("ARES_CATALOG_FILE")
	if path == "" {
		t.Skip("set ARES_CATALOG_FILE")
	}
	n := openTestNode(t)
	in, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	zr, err := gzip.NewReader(in)
	if err != nil {
		t.Fatal(err)
	}
	out, err := os.Create(n.catalogPath())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, zr); err != nil {
		t.Fatal(err)
	}
	out.Close()
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	began := time.Now()
	k := n.loadCatalog()
	took := time.Since(began)
	runtime.GC()
	runtime.ReadMemStats(&after)
	if k < 100000 {
		t.Fatalf("only %d artists", k)
	}
	t.Logf("%d artists: read in %v, %.0f MB kept in memory", k, took.Round(time.Millisecond), float64(after.HeapAlloc-before.HeapAlloc)/1e6)
	n.catalog.mu.Lock()
	sample := []string{n.catalog.names[0].id, n.catalog.names[k/2].id, n.catalog.names[k-1].id}
	n.catalog.mu.Unlock()
	years, groups := 0, 0
	for _, id := range sample {
		name, albums, ok := n.catalogArtist(id)
		if !ok || name == "" || len(albums) == 0 {
			t.Fatalf("artist %s: %q %d %v", id, name, len(albums), ok)
		}
		for _, a := range albums {
			groups++
			if a.Year != "" {
				years++
			}
			if a.Type == "" || a.Title == "" {
				t.Fatalf("release group without kind or title: %+v", a)
			}
		}
	}
	t.Logf("sampled %d release groups, %d with a year", groups, years)
	for _, q := range []string{"the", "john", "orchestra"} {
		if len(n.searchCatalog(q, 10)) == 0 {
			t.Fatalf("no artist matches %q", q)
		}
	}
}
