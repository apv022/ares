package media

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
)

// MP4Tags are the labels written into an M4A file's iTunes-style metadata (moov/udta/meta/
// ilst), which music players on every system read: title, artist, album, album artist, track
// number, year, cover and lyrics. Empty fields are left out.
type MP4Tags struct {
	Title, Artist, Album, AlbumArtist, Year, Lyrics string
	Track, Tracks                                   int
	Cover                                           []byte // JPEG
}

type mp4Box struct {
	typ        string
	start, end int // the whole box, header included
	head       int // header length
}

func mp4Boxes(b []byte, from, to int) ([]mp4Box, error) {
	var out []mp4Box
	for p := from; p < to; {
		if to-p < 8 {
			return nil, errors.New("mp4: truncated box header")
		}
		size, head := int(binary.BigEndian.Uint32(b[p:])), 8
		switch size {
		case 1:
			if to-p < 16 {
				return nil, errors.New("mp4: truncated large box")
			}
			s := binary.BigEndian.Uint64(b[p+8:])
			if s > uint64(to-p) {
				return nil, errors.New("mp4: box too large")
			}
			size, head = int(s), 16
		case 0:
			size = to - p
		}
		if size < head || p+size > to {
			return nil, errors.New("mp4: bad box size")
		}
		out = append(out, mp4Box{typ: string(b[p+4 : p+8]), start: p, end: p + size, head: head})
		p += size
	}
	return out, nil
}

func mp4Make(typ string, payload ...[]byte) []byte {
	n := 8
	for _, p := range payload {
		n += len(p)
	}
	out := make([]byte, 8, n)
	binary.BigEndian.PutUint32(out, uint32(n))
	copy(out[4:], typ)
	for _, p := range payload {
		out = append(out, p...)
	}
	return out
}

func mp4Item(typ string, kind uint32, value []byte) []byte {
	head := make([]byte, 8)
	binary.BigEndian.PutUint32(head, kind)
	return mp4Make(typ, mp4Make("data", head, value))
}

func (t MP4Tags) ilst() []byte {
	var items [][]byte
	text := func(typ, v string) {
		if v != "" {
			items = append(items, mp4Item(typ, 1, []byte(v)))
		}
	}
	text("\xa9nam", t.Title)
	text("\xa9ART", t.Artist)
	text("aART", t.AlbumArtist)
	text("\xa9alb", t.Album)
	text("\xa9day", t.Year)
	text("\xa9lyr", t.Lyrics)
	if t.Track > 0 && t.Track < 1<<16 {
		v := make([]byte, 8)
		binary.BigEndian.PutUint16(v[2:], uint16(t.Track))
		if t.Tracks >= t.Track && t.Tracks < 1<<16 {
			binary.BigEndian.PutUint16(v[4:], uint16(t.Tracks))
		}
		items = append(items, mp4Item("trkn", 0, v))
	}
	if len(t.Cover) > 0 {
		items = append(items, mp4Item("covr", 13, t.Cover))
	}
	return mp4Make("ilst", items...)
}

// WithMP4Tags returns the file with its labels replaced by t. The audio is untouched: only the
// metadata inside moov changes, and when moov comes before the audio, the audio offsets in
// the sample tables move by the same amount. A file this can't change safely (absolute
// fragment offsets, a fragment index) is refused rather than risked.
func WithMP4Tags(data []byte, t MP4Tags) ([]byte, error) {
	top, err := mp4Boxes(data, 0, len(data))
	if err != nil {
		return nil, err
	}
	moovAt, mdatAt := -1, -1
	for i, bx := range top {
		switch bx.typ {
		case "moov":
			if moovAt >= 0 {
				return nil, errors.New("mp4: two moov boxes")
			}
			moovAt = i
		case "mdat":
			if mdatAt < 0 {
				mdatAt = i
			}
		case "moof":
			if absoluteFragments(data, bx) {
				return nil, errors.New("mp4: fragments use absolute offsets")
			}
		}
	}
	if len(top) == 0 || top[0].typ != "ftyp" || moovAt < 0 {
		return nil, errors.New("mp4: not an MP4 file")
	}
	moov := top[moovAt]
	kids, err := mp4Boxes(data, moov.start+moov.head, moov.end)
	if err != nil {
		return nil, err
	}
	// The new udta: what it had, except its old metadata, plus the new metadata.
	var udtaParts [][]byte
	var rest [][]byte
	for _, k := range kids {
		if k.typ != "udta" {
			rest = append(rest, data[k.start:k.end])
			continue
		}
		uk, err := mp4Boxes(data, k.start+k.head, k.end)
		if err != nil {
			return nil, err
		}
		for _, u := range uk {
			if u.typ != "meta" {
				udtaParts = append(udtaParts, data[u.start:u.end])
			}
		}
	}
	hdlr := mp4Make("hdlr", make([]byte, 8), []byte("mdirappl"), make([]byte, 9))
	meta := mp4Make("meta", make([]byte, 4), hdlr, t.ilst())
	udtaParts = append(udtaParts, meta)
	newMoov := mp4Make("moov", append(rest, mp4Make("udta", udtaParts...))...)
	delta := len(newMoov) - (moov.end - moov.start)
	if delta != 0 && mdatAt > moovAt {
		if err := shiftChunkOffsets(newMoov, delta); err != nil {
			return nil, err
		}
	}
	var out bytes.Buffer
	out.Grow(len(data) + delta)
	out.Write(data[:moov.start])
	out.Write(newMoov)
	out.Write(data[moov.end:])
	res := out.Bytes()
	// A fragment index (mfra) names each fragment by its absolute place in the file.
	for _, bx := range top {
		if bx.typ == "mfra" && bx.start > moov.start && delta != 0 {
			if err := shiftFragmentIndex(res, bx.start+delta, bx.end+delta, delta); err != nil {
				return nil, err
			}
		}
	}
	return res, nil
}

// shiftFragmentIndex moves the fragment offsets in an mfra box's tfra tables by delta.
func shiftFragmentIndex(b []byte, from, to, delta int) error {
	kids, err := mp4Boxes(b, from+8, to)
	if err != nil {
		return err
	}
	for _, k := range kids {
		if k.typ != "tfra" {
			continue
		}
		p := k.start + k.head
		if k.end-p < 16 {
			return errors.New("mp4: short tfra")
		}
		v := b[p]
		sizes := binary.BigEndian.Uint32(b[p+8:])
		n := int(binary.BigEndian.Uint32(b[p+12:]))
		tw, w := 4, 4
		if v == 1 {
			tw, w = 8, 8
		}
		rest := int((sizes>>4)&3) + 1 + int((sizes>>2)&3) + 1 + int(sizes&3) + 1
		entry := tw + w + rest
		q := p + 16
		if q+n*entry > k.end {
			return errors.New("mp4: tfra overruns its box")
		}
		for i := 0; i < n; i++ {
			o := q + i*entry + tw
			if w == 4 {
				binary.BigEndian.PutUint32(b[o:], uint32(int64(binary.BigEndian.Uint32(b[o:]))+int64(delta)))
			} else {
				binary.BigEndian.PutUint64(b[o:], uint64(int64(binary.BigEndian.Uint64(b[o:]))+int64(delta)))
			}
		}
	}
	return nil
}

// absoluteFragments reports a movie fragment whose track header names an absolute base offset.
func absoluteFragments(data []byte, moof mp4Box) bool {
	kids, err := mp4Boxes(data, moof.start+moof.head, moof.end)
	if err != nil {
		return true
	}
	for _, k := range kids {
		if k.typ != "traf" {
			continue
		}
		tk, err := mp4Boxes(data, k.start+k.head, k.end)
		if err != nil {
			return true
		}
		for _, x := range tk {
			if x.typ == "tfhd" && x.end-x.start >= x.head+4 && data[x.start+x.head+3]&1 != 0 {
				return true
			}
		}
	}
	return false
}

// shiftChunkOffsets moves every stco and co64 entry in moov by delta.
func shiftChunkOffsets(moov []byte, delta int) error {
	var walk func(from, to int) error
	walk = func(from, to int) error {
		kids, err := mp4Boxes(moov, from, to)
		if err != nil {
			return err
		}
		for _, k := range kids {
			body := k.start + k.head
			switch k.typ {
			case "trak", "mdia", "minf", "stbl":
				if err := walk(body, k.end); err != nil {
					return err
				}
			case "stco", "co64":
				if k.end-body < 8 {
					return errors.New("mp4: short chunk offset table")
				}
				n := int(binary.BigEndian.Uint32(moov[body+4:]))
				w := 4
				if k.typ == "co64" {
					w = 8
				}
				if body+8+n*w > k.end {
					return errors.New("mp4: chunk offset table overruns its box")
				}
				for i := 0; i < n; i++ {
					p := body + 8 + i*w
					if w == 4 {
						v := int64(binary.BigEndian.Uint32(moov[p:])) + int64(delta)
						if v < 0 || v > 1<<32-1 {
							return errors.New("mp4: chunk offset out of range")
						}
						binary.BigEndian.PutUint32(moov[p:], uint32(v))
					} else {
						binary.BigEndian.PutUint64(moov[p:], uint64(int64(binary.BigEndian.Uint64(moov[p:]))+int64(delta)))
					}
				}
			}
		}
		return nil
	}
	kids, err := mp4Boxes(moov, 0, len(moov))
	if err != nil || len(kids) != 1 {
		return errors.New("mp4: bad moov")
	}
	return walk(kids[0].start+kids[0].head, kids[0].end)
}

// MP4Lyrics skips media data even when the metadata follows it. Bound
// both the number of top-level boxes and the allocation on a phone.
func MP4Lyrics(r io.ReaderAt, size int64) string {
	var pos int64
	for i := 0; i < 4096 && pos+8 <= size; i++ {
		var h [8]byte
		if _, err := r.ReadAt(h[:], pos); err != nil {
			return ""
		}
		length := int64(binary.BigEndian.Uint32(h[:]))
		if length < 8 || length > size-pos {
			return ""
		}
		if string(h[4:]) == "moov" {
			if length > 8<<20 {
				return ""
			}
			buf := make([]byte, length)
			if _, err := r.ReadAt(buf, pos); err != nil {
				return ""
			}
			tags, ok := ReadMP4Tags(buf)
			if ok && len(tags.Lyrics) <= 256<<10 {
				return tags.Lyrics
			}
			return ""
		}
		pos += length
	}
	return ""
}

// ReadMP4Tags reads the labels WithMP4Tags writes.
func ReadMP4Tags(data []byte) (MP4Tags, bool) {
	var t MP4Tags
	top, err := mp4Boxes(data, 0, len(data))
	if err != nil {
		return t, false
	}
	find := func(bs []mp4Box, typ string) (mp4Box, bool) {
		for _, b := range bs {
			if b.typ == typ {
				return b, true
			}
		}
		return mp4Box{}, false
	}
	moov, ok := find(top, "moov")
	if !ok {
		return t, false
	}
	kids, _ := mp4Boxes(data, moov.start+moov.head, moov.end)
	udta, ok := find(kids, "udta")
	if !ok {
		return t, false
	}
	uk, _ := mp4Boxes(data, udta.start+udta.head, udta.end)
	meta, ok := find(uk, "meta")
	if !ok || meta.end-meta.start < meta.head+4 {
		return t, false
	}
	mk, _ := mp4Boxes(data, meta.start+meta.head+4, meta.end)
	ilst, ok := find(mk, "ilst")
	if !ok {
		return t, false
	}
	items, _ := mp4Boxes(data, ilst.start+ilst.head, ilst.end)
	for _, it := range items {
		d, _ := mp4Boxes(data, it.start+it.head, it.end)
		box, ok := find(d, "data")
		if !ok || box.end-box.start < box.head+8 {
			continue
		}
		v := data[box.start+box.head+8 : box.end]
		switch it.typ {
		case "\xa9nam":
			t.Title = string(v)
		case "\xa9ART":
			t.Artist = string(v)
		case "aART":
			t.AlbumArtist = string(v)
		case "\xa9alb":
			t.Album = string(v)
		case "\xa9day":
			t.Year = string(v)
		case "\xa9lyr":
			t.Lyrics = string(v)
		case "trkn":
			if len(v) >= 6 {
				t.Track, t.Tracks = int(binary.BigEndian.Uint16(v[2:])), int(binary.BigEndian.Uint16(v[4:]))
			}
		case "covr":
			t.Cover = append([]byte(nil), v...)
		}
	}
	return t, true
}
