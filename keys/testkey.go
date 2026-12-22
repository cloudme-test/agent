//go:build cmt_testkey

package keys

// TestKey replaces the embedded release key in test builds only:
//
//	go build -tags cmt_testkey -ldflags "-X go.cloud.me/test-agent/keys.TestKey=<base64>"
//
// Release builds never use the cmt_testkey tag (the release tool's build check
// rejects it); without the tag this variable does not exist and -X is ignored.
// The embedded release key itself (releaseKey in keys.go) is a []byte, which the
// linker's -X refuses to set, so this hook is the only way to replace it.
var TestKey string

// TestNextKey is the next release key a test build that sets TestKey commits
// to (the same base64 form, "" for no commitment), e.g. for a key transition
// rehearsal with one-time keys:
//
//	-X go.cloud.me/test-agent/keys.TestNextKey=<base64>
//
// It has no effect without TestKey.
var TestNextKey string

func init() {
	testKey = func() string { return TestKey }
	testNextKey = func() string { return TestNextKey }
}
