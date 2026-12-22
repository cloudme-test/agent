package core

import (
	"context"
	"errors"
	"testing"
	"time"

	"go.cloud.me/test-agent/proto"
)

// lateCtx has a deadline that has passed but, like a context whose timer
// goroutine has not run yet, does not report done.
type lateCtx struct{ context.Context }

func (lateCtx) Deadline() (time.Time, bool) { return time.Now().Add(-time.Millisecond), true }
func (lateCtx) Err() error                  { return nil }

func TestExpiredChecksTheClock(t *testing.T) {
	if Expired(context.Background()) {
		t.Fatal("background context reported expired")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()
	if Expired(ctx) {
		t.Fatal("context with a future deadline reported expired")
	}
	if !Expired(lateCtx{context.Background()}) {
		t.Fatal("passed deadline not reported as expired")
	}
	st, code := Classify(lateCtx{context.Background()}, errors.New("read: i/o timeout"), proto.CodeDNSFailed)
	if st != proto.StatusTimeout || code != proto.CodeTimeout {
		t.Fatalf("Classify after the deadline = %s/%s, want timeout/timeout", st, code)
	}
	cancel()
	if !Expired(ctx) {
		t.Fatal("cancelled context not reported as expired")
	}
}
