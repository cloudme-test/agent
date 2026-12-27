package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/user"
	"path/filepath"
	"reflect"
	"strconv"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/agent"
	"go.cloud.me/test-agent/runtime/platform"
	"go.cloud.me/test-agent/runtime/upgrade"
)

// otherCopyWait is how long a second copy waits for the first to end: longer than
// that one may take to stop (agent.Config.StopTimeout), so that a service that is
// stopped and started again loses no start. Tests shorten it.
var otherCopyWait = 75 * time.Second

// rootByHand tells a start as root of a node that belongs to a service account.
// The agent replaces its files by new ones, and those would be root's: the service
// could not read its own identity any more. On a Mac, where nothing but a hand
// starts it as root, that is refused; on Linux only from a terminal, since a
// unit may have been changed to run as root for good: text is a warning then. The
// other platforms run it as root, or in a container of its own.
func rootByHand(prof platform.Profile, euid int, owner func(path string) (uid int, name string, ok bool), terminal func() bool) (text string, refuse bool) {
	if euid != 0 {
		return "", false
	}
	uid, name, ok := owner(prof.StateDir)
	if !ok || uid == 0 {
		return "", false
	}
	switch prof.Platform {
	case proto.PlatformMacOS:
		return "This node runs as the account " + name + ". Started as root, it would leave files that account cannot read, and the node would stay off.\n" +
			"To start the node again: sudo launchctl kickstart -k system/me.cloud.test-agent\n" +
			"To see what it does: tail -f /private/var/log/cloudme-test/agent.log", true
	case proto.PlatformLinux:
		if terminal() {
			return "This node runs as the account " + name + ". Started as root, it would leave files that account cannot read, and the node would stay off.\n" +
				"To start the node again: sudo systemctl restart cloudme-test\n" +
				"To see what it does: sudo journalctl -fu cloudme-test", true
		}
		return "running as root while the state belongs to the account " + name + ": that account will not be able to read the files this run writes", false
	}
	return "", false
}

// ownerOf returns the account a path belongs to, its number where it has no name.
func ownerOf(path string) (uid int, name string, ok bool) {
	st, err := os.Stat(path)
	if err != nil {
		return 0, "", false
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, "", false
	}
	uid, name = int(sys.Uid), strconv.Itoa(int(sys.Uid))
	if u, err := user.LookupId(name); err == nil {
		name = u.Username
	}
	return uid, name, true
}

// fromTerminal reports whether somebody typed the command: stdin is a terminal.
func fromTerminal() bool {
	_, err := unix.IoctlGetTermios(int(os.Stdin.Fd()), getTermios)
	return err == nil
}

// badSettings ends a start whose settings cannot be used: status says why, since
// the log is not where somebody who has just changed a setting looks. files are
// those the settings came from.
//
// launchd starts the agent again ten seconds after any exit. On a Mac it so waits
// for one of the files to change instead of filling its log with the same line.
func badSettings(ctx context.Context, prof platform.Profile, self upgrade.Binary, why error, log *slog.Logger, files ...string) int {
	path := filepath.Join(prof.RunDir, agent.StatusFile)
	old, err := agent.ReadStatus(path)
	st := old
	st.Version, st.Platform, st.Phase, st.LastError = self.Version, string(prof.Platform), agent.PhaseConfigError, why.Error()
	st.Connected, st.GatewayID, st.RunningTasks = false, "", 0
	if err != nil || !reflect.DeepEqual(st, old) {
		st.UpdatedUnixMs = time.Now().UnixMilli()
		if err := agent.WriteStatus(path, st); err != nil {
			log.Warn("cannot write status", "err", err)
		}
	}
	if prof.Platform == proto.PlatformMacOS && !fromTerminal() {
		log.Info("waiting for the settings to be changed")
		waitForChange(ctx, 5*time.Second, 10*time.Minute, files...)
	}
	return exitConfig
}

// waitForChange returns when one of files is not what it was, looking every so
// often, when most is over or when ctx ends.
func waitForChange(ctx context.Context, every, most time.Duration, files ...string) {
	look := func() (s string) {
		for _, f := range files {
			if st, err := os.Stat(f); err == nil {
				s += fmt.Sprint(st.ModTime().UnixNano(), st.Size(), st.Mode(), ";")
			} else {
				s += "none;"
			}
		}
		return s
	}
	ctx, stop := context.WithTimeout(ctx, most)
	defer stop()
	for before := look(); ; {
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
		if look() != before {
			return
		}
	}
}
