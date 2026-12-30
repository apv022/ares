package node

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/apv022/ares/internal/browsertest"
)

// coverShotPicture is a made-up cover like APV's "Eye in the Sky" (Dec 23): square, a flat
// teal ground, its title down the left edge and a band name along the top edge.
func coverShotPicture(wide bool) []byte {
	w, h, x0 := 1000, 1000, 0
	if wide {
		w, h, x0 = 1280, 720, 280 // a 16:9 video picture: the cover between black bars
	}
	side := h
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := color.RGBA{0, 0, 0, 255}
			if cx, cy := x-x0, y; cx >= 0 && cx < side {
				c = color.RGBA{38, 128, 140, 255}
				u, v := cx*1000/side, cy*1000/side
				switch {
				case u > 18 && u < 70 && v > 120 && v < 880: // the title, at the left edge
					c = color.RGBA{236, 214, 150, 255}
				case v > 18 && v < 60 && u > 200 && u < 800: // the band, along the top edge
					c = color.RGBA{236, 214, 150, 255}
				case (u-500)*(u-500)+(v-520)*(v-520) < 200*200 && (u-500)*(u-500)+(v-520)*(v-520) > 170*170:
					c = color.RGBA{236, 214, 150, 255} // a ring in the middle
				}
			}
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	_ = jpeg.Encode(&buf, img, &jpeg.Options{Quality: 92})
	return buf.Bytes()
}

// ARES_SHOTS=dir saves the full player with a song's cover, phone-sized (Pixel 9a) and
// desktop-sized, from a square cover and from a 16:9 video picture. Run on the old and the new
// code for before and after pictures.
func TestCoverShotsInBrowser(t *testing.T) {
	exe, dir := browsertest.Executable(), os.Getenv("ARES_SHOTS")
	if exe == "" || dir == "" {
		t.Skip("set ARES_CHROMIUM and ARES_SHOTS")
	}
	for _, wide := range []bool{false, true} {
		n := openTestNode(t)
		lt := importFixture(t, n, "Made Up Song.wav", beepWAV(t))
		m := n.storeCover(context.Background(), coverShotPicture(wide))
		lf := n.folder()
		lf.mu.Lock()
		for i := range lf.local {
			if lf.local[i].ID == lt.ID {
				lf.local[i].Artwork = m
			}
		}
		lf.mu.Unlock()
		srv := httptest.NewServer(n.PrivateHandler(PrivateOptions{Token: "test"}))
		name := "cover-square"
		if wide {
			name = "cover-video"
		}
		for _, size := range []struct {
			w, h   int
			mobile bool
			tag    string
		}{{412, 915, true, "phone"}, {1280, 800, false, "desktop"}} {
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			b, err := browsertest.Launch(ctx, exe)
			if err != nil {
				t.Fatal(err)
			}
			p, err := b.NewPage(ctx, size.w, size.h, size.mobile)
			if err != nil {
				t.Fatal(err)
			}
			if err = p.Go(ctx, srv.URL+"/login?token=test"); err != nil {
				t.Fatal(err)
			}
			_ = p.Go(ctx, srv.URL+"/#library")
			if err := p.WaitFor(ctx, `document.querySelector('#history-on')`, 15*time.Second); err != nil {
				t.Fatal(err)
			}
			_ = p.Eval(ctx, `document.querySelector('[data-lib=saved]').click()`, nil)
			if err := p.WaitFor(ctx, `document.querySelector('#library .trow .trow-main')`, 15*time.Second); err != nil {
				t.Fatal(err, p.Errors)
			}
			_ = p.Eval(ctx, `document.querySelector('#library .trow .trow-main').click()`, nil)
			if err := p.WaitFor(ctx, `document.querySelector('#audio').currentTime > 0.1`, 10*time.Second); err != nil {
				t.Fatal(err, p.Errors)
			}
			_ = p.Eval(ctx, `document.querySelector('#audio').pause(); document.querySelector('#now-playing').showModal()`, nil)
			if err := p.WaitFor(ctx, `[...document.querySelectorAll('.np-art img')].some(i => i.complete && i.naturalWidth > 0)`, 10*time.Second); err != nil {
				t.Fatal(err, p.Errors)
			}
			time.Sleep(700 * time.Millisecond)
			if err := p.Screenshot(ctx, filepath.Join(dir, name+"-"+size.tag+".png")); err != nil {
				t.Fatal(err)
			}
			b.Close()
			cancel()
		}
		srv.Close()
	}
}
