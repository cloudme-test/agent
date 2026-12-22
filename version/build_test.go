package version

import (
	"testing"
	"time"
)

func TestBuildTime(t *testing.T) {
	old := BuildUnix
	t.Cleanup(func() { BuildUnix = old })
	BuildUnix = ""
	if !BuildTime().IsZero() {
		t.Fatal("unset BuildUnix must give zero time")
	}
	BuildUnix = "1764633600"
	if got := BuildTime(); !got.Equal(time.Unix(1764633600, 0)) {
		t.Fatalf("BuildTime() = %v", got)
	}
	BuildUnix = "abc"
	if !BuildTime().IsZero() {
		t.Fatal("invalid BuildUnix must give zero time")
	}
}
