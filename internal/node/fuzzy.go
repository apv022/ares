package node

import (
	"strings"
	"unicode"
)

// Typo-tolerant matching for search. A query word matches a text word as:
//   exact (3), prefix (2), or close (1): within one edit for 4-7 letters, two for 8 or more,
//   counting a swap of neighbouring letters as one edit, against the whole word or its start.
// Accents are folded (é = e) and a query word can also match words run together
// ("glassharbor" finds "Glass Harbor"). Words shorter than four letters must match exactly or
// as a prefix, so short queries don't match everything.

const (
	matchNone = iota
	matchClose
	matchPrefix
	matchExact
)

var foldMap = map[rune]rune{}

func init() {
	for base, variants := range map[rune]string{
		'a': "àáâãäåāăąǎ", 'c': "çćĉċč", 'd': "ďđ", 'e': "èéêëēĕėęě", 'g': "ĝğġģ", 'h': "ĥħ",
		'i': "ìíîïĩīĭįı", 'j': "ĵ", 'k': "ķ", 'l': "ĺļľŀł", 'n': "ñńņňŉ", 'o': "òóôõöøōŏőǒ",
		'r': "ŕŗř", 's': "śŝşšß", 't': "ţťŧ", 'u': "ùúûüũūŭůűųǔ", 'w': "ŵ", 'y': "ýÿŷ", 'z': "źżž",
	} {
		for _, v := range variants {
			foldMap[v] = base
		}
	}
}

// searchWords lowercases, folds accents and splits on anything not a letter or digit.
func searchWords(s string) []string {
	s = strings.Map(func(r rune) rune {
		r = unicode.ToLower(r)
		if f, ok := foldMap[r]; ok {
			return f
		}
		return r
	}, s)
	return strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

// wordMatch rates how well query word q matches text word w.
func wordMatch(q, w string) int {
	switch {
	case q == w:
		return matchExact
	case strings.HasPrefix(w, q):
		return matchPrefix
	}
	qr, wr := []rune(q), []rune(w)
	k := 0
	switch {
	case len(qr) >= 8:
		k = 2
	case len(qr) >= 4:
		k = 1
	default:
		return matchNone
	}
	if abs(len(qr)-len(wr)) <= k && editDistance(qr, wr, k) <= k {
		return matchClose
	}
	// A misspelled start of a longer word: "harbr" in "harbourside".
	for n := len(qr) - k; n <= len(qr)+k; n++ {
		if n >= 4 && n < len(wr) && editDistance(qr, wr[:n], k) <= k {
			return matchClose
		}
	}
	return matchNone
}

// fieldMatch rates query word q against a field's words (and the words run together).
func fieldMatch(q string, words []string) int {
	best := matchNone
	for _, w := range words {
		if m := wordMatch(q, w); m > best {
			best = m
			if best == matchExact {
				return best
			}
		}
	}
	if best < matchPrefix && len(words) > 1 && len([]rune(q)) >= 4 {
		joined := strings.Join(words, "")
		if strings.HasPrefix(joined, q) {
			return matchPrefix
		}
		if best < matchClose && wordMatch(q, joined) >= matchClose {
			return matchClose
		}
	}
	return best
}

// queryMatch is the weakest match over all query words, each taking its best field; 0 if any
// query word matches nothing.
func queryMatch(q []string, fields ...[]string) int {
	if len(q) == 0 {
		return matchNone
	}
	worst := matchExact
	for _, t := range q {
		best := matchNone
		for _, f := range fields {
			if m := fieldMatch(t, f); m > best {
				best = m
			}
		}
		if best == matchNone {
			return matchNone
		}
		if best < worst {
			worst = best
		}
	}
	return worst
}

// fuzzyContains reports whether every query word matches somewhere in texts.
func fuzzyContains(query string, texts ...string) int {
	fields := make([][]string, len(texts))
	for i, t := range texts {
		fields[i] = searchWords(t)
	}
	return queryMatch(searchWords(query), fields...)
}

// editDistance is the optimal string alignment distance (Damerau-Levenshtein with adjacent
// swaps), giving up early once every path exceeds limit.
func editDistance(a, b []rune, limit int) int {
	if abs(len(a)-len(b)) > limit {
		return limit + 1
	}
	prev2 := make([]int, len(b)+1)
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		rowMin := cur[0]
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			v := min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				v = min(v, prev2[j-2]+1)
			}
			cur[j] = v
			rowMin = min(rowMin, v)
		}
		if rowMin > limit {
			return limit + 1
		}
		prev2, prev, cur = prev, cur, prev2
	}
	return prev[len(b)]
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}
