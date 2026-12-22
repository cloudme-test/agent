package httpprobe

import (
	"slices"
	"strings"
	"testing"
)

func TestKeywordMatcherAcrossChunks(t *testing.T) {
	km := newKeywordMatcher([]string{"劫持检测", "absent", "abc"})
	for _, chunk := range []string{"xx劫", "持检", "测yy a", "bc"} {
		km.feed([]byte(chunk))
	}
	if got := km.result(); !slices.Equal(got, []string{"劫持检测", "abc"}) {
		t.Fatalf("matched = %v", got)
	}
	if got := newKeywordMatcher(nil).result(); got != nil {
		t.Fatalf("no keywords must give nil, got %v", got)
	}
}

func TestTitle(t *testing.T) {
	cases := map[string]string{
		"<html><head><title>Plain</title>":                     "Plain",
		"<TITLE id=x>\n  Spaced \t out  </TITLE>":              "Spaced out",
		"<title>Tom &amp; Jerry &#x4e2d;</title>":              "Tom & Jerry 中",
		"<title>never closed":                                  "",
		"no title here":                                        "",
		"<title>\xff\xfeBad</title>":                           "\uFFFDBad",
		"<title>" + strings.Repeat("长", 300) + "</title>":      strings.Repeat("长", maxTitleRunes),
		"<head><meta name=x><title>Second</title><title>Third": "Second",
	}
	for in, want := range cases {
		if got := (bodyStats{head: []byte(in)}).title(); got != want {
			t.Errorf("title(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestTitleOffsetsSurviveCaseFolding: bytes before <title> that are not ASCII
// (GBK text, letters whose lower case has another width) must not shift where
// the title is cut from the original bytes.
func TestTitleOffsetsSurviveCaseFolding(t *testing.T) {
	cases := map[string]string{
		"\xc4\xe3\xba\xc3 GBK head <TITLE>Right</TITLE>": "Right",
		"Ⱥ İ <TITLE>Right</TITLE>":                       "Right",
		"\xff\xfe\xfd<Title>xȺ</Title>tail":              "xȺ",
	}
	for in, want := range cases {
		if got := (bodyStats{head: []byte(in)}).title(); got != want {
			t.Errorf("title(%q) = %q, want %q", in, got, want)
		}
	}
}
