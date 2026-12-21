package media

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/apv022/ares/internal/record"
)

// ReadTags reads display tags (title, artist, album, track number, genre, lyrics, ReplayGain)
// from FLAC Vorbis comments, Ogg (Opus or Vorbis) comment headers or an MP3's ID3v2 tag. It
// inspects at most the first 256 KiB. Tags are suggestions, never evidence of authorship.
func ReadTags(typ string, r io.Reader) (FLACTags, error) {
	switch typ {
	case "audio/flac":
		return ReadFLACTags(r)
	case "audio/ogg":
		return readOggTags(io.LimitReader(r, 256<<10))
	case "audio/mpeg":
		return readID3Tags(io.LimitReader(r, 256<<10))
	}
	return FLACTags{}, fmt.Errorf("no tag reader for %s", typ)
}

// readOggTags finds the second packet of the first logical stream (the comment header) and
// parses it like a FLAC Vorbis comment block.
func readOggTags(r io.Reader) (FLACTags, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return FLACTags{}, err
	}
	var packets [][]byte
	var cur []byte
	var serial uint32
	first := true
	for len(data) >= 27 && len(packets) < 2 {
		if string(data[:4]) != "OggS" || data[4] != 0 {
			return FLACTags{}, fmt.Errorf("invalid Ogg page")
		}
		s := binary.LittleEndian.Uint32(data[14:18])
		n := int(data[26])
		if len(data) < 27+n {
			break
		}
		lacing := data[27 : 27+n]
		body := data[27+n:]
		total := 0
		for _, l := range lacing {
			total += int(l)
		}
		if len(body) < total {
			break
		}
		if first {
			serial, first = s, false
		}
		if s == serial {
			off := 0
			for _, l := range lacing {
				cur = append(cur, body[off:off+int(l)]...)
				off += int(l)
				if len(cur) > 192<<10 {
					return FLACTags{}, fmt.Errorf("Ogg comment header too large")
				}
				if l < 255 {
					packets = append(packets, cur)
					cur = nil
					if len(packets) == 2 {
						break
					}
				}
			}
		}
		data = body[total:]
	}
	if len(packets) < 2 {
		return FLACTags{}, fmt.Errorf("no Ogg comment header")
	}
	c := packets[1]
	switch {
	case bytes.HasPrefix(c, []byte("OpusTags")):
		c = c[8:]
	case len(c) > 7 && c[0] == 3 && string(c[1:7]) == "vorbis":
		c = c[7:]
		// A Vorbis comment header ends with a framing bit after the comments.
		if t, err := parseFLACComments(c); err == nil {
			return t, nil
		}
		if len(c) > 0 {
			c = c[:len(c)-1]
		}
	default:
		return FLACTags{}, fmt.Errorf("unknown Ogg comment header")
	}
	t, err := parseFLACComments(c)
	if err != nil && bytes.HasPrefix(packets[1], []byte("OpusTags")) {
		// Opus allows padding after the comments; parse up to the last whole comment.
		return parseCommentsLenient(c)
	}
	return t, err
}

// parseCommentsLenient accepts trailing bytes after the declared comments.
func parseCommentsLenient(b []byte) (FLACTags, error) {
	if len(b) < 8 {
		return FLACTags{}, fmt.Errorf("truncated comments")
	}
	v := binary.LittleEndian.Uint32(b)
	if uint64(v)+8 > uint64(len(b)) {
		return FLACTags{}, fmt.Errorf("truncated vendor")
	}
	rest := b[4+v:]
	n := binary.LittleEndian.Uint32(rest)
	end := 4 + int(v) + 4
	p := rest[4:]
	for i := uint32(0); i < n && i < 256; i++ {
		if len(p) < 4 {
			return FLACTags{}, fmt.Errorf("truncated comment")
		}
		l := binary.LittleEndian.Uint32(p)
		if uint64(l)+4 > uint64(len(p)) {
			return FLACTags{}, fmt.Errorf("truncated comment")
		}
		p = p[4+l:]
		end += 4 + int(l)
	}
	return parseFLACComments(b[:end])
}

// readID3Tags reads an ID3v2.3 or v2.4 tag at the start of an MP3.
func readID3Tags(r io.Reader) (FLACTags, error) {
	var h [10]byte
	if _, err := io.ReadFull(r, h[:]); err != nil || string(h[:3]) != "ID3" {
		return FLACTags{}, fmt.Errorf("no ID3v2 tag")
	}
	ver, flags := h[3], h[5]
	if ver != 3 && ver != 4 {
		return FLACTags{}, fmt.Errorf("unsupported ID3v2.%d", ver)
	}
	if flags&0x80 != 0 {
		return FLACTags{}, fmt.Errorf("unsynchronised ID3 tags are not read")
	}
	size := syncsafe(h[6:10])
	if size > 256<<10 {
		size = 256 << 10
	}
	body := make([]byte, size)
	n, _ := io.ReadFull(r, body)
	body = body[:n]
	if flags&0x40 != 0 && len(body) >= 4 { // extended header
		ext := int(binary.BigEndian.Uint32(body))
		if ver == 4 {
			ext = syncsafe(body[:4])
		} else {
			ext += 4
		}
		if ext > len(body) {
			return FLACTags{}, fmt.Errorf("bad ID3 extended header")
		}
		body = body[ext:]
	}
	var out FLACTags
	seen := map[string]bool{}
	for len(body) >= 10 && body[0] != 0 {
		id := string(body[:4])
		fs := int(binary.BigEndian.Uint32(body[4:8]))
		if ver == 4 {
			fs = syncsafe(body[4:8])
		}
		fflags := binary.BigEndian.Uint16(body[8:10])
		if fs < 0 || 10+fs > len(body) {
			break
		}
		frame := body[10 : 10+fs]
		body = body[10+fs:]
		if fflags&0x00ff != 0 && ver == 4 || fflags&0x00e0 != 0 && ver == 3 {
			continue // compressed, encrypted or grouped frames
		}
		set := func(dst *string, v string, max int) {
			if seen[id] {
				*dst = ""
				return
			}
			seen[id] = true
			if record.ValidateText(id, v, 1, max, max > 1000) == nil {
				*dst = strings.TrimSpace(v)
			}
		}
		switch id {
		case "TIT2":
			set(&out.Title, id3Text(frame), 120)
		case "TPE1":
			set(&out.Artist, id3Text(frame), 120)
		case "TALB":
			set(&out.Album, id3Text(frame), 120)
		case "TCON":
			set(&out.Genre, id3Text(frame), 120)
		case "TRCK":
			if v := strings.TrimSpace(id3Text(frame)); !seen[id] {
				seen[id] = true
				first, _, _ := strings.Cut(v, "/")
				if j, err := strconv.Atoi(first); err == nil && j >= 1 && j <= 999 {
					out.TrackNumber = j
				}
			}
		case "USLT":
			if len(frame) < 5 {
				continue
			}
			enc, rest := frame[0], frame[4:] // encoding, 3-byte language
			_, text := splitID3(enc, rest)
			text = strings.ReplaceAll(text, "\r\n", "\n")
			set(&out.Lyrics, text, 16<<10)
		case "TXXX":
			if len(frame) < 2 {
				continue
			}
			desc, val := splitID3(frame[0], frame[1:])
			if strings.EqualFold(desc, "REPLAYGAIN_TRACK_GAIN") {
				v := strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(strings.TrimSpace(val), "dB"), "db"))
				if g, err := strconv.ParseFloat(v, 64); err == nil && g >= -30 && g <= 20 {
					out.TrackGainDB, out.HasGain = g, true
				}
			}
		}
	}
	return out, nil
}

func syncsafe(b []byte) int {
	return int(b[0]&0x7f)<<21 | int(b[1]&0x7f)<<14 | int(b[2]&0x7f)<<7 | int(b[3]&0x7f)
}

// id3Text decodes a text frame (first string only).
func id3Text(f []byte) string {
	if len(f) < 1 {
		return ""
	}
	s, _ := splitID3(f[0], f[1:])
	return s
}

// splitID3 decodes a terminated string, then the rest, in an ID3 text encoding.
func splitID3(enc byte, b []byte) (string, string) {
	wide := enc == 1 || enc == 2
	cut := -1
	if wide {
		for i := 0; i+1 < len(b); i += 2 {
			if b[i] == 0 && b[i+1] == 0 {
				cut = i
				break
			}
		}
	} else {
		cut = bytes.IndexByte(b, 0)
	}
	if cut < 0 {
		return decodeID3(enc, b), ""
	}
	skip := 1
	if wide {
		skip = 2
	}
	return decodeID3(enc, b[:cut]), decodeID3(enc, bytes.TrimRight(b[cut+skip:], "\x00"))
}

func decodeID3(enc byte, b []byte) string {
	switch enc {
	case 0: // ISO-8859-1
		r := make([]rune, len(b))
		for i, c := range b {
			r[i] = rune(c)
		}
		return string(r)
	case 1, 2: // UTF-16 with BOM, UTF-16BE
		big := enc == 2
		if len(b) >= 2 && b[0] == 0xff && b[1] == 0xfe {
			b, big = b[2:], false
		} else if len(b) >= 2 && b[0] == 0xfe && b[1] == 0xff {
			b, big = b[2:], true
		}
		u := make([]uint16, 0, len(b)/2)
		for i := 0; i+1 < len(b); i += 2 {
			if big {
				u = append(u, uint16(b[i])<<8|uint16(b[i+1]))
			} else {
				u = append(u, uint16(b[i+1])<<8|uint16(b[i]))
			}
		}
		return string(utf16.Decode(u))
	case 3:
		if utf8.Valid(b) {
			return string(b)
		}
	}
	return ""
}

// WithOggComments returns a copy of an Ogg Opus file whose comment header holds entries
// ("KEY=value"). The comment header must fit one page, as it does in the fixtures. For
// fixtures and tests.
func WithOggComments(ogg []byte, entries ...string) ([]byte, error) {
	type page struct{ start, end int }
	var pages []page
	for off := 0; off+27 <= len(ogg); {
		if string(ogg[off:off+4]) != "OggS" {
			return nil, fmt.Errorf("invalid Ogg page")
		}
		n := int(ogg[off+26])
		total := 0
		for _, l := range ogg[off+27 : off+27+n] {
			total += int(l)
		}
		end := off + 27 + n + total
		pages = append(pages, page{off, end})
		off = end
	}
	if len(pages) < 2 {
		return nil, fmt.Errorf("too few Ogg pages")
	}
	second := ogg[pages[1].start:pages[1].end]
	if !bytes.Contains(second, []byte("OpusTags")) || second[26] == 0 || second[27+int(second[26])-1] == 255 {
		return nil, fmt.Errorf("comment header is not a single Opus page")
	}
	body := []byte("OpusTags")
	body = binary.LittleEndian.AppendUint32(body, 4)
	body = append(body, "ares"...)
	body = binary.LittleEndian.AppendUint32(body, uint32(len(entries)))
	for _, e := range entries {
		body = binary.LittleEndian.AppendUint32(body, uint32(len(e)))
		body = append(body, e...)
	}
	var lacing []byte
	for left := len(body); ; left -= 255 {
		if left >= 255 {
			lacing = append(lacing, 255)
			continue
		}
		lacing = append(lacing, byte(left))
		break
	}
	if len(lacing) > 255 {
		return nil, fmt.Errorf("comments too large for one page")
	}
	hdr := append([]byte(nil), second[:26]...)
	copy(hdr[22:26], []byte{0, 0, 0, 0})
	pg := append(hdr, byte(len(lacing)))
	pg = append(pg, lacing...)
	pg = append(pg, body...)
	binary.LittleEndian.PutUint32(pg[22:26], oggCRC(pg))
	out := append([]byte(nil), ogg[:pages[1].start]...)
	out = append(out, pg...)
	return append(out, ogg[pages[1].end:]...), nil
}

func oggCRC(b []byte) uint32 {
	var crc uint32
	for _, c := range b {
		crc ^= uint32(c) << 24
		for i := 0; i < 8; i++ {
			if crc&0x80000000 != 0 {
				crc = crc<<1 ^ 0x04c11db7
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}

// WithID3 returns a copy of an MP3 with an ID3v2.4 tag holding UTF-8 text frames (id to
// value; USLT for lyrics, TXXX:NAME for a user text field) in place of any tag it had.
func WithID3(mp3 []byte, frames map[string]string) []byte {
	if len(mp3) >= 10 && string(mp3[:3]) == "ID3" {
		mp3 = mp3[10+syncsafe(mp3[6:10]):]
	}
	var body []byte
	for id, v := range frames {
		var data []byte
		switch {
		case id == "USLT":
			data = append([]byte{3, 'e', 'n', 'g', 0}, v...)
		case strings.HasPrefix(id, "TXXX:"):
			data = append(append([]byte{3}, id[5:]...), 0)
			data = append(data, v...)
			id = "TXXX"
		default:
			data = append([]byte{3}, v...)
		}
		body = append(body, id...)
		body = append(body, putSyncsafe(len(data))...)
		body = append(body, 0, 0)
		body = append(body, data...)
	}
	tag := append([]byte{'I', 'D', '3', 4, 0, 0}, putSyncsafe(len(body))...)
	return append(append(tag, body...), mp3...)
}

func putSyncsafe(n int) []byte {
	return []byte{byte(n >> 21 & 0x7f), byte(n >> 14 & 0x7f), byte(n >> 7 & 0x7f), byte(n & 0x7f)}
}
