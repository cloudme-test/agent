//go:build !darwin

package egress

import (
	"context"
	"errors"
)

const supported = false

var errOther = errors.New("egress: not on this system")

func bindTo(int, bool, int) error { return errOther }

func findLine(string) (Line, error) { return Line{}, errOther }

func managed() error { return errOther }

// Watch does nothing: only macOS has the option, and NetworkID.
func Watch(context.Context) {}

// NetworkID is known on macOS only.
func NetworkID() string { return "" }
