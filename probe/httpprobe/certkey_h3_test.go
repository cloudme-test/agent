//go:build http3

package httpprobe

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"go.cloud.me/test-agent/internal/testcert"
)

// Over HTTP/3 too, the result says whether the chain verified and carries the
// leaf's key, also when it did not verify.
func TestHTTP3ReportsVerifiedAndLeafKey(t *testing.T) {
	ca, other := testcert.NewCA(t), testcert.NewCA(t)
	port := h3Server(t, ca, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, page) }))
	// h3Server signs its own leaf; the key is compared between the two runs.
	r := newResolver(map[string][]string{"site.test": {"127.0.0.1"}})
	p := params(fmt.Sprintf("https://site.test:%d/", port))
	p.HTTPVersion = "3"
	ok, err := Run(context.Background(), testEnv(t, r, ca.Pool), p)
	if err != nil {
		t.Fatal(err)
	}
	if ok.TLS == nil || ok.TLS.Verified == nil || !*ok.TLS.Verified || len(ok.TLS.LeafSPKI) != 43 {
		t.Fatalf("tls %+v, want verified with a leaf key", ok.TLS)
	}
	valid(t, "result-http.json", ok)
	bad, err := Run(context.Background(), testEnv(t, r, other.Pool), p)
	if err == nil || bad == nil || bad.TLS == nil || bad.TLS.Verified == nil || *bad.TLS.Verified || bad.TLS.LeafSPKI != ok.TLS.LeafSPKI {
		t.Fatalf("untrusted: %+v, %v; want not verified with the same leaf key", bad, err)
	}
}
