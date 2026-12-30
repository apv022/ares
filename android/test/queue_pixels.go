// Check the rendered Android CI queue, including what accessibility cannot
// see. A WebView regression painted strips of the previous page over the
// controls and duplicated text exactly one 512-pixel raster tile below it.
package main

import (
	"fmt"
	"image"
	"image/png"
	"log"
	"os"
)

// Neither fixture has two lines a tile apart. Look for multiple scanlines
// with matching bright glyphs, ignoring the dark gradient and sparse noise.
func repeatedLines(im image.Image) int {
	b := im.Bounds()
	const tile = 512
	bright := func(x, y int) bool {
		_, g, _, _ := im.At(x, y).RGBA()
		return g >= 192*257
	}
	lines := 0
	for y := b.Min.Y + b.Dy()/6 + tile; y < b.Max.Y; y++ {
		count, same := 0, 0
		for x := b.Min.X; x < b.Max.X; x++ {
			if bright(x, y) {
				count++
				if bright(x, y-tile) {
					same++
				}
			}
		}
		if count >= 12 && same*100 > 88*count {
			lines++
		}
	}
	return lines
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
			log.Fatal("repeated queue rendering in ", path)
		}
	}
}
