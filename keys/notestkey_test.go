//go:build !cmt_testkey

package keys

import "testing"

// Without the cmt_testkey tag there is no way to replace the release key or
// its commitment: the hooks are never installed.
func TestNoTestKeyHookInNormalBuilds(t *testing.T) {
	if testKey != nil || testNextKey != nil {
		t.Fatal("a test key hook is installed in a build without the cmt_testkey tag")
	}
}
