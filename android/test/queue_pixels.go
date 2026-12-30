// Check what Android actually painted in the player queue and its menu.
// The CI WebView has repeated strips one or two raster tiles away.
package main

import (
	"fmt"
	"image"
	"image/png"
	"log"
	"os"
)

// These fixtures have no repeated glyphs a tile apart. A partial copy can
// appear above or below the original, so measure the smaller bright run.
// A 512-pixel tile can have a one-pixel overlap on both edges.
func repeatedLines(im image.Image) int {
	b := im.Bounds()
	w, h := b.Dx(), b.Dy()
	mask := make([]bool, w*h)
	counts := make([]int, h)
	for y := h / 6; y < h; y++ {
		for x := 0; x < w; x++ {
			_, g, _, _ := im.At(x+b.Min.X, y+b.Min.Y).RGBA()
			if g >= 192*257 {
				mask[y*w+x] = true
				counts[y]++
			}
		}
	}
	worst := 0
	for _, delta := range []int{510, 512, 1020, 1024} {
		lines := 0
		for y := h/6 + delta; y < h; y++ {
			count := min(counts[y], counts[y-delta])
			if count < 12 {
				continue
			}
			same := 0
			for x := 0; x < w; x++ {
				if mask[y*w+x] && mask[(y-delta)*w+x] {
					same++
				}
			}
			if same*100 > 88*count {
				lines++
			}
		}
		worst = max(worst, lines)
	}
	return worst
}

func main() {
	for _, path := range os.Args[1:] {
		f, err := os.Open(path)
		if err != nil {
			log.Fatal(err)
		}
		im, err := png.Decode(f)
		f.Close()
		if err != nil {
			log.Fatal(err)
		}
		n := repeatedLines(im)
		fmt.Printf("%s at %dx%d, repeated lines %d\n", path, im.Bounds().Dx(), im.Bounds().Dy(), n)
		if n >= 8 {
			log.Fatal("repeated player rendering in ", path)
		}
	}
}
