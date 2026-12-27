package main

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"

	"go.cloud.me/test-agent/egress"
	"go.cloud.me/test-agent/runtime/settings"
	"go.cloud.me/test-agent/runtime/upgrade"
)

// installedOnMac is where the installer puts the program launchd starts. Tests
// replace it.
var installedOnMac = "/Library/cloudme-test/bin/cloudme-test-agent"

// useLine switches the option on to use the computer's own line although a VPN is on
// (want is settings.Settings.RealLine), before anything opens a socket. mayGoBack is
// for agent.Config: nil with the option off.
//
// An older program does not know the option. It would only warn about the setting and
// measure by the VPN, which the owner must not learn from the results. So none is
// gone back to, and when the installed one is older, which starts this one and would
// run in its place after a few failed starts, no line is used at all: the node stays
// offline and says that it has to be installed again.
func useLine(want string, self upgrade.Binary, log *slog.Logger) (mayGoBack func(path string) error, err error) {
	if want == "" {
		return nil, nil
	}
	var never error
	if self.Path != installedOnMac {
		if err := knowsLine(installedOnMac); err != nil && !errors.Is(err, fs.ErrNotExist) {
			log.Error("the installed program does not know the option to use this computer's own line", "path", installedOnMac, "err", err)
			never = egress.ErrOldProgram
		}
	}
	if err := egress.Use(want, never); err != nil {
		return nil, err
	}
	return knowsLine, nil
}

// knowsLine is nil when the program at path knows the option: it has the name of the
// setting in it.
func knowsLine(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	found, err := contains(f, []byte(settings.RealLineKey))
	if err != nil {
		return err
	}
	if !found {
		return egress.ErrOldProgram
	}
	return nil
}

// contains reports whether r has text in it, reading it in pieces.
func contains(r io.Reader, text []byte) (bool, error) {
	b := bufio.NewReaderSize(r, 1<<20)
	for {
		piece, err := b.Peek(b.Size())
		if bytes.Contains(piece, text) {
			return true, nil
		}
		if err == io.EOF {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if _, err := b.Discard(len(piece) - len(text) + 1); err != nil {
			return false, err
		}
	}
}
