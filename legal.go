// Package legal holds the license texts that go with every copy of the agent:
// LICENSE (Apache-2.0), NOTICE and THIRD_PARTY_NOTICES (written by
// tools/notices). They are built into the binary so that a bare binary, as
// downloaded or installed by a self-upgrade, carries them too
// (`cloudme-test-agent licenses` prints them). The import path is the module
// root, go.cloud.me/test-agent: go:embed reads files of its own directory only.
//
// The three texts are embedded gzipped, as legal.gz (about 38 KB less in the
// router binaries, whose size has a budget). tools/notices writes legal.gz
// together with THIRD_PARTY_NOTICES; legal_test.go fails when it no longer
// matches the three files.
package legal

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
)

// Files names the texts of legal.gz, in their order there.
var Files = [3]string{"LICENSE", "NOTICE", "THIRD_PARTY_NOTICES"}

//go:embed legal.gz
var legalGz []byte

// texts unpacks legal.gz on first use: only the licenses command needs it.
var texts = sync.OnceValue(func() [3]string {
	t, err := Unpack(legalGz)
	if err != nil {
		panic("legal: the embedded legal.gz: " + err.Error())
	}
	return t
})

// License is the agent's license, LICENSE.
func License() string { return texts()[0] }

// Notice is the agent's NOTICE: its copyright line.
func Notice() string { return texts()[1] }

// ThirdPartyNotices are the licenses of the third-party software in the
// binaries, packages and image, THIRD_PARTY_NOTICES.
func ThirdPartyNotices() string { return texts()[2] }

// Pack returns legal.gz for the texts of Files (in that order): joined with NUL
// bytes and gzipped at the best compression, with no name, time or comment in
// the header, so the same texts give the same bytes with the same Go release.
// tools/notices keeps its own copy of this format; the tests of both hold them
// together.
func Pack(texts [3]string) ([]byte, error) {
	for i, t := range texts {
		if strings.IndexByte(t, 0) >= 0 {
			return nil, fmt.Errorf("legal: %s contains a NUL byte", Files[i])
		}
	}
	var b bytes.Buffer
	zw, err := gzip.NewWriterLevel(&b, gzip.BestCompression)
	if err != nil {
		return nil, err
	}
	if _, err := zw.Write([]byte(strings.Join(texts[:], "\x00"))); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// Unpack returns the texts of Files from legal.gz.
func Unpack(gz []byte) ([3]string, error) {
	zr, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		return [3]string{}, err
	}
	raw, err := io.ReadAll(zr)
	if err != nil {
		return [3]string{}, err
	}
	parts := strings.Split(string(raw), "\x00")
	if len(parts) != len(Files) {
		return [3]string{}, errors.New("legal: legal.gz does not hold exactly " + fmt.Sprint(len(Files)) + " texts")
	}
	return [3]string(parts), nil
}
