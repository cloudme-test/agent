package upgrade

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/fsutil"
	"go.cloud.me/test-agent/runtime/sysinfo"
	"go.cloud.me/test-agent/version"
)

// Going back where a restart loses the version before (OpenWrt /tmp mode, Options.PinFile): the binaries and the state
// are in RAM, the pin file is not. A rollback frame names the signed build it goes back to (the centers from 2.2.0 on),
// and the agent fetches it again.
//
// The frame itself is not signed, and a signature alone would let a gateway in strange hands send such a router back to
// any version there ever was. So the limits that hold for a kept binary have to survive the restart: only the version
// this one came from, only within RollbackWindow of the upgrade, and once. They are in a file of their own beside the
// pin file, which an agent before 2.2.0 leaves alone when it writes its pin. The boot script reads it too: a pin older
// than the stable version counts only when the stable one is what was taken back.

// backFile is the file with a backRecord.
func (u *Upgrader) backFile() string { return u.o.PinFile + ".back" }

// maxBackBytes bounds what is read of it.
const maxBackBytes = 4096

// backRecord is what a restart must not lose of the last confirmed upgrade.
type backRecord struct {
	Version, From string   // the version that was confirmed, and the one it came from
	UntilUnix     int64    // the end of RollbackWindow
	Taken         []string // versions taken back on request, the newest last (State.RequestedRollbacks)
}

func (u *Upgrader) readBack() (r backRecord) {
	b, err := readOwnFile(u.backFile(), maxBackBytes)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			u.o.Log.Warn("cannot read what a restart would lose of the last upgrade", "err", err)
		}
		return r
	}
	for _, line := range strings.Split(string(b), "\n") {
		switch key, v, _ := strings.Cut(strings.TrimSpace(line), "="); key {
		case "VERSION":
			r.Version = v
		case "FROM":
			r.From = v
		case "UNTIL":
			r.UntilUnix, _ = strconv.ParseInt(v, 10, 64)
		case "TAKEN":
			r.Taken = strings.Fields(v)
		}
	}
	return r
}

func (u *Upgrader) writeBack(r backRecord) error {
	r.Taken = r.Taken[max(0, len(r.Taken)-maxRequestedRollbacks):]
	return fsutil.WriteFileAtomic(u.backFile(), fmt.Appendf(nil, "VERSION=%s\nFROM=%s\nUNTIL=%d\nTAKEN=%s\n",
		r.Version, r.From, r.UntilUnix, strings.Join(r.Taken, " ")), 0o644)
}

// refuses says why a rollback from self to ver is none that r allows, "" when it is one.
func (r backRecord) refuses(self, ver string, now time.Time) string {
	switch {
	case r.Version == "" || !sameVersion(r.Version, self) || !sameVersion(r.From, ver):
		return "not the version this one came from"
	case now.Before(sysinfo.MinPlausible) || now.Unix() >= r.UntilUnix || now.Add(RollbackWindow).Unix() < r.UntilUnix:
		return "the upgrade is older than the rollback window"
	case slices.ContainsFunc(r.Taken, func(v string) bool { return sameVersion(v, self) }):
		return "this version was rolled back on request before"
	}
	if c, err := version.Compare(ver, self); err != nil || c >= 0 {
		return "not an older version"
	}
	return ""
}

// writePin makes the boot script start this build.
func (u *Upgrader) writePin(ver, sha, url string) {
	if u.o.PinFile == "" {
		return
	}
	pin := "VERSION=" + ver + "\nSHA256=" + sha + "\nURL=" + url + "\n"
	if err := fsutil.WriteFileAtomic(u.o.PinFile, []byte(pin), 0o644); err != nil {
		u.o.Log.Warn("cannot write pin file", "err", err)
	}
}

// goBack follows a rollback frame: to the kept binary at once, else, where a
// restart loses it, by fetching it again.
func (u *Upgrader) goBack(ctx context.Context, up proto.Upgrade) (restart bool, err error) {
	build := up
	build.Rollback = false
	signed, _ := u.accepts(build) // asks nobody: a kept binary does not wait for the network
	u.mu.Lock()
	restart, kept, err := u.rollbackLocked(up.Version)
	u.mu.Unlock()
	if restart && signed {
		u.writePin(build.Version, build.SHA256, build.URL) // else the next boot fetches the stable version, whichever that is
	}
	if kept || err != nil || u.o.PinFile == "" || build.URL == "" {
		return restart, err
	}
	return u.fetchBack(ctx, build)
}

// fetchBack installs up, an older version, over the running one (see the top).
func (u *Upgrader) fetchBack(ctx context.Context, up proto.Upgrade) (bool, error) {
	u.applyMu.Lock()
	defer u.applyMu.Unlock()
	self := u.o.Self
	rec := u.readBack()
	if why := rec.refuses(self.Version, up.Version, u.o.Now()); why != "" {
		u.o.Log.Warn("ignoring rollback: "+why, "version", up.Version, "current", self.Version)
		return false, nil
	}
	if reason, err := u.prepareDir(); err != nil {
		return u.refuse(up, reason, err)
	}
	u.mu.Lock()
	st := u.loadLocked()
	skip := u.skipLocked(st, up) || st.failedURLs(up.Version, u.o.Now()) >= maxFailedURLs
	u.mu.Unlock()
	if skip {
		return false, nil
	}
	if reason, err := u.admit(ctx, up); err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		return u.refuse(up, reason, err)
	}
	// Before the download: a router that loses its power in the middle of it does
	// not get a second try. One that goes on running does, when nothing came of it.
	taken := rec
	taken.Taken = append(slices.Clone(rec.Taken), self.Version)
	if err := u.writeBack(taken); err != nil {
		return false, fmt.Errorf("upgrade: not going back: %w", err)
	}
	u.beginInstall(up.Version)
	defer u.endInstall()
	file, reason, err := u.fetchBinary(ctx, up)
	if err != nil {
		if werr := u.writeBack(rec); werr != nil {
			u.o.Log.Warn("cannot take the attempt to go back out of the record", "err", werr)
		}
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		return u.fail(up, reason, err)
	}
	// The pin first: a power cut after it boots the older version.
	u.writePin(up.Version, up.SHA256, up.URL)
	u.mu.Lock()
	defer u.mu.Unlock()
	st = u.loadLocked()
	now := u.o.Now()
	st.Current, st.Previous, st.Pending = &self, &Binary{Version: up.Version, Path: file}, nil
	Rollback(&st, reasonRequested, now)
	st.requested(self.Version)
	st.TakenBack = self.Version
	if err := u.saveState(st); err != nil {
		_ = os.Remove(file)
		return false, err
	}
	u.installing = false // the state references file now
	u.pruneLocked(st)
	u.o.Log.Warn("going back on request, restarting", "from", self.Version, "to", up.Version)
	return true, nil
}
