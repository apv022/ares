// Package media validates uploaded audio and artwork by their content, never by file name or a
// client-declared type, and reads durations where the format makes that cheap.
//
// Invariants: Sniff* only inspect bytes; a file whose bytes do not match one of the allowed
// formats is refused. Duration is best effort and 0 when unknown.
package media

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	_ "image/jpeg" // registers the JPEG decoder for DecodeConfig
	_ "image/png"  // registers the PNG decoder for DecodeConfig
	"io"
)

// ErrUnsupported means the bytes are not an allowed format.
var ErrUnsupported = errors.New("unsupported or unrecognised format")

// SniffAudio returns the audio media type of the file starting with head (at least 64 bytes
// read when available), or ErrUnsupported.
func SniffAudio(head []byte) (string, error) {
	switch {
	case bytes.HasPrefix(head, []byte("fLaC")):
		return "audio/flac", nil
	case bytes.HasPrefix(head, []byte("OggS")):
		return "audio/ogg", nil
	case len(head) >= 12 && bytes.HasPrefix(head, []byte("RIFF")) && bytes.Equal(head[8:12], []byte("WAVE")):
		return "audio/wav", nil
	case bytes.HasPrefix(head, []byte("ID3")):
		return "audio/mpeg", nil
	case len(head) >= 2 && head[0] == 0xFF && head[1]&0xE0 == 0xE0 && head[1]&0x06 != 0:
		// MPEG audio frame sync with a layer set (not AAC ADTS, whose layer bits are 0).
		return "audio/mpeg", nil
	case len(head) >= 12 && bytes.Equal(head[4:8], []byte("ftyp")):
		brand := string(head[8:12])
		switch brand {
		case "M4A ", "M4B ", "mp42", "isom", "dash", "iso2", "mp41":
			return "audio/mp4", nil
		}
	case bytes.HasPrefix(head, []byte{0x1A, 0x45, 0xDF, 0xA3}):
		return "audio/webm", nil
	}
	return "", ErrUnsupported
}

// Extension returns a file extension for an audio or image media type.
func Extension(typ string) string {
	switch typ {
	case "audio/flac":
		return ".flac"
	case "audio/ogg":
		return ".ogg"
	case "audio/wav":
		return ".wav"
	case "audio/mpeg":
		return ".mp3"
	case "audio/mp4":
		return ".m4a"
	case "audio/webm":
		return ".webm"
	case "image/png":
		return ".png"
	case "image/jpeg":
		return ".jpg"
	}
	return ""
}

// MaxArtPixels bounds artwork dimensions so a decompression bomb cannot be accepted.
const MaxArtPixels = 4096

// SniffImage checks that r is a PNG or JPEG of at most MaxArtPixels on each side and returns its
// media type. Only the header is decoded.
func SniffImage(r io.Reader) (string, error) {
	cfg, format, err := image.DecodeConfig(r)
	if err != nil {
		return "", ErrUnsupported
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > MaxArtPixels || cfg.Height > MaxArtPixels {
		return "", errors.New("artwork must be at most 4096 pixels on each side")
	}
	switch format {
	case "png":
		return "image/png", nil
	case "jpeg":
		return "image/jpeg", nil
	}
	return "", ErrUnsupported
}

// DurationMS reads the duration of an audio file where the format records it cheaply: WAV
// (data size / byte rate), FLAC (STREAMINFO), Ogg (last granule position, Opus or Vorbis). It
// returns 0 when unknown. r must be the whole file.
func DurationMS(typ string, r io.ReaderAt, size int64) int64 {
	switch typ {
	case "audio/wav":
		return wavDuration(r, size)
	case "audio/flac":
		return flacDuration(r)
	case "audio/ogg":
		return oggDuration(r, size)
	}
	return 0
}

func wavDuration(r io.ReaderAt, size int64) int64 {
	var byteRate uint32
	off := int64(12)
	hdr := make([]byte, 8)
	for i := 0; i < 64 && off+8 <= size; i++ {
		if _, err := r.ReadAt(hdr, off); err != nil {
			return 0
		}
		id, n := string(hdr[:4]), int64(binary.LittleEndian.Uint32(hdr[4:]))
		switch id {
		case "fmt ":
			f := make([]byte, 16)
			if _, err := r.ReadAt(f, off+8); err != nil {
				return 0
			}
			byteRate = binary.LittleEndian.Uint32(f[8:12])
		case "data":
			if byteRate == 0 {
				return 0
			}
			if off+8+n > size {
				n = size - off - 8
			}
			return n * 1000 / int64(byteRate)
		}
		off += 8 + n + n%2
	}
	return 0
}

func flacDuration(r io.ReaderAt) int64 {
	b := make([]byte, 4+4+34)
	if _, err := r.ReadAt(b, 0); err != nil {
		return 0
	}
	if b[4]&0x7F != 0 { // first metadata block must be STREAMINFO
		return 0
	}
	si := b[8:]
	rate := uint64(si[10])<<12 | uint64(si[11])<<4 | uint64(si[12])>>4
	total := uint64(si[13]&0x0F)<<32 | uint64(binary.BigEndian.Uint32(si[14:18]))
	if rate == 0 {
		return 0
	}
	return int64(total * 1000 / rate)
}

func oggDuration(r io.ReaderAt, size int64) int64 {
	first := make([]byte, 128)
	n, _ := r.ReadAt(first, 0)
	first = first[:n]
	var rate uint64
	preskip := uint64(0)
	switch {
	case bytes.Contains(first, []byte("OpusHead")):
		i := bytes.Index(first, []byte("OpusHead"))
		if i+12 > len(first) {
			return 0
		}
		preskip = uint64(binary.LittleEndian.Uint16(first[i+10:]))
		rate = 48000 // Opus granules always count 48 kHz samples
	case bytes.Contains(first, []byte("\x01vorbis")):
		i := bytes.Index(first, []byte("\x01vorbis"))
		if i+16 > len(first) {
			return 0
		}
		rate = uint64(binary.LittleEndian.Uint32(first[i+12:]))
	default:
		return 0
	}
	if rate == 0 {
		return 0
	}
	tail := int64(65536)
	if tail > size {
		tail = size
	}
	buf := make([]byte, tail)
	if _, err := r.ReadAt(buf, size-tail); err != nil && !errors.Is(err, io.EOF) {
		return 0
	}
	i := bytes.LastIndex(buf, []byte("OggS"))
	if i < 0 || i+14 > len(buf) {
		return 0
	}
	g := binary.LittleEndian.Uint64(buf[i+6:])
	if g <= preskip || g == ^uint64(0) {
		return 0
	}
	return int64((g - preskip) * 1000 / rate)
}
