package node

import (
	"errors"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Before sending uploaded metadata to Transmission, check every declared path.
func checkTorrentMetainfo(raw []byte) error {
	bad := errors.New("invalid .torrent metadata or unsafe path")
	if len(raw) == 0 || len(raw) > 4<<20 {
		return bad
	}
	d := bencodeTorrent{raw: string(raw)}
	v, ok := d.value(0)
	root, dict := v.(map[string]any)
	info, found := root["info"].(map[string]any)
	if !ok || !dict || !found || d.pos != len(raw) || !safeTorrentComponent(info["name"]) {
		return bad
	}
	if alt, ok := info["name.utf-8"]; ok && !safeTorrentComponent(alt) {
		return bad
	}
	if badTorrentAttrs(info) {
		return bad
	}
	var anyFiles bool
	if v, ok := info["length"].(int64); ok && v >= 0 {
		anyFiles = true
	}
	if fs, has := info["files"]; has {
		entries, ok := fs.([]any)
		if !ok || len(entries) == 0 {
			return bad
		}
		for _, ent := range entries {
			f, ok := ent.(map[string]any)
			if !ok || badTorrentAttrs(f) || !safeTorrentPath(f["path"]) {
				return bad
			}
			if alt, ok := f["path.utf-8"]; ok && !safeTorrentPath(alt) {
				return bad
			}
		}
		anyFiles = true
	}
	if ft, has := info["file tree"]; has {
		tree, ok := ft.(map[string]any)
		if !ok || !safeTorrentTree(tree, 0) {
			return bad
		}
		anyFiles = true
	}
	if !anyFiles {
		return bad
	}
	return nil
}
func badTorrentAttrs(d map[string]any) bool {
	attr, _ := d["attr"].(string)
	_, link := d["symlink path"]
	return link || strings.Contains(attr, "l")
}
func safeTorrentComponent(v any) bool {
	s, ok := v.(string)
	if !ok || !utf8.ValidString(s) || s == "" || s == "." || s == ".." || len(s) > 255 || strings.ContainsAny(s, "/\\:") || strings.TrimSpace(s) != s {
		return false
	}
	return strings.IndexFunc(s, unicode.IsControl) < 0
}
func safeTorrentPath(v any) bool {
	p, ok := v.([]any)
	if !ok || len(p) == 0 || len(p) > 32 {
		return false
	}
	for _, c := range p {
		if !safeTorrentComponent(c) {
			return false
		}
	}
	return true
}
func safeTorrentTree(tree map[string]any, depth int) bool {
	if depth >= 32 || len(tree) == 0 {
		return false
	}
	for name, value := range tree {
		branch, ok := value.(map[string]any)
		if !ok {
			return false
		}
		if name == "" {
			if len(tree) != 1 || badTorrentAttrs(branch) {
				return false
			}
			continue
		}
		if !safeTorrentComponent(name) || !safeTorrentTree(branch, depth+1) {
			return false
		}
	}
	return true
}

type bencodeTorrent struct {
	raw    string
	pos, n int
}

func (d *bencodeTorrent) value(depth int) (any, bool) {
	d.n++
	if d.pos >= len(d.raw) || d.n > 60000 || depth > 40 {
		return nil, false
	}
	switch d.raw[d.pos] {
	case 'd':
		d.pos++
		m := map[string]any{}
		for d.pos < len(d.raw) && d.raw[d.pos] != 'e' {
			k, ok := d.str()
			if !ok {
				return nil, false
			}
			if _, dup := m[k]; dup {
				return nil, false
			}
			v, ok := d.value(depth + 1)
			if !ok {
				return nil, false
			}
			m[k] = v
		}
		if d.pos >= len(d.raw) {
			return nil, false
		}
		d.pos++
		return m, true
	case 'l':
		d.pos++
		l := []any{}
		for d.pos < len(d.raw) && d.raw[d.pos] != 'e' {
			v, ok := d.value(depth + 1)
			if !ok {
				return nil, false
			}
			l = append(l, v)
		}
		if d.pos >= len(d.raw) {
			return nil, false
		}
		d.pos++
		return l, true
	case 'i':
		d.pos++
		end := strings.IndexByte(d.raw[d.pos:], 'e')
		if end < 1 || end > 20 {
			return nil, false
		}
		v, err := strconv.ParseInt(d.raw[d.pos:d.pos+end], 10, 64)
		if err != nil {
			return nil, false
		}
		d.pos += end + 1
		return v, true
	default:
		return d.str()
	}
}
func (d *bencodeTorrent) str() (string, bool) {
	end := strings.IndexByte(d.raw[d.pos:], ':')
	if end < 1 || end > 8 {
		return "", false
	}
	n, e := strconv.Atoi(d.raw[d.pos : d.pos+end])
	if e != nil || n < 0 {
		return "", false
	}
	d.pos += end + 1
	if n > len(d.raw)-d.pos {
		return "", false
	}
	value := d.raw[d.pos : d.pos+n]
	d.pos += n
	return value, true
}
