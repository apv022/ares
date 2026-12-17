package record

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base32"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Domain separates Ares signatures from every other use of an Ed25519 key.
const Domain = "ares-record-v1\n"

// Record types.
const (
	TypeCatalog    = "ares.catalog"
	TypeWithdrawal = "ares.withdrawal"
)

// Withdrawal scopes.
const (
	// ScopeAll retracts the whole catalog: origins stop serving it, indexes and followers drop it.
	ScopeAll = "all"
	// ScopeDiscovery asks indexes to stop listing the artist; direct links keep working.
	ScopeDiscovery = "discovery"
)

// Bounds. A record must stay small enough to pass through an index cheaply.
const (
	MaxRecordBytes = 256 << 10
	MaxTracks      = 500
	MaxCredits     = 20
	MaxEndpoints   = 4
	MaxMirrors     = 8
	MaxMediaBytes  = 512 << 20
	MaxArtBytes    = 4 << 20
	// MaxClockSkew is how far in the future a record's time may be.
	MaxClockSkew = 10 * time.Minute
)

var (
	// ErrBadSignature means the signature does not verify for the named artist key.
	ErrBadSignature = errors.New("bad signature")
	// ErrInvalid wraps every structural problem.
	ErrInvalid = errors.New("invalid record")
)

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

var (
	trackIDRe   = regexp.MustCompile(`^t[a-z2-7]{25}$`)
	catalogIDRe = regexp.MustCompile(`^c[a-z2-7]{25}$`)
	hashRe      = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	onionRe     = regexp.MustCompile(`^[a-z2-7]{56}\.onion$`)
)

// AudioTypes are the media types a track may declare. They match what media.SniffAudio detects.
var AudioTypes = map[string]bool{
	"audio/mpeg": true, "audio/ogg": true, "audio/flac": true, "audio/wav": true,
	"audio/mp4": true, "audio/webm": true,
}

// ImageTypes are the media types artwork may declare.
var ImageTypes = map[string]bool{"image/png": true, "image/jpeg": true}

// Media names bytes by hash, with their type and size. Any copy whose SHA-256 matches is the
// real thing, so media can come from any endpoint or mirror.
type Media struct {
	Hash string `json:"hash"`
	Type string `json:"type"`
	Size int64  `json:"size"`
}

// Credit is one person credited on a track, with what they did.
type Credit struct {
	Name string `json:"name"`
	Role string `json:"role"`
}

// Track is one published track.
type Track struct {
	ID         string   `json:"id"`
	Title      string   `json:"title"`
	Credits    []Credit `json:"credits,omitempty"`
	DurationMS int64    `json:"duration_ms,omitempty"`
	Media      Media    `json:"media"`
	Artwork    *Media   `json:"artwork,omitempty"`
	// Rights is the artist's own statement about rights, verbatim. Ares never fills it in.
	Rights string `json:"rights,omitempty"`
}

// Catalog is an artist's signed catalog: who they are, where their media is served and the
// tracks they published. One catalog per artist key in v1.
type Catalog struct {
	Type    string `json:"type"`
	V       int    `json:"v"`
	Artist  string `json:"artist"`
	Catalog string `json:"catalog"`
	Seq     int64  `json:"seq"`
	Time    int64  `json:"time"`
	Name    string `json:"name"`
	Bio     string `json:"bio,omitempty"`
	Artwork *Media `json:"artwork,omitempty"`
	// Endpoints are base URLs of Ares media listeners serving this catalog and its media.
	Endpoints []string `json:"endpoints"`
	// Mirrors are base URLs that serve only /ares/v1/media/<hex> for these hashes.
	Mirrors []string `json:"mirrors,omitempty"`
	// Discoverable is the artist's opt-in to being listed by indexes.
	Discoverable bool    `json:"discoverable"`
	Tracks       []Track `json:"tracks"`
}

// Withdrawal retracts an artist's catalog (ScopeAll) or their listing in indexes
// (ScopeDiscovery). It supersedes every record of that artist with a lower seq.
type Withdrawal struct {
	Type   string `json:"type"`
	V      int    `json:"v"`
	Artist string `json:"artist"`
	Seq    int64  `json:"seq"`
	Time   int64  `json:"time"`
	Scope  string `json:"scope"`
	Reason string `json:"reason,omitempty"`
}

// Envelope is a record on the wire: the payload and its signature.
type Envelope struct {
	Payload json.RawMessage `json:"payload"`
	Sig     string          `json:"sig"`
}

// header is the part of every payload needed before knowing its type.
type header struct {
	Type   string `json:"type"`
	V      int    `json:"v"`
	Artist string `json:"artist"`
	Seq    int64  `json:"seq"`
	Time   int64  `json:"time"`
}

// Verified is a record whose signature and structure were checked.
type Verified struct {
	Envelope   Envelope
	Canonical  []byte
	Type       string
	Artist     string
	Seq        int64
	Time       int64
	Catalog    *Catalog
	Withdrawal *Withdrawal
}

// Key is an artist's signing key.
type Key struct {
	priv ed25519.PrivateKey
}

// NewKey makes a fresh random artist key.
func NewKey() (*Key, error) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	return &Key{priv: priv}, nil
}

// KeyFromSeed rebuilds a key from its 32-byte seed.
func KeyFromSeed(seed []byte) (*Key, error) {
	if len(seed) != ed25519.SeedSize {
		return nil, errors.New("record: bad key seed length")
	}
	return &Key{priv: ed25519.NewKeyFromSeed(seed)}, nil
}

// Seed returns the private seed. Callers must keep it out of logs and outputs.
func (k *Key) Seed() []byte { return k.priv.Seed() }

// ID returns the artist ID: base32 (lowercase, no padding) of the public key.
func (k *Key) ID() string { return ArtistID(k.priv.Public().(ed25519.PublicKey)) }

// ArtistID encodes a public key as an artist ID.
func ArtistID(pub ed25519.PublicKey) string { return strings.ToLower(b32.EncodeToString(pub)) }

// ParseArtistID decodes an artist ID into its public key.
func ParseArtistID(id string) (ed25519.PublicKey, error) {
	if len(id) != 52 || strings.ToLower(id) != id {
		return nil, fmt.Errorf("%w: bad artist id", ErrInvalid)
	}
	raw, err := b32.DecodeString(strings.ToUpper(id))
	if err != nil || len(raw) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("%w: bad artist id", ErrInvalid)
	}
	return ed25519.PublicKey(raw), nil
}

// ValidArtistID reports whether id is a well-formed artist ID.
func ValidArtistID(id string) bool { _, err := ParseArtistID(id); return err == nil }

// NewTrackID returns a random track ID ("t" + 25 base32 chars, 125 bits).
func NewTrackID() string { return "t" + randB32(25) }

// NewCatalogID returns a random catalog ID.
func NewCatalogID() string { return "c" + randB32(25) }

// ValidTrackID reports whether s is a well-formed track ID.
func ValidTrackID(s string) bool { return trackIDRe.MatchString(s) }

// ValidHash reports whether s is "sha256:" and 64 lowercase hex digits.
func ValidHash(s string) bool { return hashRe.MatchString(s) }

// HashHex returns the hex digest of a "sha256:" hash.
func HashHex(h string) string { return strings.TrimPrefix(h, "sha256:") }

func randB32(n int) string {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		panic(err)
	}
	const alphabet = "abcdefghijklmnopqrstuvwxyz234567"
	for i := range buf {
		buf[i] = alphabet[int(buf[i])%32]
	}
	return string(buf)
}

// Sign signs payload (a *Catalog or *Withdrawal) with k. The payload's Artist must be k's ID.
func Sign(k *Key, payload any) (Envelope, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return Envelope{}, err
	}
	var h header
	if err := json.Unmarshal(raw, &h); err != nil {
		return Envelope{}, err
	}
	if h.Artist != k.ID() {
		return Envelope{}, errors.New("record: payload artist is not the signing key")
	}
	canon, err := Canonical(raw)
	if err != nil {
		return Envelope{}, err
	}
	sig := ed25519.Sign(k.priv, append([]byte(Domain), canon...))
	env := Envelope{Payload: canon, Sig: base64.RawURLEncoding.EncodeToString(sig)}
	if _, err := Verify(env, time.Now()); err != nil {
		return Envelope{}, fmt.Errorf("record: signed record does not verify: %w", err)
	}
	return env, nil
}

// Marshal encodes an envelope as compact JSON.
func (e Envelope) Marshal() []byte {
	b, _ := json.Marshal(e)
	return b
}

// Parse decodes an envelope from JSON, bounded by MaxRecordBytes.
func Parse(data []byte) (Envelope, error) {
	if len(data) > MaxRecordBytes {
		return Envelope{}, fmt.Errorf("%w: record larger than %d bytes", ErrInvalid, MaxRecordBytes)
	}
	var e Envelope
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&e); err != nil {
		return Envelope{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if len(e.Payload) == 0 || e.Sig == "" {
		return Envelope{}, fmt.Errorf("%w: missing payload or sig", ErrInvalid)
	}
	return e, nil
}

// ParseVerify is Parse followed by Verify.
func ParseVerify(data []byte, now time.Time) (*Verified, error) {
	e, err := Parse(data)
	if err != nil {
		return nil, err
	}
	return Verify(e, now)
}

// Verify checks an envelope's signature and structure. now bounds how far in the future the
// record's time may be.
func Verify(e Envelope, now time.Time) (*Verified, error) {
	if len(e.Payload) > MaxRecordBytes {
		return nil, fmt.Errorf("%w: record too large", ErrInvalid)
	}
	canon, err := Canonical(e.Payload)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	var h header
	if err := json.Unmarshal(canon, &h); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	pub, err := ParseArtistID(h.Artist)
	if err != nil {
		return nil, err
	}
	sig, err := base64.RawURLEncoding.DecodeString(e.Sig)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return nil, ErrBadSignature
	}
	if !ed25519.Verify(pub, append([]byte(Domain), canon...), sig) {
		return nil, ErrBadSignature
	}
	if h.V != 1 {
		return nil, fmt.Errorf("%w: unsupported version %d", ErrInvalid, h.V)
	}
	if h.Seq < 1 || h.Seq > maxSafeInt {
		return nil, fmt.Errorf("%w: bad seq", ErrInvalid)
	}
	if h.Time < 1 || time.Unix(h.Time, 0).After(now.Add(MaxClockSkew)) {
		return nil, fmt.Errorf("%w: time is in the future", ErrInvalid)
	}
	v := &Verified{Envelope: Envelope{Payload: canon, Sig: e.Sig}, Canonical: canon,
		Type: h.Type, Artist: h.Artist, Seq: h.Seq, Time: h.Time}
	switch h.Type {
	case TypeCatalog:
		var c Catalog
		if err := strictDecode(canon, &c); err != nil {
			return nil, err
		}
		if err := validateCatalog(&c); err != nil {
			return nil, err
		}
		v.Catalog = &c
	case TypeWithdrawal:
		var w Withdrawal
		if err := strictDecode(canon, &w); err != nil {
			return nil, err
		}
		if w.Scope != ScopeAll && w.Scope != ScopeDiscovery {
			return nil, fmt.Errorf("%w: bad withdrawal scope", ErrInvalid)
		}
		if err := checkText("reason", w.Reason, 0, 500, false); err != nil {
			return nil, err
		}
		v.Withdrawal = &w
	default:
		return nil, fmt.Errorf("%w: unknown type %q", ErrInvalid, h.Type)
	}
	return v, nil
}

func strictDecode(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	return nil
}

func validateCatalog(c *Catalog) error {
	if !catalogIDRe.MatchString(c.Catalog) {
		return fmt.Errorf("%w: bad catalog id", ErrInvalid)
	}
	if err := checkText("name", c.Name, 1, 100, false); err != nil {
		return err
	}
	if err := checkText("bio", c.Bio, 0, 2000, true); err != nil {
		return err
	}
	if c.Artwork != nil {
		if err := checkMedia(*c.Artwork, ImageTypes, MaxArtBytes); err != nil {
			return fmt.Errorf("artwork: %w", err)
		}
	}
	if len(c.Endpoints) == 0 && len(c.Mirrors) == 0 && len(c.Tracks) > 0 {
		return fmt.Errorf("%w: tracks need at least one endpoint or mirror", ErrInvalid)
	}
	if len(c.Endpoints) > MaxEndpoints || len(c.Mirrors) > MaxMirrors {
		return fmt.Errorf("%w: too many endpoints or mirrors", ErrInvalid)
	}
	for _, u := range append(append([]string{}, c.Endpoints...), c.Mirrors...) {
		if err := ValidateEndpoint(u); err != nil {
			return err
		}
	}
	if len(c.Tracks) > MaxTracks {
		return fmt.Errorf("%w: too many tracks", ErrInvalid)
	}
	seen := map[string]bool{}
	for i, t := range c.Tracks {
		if !ValidTrackID(t.ID) || seen[t.ID] {
			return fmt.Errorf("%w: track %d: bad or duplicate id", ErrInvalid, i)
		}
		seen[t.ID] = true
		if err := checkText("title", t.Title, 1, 200, false); err != nil {
			return err
		}
		if len(t.Credits) > MaxCredits {
			return fmt.Errorf("%w: too many credits", ErrInvalid)
		}
		for _, cr := range t.Credits {
			if err := checkText("credit name", cr.Name, 1, 100, false); err != nil {
				return err
			}
			if err := checkText("credit role", cr.Role, 1, 40, false); err != nil {
				return err
			}
		}
		if t.DurationMS < 0 || t.DurationMS > 24*3600*1000 {
			return fmt.Errorf("%w: bad duration", ErrInvalid)
		}
		if err := checkMedia(t.Media, AudioTypes, MaxMediaBytes); err != nil {
			return fmt.Errorf("track %s: %w", t.ID, err)
		}
		if t.Artwork != nil {
			if err := checkMedia(*t.Artwork, ImageTypes, MaxArtBytes); err != nil {
				return fmt.Errorf("track %s artwork: %w", t.ID, err)
			}
		}
		if err := checkText("rights", t.Rights, 0, 500, true); err != nil {
			return err
		}
	}
	return nil
}

func checkMedia(m Media, types map[string]bool, max int64) error {
	if !ValidHash(m.Hash) {
		return fmt.Errorf("%w: bad media hash", ErrInvalid)
	}
	if !types[m.Type] {
		return fmt.Errorf("%w: media type %q not allowed", ErrInvalid, m.Type)
	}
	if m.Size < 1 || m.Size > max {
		return fmt.Errorf("%w: bad media size", ErrInvalid)
	}
	return nil
}

func checkText(field, s string, min, max int, multiline bool) error {
	if !utf8.ValidString(s) {
		return fmt.Errorf("%w: %s is not UTF-8", ErrInvalid, field)
	}
	n := utf8.RuneCountInString(s)
	if n < min || n > max {
		return fmt.Errorf("%w: %s must be %d to %d characters", ErrInvalid, field, min, max)
	}
	if min > 0 && strings.TrimSpace(s) == "" {
		return fmt.Errorf("%w: %s is blank", ErrInvalid, field)
	}
	for _, r := range s {
		if r == '\n' && multiline {
			continue
		}
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' || unicode.Is(unicode.Bidi_Control, r) {
			return fmt.Errorf("%w: %s has control characters", ErrInvalid, field)
		}
	}
	return nil
}

// ValidateText checks a metadata string with the same rules records use.
func ValidateText(field, s string, min, max int, multiline bool) error {
	return checkText(field, s, min, max, multiline)
}

// ValidateEndpoint checks a base URL a record may name: http or https, no user info, query or
// fragment, no path beyond "/", and a host that is an onion (v3) or a hostname. Whether a node
// will actually connect to a given host is the fetcher's policy, not the record's.
func ValidateEndpoint(raw string) error {
	if len(raw) > 200 {
		return fmt.Errorf("%w: endpoint too long", ErrInvalid)
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
		u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") || u.Opaque != "" {
		return fmt.Errorf("%w: bad endpoint %q", ErrInvalid, raw)
	}
	host := u.Hostname()
	if strings.HasSuffix(host, ".onion") && !onionRe.MatchString(host) {
		return fmt.Errorf("%w: bad onion address %q", ErrInvalid, raw)
	}
	if host != strings.ToLower(host) {
		return fmt.Errorf("%w: endpoint host must be lowercase", ErrInvalid)
	}
	return nil
}

// NormalizeEndpoint trims a trailing slash so endpoints compare equal.
func NormalizeEndpoint(raw string) string { return strings.TrimRight(raw, "/") }

// IsOnion reports whether a base URL's host is a v3 onion.
func IsOnion(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && onionRe.MatchString(u.Hostname())
}

// IsLoopbackHost reports whether host is a loopback name or address.
func IsLoopbackHost(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// Compare orders two verified records of the same artist: positive when a wins, negative when b
// wins, zero when they are the same record. Two different records with the same seq are a
// conflict (ErrConflict); the record seen first stays.
func Compare(a, b *Verified) (int, error) {
	switch {
	case a.Seq > b.Seq:
		return 1, nil
	case a.Seq < b.Seq:
		return -1, nil
	case bytes.Equal(a.Canonical, b.Canonical):
		return 0, nil
	}
	return 0, ErrConflict
}

// ErrConflict is two different records with the same artist and seq.
var ErrConflict = errors.New("conflicting record with the same seq")

// NextSeq picks the seq for a new record: max(prev+1, now in unix seconds), so a record signed on
// another machine with no knowledge of prev still moves forward (as Sol's channel records do).
func NextSeq(prev int64, now time.Time) int64 {
	s := now.Unix()
	if prev+1 > s {
		return prev + 1
	}
	return s
}

// HashBytes returns the "sha256:" hash of b. Kept here so every package names media the same way.
func HashBytes(sum []byte) string { return "sha256:" + hex.EncodeToString(sum) }
