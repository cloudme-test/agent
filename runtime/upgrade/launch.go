package upgrade

import (
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"strings"
	"time"

	"go.cloud.me/test-agent/proto"
	"go.cloud.me/test-agent/runtime/fsutil"
	"go.cloud.me/test-agent/version"
)

// Launch runs first in `cloudme-test-agent run`. It decides which binary should
// run and execs it (same arguments, CMT_LAUNCHED=1). It returns nil when this
// process should continue; an error only when exec itself failed. platform is
// the agent's: on android, /data may be system_server's (see safeDir).
//
// pinFile is the --pin-file of OpenWrt /tmp mode ("" elsewhere), where there is
// no package binary: the init script starts the version the pin file names, and
// without a pin file it downloads the build stable.txt names. A rollback by
// this launch (crash loop or health deadline) undoes an upgrade that never
// reached welcome, so an existing pin names the confirmed version that runs
// again and stays; the pin file is removed only when it names the version that
// was rolled back (see Options.PinFile), so that the next boot does not
// download that one again. A launch that rolls nothing back leaves it alone.
//
// Nothing is exec'd, and the state is not even read, unless the bin directory
// and every directory above it are safe from other local users (safeDir; on
// OpenWrt it is in /tmp); the binary must be a regular file in the bin
// directory that only root or the agent's user can write (safeExec).
//
// A binary that cannot be started (safeExec refuses it, or exec fails) is
// rolled back at once, whether it was confirmed or not, like a crash loop: the
// process goes on as itself, and a state that still named the other binary
// would make the upgrader turn down every later offer. Then the launcher
// decides once more (the previous binary may be another upgrade).
//
// The state may not be saved: the disk is full. Room is made then (saveAndPrune).
// When that does not help, a version that awaits its welcome is not started: a
// start that is not counted would be repeated without end. The version before it
// runs, which goes on trying to save (Upgrader.CatchUp).
func Launch(binDir, pinFile string, platform proto.Platform, self Binary, args []string, now time.Time, log *slog.Logger) error {
	if os.Getenv(EnvLaunched) == "1" {
		return nil
	}
	dir, err := safeDir(binDir, androidDataDir(platform))
	if err == nil {
		err = safeStateFile(dir)
	}
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil // nothing installed yet
	case err != nil:
		log.Error("not starting an upgraded binary: the bin directory is not safe", "dir", binDir, "err", err)
		return nil
	}
	st, err := LoadState(dir)
	if err != nil {
		log.Warn("ignoring unreadable upgrade state", "dir", dir, "err", err)
		return nil
	}
	var execErr error
	for range 2 {
		d := DecideLaunch(st, self, now, fsutil.Exists)
		saved := !d.Changed || saveAndPrune(dir, d.State, log)
		// DecideLaunch returns a copy, so compare the report by value.
		if r := d.State.Report; r != nil && (st.Report == nil || *r != *st.Report) {
			log.Warn("upgrade rolled back by the launcher", "to", r.ToVersion, "reason", r.Reason)
			removePinFile(pinFile, r.ToVersion, log) // ToVersion: the version rolled back
		}
		st = d.State
		if d.Exec == "" {
			return execErr
		}
		if !saved && d.State.pendingCurrent() != nil {
			log.Error("not starting the new version: its start cannot be counted", "version", d.State.Current.Version)
			prev := d.State.Previous
			if prev == nil || prev.Path == self.Path {
				return execErr
			}
			if newer, err := version.Compare(prev.Version, self.Version); err != nil || newer <= 0 {
				return execErr
			}
			path, err := safeExec(dir, prev.Path)
			if err != nil {
				return err
			}
			log.Info("starting the version before it", "path", path)
			return execve(path, args, launchEnv(os.Environ()))
		}
		path, err := safeExec(dir, d.Exec)
		if err == nil {
			log.Info("starting upgraded binary", "path", path)
			err = execve(path, args, launchEnv(os.Environ()))
			execErr = err
		}
		// Still here: the binary cannot be started.
		log.Error("cannot start the upgraded binary, rolling it back", "path", d.Exec, "err", err)
		Rollback(&st, reasonCrashLoop, now)
		saveAndPrune(dir, st, log)
		removePinFile(pinFile, st.Report.ToVersion, log)
	}
	return execErr
}

// save is SaveState; tests replace it.
var save = SaveState

// saveAndPrune saves st and removes the binaries it no longer names. When it
// cannot be saved, that has made room, and it is tried once more.
func saveAndPrune(dir string, st State, log *slog.Logger) bool {
	err := save(dir, st)
	Prune(dir, st)
	if err != nil {
		err = save(dir, st)
	}
	if err != nil {
		log.Warn("cannot save upgrade state", "err", err)
	}
	return err == nil
}

// launchEnv returns environ with exactly one CMT_LAUNCHED=1. Any inherited
// CMT_LAUNCHED is dropped first: with duplicate entries Go's getenv sees the
// first one, which would make the new binary run the launcher again.
func launchEnv(environ []string) []string {
	env := make([]string, 0, len(environ)+1)
	for _, kv := range environ {
		if !strings.HasPrefix(kv, EnvLaunched+"=") {
			env = append(env, kv)
		}
	}
	return append(env, EnvLaunched+"=1")
}
