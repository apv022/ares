package media

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"io"
	"strings"
)

// Quality describes the file on this host, not the signed catalog or the
// downloader's advertised stream. Zero values are unknown. Average includes
// container overhead. Never derive losslessness from a filename.
type Quality struct {
	Container string `json:"container"`
	Codec     string `json:"codec,omitempty"`
	Duration  int64  `json:"duration_ms,omitempty"`
	Average   int64  `json:"average_bps,omitempty"`
	Hz        int    `json:"sample_rate,omitempty"`
	Channels  int    `json:"channels,omitempty"`
	Bits      int    `json:"bit_depth,omitempty"`
}

// Inspect reads completed audio. Reject ambiguous video-capable containers
// unless their track metadata positively identifies audio alone.
func Inspect(typ string, r io.ReaderAt, size int64) (Quality, error) {
	q := Quality{Container: strings.TrimPrefix(typ, "audio/"), Duration: DurationMS(typ, r, size)}
	var head [256]byte
	n, _ := r.ReadAt(head[:], 0)
	b := head[:n]
	if t, err := SniffAudio(b); err != nil || typ != t {
		return Quality{}, ErrUnsupported
	}
	le := binary.LittleEndian
	switch typ {
	case "audio/flac":
		if len(b) < 42 || b[4]&127 != 0 || q.Duration <= 0 {
			return Quality{}, ErrUnsupported
		}
		v := binary.BigEndian.Uint64(b[18:26])
		q.Codec = "FLAC"
		q.Hz = int(v >> 44)
		q.Channels = 1 + int(v>>41&7)
		q.Bits = 1 + int(v>>36&31)
	case "audio/wav":
		for off := int64(12); off+24 <= size && off < 1<<20; {
			var chunk [24]byte
			if _, err := r.ReadAt(chunk[:], off); err != nil {
				break
			}
			length := int64(le.Uint32(chunk[4:]))
			if string(chunk[:4]) == "fmt " && length >= 16 {
				switch le.Uint16(chunk[8:]) {
				case 1:
					q.Codec = "PCM"
				case 3:
					q.Codec = "IEEE float"
				default:
					return Quality{}, ErrUnsupported
				}
				q.Hz = int(le.Uint32(chunk[12:]))
				q.Channels = int(le.Uint16(chunk[10:]))
				q.Bits = int(le.Uint16(chunk[22:]))
				break
			}
			off += 8 + length + length%2
		}
		if q.Codec == "" || q.Duration <= 0 {
			return Quality{}, ErrUnsupported
		}
	case "audio/ogg":
		if i := bytes.Index(b, []byte("OpusHead")); i >= 0 && i+12 <= len(b) {
			q.Codec = "Opus"
			q.Hz = 48000
			q.Channels = int(b[i+9])
		} else if i := bytes.Index(b, []byte("\x01vorbis")); i >= 0 && i+16 <= len(b) {
			q.Codec = "Vorbis"
			q.Hz = int(le.Uint32(b[i+12:]))
			q.Channels = int(b[i+11])
		} else {
			return Quality{}, ErrUnsupported
		}
		if bytes.Contains(b, []byte("theora")) {
			return Quality{}, ErrUnsupported
		}
	case "audio/mpeg":
		if !q.mp3(r, size) {
			return Quality{}, ErrUnsupported
		}
	case "audio/mp4":
		if !q.mp4(r, size) {
			return Quality{}, ErrUnsupported
		}
	default:
		return Quality{}, ErrUnsupported
	}
	if q.Duration > 0 {
		q.Average = size * 8000 / q.Duration
	}
	return q, nil
}

// Walk Layer III frames instead of extrapolating the first frame's bitrate.
func (q *Quality) mp3(r io.ReaderAt, size int64) bool {
	rd := bufio.NewReaderSize(io.NewSectionReader(r, 0, size), 32768)
	var samples int64
	for {
		b, err := rd.Peek(10)
		if err != nil {
			break
		}
		if string(b[:3]) == "ID3" {
			length := 10 + int(b[6])<<21 + int(b[7])<<14 + int(b[8])<<7 + int(b[9])
			if _, err := rd.Discard(length); err != nil {
				return false
			}
			continue
		}
		ver := b[1] >> 3 & 3
		if b[0] != 255 || b[1]&0xe6 != 0xe2 || ver == 1 {
			break
		}
		rate := [4]int{44100, 48000, 32000, 0}[b[2]>>2&3]
		kbps := [16]int{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 0}[b[2]>>4]
		count := 1152
		if ver != 3 {
			rate /= 2
			if ver == 0 {
				rate /= 2
			}
			count = 576
			kbps = [16]int{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160, 0}[b[2]>>4]
		}
		if rate == 0 || kbps == 0 || q.Hz != 0 && q.Hz != rate {
			break
		}
		channels := 2
		if b[3]>>6 == 3 {
			channels = 1
		}
		length := count*125*kbps/rate + int(b[2]>>1&1)
		if _, err := rd.Discard(length); err != nil {
			break
		}
		q.Hz = rate
		q.Channels = channels
		samples += int64(count)
	}
	if samples < 1152 {
		return false
	}
	q.Duration = samples * 1000 / int64(q.Hz)
	q.Container = "MP3"
	q.Codec = "MPEG Layer III"
	return true
}

// Read ISO BMFF boxes by offset, skipping mdat even when moov follows it.
// Only descend through known containers and bound both depth and box count.
func (q *Quality) mp4(r io.ReaderAt, size int64) bool {
	be := binary.BigEndian
	handlers, boxes := 0, 0
	var walk func(int64, int64, int) bool
	walk = func(off, end int64, depth int) bool {
		if depth > 8 {
			return false
		}
		for off < end {
			boxes++
			if boxes > 4096 || end-off < 8 {
				return false
			}
			var h [64]byte
			n, _ := r.ReadAt(h[:], off)
			if n < 8 {
				return false
			}
			length := int64(be.Uint32(h[:]))
			if length < 8 || length > end-off {
				return false
			}
			switch string(h[4:8]) {
			case "moov", "trak", "mdia", "minf", "stbl":
				if !walk(off+8, off+length, depth+1) {
					return false
				}
			case "hdlr":
				if depth == 3 {
					if length < 20 || n < 20 || string(h[16:20]) != "soun" {
						return false
					}
					handlers++
				}
			case "mdhd":
				if length >= 28 && n >= 28 && h[8] == 0 {
					scale := be.Uint32(h[20:])
					if scale > 0 {
						q.Duration = int64(be.Uint32(h[24:])) * 1000 / int64(scale)
					}
				}
			case "stsd":
				if length < 52 || n < 52 || be.Uint32(h[12:]) != 1 {
					return false
				}
				switch string(h[20:24]) {
				case "mp4a":
					q.Codec = "mp4a"
				case "alac":
					q.Codec = "ALAC"
				default:
					return false
				}
				q.Hz = int(be.Uint16(h[48:]))
				q.Channels = int(be.Uint16(h[40:]))
				// AAC sample entries can say stereo even for mono. Use AudioSpecificConfig.
				if q.Codec == "mp4a" {
					q.Channels = 0
					data := make([]byte, min(length, 4096))
					r.ReadAt(data, off)
					if i := bytes.Index(data, []byte("esds")); i >= 0 {
						for j := i + 8; j+4 <= len(data); j++ {
							if data[j] != 5 {
								continue
							}
							k := j + 1
							for k < j+5 && k < len(data) && data[k]&128 != 0 {
								k++
							}
							if k+3 > len(data) || data[k] < 2 || data[k] > 32 || data[k+1]>>3 != 2 {
								continue
							}
							q.Codec = "AAC LC"
							ch := int(data[k+2] >> 3 & 15)
							if ch > 0 && ch <= 6 {
								q.Channels = ch
							}
							break
						}
					}
				}
			}
			off += length
		}
		return true
	}
	return walk(0, size, 0) && handlers == 1 && q.Codec != ""
}
