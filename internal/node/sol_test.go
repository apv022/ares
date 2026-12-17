package node

import (
	"context"
	"crypto/sha256"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/apv022/ares"
	"github.com/apv022/ares/internal/record"
	"github.com/apv022/sol/sdk/go/sol"
	"github.com/apv022/sol/sdk/go/sol/memsol"
)

// Under Sol, media lives in Sol blobs and the published record goes to the person's own
// "catalog" feed, so a second device holding the same artist key serves the same catalog.
func TestSolDevicesShareOneCatalog(t *testing.T) {
	net := memsol.New()
	alice := net.AddPerson("Alice")
	phone := alice.AddDevice("phone", false)
	m, err := sol.ParseManifest(ares.ManifestJSON)
	if err != nil {
		t.Fatal(err)
	}
	alice.Install(m, http.NotFoundHandler())

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	desk, err := Open(Options{Dir: t.TempDir(), Sol: alice.Devices[0].Client("ares"), Logf: t.Logf})
	if err != nil {
		t.Fatal(err)
	}
	mode := ModeCreator
	if _, err := desk.SetSettings(SettingsInput{Mode: &mode}); err != nil {
		t.Fatal(err)
	}
	f, _ := os.Open("../../fixtures/audio/first-light.ogg")
	tr, err := desk.UploadAudio(ctx, f, "first-light.ogg")
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	pubVis := "published"
	if _, err := desk.UpdateTrack(TrackInput{ID: tr.ID, Visibility: &pubVis}); err != nil {
		t.Fatal(err)
	}
	name := "Desk Artist"
	if _, err := desk.SetProfile(ProfileInput{Name: &name, Endpoints: []string{testOnion}}); err != nil {
		t.Fatal(err)
	}
	res, err := desk.Publish(ctx, false)
	if err != nil {
		t.Fatal(err)
	}

	// The phone imports the same key, then picks the record up from the feed.
	keyFile := filepath.Join(t.TempDir(), "artist.key")
	if _, err := desk.ExportKeyTo(keyFile); err != nil {
		t.Fatal(err)
	}
	ph, err := Open(Options{Dir: t.TempDir(), Sol: phone.Client("ares"), Logf: t.Logf})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ph.SetSettings(SettingsInput{Mode: &mode}); err != nil {
		t.Fatal(err)
	}
	if _, err := ph.ImportKey(keyFile, false); err != nil {
		t.Fatal(err)
	}
	ph.Start(ctx)
	defer ph.Stop()
	deadline := time.Now().Add(5 * time.Second)
	for ph.Served() == nil && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	v := ph.Served()
	if v == nil || v.Seq != res.Seq || v.Artist != desk.ArtistID() {
		t.Fatalf("phone serves %+v, want seq %d", v, res.Seq)
	}
	// And its read-only listener serves the media from Sol blobs.
	srv := httptest.NewServer(ph.MediaHandler())
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/ares/v1/media/" + record.HashHex(tr.Media.Hash))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || record.HashBytes(sum(b)) != tr.Media.Hash {
		t.Fatalf("phone media: %d", resp.StatusCode)
	}
}

func sum(b []byte) []byte { s := sha256.Sum256(b); return s[:] }

func TestOnionStatusReturnsOnlyTheMatchingMediaService(t *testing.T) {
	addr := strings.Repeat("b", 56) + ".onion"
	raw := []byte(`[{"name":"unrelated","port":8080,"address":"private.onion"},{"name":"ares-media","port":9999,"address":"wrong.onion"},{"name":"ares-media","port":8080,"address":"` + addr + `","onion_port":8081}]`)
	s, err := matchingOnionStatus(raw, "8080")
	if err != nil || s.Address != "http://"+addr+":8081" {
		t.Fatalf("matched status %+v, %v", s, err)
	}
	s, err = matchingOnionStatus(raw, "8181")
	if err != nil || s.Address != "" {
		t.Fatalf("unrelated service leaked: %+v, %v", s, err)
	}
}
