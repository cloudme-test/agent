# Upgrades and directory permissions

The node downloads new versions, checks their signature and installs them by itself. Requirements on directory
permissions: the node starts an upgraded program only when every directory from the root down to the upgrade directory
belongs to root or to the node's own user and is not writable by its group or by others (a directory above the upgrade
directory may also be a sticky directory owned by root, such as `/tmp`). Otherwise it installs and starts
nothing and keeps running the current version; "My nodes" in My account shows the upgrade as failed,
`cloudme-test-agent status` shows `unsafe_bin_dir` (older versions show `download_failed`), and the log names the directory that is not safe.

## What each way of installing needs {#directories}

- **Asuswrt-Merlin**: the upgrade directory is `/jffs/addons/cloudme-test/bin` and the node runs as root. By default the
  firmware's `/jffs` and `/jffs/addons` belong to root with mode 0755, which is fine; do not change `/jffs`,
  `/jffs/addons` or `/jffs/addons/cloudme-test` to 0777 or 0775, or give them to another user.
<!-- open-source: on -->
- **Docker**: use a named volume, for example `-v cmt-data:/data`. The container sees only the mount point, not the
  host directories above it: what is checked is the container's `/`, `/data` and `/data/bin`. So if you bind-mount a
  host directory on `/data`, that directory must belong to root or to the user the node runs as in the container and
  must not be writable by its group or by others (0777 and 0775 are refused); the exception is a sticky directory owned
  by root (such as `/tmp` with mode 1777).
- **Podman**: the same as Docker. With rootless Podman, "the user the node runs as in the container" of a host directory is
  uid 377 inside your user's namespace: give the directory to it with `podman unshare chown 377:377 <directory>`.
<!-- open-source: end -->
<!-- macos: on -->
- **macOS**: the upgrade directory is `/private/var/db/cloudme-test/bin` and belongs to the node's own account; nothing to do. Do not change the
  owner or the mode of `/private/var/db/cloudme-test`.
<!-- macos: end -->
- **OpenWrt**: the init script creates `/tmp/cloudme-test` and hands it to the `cloudme-test` user; nothing to do.
- **Android**: the upgrade directory is `/data/adb/cloudme-test/bin` and the node runs as root. Android's `/data`
  belongs to the `system` user (uid 1000) and is writable by its group (0771), as the system sets it up; for that one
  directory the node accepts this. A directory others can write is still refused, and every directory below `/data`
  is checked as described above.

## deb / rpm packages {#packages}

A package install upgrades itself as well (signature-checked): new versions are downloaded into `/var/lib/cloudme-test/bin`
and run from there, not through apt / dnf, so here too `/var/lib` must not be mounted `noexec`. An apt / dnf upgrade of the
package replaces `/usr/bin/cloudme-test-agent`; the agent starts whichever of the two is newer.

<!-- macos: on -->
## macOS: what needs a new installation {#macos-install-again}

An upgrade replaces the program the node runs, but not the one the installer has put into `/Library/cloudme-test/bin`: only an administrator can change that
one. Three things of version 2.3.0 therefore reach a Mac that was installed with version 2.2.0 only when you [run the installer again](./install#macos-install),
without a token. The node and its settings stay.

- The option [`--real-line`](./macos#real-line).
- A new version is not started while its start cannot be saved because the disk is full; the version before runs in the meantime. With the old installation, a
  faulty new version can keep the node offline until there is room on the disk again.
- The command `/Library/cloudme-test/bin/cloudme-test-agent`: `status` says when the program is not running, and `run` refuses to start as root.

Everything else comes with the upgrade.
<!-- macos: end -->

## OpenWrt 21.02: what comes only with the package {#openwrt-package}

An upgrade replaces the program the node runs, but not the OpenWrt package it was installed with, and the start script is part of that package. On OpenWrt 21.02 a [router that has been running for a long time](./install#openwrt-install) therefore needs the package of version 2.4.1 or later. To see which package is installed:

```sh
opkg list-installed | grep cloudme-test
```

To update it, run the installer again, without a token. If the router has been running for more than 24 days, restart it first; as long as the node runs, the installer otherwise changes nothing and says so.

```sh
wget -qO- https://www.cloud.me/dl/openwrt/install.sh | sh
```

If you have installed the LuCI settings page, run it with `--luci`, which updates that page as well:

```sh
wget -qO- https://www.cloud.me/dl/openwrt/install.sh | sh -s -- --luci
```

The node keeps its identity and settings and is away for a few seconds. If opkg reports that the configuration file `/etc/config/cloudme-test` is different, that is no error: your settings stay as they are.

## When a version has a problem {#rollback}

If a version has a problem, we can roll back only the nodes that installed it less than 7 days ago; for the others we
publish a fixed new version, which the nodes install as usual.

An OpenWrt router that downloads the program into memory at every boot fetches the version before it again. It stays with that
version after a restart too, until a fixed one is out or the 7 days are over.
