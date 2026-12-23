package main

import (
	"compress/gzip"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The builder keeps the most played songs, finds columns by name, and writes Ares's shape.
func TestBuildSeed(t *testing.T) {
	dir := t.TempDir()
	canon := "id,artist_credit_id,artist_mbids,artist_credit_name,release_mbid,release_name,recording_mbid,recording_name,combined_lookup,score\n" +
		"1,10,{a1},Harbor Lights,rel1,Shore,rec1,Starlight Hollow,x,1\n" +
		"2,11,\"{a2,a3}\",Two & Three,rel2,Duets,rec2,\"Song, With Comma\",x,1\n" +
		"3,12,{a4},Nobody Plays,rel3,Quiet,rec3,Unheard,x,1\n"
	pop := "recording_mbid,total_listen_count,total_user_count\nrec1,500,40\nrec2,9000,300\n"
	os.WriteFile(filepath.Join(dir, "canon.csv"), []byte(canon), 0o600)
	os.WriteFile(filepath.Join(dir, "pop.csv"), []byte(pop), 0o600)
	out := filepath.Join(dir, "seed.json.gz")
	cmd := exec.Command("go", "run", ".", "-canonical", filepath.Join(dir, "canon.csv"), "-popularity", filepath.Join(dir, "pop.csv"), "-out", out)
	if b, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(b), "2 songs") {
		t.Fatalf("%v %s", err, b)
	}
	f, _ := os.Open(out)
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var s seed
	if err := json.NewDecoder(zr).Decode(&s); err != nil {
		t.Fatal(err)
	}
	if s.Songs["rec3"] != nil || s.Songs["rec1"].Title != "Starlight Hollow" || s.Songs["rec2"].Title != "Song, With Comma" ||
		s.Songs["rec2"].ArtistID != "a2" || s.Songs["rec2"].Releases <= s.Songs["rec1"].Releases || s.Artists["a1"].Name != "Harbor Lights" {
		t.Fatalf("%+v %+v", s.Songs, s.Artists)
	}
}

// Without listen counts, the redirect file ranks songs by how many recordings point at them,
// and only the best -songs are kept.
func TestBuildSeedFromRedirects(t *testing.T) {
	dir := t.TempDir()
	var canon strings.Builder
	canon.WriteString("id,artist_credit_id,artist_mbids,artist_credit_name,release_mbid,release_name,recording_mbid,recording_name,combined_lookup,score,year\n")
	red := "recording_mbid,canonical_recording_mbid,canonical_release_mbid\n"
	for i := 1; i <= 50; i++ {
		canon.WriteString(fmt.Sprintf("%d,1,{a%d},Artist %d,rel%d,Album %d,rec%d,Song %d,x,1,2000\n", i, i, i, i, i, i, i))
		for k := 0; k < i%7; k++ { // song i has i%7 other recordings
			red += fmt.Sprintf("dup%d-%d,rec%d,rel%d\n", i, k, i, i)
		}
	}
	os.WriteFile(filepath.Join(dir, "canon.csv"), []byte(canon.String()), 0o600)
	os.WriteFile(filepath.Join(dir, "red.csv"), []byte(red), 0o600)
	out := filepath.Join(dir, "seed.json.gz")
	cmd := exec.Command("go", "run", ".", "-canonical", filepath.Join(dir, "canon.csv"), "-redirects", filepath.Join(dir, "red.csv"), "-songs", "7", "-out", out)
	if b, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(b), "7 songs") {
		t.Fatalf("%v %s", err, b)
	}
	f, _ := os.Open(out)
	defer f.Close()
	zr, _ := gzip.NewReader(f)
	var s seed
	if err := json.NewDecoder(zr).Decode(&s); err != nil {
		t.Fatal(err)
	}
	for id := range s.Songs { // every kept song has 6 other recordings, the most
		var n int
		fmt.Sscanf(id, "rec%d", &n)
		if n%7 != 6 {
			t.Fatalf("kept %s with %d others: %v", id, n%7, s.Songs)
		}
	}
}
