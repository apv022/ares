// Command aresdemo runs four disposable Ares nodes on loopback. Do not expose them.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/apv022/ares/internal/node"
)

func main() {
	check := flag.Bool("check", false, "verify index sync, listening and range playback, then exit")
	flag.BoolVar(&rich, "rich", false, "five made-up artists and a lived-in listener library (for screenshots and browser tests)")
	listenerOnly := flag.Bool("listener", false, "use the phone listener permissions")
	flag.StringVar(&uiAddr, "addr", "", "loopback address for the private player (default: any free port)")
	flag.StringVar(&uiToken, "token", "", "session token for the private player (default: random)")
	flag.Parse()
	if err := run(*check, *listenerOnly); err != nil {
		log.Fatal(err)
	}
}

var (
	rich            bool
	uiAddr, uiToken string
)

func run(check, listenerOnly bool) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	root, err := os.MkdirTemp("", "ares-demo-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(root)
	create := func(name, mode string) (*node.Node, error) {
		n, err := node.Open(node.Options{Dir: filepath.Join(root, name), Now: demoNow})
		if err != nil {
			return nil, err
		}
		yes := true
		_, err = n.SetSettings(node.SettingsInput{Mode: &mode, AllowLocal: &yes})
		return n, err
	}
	call := func(n *node.Node, action string, data map[string]any) error {
		in, _ := json.Marshal(data)
		_, err := n.Call(ctx, action, in, false)
		return err
	}
	a, err := create("index-a", "index")
	if err != nil {
		return err
	}
	b, err := create("index-b", "index")
	if err != nil {
		return err
	}
	ia, ib := httptest.NewServer(a.IndexHandler()), httptest.NewServer(b.IndexHandler())
	defer ia.Close()
	defer ib.Close()
	if err = call(b, "ares.node_peer_add", map[string]any{"url": ia.URL}); err != nil {
		return err
	}
	if _, err = b.AddIndex(ib.URL, "Demo index B"); err != nil {
		return err
	}

	var artistURLs []string
	var seeds []richSeed
	if rich {
		serve := func(n *node.Node) string {
			srv := httptest.NewServer(n.MediaHandler())
			artistURLs = append(artistURLs, srv.URL)
			go func() { <-ctx.Done(); srv.Close() }()
			return srv.URL
		}
		create2 := func(dir, mode string) (*node.Node, error) { return create(dir, mode) }
		if seeds, err = publishRich(ctx, create2, serve, call, ia.URL); err != nil {
			return err
		}
	}
	for _, item := range []struct{ dir, name, fixture string }{
		{"harbor", "Glass Harbor", "first-light.ogg"}, {"ember", "Ember Lines", "low-tide.flac"},
	} {
		if rich {
			break
		}
		artist, err := create(item.dir, "creator")
		if err != nil {
			return err
		}
		srv := httptest.NewServer(artist.MediaHandler())
		defer srv.Close()
		artistURLs = append(artistURLs, srv.URL)
		y := true
		if _, err = artist.SetProfile(node.ProfileInput{Name: &item.name, Endpoints: []string{srv.URL}, Discoverable: &y}); err != nil {
			return err
		}
		input, err := os.Open(filepath.Join("fixtures", "audio", item.fixture))
		if err != nil {
			return err
		}
		track, err := artist.UploadAudio(ctx, input, item.fixture)
		_ = input.Close()
		if err != nil {
			return err
		}
		if err = call(artist, "ares.track_edit", map[string]any{"id": track.ID, "rights": "Original Ares test fixture", "visibility": "published"}); err != nil {
			return err
		}
		if _, err = artist.Publish(ctx, false); err != nil {
			return err
		}
		if err = call(artist, "ares.submit", map[string]any{"url": ia.URL}); err != nil {
			return err
		}
	}
	_ = b.SyncPeers(ctx)
	for _, name := range []string{"Glass", "Ember"} {
		results, err := b.Search(ctx, name)
		if err != nil || len(results.Hits) == 0 || (!rich && len(results.Hits) != 1) {
			return fmt.Errorf("index B did not find %s: %v", name, err)
		}
	}
	if rich {
		if err = seedListener(ctx, b, seeds, call); err != nil {
			return fmt.Errorf("seed listener: %w", err)
		}
	}
	token := uiToken
	if token == "" {
		tokenBytes := make([]byte, 24)
		if _, err = rand.Read(tokenBytes); err != nil {
			return err
		}
		token = hex.EncodeToString(tokenBytes)
	}
	ui := httptest.NewUnstartedServer(b.PrivateHandler(node.PrivateOptions{Token: token, Listener: listenerOnly}))
	if uiAddr != "" {
		host, _, splitErr := net.SplitHostPort(uiAddr)
		if splitErr != nil || (host != "127.0.0.1" && host != "localhost" && host != "::1") {
			return errors.New("-addr must be a loopback host:port")
		}
		l, err := net.Listen("tcp", uiAddr)
		if err != nil {
			return err
		}
		ui.Listener.Close()
		ui.Listener = l
	}
	ui.Start()
	defer ui.Close()
	if check {
		res, err := b.Search(ctx, "first light")
		if err != nil {
			return err
		}
		if len(res.Hits) != 1 || res.Hits[0].Track == nil {
			return errors.New("test track not found")
		}
		h := res.Hits[0]
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, ui.URL+"/api/play/"+h.Artist+"/"+h.Track.ID, nil)
		if err != nil {
			return err
		}
		req.Header.Set("Range", "bytes=0-3")
		req.AddCookie(&http.Cookie{Name: "ares_session", Value: token})
		client := http.Client{Timeout: 5 * time.Second}
		response, err := client.Do(req)
		if err != nil {
			return err
		}
		defer response.Body.Close()
		body, err := io.ReadAll(io.LimitReader(response.Body, 1024))
		if err != nil {
			return err
		}
		if response.StatusCode != 206 || string(body) != "OggS" {
			return fmt.Errorf("demo play seek failed: HTTP %d", response.StatusCode)
		}
		b.WaitBackground()
		fmt.Println("Verified two artist hosts, two indexes, signed search, and authenticated range playback.")
		return nil
	}
	fmt.Printf("Artist pages: %s and %s\nIndex A: %s\nIndex B: %s\nPrivate player: %s/login?token=%s\nSearch Glass or Ember. Ctrl+C stops all four demo nodes.\n", artistURLs[0], artistURLs[1], ia.URL, ib.URL, ui.URL, token)
	<-ctx.Done()
	return nil
}
