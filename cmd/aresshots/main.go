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
	"os/exec"
	"path/filepath"
	"strings"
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
	// Record: Steps before "record" set the scene up; the rest are recorded as a video
	// (name.mp4, with ffmpeg) instead of taking a screenshot. "touch:x0,y0,x1,y1" drags a
	// finger in CSS pixels.
	Record bool `json:"record"`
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
		shootOrRecord := shoot
		path := filepath.Join(*out, s.Name+".png")
		if s.Record {
			shootOrRecord, path = record, filepath.Join(*out, s.Name)
		}
		if err := shootOrRecord(ctx, b, *base, *token, s, path); err != nil {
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
	if err := runSteps(ctx, p, s.Steps, true); err != nil {
		return err
	}
	time.Sleep(400 * time.Millisecond)
	p.Drain()
	if len(p.Errors) > 0 {
		log.Printf("%s: page errors: %v", s.Name, p.Errors)
	}
	return p.Screenshot(ctx, path)
}

// runSteps runs scene steps. Without drain (while recording), waits poll by Eval alone.
func runSteps(ctx context.Context, p *browsertest.Page, steps []string, drain bool) error {
	for _, step := range steps {
		if strings.HasPrefix(step, "touch:") {
			var x0, y0, x1, y1 float64
			fmt.Sscanf(step[6:], "%f,%f,%f,%f", &x0, &y0, &x1, &y1)
			if err := p.Touch(ctx, x0, y0, x1, y1); err != nil {
				return err
			}
			continue
		}
		if !drain && strings.HasPrefix(step, "wait:") {
			ok := false
			for i := 0; i < 100 && !ok; i++ {
				_ = p.Eval(ctx, "!!("+step[5:]+")", &ok)
				if !ok {
					time.Sleep(100 * time.Millisecond)
				}
			}
			if !ok {
				return fmt.Errorf("timed out: %s", step)
			}
			continue
		}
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
	return nil
}

// record sets the scene up with the steps before "record", records the rest, and turns the
// frames into dir.mp4 at their real timing.
func record(ctx context.Context, b *browsertest.Browser, base, token string, s scene, dir string) error {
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
	setup, rest := s.Steps, []string(nil)
	for i, st := range s.Steps {
		if st == "record" {
			setup, rest = s.Steps[:i], s.Steps[i+1:]
		}
	}
	if err := runSteps(ctx, p, setup, true); err != nil {
		return err
	}
	_ = os.RemoveAll(dir)
	n, err := p.Record(ctx, dir, func() error { return runSteps(ctx, p, rest, false) })
	if err != nil {
		return err
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "frames.txt"))
	times := strings.Fields(string(raw))
	var list strings.Builder
	for i := 1; i <= n && i <= len(times); i++ {
		d := 1.0 / 30
		if i < len(times) {
			var a, c float64
			fmt.Sscan(times[i-1], &a)
			fmt.Sscan(times[i], &c)
			d = c - a
		}
		fmt.Fprintf(&list, "file 'frame-%05d.jpg'\nduration %.4f\n", i, d)
	}
	fmt.Fprintf(&list, "file 'frame-%05d.jpg'\n", n)
	if err := os.WriteFile(filepath.Join(dir, "list.txt"), []byte(list.String()), 0o644); err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, "ffmpeg", "-y", "-loglevel", "error", "-f", "concat", "-safe", "0", "-i", filepath.Join(dir, "list.txt"),
		"-vf", "fps=30,scale=trunc(iw/2)*2:trunc(ih/2)*2", "-pix_fmt", "yuv420p", dir+".mp4")
	cmd.Stderr = os.Stderr
	return cmd.Run()
}
