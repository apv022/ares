// Command aresshots takes screenshots of a running private player with headless Chromium, for
// the README, the website and before/after reviews. It is a development tool; start a demo
// first (`go run ./cmd/aresdemo -rich -addr 127.0.0.1:8090 -token devtoken`).
//
//	ARES_CHROMIUM=/path/to/chromium go run ./cmd/aresshots -base http://127.0.0.1:8090 \
//	  -token devtoken -scenes scripts/screens/after.json -out /tmp/shots
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/apv022/ares/internal/browsertest"
)

// scene is one screenshot: a viewport, a page and JavaScript steps run before the capture.
// Each step is awaited; a step that starts with "wait:" polls until its expression is truthy.
type scene struct {
	Name   string   `json:"name"`
	Width  int      `json:"width"`
	Height int      `json:"height"`
	Mobile bool     `json:"mobile"`
	Hash   string   `json:"hash"`
	Steps  []string `json:"steps"`
}

func main() {
	base := flag.String("base", "http://127.0.0.1:8090", "private player base URL (loopback)")
	token := flag.String("token", "", "session token")
	scenes := flag.String("scenes", "", "JSON file with the scenes")
	out := flag.String("out", "shots", "output directory")
	flag.Parse()
	exe := browsertest.Executable()
	if exe == "" {
		log.Fatal("set ARES_CHROMIUM to a Chromium executable")
	}
	data, err := os.ReadFile(*scenes)
	if err != nil {
		log.Fatal(err)
	}
	var list []scene
	if err := json.Unmarshal(data, &list); err != nil {
		log.Fatal(err)
	}
	if err := os.MkdirAll(*out, 0o755); err != nil {
		log.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	b, err := browsertest.Launch(ctx, exe)
	if err != nil {
		log.Fatal(err)
	}
	defer b.Close()
	failed := false
	for _, s := range list {
		if err := shoot(ctx, b, *base, *token, s, filepath.Join(*out, s.Name+".png")); err != nil {
			log.Printf("%s: %v", s.Name, err)
			failed = true
			continue
		}
		fmt.Println(s.Name)
	}
	if failed {
		os.Exit(1)
	}
}

func shoot(ctx context.Context, b *browsertest.Browser, base, token string, s scene, path string) error {
	p, err := b.NewPage(ctx, s.Width, s.Height, s.Mobile)
	if err != nil {
		return err
	}
	if err := p.Go(ctx, base+"/login?token="+token); err != nil {
		return err
	}
	if err := p.Go(ctx, base+"/#"+s.Hash); err != nil {
		return err
	}
	time.Sleep(700 * time.Millisecond)
	for _, step := range s.Steps {
		if len(step) > 5 && step[:5] == "wait:" {
			if err := p.WaitFor(ctx, step[5:], 10*time.Second); err != nil {
				return err
			}
			continue
		}
		if len(step) > 6 && step[:6] == "sleep:" {
			var ms int
			fmt.Sscan(step[6:], &ms)
			time.Sleep(time.Duration(ms) * time.Millisecond)
			continue
		}
		if err := p.Eval(ctx, step, nil); err != nil {
			return err
		}
	}
	time.Sleep(400 * time.Millisecond)
	p.Drain()
	if len(p.Errors) > 0 {
		log.Printf("%s: page errors: %v", s.Name, p.Errors)
	}
	return p.Screenshot(ctx, path)
}
