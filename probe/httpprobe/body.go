package httpprobe

import (
	"bytes"
	"html"
	"strings"
	"unicode/utf8"
)

// keywordMatcher finds keywords in a stream of chunks, including keywords
// split across chunk boundaries. Matching is exact on bytes.
type keywordMatcher struct {
	keywords [][]byte
	found    []bool
	tail     []byte
	keep     int
}

func newKeywordMatcher(keywords []string) *keywordMatcher {
	km := &keywordMatcher{found: make([]bool, len(keywords))}
	for _, k := range keywords {
		km.keywords = append(km.keywords, []byte(k))
		km.keep = max(km.keep, len(k)-1)
	}
	return km
}

func (km *keywordMatcher) feed(chunk []byte) {
	if len(km.keywords) == 0 {
		return
	}
	window := append(km.tail, chunk...)
	for i, k := range km.keywords {
		if !km.found[i] && bytes.Contains(window, k) {
			km.found[i] = true
		}
	}
	if len(window) > km.keep {
		window = window[len(window)-km.keep:]
	}
	km.tail = append(km.tail[:0:0], window...)
}

// result lists the matched keywords in the order they were given, or nil.
func (km *keywordMatcher) result() []string {
	var out []string
	for i, f := range km.found {
		if f {
			out = append(out, string(km.keywords[i]))
		}
	}
	return out
}

// asciiLower folds A-Z to a-z and leaves every other byte alone, so the result
// has the length of b and an offset found in it is valid in b. bytes.ToLower
// does not: it turns each invalid UTF-8 byte into a 3-byte U+FFFD and changes
// the width of some letters (U+023A is 2 bytes, its lower case 3), which would
// shift the title offsets on any page with such bytes before <title>.
func asciiLower(b []byte) []byte {
	out := make([]byte, len(b))
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			c += 'a' - 'A'
		}
		out[i] = c
	}
	return out
}

// title extracts the first <title> element from the start of the body:
// entities decoded, whitespace collapsed, invalid UTF-8 replaced, cut to
// maxTitleRunes runes.
func (b bodyStats) title() string {
	lower := asciiLower(b.head)
	i := bytes.Index(lower, []byte("<title"))
	if i < 0 {
		return ""
	}
	j := bytes.IndexByte(lower[i:], '>')
	if j < 0 {
		return ""
	}
	start := i + j + 1
	end := bytes.Index(lower[start:], []byte("</title"))
	if end < 0 {
		return ""
	}
	t := string(b.head[start : start+end])
	t = strings.ToValidUTF8(t, "\uFFFD")
	t = strings.Join(strings.Fields(html.UnescapeString(t)), " ")
	if utf8.RuneCountInString(t) > maxTitleRunes {
		t = string([]rune(t)[:maxTitleRunes])
	}
	return t
}
