package media

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/jpeg"
	_ "image/png" // cover art may be PNG
	"io"
	"slices"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp" // yt-dlp writes most thumbnails as WebP
)

// MaxPictureBytes bounds an embedded or sidecar picture before it is decoded.
const MaxPictureBytes = 8 << 20

// ReadPicture returns the front cover (or first picture) embedded in a FLAC or MP3 file, or nil.
func ReadPicture(typ string, r io.Reader) []byte {
	switch typ {
	case "audio/flac":
		return flacPicture(r)
	case "audio/mpeg":
		return id3Picture(r)
	}
	return nil
}

func flacPicture(r io.Reader) []byte {
	r = io.LimitReader(r, 16<<20)
	var h [4]byte
	if _, err := io.ReadFull(r, h[:]); err != nil || string(h[:]) != "fLaC" {
		return nil
	}
	var first []byte
	for i := 0; i < 128; i++ {
		if _, err := io.ReadFull(r, h[:]); err != nil {
			return first
		}
		length := int(h[1])<<16 | int(h[2])<<8 | int(h[3])
		if h[0]&0x7f == 6 && length <= MaxPictureBytes+4096 {
			b := make([]byte, length)
			if _, err := io.ReadFull(r, b); err != nil {
				return first
			}
			kind, data := parseFLACPicture(b)
			if data != nil && kind == 3 {
				return data
			}
			if first == nil {
				first = data
			}
		} else if _, err := io.CopyN(io.Discard, r, int64(length)); err != nil {
			return first
		}
		if h[0]&0x80 != 0 {
			break
		}
	}
	return first
}

// parseFLACPicture reads a METADATA_BLOCK_PICTURE body.
func parseFLACPicture(b []byte) (uint32, []byte) {
	u32 := func() (uint32, bool) {
		if len(b) < 4 {
			return 0, false
		}
		v := binary.BigEndian.Uint32(b)
		b = b[4:]
		return v, true
	}
	kind, ok := u32()
	if !ok {
		return 0, nil
	}
	for i := 0; i < 2; i++ { // MIME type, description
		l, ok := u32()
		if !ok || int(l) > len(b) {
			return 0, nil
		}
		b = b[l:]
	}
	if len(b) < 20 {
		return 0, nil
	}
	b = b[16:] // width, height, depth, colours
	l, _ := u32()
	if int(l) > len(b) || l == 0 {
		return 0, nil
	}
	return kind, b[:l]
}

func id3Picture(r io.Reader) []byte {
	var h [10]byte
	if _, err := io.ReadFull(r, h[:]); err != nil || string(h[:3]) != "ID3" || h[3] < 3 || h[3] > 4 {
		return nil
	}
	size := syncsafe(h[6:10])
	if size > 16<<20 {
		return nil
	}
	body := make([]byte, size)
	if _, err := io.ReadFull(r, body); err != nil {
		return nil
	}
	if h[5]&0x40 != 0 && len(body) >= 4 { // extended header
		ext := int(binary.BigEndian.Uint32(body))
		if h[3] == 4 {
			ext = syncsafe(body[:4])
		} else {
			ext += 4
		}
		if ext > len(body) {
			return nil
		}
		body = body[ext:]
	}
	var first []byte
	for len(body) >= 10 && body[0] != 0 {
		id := string(body[:4])
		fl := int(binary.BigEndian.Uint32(body[4:8]))
		if h[3] == 4 {
			fl = syncsafe(body[4:8])
		}
		if fl < 0 || fl > len(body)-10 {
			break
		}
		f := body[10 : 10+fl]
		body = body[10+fl:]
		if id != "APIC" || len(f) < 4 {
			continue
		}
		enc := f[0]
		rest := f[1:]
		i := bytes.IndexByte(rest, 0) // MIME type
		if i < 0 || i+2 > len(rest) {
			continue
		}
		kind := rest[i+1]
		rest = rest[i+2:]
		// Description, terminated by one or two zero bytes depending on the encoding.
		if enc == 1 || enc == 2 {
			j := 0
			for ; j+1 < len(rest); j += 2 {
				if rest[j] == 0 && rest[j+1] == 0 {
					break
				}
			}
			if j+2 > len(rest) {
				continue
			}
			rest = rest[j+2:]
		} else {
			j := bytes.IndexByte(rest, 0)
			if j < 0 {
				continue
			}
			rest = rest[j+1:]
		}
		if len(rest) == 0 {
			continue
		}
		if kind == 3 {
			return rest
		}
		if first == nil {
			first = rest
		}
	}
	return first
}

// SquareCover decodes a JPEG, PNG or WebP picture, crops it to a centred square (video
// thumbnails are 16:9 with the cover in the middle) and returns it as a JPEG of at most max
// pixels on each side.
func SquareCover(data []byte, max int) ([]byte, error) {
	if len(data) == 0 || len(data) > MaxPictureBytes {
		return nil, errors.New("no usable picture")
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > MaxArtPixels*2 || cfg.Height > MaxArtPixels*2 {
		return nil, errors.New("no usable picture")
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	b := trimBars(img)
	side := min(b.Dx(), b.Dy())
	x0, y0 := b.Min.X+(b.Dx()-side)/2, b.Min.Y+(b.Dy()-side)/2
	out := min(side, max)
	dst := image.NewRGBA(image.Rect(0, 0, out, out))
	draw.CatmullRom.Scale(dst, dst.Bounds(), img, image.Rect(x0, y0, x0+side, y0+side), draw.Src, nil)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 88}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// trimBars finds the picture inside flat bars at its edges: a YouTube video picture of a song
// is often the square album cover with black bars above and below (a 4:3 frame around 16:9)
// and grey or blurred bars at the sides. Each edge loses rows or columns while they are one
// even color, so the square crop that follows takes the cover, not the bars.
func trimBars(img image.Image) image.Rectangle {
	b := img.Bounds()
	// Repeat: black bars first, then the grey bars inside them.
	for pass := 0; pass < 3; pass++ {
		r := b
		for r.Dy() > b.Dy()/5 && flatLine(img, r.Min.X, r.Max.X, r.Min.Y, true) {
			r.Min.Y++
		}
		for r.Dy() > b.Dy()/5 && flatLine(img, r.Min.X, r.Max.X, r.Max.Y-1, true) {
			r.Max.Y--
		}
		for r.Dx() > b.Dx()/5 && flatLine(img, r.Min.Y, r.Max.Y, r.Min.X, false) {
			r.Min.X++
		}
		for r.Dx() > b.Dx()/5 && flatLine(img, r.Min.Y, r.Max.Y, r.Max.X-1, false) {
			r.Max.X--
		}
		if r == b {
			break
		}
		b = r
	}
	// Bars around a cover leave a square. Anything else (a plain cover with a small motif in
	// the middle, or a flat picture) keeps its whole frame.
	o := img.Bounds()
	if b == o || b.Dx() < o.Dx()/4 || b.Dy() < o.Dy()/4 {
		return o
	}
	if ratio := float64(b.Dx()) / float64(b.Dy()); ratio < 0.9 || ratio > 1.11 {
		return o
	}
	return b
}

// flatLine reports whether one row (or column) is a single even color: nearly every sample
// within about 24 of 255 of the line's middle color on each channel, allowing for JPEG noise
// and the few pixels where the cover's edge bleeds into a bar.
func flatLine(img image.Image, from, to, at int, row bool) bool {
	n := to - from
	if n < 8 {
		return false
	}
	step := max(1, n/96)
	var px [][3]uint32
	for i := from; i < to; i += step {
		var c [3]uint32
		if row {
			c[0], c[1], c[2], _ = img.At(i, at).RGBA()
		} else {
			c[0], c[1], c[2], _ = img.At(at, i).RGBA()
		}
		px = append(px, c)
	}
	var mid [3]uint32
	for k := range mid {
		vals := make([]uint32, len(px))
		for i, c := range px {
			vals[i] = c[k]
		}
		slices.Sort(vals)
		mid[k] = vals[len(vals)/2]
	}
	near := 0
	for _, c := range px {
		ok := true
		for k := range c {
			d := int(c[k]) - int(mid[k])
			if d < -24*257 || d > 24*257 {
				ok = false
			}
		}
		if ok {
			near++
		}
	}
	return near*100 >= len(px)*94
}
