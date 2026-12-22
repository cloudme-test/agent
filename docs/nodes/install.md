# Install a node

Sign up at [www.cloud.me](https://www.cloud.me/), verify your email, open "Contribute a node" in the member center, read and
accept the [node rules](./rules) and get a **one-time install token**. The token is valid for 24 hours and works once. The
install scripts (Linux, OpenWrt, Merlin) delete it from the configuration once the node has first connected; when the script
stops waiting before that, it says where the token is still stored and how to remove it. A token you put into the
configuration yourself (deb / rpm packages, the LuCI page) is not deleted for you: each section below says where it
stays and how to remove it.

## Linux (systemd)

```sh
curl -fsSL https://www.cloud.me/dl/install.sh | sudo sh -s -- --token YOUR_TOKEN
```

Needs root and systemd; the agent runs as its own user `cloudme-test` with `CAP_NET_RAW` as its only privilege and upgrades
itself (signed packages). To uninstall:

```sh
curl -fsSL https://www.cloud.me/dl/install.sh | sudo sh -s -- --uninstall
```

Where the files are (the same for the script and the packages):

- `/etc/cloudme-test/`: the settings, owned by root, group `cloudme-test`, mode 0750. `agent.conf` and `extra-ca.pem` (with
  `--extra-ca`) belong to root: the agent can read them, not change them.
- `/var/lib/cloudme-test/`: what the agent writes itself, its identity `identity.json`, the traffic counters and, in `bin/`,
  the programs it upgrades itself to. It runs them from there, so the file system of `/var/lib` must not be mounted
  `noexec`, or every upgrade fails.
- `/run/cloudme-test/status.json`: the current status.

### Package repositories (deb / rpm)

You can install the packages instead; use either the one-line script above or the packages, not both.

Debian / Ubuntu:

```sh
sudo install -d -m 0755 /etc/apt/keyrings
curl -fsSL https://www.cloud.me/dl/keys/cloudme-test-packages.gpg | sudo tee /etc/apt/keyrings/cloudme-test.gpg >/dev/null
echo "deb [signed-by=/etc/apt/keyrings/cloudme-test.gpg] https://www.cloud.me/dl/apt stable main" | sudo tee /etc/apt/sources.list.d/cloudme-test.list
sudo apt update && sudo apt install cloudme-test-agent
```

RHEL / AlmaLinux / Rocky / Fedora:

```sh
sudo curl -fsSL -o /etc/yum.repos.d/cloudme-test.repo https://www.cloud.me/dl/rpm/cloudme-test.repo
sudo dnf install cloudme-test-agent
```

Then put the token into `/etc/cloudme-test/agent.conf` as a line `CMT_TOKEN=YOUR_TOKEN` and run
`sudo systemctl restart cloudme-test` (the package enables and starts the service; without a token it just waits). The line
is not removed for you: once the node shows up under "My nodes" in the member center, delete it with
`sudo sed -i '/^CMT_TOKEN=/d' /etc/cloudme-test/agent.conf`.

A package install upgrades itself as well (signature-checked): new versions are downloaded into `/var/lib/cloudme-test/bin`
and run from there, not through apt / dnf, so here too `/var/lib` must not be mounted `noexec`. An apt / dnf upgrade of the
package replaces `/usr/bin/cloudme-test-agent`; the agent starts whichever of the two is newer.

<!-- open-source: on -->
## Docker

```sh
docker run -d --restart=always --network host \
  --cap-drop=ALL --cap-add=NET_RAW --security-opt=no-new-privileges \
  -e TOKEN=YOUR_TOKEN -v cmt-data:/data ghcr.io/cloudme-test/agent:latest
```

`--network host` and `NET_RAW` are needed for PING and traceroute. In the container the agent runs as uid 377, not as root,
with `NET_RAW` as its only privilege. Upgrades are stored in the `/data` volume, so re-creating the container does not need a
new image. Use a named volume (such as `cmt-data` above): a new one belongs to 377 by itself. If you must mount a host
directory at `/data`, run `sudo chown 377:377` on it first; do not make it 0777. On a host with SELinux, add `:Z` to the
mount (`-v /srv/cloudme-test:/data:Z`).

The token stays in the container's settings (`docker inspect` shows it). Once the node shows up in the member center,
re-create the container without `-e TOKEN` (the identity is in the volume): `docker rm -f <container>`, then the command
above without `-e TOKEN=...`.

### Docker Compose {#docker-compose}

The same settings in a `compose.yaml`:

```yaml
services:
  agent:
    image: ghcr.io/cloudme-test/agent:latest
    restart: always
    network_mode: host
    cap_drop: [ALL]
    cap_add: [NET_RAW]
    security_opt: [no-new-privileges:true]
    environment:
      TOKEN: ${TOKEN:-}
    volumes:
      - cmt-data:/data
volumes:
  cmt-data:
```

Start it in the directory of the file with `TOKEN=YOUR_TOKEN docker compose up -d`. Once the node shows up in the member
center, run `docker compose up -d` again without `TOKEN=...`: Compose re-creates the container without the token, and the
identity stays in the volume.

Compose names the volume `<project>_cmt-data` (`<project>` is the Compose project name, by default the name of the
directory). It is not the `cmt-data` volume of `docker run`, so switching between the two starts a new node identity.
To uninstall, run `docker compose down -v` in the same directory (it removes the container and the volume, which holds
the node identity).

## Podman {#podman}

The same image runs under Podman. With root the node can do everything; without root it cannot run traceroute and MTR.

### With root (recommended) {#podman-rootful}

Podman 4.4 or later runs the node as a systemd service from a Quadlet file. Put the token into a file only root can read:

```sh
sudo install -d -m 0755 /etc/cloudme-test
sudo install -m 0600 /dev/null /etc/cloudme-test/agent.env
echo 'TOKEN=YOUR_TOKEN' | sudo tee /etc/cloudme-test/agent.env >/dev/null
```

Save this as `/etc/containers/systemd/cloudme-test-agent.container`:

```ini
[Unit]
Description=Cloud.me Test node

[Container]
Image=ghcr.io/cloudme-test/agent:latest
ContainerName=cloudme-test-agent
Network=host
DropCapability=all
AddCapability=NET_RAW
NoNewPrivileges=true
Volume=cmt-data:/data
EnvironmentFile=/etc/cloudme-test/agent.env

[Service]
Restart=always

[Install]
WantedBy=multi-user.target default.target
```

Then start it:

```sh
sudo systemctl daemon-reload
sudo systemctl start cloudme-test-agent
```

The `[Install]` section starts it at every boot (`systemctl enable` does not work on a service Quadlet generates). After an
upgrade the agent exits and systemd starts it again on the new version, which stays in the `cmt-data` volume. Once the node
shows up in the member center, remove the token and restart (the identity is in the volume):

```sh
sudo sed -i '/^TOKEN=/d' /etc/cloudme-test/agent.env
sudo systemctl restart cloudme-test-agent
```

Without systemd the same is one command, with the Docker flags. The container restarts after an upgrade, but does not come
back after the machine reboots:

```sh
sudo podman run -d --name cloudme-test-agent --restart=always --network host \
  --cap-drop=ALL --cap-add=NET_RAW --security-opt=no-new-privileges \
  -e TOKEN=YOUR_TOKEN -v cmt-data:/data ghcr.io/cloudme-test/agent:latest
```

Uninstall: run `sudo systemctl stop cloudme-test-agent`, delete the two files (`/etc/containers/systemd/cloudme-test-agent.container`
and `/etc/cloudme-test/agent.env`), run `sudo systemctl daemon-reload`, then `sudo podman volume rm cmt-data` (the volume holds
the node identity).

### Without root (limited) {#podman-rootless}

A user without root can run the node too, with less: **no traceroute and no MTR** (rootless Podman gives no raw socket), and
PING works only when the kernel lets the container's group use ping sockets. Check:

```sh
sysctl net.ipv4.ping_group_range
```

The two numbers must include the group the container runs as on the host; `0 2147483647` includes every group. If it prints
`1 0` (no group), allow them:

```sh
echo 'net.ipv4.ping_group_range = 0 2147483647' | sudo tee /etc/sysctl.d/90-cloudme-test-ping.conf
sudo sysctl --system
```

As that user, put the token next to the same Quadlet unit in `~/.config/containers/systemd/`; only the token file differs:

```sh
mkdir -p ~/.config/containers/systemd
cd ~/.config/containers/systemd
install -m 0600 /dev/null cloudme-test-agent.env
echo 'TOKEN=YOUR_TOKEN' > cloudme-test-agent.env
```

Save this as `~/.config/containers/systemd/cloudme-test-agent.container`:

```ini
[Unit]
Description=Cloud.me Test node

[Container]
Image=ghcr.io/cloudme-test/agent:latest
ContainerName=cloudme-test-agent
Network=host
DropCapability=all
AddCapability=NET_RAW
NoNewPrivileges=true
Volume=cmt-data:/data
EnvironmentFile=cloudme-test-agent.env

[Service]
Restart=always

[Install]
WantedBy=default.target
```

`EnvironmentFile` without a directory is the file next to the unit. Start it, and keep it running while you are logged out
and after a reboot:

```sh
systemctl --user daemon-reload
systemctl --user start cloudme-test-agent
sudo loginctl enable-linger "$USER"
```

`sudo loginctl enable-linger` and, if the check above asks for it, the `net.ipv4.ping_group_range` setting are one-time
steps that need an administrator, and `systemctl --user` must run in that user's own login session, not after `su` or
`sudo -u` (it cannot reach that user's systemd from there).

Once the node shows up in the member center, remove the token (`sed -i '/^TOKEN=/d' ~/.config/containers/systemd/cloudme-test-agent.env`)
and run `systemctl --user restart cloudme-test-agent`. "My nodes" says that the node cannot run traceroute and MTR; running it
with root as above adds them.

A host directory instead of the named volume must belong to uid 377 inside that user's namespace: run
`podman unshare chown 377:377 <directory>` as that user (a plain `chown 377:377` gives it to another user). On a host with
SELinux, add `:Z` (`Volume=/srv/cloudme-test:/data:Z`).

Uninstall: as that user run `systemctl --user stop cloudme-test-agent`, delete the two files
(`~/.config/containers/systemd/cloudme-test-agent.container` and `~/.config/containers/systemd/cloudme-test-agent.env`),
run `systemctl --user daemon-reload`, then `podman volume rm cmt-data` (the volume holds the node identity).

<!-- open-source: end -->

## OpenWrt

```sh
wget -qO- https://www.cloud.me/dl/openwrt/install.sh | sh -s -- --token YOUR_TOKEN
```

The script picks the build that stays in flash or the one downloaded into memory at every boot, depending on free space
(`--mode flash` or `--mode tmp` forces one); `--luci` also installs the LuCI settings page. The agent runs as its own user
`cloudme-test` in a ujail with `CAP_NET_RAW` as its only privilege. The memory build checks the release signature of the
program every time it downloads it at boot.

The token is stored in `/etc/config/cloudme-test` (mode 0600, readable by root only). A token entered on the LuCI page stays
until you clear the field, or run `uci delete cloudme-test.main.token; uci commit cloudme-test`.

## Asuswrt-Merlin

```sh
curl -fsSL https://www.cloud.me/dl/merlin/install.sh | sh -s -- --token YOUR_TOKEN
```

On Asuswrt-Merlin the agent runs as root: the firmware has no dedicated users or privilege separation for add-ons. Keep
`/jffs` with the firmware's owner and mode (root, 0755); do not loosen them.

## Android phones (rooted)

For measuring mobile data networks. You need a rooted phone (Magisk, KernelSU or APatch) with Android 8.0 or later.

The Android node is in the stable channel from v2.0.0 on. Before that it was in the beta channel, and the module wrote `CMT_CHANNEL=beta` into `agent.conf`, with the line `# CMT_CHANNEL_SET_BY=installer` above it. The module of v2.0.0 or later takes these two lines out. If you installed an earlier one, download the module again and install it over the old one; the phone stays the same node. A channel you set yourself in `agent.conf` is left as it is.

1. Download the module, [cloudme-test-android.zip](https://www.cloud.me/dl/android/cloudme-test-android.zip), install it
   from storage under "Modules" in Magisk (or KernelSU, APatch) and restart the phone. The module holds the program for
   arm64 and armv7; the installer keeps the one for the phone's CPU and checks it against the checksums in the package.
   Magisk checks no module signature: compare the zip's sha256 (`sha256sum cloudme-test-android.zip`) with
   [SHA256SUMS](https://www.cloud.me/dl/android/SHA256SUMS) after downloading it.
2. Bind the phone in one of two ways:
   - **Token file**: after getting a token in the member center, tap "Download token file"; the browser saves
     `cloudme-test-token.txt` in the phone's Download folder. The module reads it at boot, every little while, and when
     you tap the module's "Action" button in Magisk: the file must hold exactly one install token, and it is deleted as
     soon as it has been read (whatever it holds). Note that apps with "All files access" can read the files in the
     Download folder; the token works once, for 24 hours. If that worries you, use the command instead.
   - **Root shell** (`su` in Termux, or `adb shell su` from a computer):

     ```sh
     su -c 'sh /data/adb/modules/cloudme-test/cloudme-test.sh bind YOUR_TOKEN'
     ```

   Once the node has connected (or the center has rejected the token), the token is removed from the settings.

The node runs as root and keeps everything in `/data/adb/cloudme-test` (root only), so a module update keeps the node's
identity:

- `module.conf`: the module's settings. `ONLY_CELLULAR=1` (default): the node works on mobile data only, stops on Wi-Fi
  and starts again on mobile data. Keep it when another node already runs at home (a router, a computer, another
  phone): with `ONLY_CELLULAR=0` the phone would share that node's IPv4 address on the home Wi-Fi, and two nodes on one
  IPv4 address go to a manual review. `WAKELOCK=charging` (default) keeps the phone awake while it is charging,
  `always` all the time (uses more battery), `off` never (the node goes offline when the screen is off). After a change
  run `su -c 'sh /data/adb/modules/cloudme-test/cloudme-test.sh restart'`.
- `agent.conf`, `identity.json`: the node's settings and identity; `run/`: its status and logs (`agent.log`,
  `supervisor.log`); `bin/`: the programs automatic upgrades download.

On battery with the screen off the phone sleeps as usual. From v2.0.0 on the node wakes it for a moment about every
25 seconds to stay connected, and for its tests, so it stays online; earlier versions were offline most of that time.
This uses some battery. With `WAKELOCK=off` the phone is left alone, and the node goes offline whenever the phone sleeps.
With `WAKELOCK=always` the phone does not sleep at all, which uses noticeably more battery.

Status: tap the module's "Action" button in Magisk, or run `su -c 'sh /data/adb/modules/cloudme-test/cloudme-test.sh status'`.
Its `network:` line ends with `private_dns=`: whether the phone uses Private DNS on that network right now (`off`,
`opportunistic`, `hostname`), not what is set: with "Automatic" it says `off` while the network's DNS servers do not
support DNS over TLS.

A module upgrade keeps `/data/adb/cloudme-test/module.conf` as it is, your changes included: the file is copied there
only when the module is first installed. The settings and notes of the new version are in the module's own copy,
`/data/adb/modules/cloudme-test/module.conf`.

Traffic: an Android node uses at most **2 GB** a month by default; change it in "My nodes" in the member center, up to
30 GB. There is no daily limit by default.

The node resolves names with the DNS servers of the current network (the carrier's), not with the phone's Private DNS,
whatever its mode: also with "Private DNS provider hostname", the node's own lookups and DNS tests with the "Node
resolver" use the network's DNS servers, not the private DNS server. Of those it uses the ones the network has a route
to (an IPv4-only mobile network whose carrier names IPv6 servers first still resolves); it goes on with the next one
when one cannot be reached, and the node's own lookups also pass over one that does not answer. When the network names none, or none of them answers, the node's own connections to the center use
public resolvers (223.5.5.5, 1.1.1.1); measurements never do.

Uninstall: remove the module in Magisk and restart; `/data/adb/cloudme-test` is deleted, the node's identity included.
Then delete the node in the member center.

### Known issues (Android)

- When all of the carrier's DNS servers fail, the node's own lookups use public DNS servers for 2 minutes. On a network
  that blocks public DNS servers, reconnecting can then take up to 2 minutes longer, and longer while the phone sleeps.

## After installing

- "My nodes" in the member center shows the node. New nodes run a **1-hour trial** that is reviewed automatically. A node
  that passes takes real tasks during a 72-hour watch period, and the credits it earns in that period are paid once the
  watch ends (see the [node rules](./rules)).
- You can set daily and monthly traffic limits and active hours, pause at any time, or uninstall (which removes all files).
- The node only makes outgoing connections and listens on no port.

## Automatic upgrades

The node downloads new versions, checks their signature and installs them by itself. Requirements on directory
permissions: the node starts an upgraded program only when every directory from the root down to the upgrade directory
belongs to root or to the node's own user and is not writable by its group or by others (a directory above the upgrade
directory may also be a sticky directory owned by root, such as `/tmp`). Otherwise it installs and starts
nothing and keeps running the current version; "My nodes" in the member center shows the upgrade as failed,
`cloudme-test-agent status` shows `unsafe_bin_dir` (older versions show `download_failed`), and the log names the directory that is not safe.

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
- **OpenWrt**: the init script creates `/tmp/cloudme-test` and hands it to the `cloudme-test` user; nothing to do.
- **Android**: the upgrade directory is `/data/adb/cloudme-test/bin` and the node runs as root. Android's `/data`
  belongs to the `system` user (uid 1000) and is writable by its group (0771), as the system sets it up; for that one
  directory the node accepts this. A directory others can write is still refused, and every directory below `/data`
  is checked as described above.

If a version has a problem, we can roll back only the nodes that installed it less than 7 days ago; for the others we
publish a fixed new version, which the nodes install as usual.
