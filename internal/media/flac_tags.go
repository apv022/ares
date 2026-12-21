package media

import (
	"encoding/binary"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/apv022/ares/internal/record"
)

// FLACTags are display suggestions, never evidence of authorship.
type FLACTags struct {
	Title       string `json:"title,omitempty"`
	Artist      string `json:"artist,omitempty"`
	Album       string `json:"album,omitempty"`
	TrackNumber int    `json:"track_number,omitempty"`
	// Lyrics come from a LYRICS or UNSYNCEDLYRICS comment, plain or LRC-timed.
	Lyrics string `json:"lyrics,omitempty"`
	// Genre is the first GENRE comment.
	Genre string `json:"genre,omitempty"`
	// TrackGainDB is REPLAYGAIN_TRACK_GAIN in decibels; HasGain says it was present and valid.
	TrackGainDB float64 `json:"track_gain_db,omitempty"`
	HasGain     bool    `json:"has_gain,omitempty"`
}

// ReadFLACTags inspects at most 256 KiB and 128 native FLAC metadata blocks.
func ReadFLACTags(r io.Reader) (FLACTags, error) {
	const limit = 256 << 10
	r = io.LimitReader(r, limit)
	var h [4]byte
	var tags FLACTags
	if _, err := io.ReadFull(r, h[:]); err != nil || string(h[:]) != "fLaC" {
		return tags, fmt.Errorf("invalid FLAC signature")
	}
	seen := false
	for i := 0; i < 128; i++ {
		if _, err := io.ReadFull(r, h[:]); err != nil {
			return FLACTags{}, err
		}
		length := int(h[1])<<16 | int(h[2])<<8 | int(h[3])
		if length > limit {
			return FLACTags{}, fmt.Errorf("FLAC metadata block too large")
		}
		if h[0]&0x7f == 4 {
			if seen {
				return FLACTags{}, fmt.Errorf("duplicate FLAC comment block")
			}
			seen = true
			b := make([]byte, length)
			if _, err := io.ReadFull(r, b); err != nil {
				return FLACTags{}, err
			}
			var err error
			tags, err = parseFLACComments(b)
			if err != nil {
				return FLACTags{}, err
			}
		} else if _, err := io.CopyN(io.Discard, r, int64(length)); err != nil {
			return FLACTags{}, err
		}
		if h[0]&0x80 != 0 {
			return tags, nil
		}
	}
	return FLACTags{}, fmt.Errorf("too many FLAC metadata blocks")
}

func parseFLACComments(b []byte) (FLACTags, error) {
	var out FLACTags
	count := func() (uint32, bool) {
		if len(b) < 4 {
			return 0, false
		}
		n := binary.LittleEndian.Uint32(b)
		b = b[4:]
		return n, true
	}
	part := func() (string, bool) {
		n, ok := count()
		if !ok || uint64(n) > uint64(len(b)) {
			return "", false
		}
		s := string(b[:n])
		b = b[n:]
		return s, true
	}
	if _, ok := part(); !ok {
		return out, fmt.Errorf("truncated FLAC vendor")
	}
	n, ok := count()
	if !ok || n > 256 {
		return out, fmt.Errorf("invalid FLAC comment count")
	}
	seen := map[string]bool{}
	for i := uint32(0); i < n; i++ {
		s, ok := part()
		if !ok {
			return FLACTags{}, fmt.Errorf("truncated FLAC comment")
		}
		key, value, ok := strings.Cut(s, "=")
		if !ok || len(key) > 32 {
			continue
		}
		key = strings.ToUpper(key)
		// Validate the untrimmed value so trimming cannot conceal control characters.
		if key == "LYRICS" || key == "UNSYNCEDLYRICS" {
			value = strings.ReplaceAll(value, "\r\n", "\n")
			if !seen["LYRICS"] && len(value) <= 16<<10 && record.ValidateText("lyrics", value, 1, 16<<10, true) == nil {
				out.Lyrics = strings.TrimSpace(value)
			} else {
				out.Lyrics = ""
			}
			seen["LYRICS"] = true
			continue
		}
		valid := !seen[key] && record.ValidateText(key, value, 1, 120, false) == nil
		value = strings.TrimSpace(value)
		switch key {
		case "TITLE":
			out.Title = ""
			if valid {
				out.Title = value
			}
		case "ALBUM":
			out.Album = ""
			if valid {
				out.Album = value
			}
		case "ARTIST":
			out.Artist = ""
			if valid {
				out.Artist = value
			}
		case "GENRE":
			out.Genre = ""
			if valid {
				out.Genre = value
			}
		case "REPLAYGAIN_TRACK_GAIN":
			out.TrackGainDB, out.HasGain = 0, false
			v := strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(value, "dB"), "db"))
			if g, err := strconv.ParseFloat(v, 64); valid && err == nil && g >= -30 && g <= 20 {
				out.TrackGainDB, out.HasGain = g, true
			}
		case "TRACKNUMBER":
			out.TrackNumber = 0
			first, last, hasTotal := strings.Cut(value, "/")
			if j, err := strconv.Atoi(first); valid && err == nil && j >= 1 && j <= 999 {
				total, totalErr := strconv.Atoi(last)
				if !hasTotal || (totalErr == nil && total >= j && total <= 999) {
					out.TrackNumber = j
				}
			}
		default:
			continue
		}
		seen[key] = true
	}
	if len(b) != 0 {
		return FLACTags{}, fmt.Errorf("trailing FLAC comment data")
	}
	return out, nil
}

// WithFLACComments returns a copy of a FLAC file with its Vorbis comment blocks replaced by one
// holding entries ("KEY=value"), placed after STREAMINFO. It is for fixtures and tests.
func WithFLACComments(flac []byte, entries ...string) ([]byte, error) {
	if len(flac) < 8 || string(flac[:4]) != "fLaC" {
		return nil, fmt.Errorf("not FLAC")
	}
	var body []byte
	body = binary.LittleEndian.AppendUint32(body, 0)
	body = binary.LittleEndian.AppendUint32(body, uint32(len(entries)))
	for _, e := range entries {
		body = binary.LittleEndian.AppendUint32(body, uint32(len(e)))
		body = append(body, e...)
	}
	// Walk the metadata blocks, drop existing comment blocks, insert ours after the first.
	out := append([]byte{}, flac[:4]...)
	pos := 4
	var blocks [][]byte
	for {
		if pos+4 > len(flac) {
			return nil, fmt.Errorf("truncated FLAC")
		}
		h := flac[pos]
		n := int(flac[pos+1])<<16 | int(flac[pos+2])<<8 | int(flac[pos+3])
		blk := append([]byte{h & 0x7f}, flac[pos+1:pos+4+n]...)
		if h&0x7f != 4 {
			blocks = append(blocks, blk)
		}
		pos += 4 + n
		if h&0x80 != 0 {
			break
		}
	}
	comment := append([]byte{4, byte(len(body) >> 16), byte(len(body) >> 8), byte(len(body))}, body...)
	blocks = append(blocks[:1], append([][]byte{comment}, blocks[1:]...)...)
	for i, blk := range blocks {
		if i == len(blocks)-1 {
			blk[0] |= 0x80
		}
		out = append(out, blk...)
	}
	return append(out, flac[pos:]...), nil
}
