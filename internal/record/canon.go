// Package record defines Ares's signed records: the catalog an artist publishes and the
// withdrawal that retracts it. A record is canonical JSON signed with the artist's Ed25519 key.
//
// Invariants:
//   - The signature covers Domain followed by the canonical encoding of the payload (keys sorted,
//     no insignificant whitespace, integers only, no HTML escaping). Any reformatting of the
//     payload in transit is harmless because verification re-canonicalizes before checking.
//   - The artist ID is the base32 of the public key, so a record names the key that must have
//     signed it; nothing else (a URL, a host, an index) is identity.
//   - seq only moves forward per artist; Compare decides which of two records wins.
//   - Everything decoded from the network is untrusted until Verify returns nil.
package record

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// maxSafeInt bounds integers to what JavaScript represents exactly, so a UI never shows a
// rounded sequence number or size.
const maxSafeInt = 1<<53 - 1

// Canonical returns the canonical encoding of the JSON document in data: object keys sorted by
// their UTF-8 bytes, no whitespace, strings escaped as encoding/json does without HTML escaping,
// and numbers restricted to integers in the JavaScript-safe range.
func Canonical(data []byte) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("record: %w", err)
	}
	if dec.More() {
		return nil, errors.New("record: trailing data after JSON value")
	}
	var b bytes.Buffer
	if err := writeCanon(&b, v, 0); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func writeCanon(b *bytes.Buffer, v any, depth int) error {
	if depth > 16 {
		return errors.New("record: JSON nested too deeply")
	}
	switch t := v.(type) {
	case nil:
		b.WriteString("null")
	case bool:
		if t {
			b.WriteString("true")
		} else {
			b.WriteString("false")
		}
	case json.Number:
		s := t.String()
		if strings.ContainsAny(s, ".eE") {
			return fmt.Errorf("record: non-integer number %s", s)
		}
		n, err := t.Int64()
		if err != nil || n > maxSafeInt || n < -maxSafeInt {
			return fmt.Errorf("record: number %s out of range", s)
		}
		fmt.Fprintf(b, "%d", n)
	case string:
		writeString(b, t)
	case []any:
		b.WriteByte('[')
		for i, e := range t {
			if i > 0 {
				b.WriteByte(',')
			}
			if err := writeCanon(b, e, depth+1); err != nil {
				return err
			}
		}
		b.WriteByte(']')
	case map[string]any:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		b.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				b.WriteByte(',')
			}
			writeString(b, k)
			b.WriteByte(':')
			if err := writeCanon(b, t[k], depth+1); err != nil {
				return err
			}
		}
		b.WriteByte('}')
	default:
		return fmt.Errorf("record: unexpected JSON type %T", v)
	}
	return nil
}

func writeString(b *bytes.Buffer, s string) {
	var tmp bytes.Buffer
	enc := json.NewEncoder(&tmp)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	b.Write(bytes.TrimRight(tmp.Bytes(), "\n"))
}
