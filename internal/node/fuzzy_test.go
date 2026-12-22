package node

import "testing"

func TestFuzzyMatch(t *testing.T) {
	cases := []struct {
		q, text string
		want    int
	}{
		{"low tide", "Low Tide", matchExact},
		{"lo", "Low Tide", matchPrefix},
		{"tdie", "Low Tide", matchClose},       // 4 letters: one edit allowed, a swap counts as one
		{"loww tide", "Low Tide", matchClose},  // one extra letter
		{"radiohed", "Radiohead", matchClose},  // missing letter
		{"beyonce", "Beyoncé", matchExact},     // accents fold
		{"motorhead", "Motörhead", matchExact}, // umlaut folds
		{"radi", "Radiohead", matchPrefix},
		{"daftpunk", "Daft Punk", matchPrefix}, // words run together
		{"kendrik lamar", "Kendrick Lamar", matchClose},
		{"cat", "Car Seat Headrest", matchNone}, // short words never match loosely
		{"zzz", "Low Tide", matchNone},
		{"metalica", "Metallica", matchClose},
	}
	for _, c := range cases {
		if got := fuzzyContains(c.q, c.text); got != c.want {
			t.Errorf("fuzzyContains(%q, %q) = %d, want %d", c.q, c.text, got, c.want)
		}
	}
	if fuzzyContains("tide", "Low Tdie") != matchClose {
		t.Fatal("transposition handled one way only")
	}
}

func TestEditDistance(t *testing.T) {
	for _, c := range []struct {
		a, b string
		d    int
	}{{"", "", 0}, {"abc", "abc", 0}, {"abc", "acb", 1}, {"kitten", "sitting", 3}, {"flaw", "lawn", 2}} {
		if got := editDistance([]rune(c.a), []rune(c.b), 9); got != c.d {
			t.Errorf("editDistance(%q,%q)=%d want %d", c.a, c.b, got, c.d)
		}
	}
}
