package apiprobe

import (
	"reflect"
	"regexp"
	"testing"

	"go.cloud.me/test-agent/proto"
)

func TestExpand(t *testing.T) {
	in := proto.APIParams{
		URL:     "https://example.com/{{$uuid}}?id={{$uuid}}&t={{$timestamp}}&q={{name}}#{{$uuid}}",
		Headers: []proto.Header{{Name: "Idempotency-Key", Value: "k-{{$uuid}}"}, {Name: "X-{{$uuid}}", Value: "{{ $uuid }} {{$UUID}} {{$uuid"}},
		Body:    `{"id":"{{$uuid}}","at":{{$timestamp}},"tpl":"{{user}}"}`,
		Checks:  []proto.APICheck{{Type: "json", Name: "id", Op: "eq", Want: "{{$uuid}}"}},
	}
	before := in
	before.Headers = append([]proto.Header(nil), in.Headers...)
	got := expand(in, "U-1", 1700000000)
	want := in
	want.URL = "https://example.com/{{$uuid}}?id=U-1&t=1700000000&q={{name}}#{{$uuid}}"
	want.Headers = []proto.Header{{Name: "Idempotency-Key", Value: "k-U-1"}, {Name: "X-{{$uuid}}", Value: "{{ $uuid }} {{$UUID}} {{$uuid"}}
	want.Body = `{"id":"U-1","at":1700000000,"tpl":"{{user}}"}`
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
	if !reflect.DeepEqual(in, before) {
		t.Errorf("the task's own parameters changed: %+v", in)
	}
	for _, u := range []string{"https://example.com/{{$uuid}}", "https://example.com/#?a={{$uuid}}"} {
		if got := expand(proto.APIParams{URL: u}, "U-1", 1); got.URL != u {
			t.Errorf("%s became %s: only the query has variables", u, got.URL)
		}
	}
}

func TestUUID(t *testing.T) {
	a, b := newUUID(), newUUID()
	if a == b || !regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`).MatchString(a) {
		t.Errorf("%s %s", a, b)
	}
}
