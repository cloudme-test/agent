//go:build !linux && !darwin

package awake

import "time"

func slept() time.Duration { return 0 }
