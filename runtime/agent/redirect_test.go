package agent

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// The install token travels in the register request, so the center API client
// follows redirects only on the center's own https host and port.
func TestAPIClientRedirects(t *testing.T) {
	var otherHits atomic.Int32
	other := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		otherHits.Add(1)
	}))
	defer other.Close()
	var center *httptest.Server
	center = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/to-other":
			http.Redirect(w, r, other.URL+"/x", http.StatusTemporaryRedirect)
		case r.URL.Path == "/to-http":
			http.Redirect(w, r, "http://"+strings.TrimPrefix(center.URL, "https://")+"/x", http.StatusTemporaryRedirect)
		case r.URL.Path == "/loop":
			http.Redirect(w, r, "/loop", http.StatusFound)
		case r.URL.Path == "/to-same":
			http.Redirect(w, r, "/ok", http.StatusTemporaryRedirect)
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer center.Close()
	client := newAPIHTTP(center.URL, center.Client().Transport)

	for _, path := range []string{"/to-other", "/to-http", "/loop"} {
		resp, err := client.Post(center.URL+path, "application/json", strings.NewReader(`{"token":"secret"}`))
		if err == nil {
			resp.Body.Close()
			t.Errorf("%s: redirect followed (status %d)", path, resp.StatusCode)
		}
	}
	if n := otherHits.Load(); n != 0 {
		t.Errorf("the other host was contacted %d times", n)
	}
	resp, err := client.Post(center.URL+"/to-same", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatalf("redirect within the center: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
}

func TestCutIsUTF8Safe(t *testing.T) {
	if got := cut("abc", 5); got != "abc" {
		t.Fatalf("cut = %q", got)
	}
	// "é" is two bytes: cutting inside it drops the whole character.
	if got := cut("aé", 2); got != "a" {
		t.Fatalf("cut = %q", got)
	}
	if got := cut(strings.Repeat("x", 100), 64); len(got) != 64 {
		t.Fatalf("len = %d", len(got))
	}
}
