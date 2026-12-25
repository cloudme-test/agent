package apiprobe

import (
	"context"
	"encoding/json"
	"unicode/utf16"
	"unicode/utf8"

	"go.cloud.me/test-agent/proto"
)

// find returns the value at steps in doc, as it is written there. doc must be
// valid JSON (json.Valid). It goes through doc once, however long the path is,
// and reads the bytes in place, so that a body of 2 MB is not built up in memory
// for one value of it. Of two members with one name the last counts, as in
// encoding/json and in browsers. It gives up when ctx ends, which the caller
// has to look at: what it returns then means nothing.
func find(ctx context.Context, doc []byte, steps []proto.JSONStep) ([]byte, bool) {
	f := finder{ctx: ctx, doc: doc, every: lookEvery, next: lookEvery}
	f.walk(space(doc, 0), steps)
	return f.raw, f.ok && !f.gone
}

// lookEvery is after how many bytes a finder looks at its context again.
const lookEvery = 64 << 10

// finder goes through a document. Each of its methods takes the place where a
// value starts and returns the place after it, or the end of the document once
// gone is set.
type finder struct {
	ctx   context.Context
	doc   []byte
	every int  // lookEvery
	next  int  // where to look at ctx again
	gone  bool // ctx has ended

	raw []byte // the value found
	ok  bool
}

// ended reports whether to give up at i.
func (f *finder) ended(i int) bool {
	if i >= f.next {
		f.next = i + f.every
		f.gone = f.gone || f.ctx.Err() != nil
	}
	return f.gone
}

// walk goes through the value at i and notes the one at steps in it.
func (f *finder) walk(i int, steps []proto.JSONStep) int {
	if len(steps) == 0 {
		end := f.value(i)
		f.raw, f.ok = f.doc[i:end], true
		return end
	}
	switch s := steps[0]; {
	case s.IsIndex && f.doc[i] == '[':
		return f.elements(i, s.Index, steps[1:])
	case !s.IsIndex && f.doc[i] == '{':
		return f.members(i, s.Key, steps[1:])
	}
	return f.value(i)
}

// elements goes through the array at i, and with rest into element n.
func (f *finder) elements(i, n int, rest []proto.JSONStep) int {
	i = space(f.doc, i+1)
	if f.doc[i] == ']' {
		return i + 1
	}
	for ; ; n-- {
		if n == 0 {
			i = f.walk(i, rest)
		} else {
			i = f.value(i)
		}
		if f.ended(i) {
			return len(f.doc)
		}
		if i = space(f.doc, i); f.doc[i] == ']' {
			return i + 1
		}
		i = space(f.doc, i+1) // after the comma
	}
}

// members goes through the object at i, and with rest into the members key.
func (f *finder) members(i int, key string, rest []proto.JSONStep) int {
	i = space(f.doc, i+1)
	for f.doc[i] != '}' {
		end := text(f.doc, i)
		name := f.doc[i+1 : end-1]
		i = space(f.doc, space(f.doc, end)+1) // after the colon
		if named(name, key) {
			f.raw, f.ok = nil, false // what an earlier one had does not count
			i = f.walk(i, rest)
		} else {
			i = f.value(i)
		}
		if f.ended(i) {
			return len(f.doc)
		}
		if i = space(f.doc, i); f.doc[i] == ',' {
			i = space(f.doc, i+1)
		}
	}
	return i + 1
}

// value goes through the value at i.
func (f *finder) value(i int) int {
	doc := f.doc
	switch doc[i] {
	case '"':
		return text(doc, i)
	case '{', '[':
		depth := 0
		for {
			if i >= f.next && f.ended(i) {
				return len(doc)
			}
			switch doc[i] {
			case '"':
				i = text(doc, i)
				continue
			case '{', '[':
				depth++
			case '}', ']':
				depth--
			}
			i++
			if depth == 0 {
				return i
			}
		}
	}
	for i < len(doc) { // a number, true, false or null
		switch doc[i] {
		case ',', ']', '}', ' ', '\t', '\n', '\r':
			return i
		}
		i++
	}
	return i
}

// space returns the place of the first byte from i on that is no white space.
func space(doc []byte, i int) int {
	for i < len(doc) && (doc[i] == ' ' || doc[i] == '\t' || doc[i] == '\n' || doc[i] == '\r') {
		i++
	}
	return i
}

// text returns the end of the string that starts at i.
func text(doc []byte, i int) int {
	for i++; doc[i] != '"'; i++ {
		if doc[i] == '\\' {
			i++
		}
	}
	return i + 1
}

// named reports whether name, the inside of a JSON string, says key. It reads no
// further than to the first difference: a document can have a great many names.
func named(name []byte, key string) bool {
	for len(name) > 0 {
		r, n := character(name)
		k, m := utf8.DecodeRuneInString(key)
		if m == 0 || r != k {
			return false
		}
		name, key = name[n:], key[m:]
	}
	return key == ""
}

// character reads the first character of the inside of a JSON string and says how
// long it is there. Bytes that are no UTF-8 and halves of a pair are U+FFFD, as
// in encoding/json.
func character(s []byte) (rune, int) {
	if s[0] != '\\' {
		return utf8.DecodeRune(s)
	}
	switch s[1] {
	case 'b':
		return '\b', 2
	case 'f':
		return '\f', 2
	case 'n':
		return '\n', 2
	case 'r':
		return '\r', 2
	case 't':
		return '\t', 2
	case 'u':
		r := hex4(s[2:])
		if !utf16.IsSurrogate(r) {
			return r, 6
		}
		if len(s) >= 12 && s[6] == '\\' && s[7] == 'u' {
			if pair := utf16.DecodeRune(r, hex4(s[8:])); pair != utf8.RuneError {
				return pair, 12
			}
		}
		return utf8.RuneError, 6
	}
	return rune(s[1]), 2 // " \ /
}

// hex4 reads four hexadecimal digits.
func hex4(s []byte) (r rune) {
	for _, c := range s[:4] {
		switch {
		case c >= 'a':
			c -= 'a' - 10
		case c >= 'A':
			c -= 'A' - 10
		default:
			c -= '0'
		}
		r = r<<4 | rune(c)
	}
	return r
}

// unquote returns the content of a JSON string.
func unquote(quoted []byte) string {
	var s string
	_ = json.Unmarshal(quoted, &s) // quoted is part of a valid document
	return s
}
