package record

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func testCatalog(k *Key, seq int64) *Catalog {
	return &Catalog{Type: TypeCatalog, V: 1, Artist: k.ID(), Catalog: NewCatalogID(), Seq: seq, Time: time.Now().Unix(),
		Name: "Test Artist", Endpoints: []string{"http://" + strings.Repeat("a", 56) + ".onion"}, Discoverable: true,
		Tracks: []Track{{ID: NewTrackID(), Title: "Tone <one> & two", Credits: []Credit{{Name: "Ana", Role: "composer"}},
			Media: Media{Hash: "sha256:" + strings.Repeat("ab", 32), Type: "audio/ogg", Size: 1234}}}}
}

func TestSignVerifyRoundTrip(t *testing.T) {
	k, _ := NewKey()
	env, err := Sign(k, testCatalog(k, 5))
	if err != nil {
		t.Fatal(err)
	}
	v, err := ParseVerify(env.Marshal(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if v.Catalog == nil || v.Artist != k.ID() || v.Seq != 5 || v.Catalog.Tracks[0].Title != "Tone <one> & two" {
		t.Fatalf("bad verified record %+v", v)
	}
	// Reformatting the payload in transit (whitespace, key order) keeps it valid.
	var m map[string]any
	_ = json.Unmarshal(env.Payload, &m)
	pretty, _ := json.MarshalIndent(m, "", "  ")
	if _, err := Verify(Envelope{Payload: pretty, Sig: env.Sig}, time.Now()); err != nil {
		t.Fatalf("reformatted payload: %v", err)
	}
}

func TestTamperingIsRejected(t *testing.T) {
	k, _ := NewKey()
	env, _ := Sign(k, testCatalog(k, 5))
	tampered := Envelope{Payload: json.RawMessage(strings.Replace(string(env.Payload), "Test Artist", "Evil Artist", 1)), Sig: env.Sig}
	if _, err := Verify(tampered, time.Now()); !errors.Is(err, ErrBadSignature) {
		t.Fatalf("tampered name: %v", err)
	}
	// Substituted media hash.
	sub := Envelope{Payload: json.RawMessage(strings.Replace(string(env.Payload), strings.Repeat("ab", 32), strings.Repeat("cd", 32), 1)), Sig: env.Sig}
	if _, err := Verify(sub, time.Now()); !errors.Is(err, ErrBadSignature) {
		t.Fatalf("substituted hash: %v", err)
	}
	// Signed by another key while claiming this artist.
	other, _ := NewKey()
	c := testCatalog(k, 6)
	if _, err := Sign(other, c); err == nil {
		t.Fatal("signing another artist's payload must fail")
	}
}

func TestValidationRejectsBadRecords(t *testing.T) {
	k, _ := NewKey()
	cases := map[string]func(c *Catalog){
		"future time":       func(c *Catalog) { c.Time = time.Now().Add(time.Hour).Unix() },
		"control chars":     func(c *Catalog) { c.Name = "a\x07b" },
		"bidi override":     func(c *Catalog) { c.Tracks[0].Title = "evil\u202Etxt" },
		"bad media type":    func(c *Catalog) { c.Tracks[0].Media.Type = "text/html" },
		"endpoint query":    func(c *Catalog) { c.Endpoints = []string{"http://x.example/?a=b"} },
		"endpoint userinfo": func(c *Catalog) { c.Endpoints = []string{"http://u:p@x.example"} },
		"javascript url":    func(c *Catalog) { c.Endpoints = []string{"javascript:alert(1)"} },
		"bad onion":         func(c *Catalog) { c.Endpoints = []string{"http://short.onion"} },
		"dup track":         func(c *Catalog) { c.Tracks = append(c.Tracks, c.Tracks[0]) },
		"zero seq":          func(c *Catalog) { c.Seq = 0 },
		"huge media":        func(c *Catalog) { c.Tracks[0].Media.Size = MaxMediaBytes + 1 },
	}
	for name, mut := range cases {
		c := testCatalog(k, 3)
		mut(c)
		if _, err := Sign(k, c); err == nil {
			t.Errorf("%s: expected rejection", name)
		}
	}
}

func TestUnknownFieldsAndFloatsRejected(t *testing.T) {
	if _, err := Canonical([]byte(`{"a":1.5}`)); err == nil {
		t.Fatal("float accepted")
	}
	if _, err := Canonical([]byte(`{"a":1}{"b":2}`)); err == nil {
		t.Fatal("trailing value accepted")
	}
	got, err := Canonical([]byte(` {"b": [1, "x<y"], "a": true} `))
	if err != nil || string(got) != `{"a":true,"b":[1,"x<y"]}` {
		t.Fatalf("canonical = %s, %v", got, err)
	}
}

func TestCompareAndNextSeq(t *testing.T) {
	k, _ := NewKey()
	e1, _ := Sign(k, testCatalog(k, 10))
	e2, _ := Sign(k, testCatalog(k, 11))
	e3, _ := Sign(k, testCatalog(k, 11))
	v1, _ := Verify(e1, time.Now())
	v2, _ := Verify(e2, time.Now())
	v3, _ := Verify(e3, time.Now())
	if c, _ := Compare(v2, v1); c <= 0 {
		t.Fatal("higher seq must win")
	}
	if _, err := Compare(v2, v3); !errors.Is(err, ErrConflict) {
		t.Fatal("same seq, different content must conflict")
	}
	if c, err := Compare(v2, v2); c != 0 || err != nil {
		t.Fatal("same record must compare equal")
	}
	now := time.Unix(1000, 0)
	if NextSeq(5, now) != 1000 || NextSeq(2000, now) != 2001 {
		t.Fatal("NextSeq")
	}
}

func TestWithdrawal(t *testing.T) {
	k, _ := NewKey()
	env, err := Sign(k, &Withdrawal{Type: TypeWithdrawal, V: 1, Artist: k.ID(), Seq: 9, Time: time.Now().Unix(), Scope: ScopeAll})
	if err != nil {
		t.Fatal(err)
	}
	v, err := Verify(env, time.Now())
	if err != nil || v.Withdrawal == nil || v.Withdrawal.Scope != ScopeAll {
		t.Fatalf("%v %+v", err, v)
	}
	if _, err := Sign(k, &Withdrawal{Type: TypeWithdrawal, V: 1, Artist: k.ID(), Seq: 9, Time: time.Now().Unix(), Scope: "weird"}); err == nil {
		t.Fatal("bad scope accepted")
	}
}
