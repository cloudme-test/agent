package apiprobe

import (
	"crypto/rand"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"go.cloud.me/test-agent/proto"
)

// expand replaces the variables of a request (proto.APIParams) in the header
// values, the body and the query of the URL. p itself stays as it is.
func expand(p proto.APIParams, uuid string, unixSec int64) proto.APIParams {
	r := strings.NewReplacer("{{$uuid}}", uuid, "{{$timestamp}}", strconv.FormatInt(unixSec, 10))
	target, fragment, _ := strings.Cut(p.URL, "#")
	if path, query, ok := strings.Cut(target, "?"); ok {
		p.URL = path + "?" + r.Replace(query) + p.URL[len(target):len(p.URL)-len(fragment)] + fragment
	}
	p.Headers = slices.Clone(p.Headers)
	for i := range p.Headers {
		p.Headers[i].Value = r.Replace(p.Headers[i].Value)
	}
	p.Body = r.Replace(p.Body)
	return p
}

// newUUID returns a random UUID (version 4).
func newUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:]) // never fails
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}
