---
outline: 2
---
# Install a node

[Get an install token](https://www.cloud.me/account/contribute){.cmt-get-token}

Sign up at [www.cloud.me](https://www.cloud.me/), verify your email, open "Contribute a node" in My account, read and accept
the [node rules](./rules) and get a **one-time install token**. The token is valid for 24 hours and works once. Put it in place of
`YOUR_TOKEN` in the commands below.

<!-- open-source: on -->
The node software is open source: [github.com/cloudme-test/agent](https://github.com/cloudme-test/agent).
<!-- open-source: end -->

## Choose the way for your device {#choose}

| Your device | How to install |
|---|---|
| Linux with systemd | [One command](#linux) |
| Linux, if you prefer apt or dnf | [deb or rpm package](#packages) |
| Runs Docker | [docker run](#docker) or [Docker Compose](#compose) |
| Runs Podman | [With root](#podman) or [without root](#podman-rootless) |
| Mac | [One command](#macos) | <!-- macos: on -->
| OpenWrt or ImmortalWrt router | [Install script](#openwrt) |
| ASUS router with Asuswrt-Merlin | [Install script](#merlin) |
| Rooted Android phone | [Module](#android) |

The install scripts delete the token from the configuration once the node has first connected; when a script stops waiting before
that, it says where the token is still stored and how to remove it. A token you put in yourself (packages, containers, the LuCI page)
stays until you remove it: each way below has a step for that.

### Others have an account on the device {#token-file}

While an install script runs, every user of the device can see its command line, the token included. If you are the only one who
can log in, that does not matter. Otherwise put the token into a file only you can read: run this, paste the token, press Enter
and then Ctrl+D.

```sh
(umask 077; cat > cloudme-token)
```

In the install commands of the scripts below, write `--token-file cloudme-token` in place of `--token YOUR_TOKEN`, and delete the file
afterwards. On Linux:

```sh
curl -fsSL https://www.cloud.me/dl/install.sh | sudo sh -s -- --token-file cloudme-token
rm cloudme-token
```

## Linux (systemd) {#linux}

Needs root and systemd. The agent runs as its own user `cloudme-test` with `CAP_NET_RAW` as its only privilege and
[upgrades itself](./upgrades) (signed packages).

### Install {#linux-install}

```sh
curl -fsSL https://www.cloud.me/dl/install.sh | sudo sh -s -- --token YOUR_TOKEN
```

### Check {#linux-check}

The script says so when the node has connected. Later, `cloudme-test-agent status` shows `"connected": true`, and
`sudo journalctl -u cloudme-test` shows the log.

### Remove the token {#linux-token}

The script does it. If it stopped waiting before the node connected, run it once more without `--token YOUR_TOKEN` when the node is
online.

### Uninstall {#linux-uninstall}

This deletes every file, the node's identity included.

```sh
curl -fsSL https://www.cloud.me/dl/install.sh | sudo sh -s -- --uninstall
```

### Where the files are {#linux-files}

They are the same for the script and the packages:

- `/etc/cloudme-test/`: the settings, owned by root, group `cloudme-test`, mode 0750. `agent.conf` and `extra-ca.pem` (with
  `--extra-ca`) belong to root: the agent can read them, not change them.
- `/var/lib/cloudme-test/`: what the agent writes itself, its identity `identity.json`, the traffic counters and, in `bin/`,
  the programs it upgrades itself to. It runs them from there, so the file system of `/var/lib` must not be mounted
  `noexec`, or every upgrade fails.
- `/run/cloudme-test/status.json`: the current status.

## deb / rpm packages {#packages}

Use either the packages or the script above, not both.

### Install {#packages-install}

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

Then add the token and restart the service (the package has already started it; without a token it just waits):

```sh
echo 'CMT_TOKEN=YOUR_TOKEN' | sudo tee -a /etc/cloudme-test/agent.conf >/dev/null
sudo systemctl restart cloudme-test
```

### Check {#packages-check}

`cloudme-test-agent status` shows `"connected": true`, and `sudo journalctl -u cloudme-test` shows the log.

### Remove the token {#packages-token}

Once the node shows up under "My nodes" in My account:

```sh
sudo sed -i '/^CMT_TOKEN=/d' /etc/cloudme-test/agent.conf
```

### Uninstall {#packages-uninstall}

This deletes every file, the node's identity included.

Debian / Ubuntu:

```sh
sudo apt remove cloudme-test-agent
```

RHEL / AlmaLinux / Rocky / Fedora:

```sh
sudo dnf remove cloudme-test-agent
```

<!-- open-source: on -->
## Docker {#docker}

Image: `ghcr.io/cloudme-test/agent` (amd64, arm64, armv7). Source: [github.com/cloudme-test/agent](https://github.com/cloudme-test/agent).

### Install {#docker-install}

```sh
docker run -d --name cloudme-test-agent --restart=always --network host \
  --cap-drop=ALL --cap-add=NET_RAW --security-opt=no-new-privileges \
  -e TOKEN=YOUR_TOKEN -v cmt-data:/data ghcr.io/cloudme-test/agent:latest
```

`--network host` and `NET_RAW` are needed for PING and traceroute. In the container the agent runs as uid 377, not as root,
with `NET_RAW` as its only privilege. Upgrades are stored in the `/data` volume, so re-creating the container does not need a
new image. Use a named volume (such as `cmt-data` above): a new one belongs to 377 by itself. If you must mount a host
directory at `/data`, run `sudo chown 377:377` on it first; do not make it 0777. On a host with SELinux, add `:Z` to the
mount (`-v /srv/cloudme-test:/data:Z`).

### Check {#docker-check}

```sh
docker exec cloudme-test-agent /usr/bin/cloudme-test-agent status
```

`"connected": true` means that the node is online. The log: `docker logs cloudme-test-agent`.

### Remove the token {#docker-token}

The token stays in the container's settings (`docker inspect` shows it). Once the node shows up in My account, re-create the
container without it; the identity is in the volume:

```sh
docker rm -f cloudme-test-agent
docker run -d --name cloudme-test-agent --restart=always --network host \
  --cap-drop=ALL --cap-add=NET_RAW --security-opt=no-new-privileges \
  -v cmt-data:/data ghcr.io/cloudme-test/agent:latest
```

### Uninstall {#docker-uninstall}

The volume holds the node's identity.

```sh
docker rm -f cloudme-test-agent
docker volume rm cmt-data
```

A container started without `--name` has a name Docker gave it: `docker ps` shows it. Use that one in place of `cloudme-test-agent`.

## Docker Compose {#compose}

### Install {#compose-install}

Save this as `compose.yaml`:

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

Start it in the directory of the file:

```sh
TOKEN=YOUR_TOKEN docker compose up -d
```

Compose names the volume `<project>_cmt-data` (`<project>` is the Compose project name, by default the name of the
directory). It is not the `cmt-data` volume of `docker run`, so switching between the two starts a new node identity.

### Check {#compose-check}

```sh
docker compose exec agent /usr/bin/cloudme-test-agent status
```

`"connected": true` means that the node is online. The log: `docker compose logs agent`.

### Remove the token {#compose-token}

Once the node shows up in My account, run the command again without `TOKEN=...`. Compose re-creates the container without the token,
and the identity stays in the volume:

```sh
docker compose up -d
```

### Uninstall {#compose-uninstall}

In the same directory (this removes the container and the volume, which holds the node's identity):

```sh
docker compose down -v
```

## Podman (with root) {#podman}

The same image runs under Podman. With root the node can do everything; [without root](#podman-rootless) it cannot run traceroute and MTR.

### Install {#podman-install}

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
upgrade the agent exits and systemd starts it again on the new version, which stays in the `cmt-data` volume.

### Check {#podman-check}

```sh
sudo podman exec cloudme-test-agent /usr/bin/cloudme-test-agent status
```

`"connected": true` means that the node is online. The log: `sudo journalctl -u cloudme-test-agent`.

### Remove the token {#podman-token}

Once the node shows up in My account, remove the token and restart (the identity is in the volume):

```sh
sudo sed -i '/^TOKEN=/d' /etc/cloudme-test/agent.env
sudo systemctl restart cloudme-test-agent
```

### Uninstall {#podman-uninstall}

The volume holds the node's identity.

```sh
sudo systemctl stop cloudme-test-agent
sudo rm /etc/containers/systemd/cloudme-test-agent.container /etc/cloudme-test/agent.env
sudo systemctl daemon-reload
sudo podman volume rm cmt-data
```

### Without systemd {#podman-single}

Without systemd the same is one command, with the Docker flags. The container restarts after an upgrade, but does not come
back after the machine reboots:

```sh
sudo podman run -d --name cloudme-test-agent --restart=always --network host \
  --cap-drop=ALL --cap-add=NET_RAW --security-opt=no-new-privileges \
  -e TOKEN=YOUR_TOKEN -v cmt-data:/data ghcr.io/cloudme-test/agent:latest
```

To uninstall it:

```sh
sudo podman rm -f cloudme-test-agent
sudo podman volume rm cmt-data
```

## Podman without root (limited) {#podman-rootless}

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

### Install {#podman-rootless-install}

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

A host directory instead of the named volume must belong to uid 377 inside that user's namespace: run
`podman unshare chown 377:377 <directory>` as that user (a plain `chown 377:377` gives it to another user). On a host with
SELinux, add `:Z` (`Volume=/srv/cloudme-test:/data:Z`).

### Check {#podman-rootless-check}

```sh
podman exec cloudme-test-agent /usr/bin/cloudme-test-agent status
```

`"connected": true` means that the node is online. The log: `journalctl --user -u cloudme-test-agent`.

"My nodes" says that the node cannot run traceroute and MTR; running it [with root](#podman) adds them.

### Remove the token {#podman-rootless-token}

Once the node shows up in My account, remove the token and restart:

```sh
sed -i '/^TOKEN=/d' ~/.config/containers/systemd/cloudme-test-agent.env
systemctl --user restart cloudme-test-agent
```

### Uninstall {#podman-rootless-uninstall}

As that user. The volume holds the node's identity.

```sh
systemctl --user stop cloudme-test-agent
rm ~/.config/containers/systemd/cloudme-test-agent.container ~/.config/containers/systemd/cloudme-test-agent.env
systemctl --user daemon-reload
podman volume rm cmt-data
```

<!-- open-source: end -->

<!-- macos: on -->
## macOS {#macos}

For a Mac that stays on, such as a Mac mini, with macOS 13 or later and Apple silicon or an Intel processor. What the installer does, sleep, VPN apps
and privacy: [macOS nodes](./macos).

### Install {#macos-install}

Open Terminal, paste the command and, when asked, enter the password of an administrator of this Mac (nothing shows while you type):

```sh
curl -fsSL https://www.cloud.me/dl/macos/install.sh | sudo sh -s -- --token YOUR_TOKEN
```

Only the installer needs administrator rights. The node runs as an account of its own without them and [upgrades itself](./upgrades) (signed
packages).

### Around a VPN {#macos-real-line}

With this command the node uses the Mac's own line and public IP address, also while a VPN app is on. Do not use it with a VPN of your employer or
school. Which VPNs it gets around: [VPN and proxy apps](./macos#real-line).

```sh
curl -fsSL https://www.cloud.me/dl/macos/install.sh | sudo sh -s -- --token YOUR_TOKEN --real-line
```

On a Mac that already runs a node, leave out `--token YOUR_TOKEN`. The choice stays when you run the installer again. This turns it off; it needs no
token, and the node and its other settings stay:

```sh
curl -fsSL https://www.cloud.me/dl/macos/install.sh | sudo sh -s -- --no-real-line
```

### Check {#macos-check}

The script says so when the node has connected. Later:

```sh
/Library/cloudme-test/bin/cloudme-test-agent status
```

`"connected": true` means that the node is online. The log: `/private/var/log/cloudme-test/agent.log`.

### Remove the token {#macos-token}

The script does it. If it stopped waiting before the node connected, run it once more without `--token YOUR_TOKEN` when the node is
online.

### Uninstall {#macos-uninstall}

This deletes every file, the node's identity included, the service and its account. Run it in Terminal on the Mac itself. When macOS asks whether
Terminal may administer the computer, click "Allow"; it asks because an account is deleted.

```sh
curl -fsSL https://www.cloud.me/dl/macos/install.sh | sudo sh -s -- --uninstall
```
<!-- macos: end -->

## OpenWrt {#openwrt}

### Install {#openwrt-install}

OpenWrt 21.02 only: if the router has been running for more than 24 days, restart it before you install the node, update its package yourself (with opkg or in LuCI) or change its settings, because this release cannot start the node then. OpenWrt 22.03 and later are not affected.

With v2.4.1 or later of the node's package, new settings applied in LuCI or with `reload` no longer stop a node that is running on such a router; they take effect after the router's restart. The node's own updates do not update the package; [this is how to do it](./upgrades#openwrt-package).

Run it on the router over SSH, as root:

```sh
wget -qO- https://www.cloud.me/dl/openwrt/install.sh | sh -s -- --token YOUR_TOKEN
```

The script picks the build that stays in flash or the one downloaded into memory at every boot, depending on free space
(`--mode flash` or `--mode tmp` forces one); `--luci` also installs the LuCI settings page. The agent runs as its own user
`cloudme-test` in a ujail with `CAP_NET_RAW` as its only privilege. The memory build checks the release signature of the
program every time it downloads it at boot.

### Check {#openwrt-check}

```sh
cat /tmp/cloudme-test/status.json
```

`"connected": true` means that the node is online. The log: `logread -e cloudme-test`. With `--luci` the page Services > Cloud.me Test shows the same.

### Remove the token {#openwrt-token}

The script does it. If it stopped waiting before the node connected, or if you entered the token on the LuCI page (it stays until you clear the field):

```sh
uci delete cloudme-test.main.token
uci commit cloudme-test
/etc/init.d/cloudme-test reload
```

### Uninstall {#openwrt-uninstall}

This removes the packages, the feed with its keys and every file.

```sh
wget -qO- https://www.cloud.me/dl/openwrt/install.sh | sh -s -- --uninstall
```

## Asuswrt-Merlin {#merlin}

### Install {#merlin-install}

Run it over SSH with the router's admin account. The router needs an ARMv7 or ARM64 CPU and JFFS turned on (Administration > System >
Persistent JFFS2 partition).

```sh
curl -fsSL https://www.cloud.me/dl/merlin/install.sh | sh -s -- --token YOUR_TOKEN
```

On Asuswrt-Merlin the agent runs as root: the firmware has no dedicated users or privilege separation for add-ons. Keep
`/jffs` with the firmware's owner and mode (root, 0755); do not loosen them.

### Check {#merlin-check}

```sh
/jffs/addons/cloudme-test/cloudme-test.sh status
```

`"connected": true` means that the node is online. The log: `/tmp/cloudme-test/agent.log`.

### Remove the token {#merlin-token}

The script does it. If it stopped waiting before the node connected, run it once more without `--token YOUR_TOKEN` when the node is
online.

### Uninstall {#merlin-uninstall}

This removes every file and the line in `/jffs/scripts/services-start` that starts the node at boot.

```sh
curl -fsSL https://www.cloud.me/dl/merlin/install.sh | sh -s -- --uninstall
```

## Android phones (rooted) {#android}

For measuring mobile data networks. You need a rooted phone (Magisk, KernelSU or APatch) with Android 8.0 or later.

Settings, battery use, traffic, DNS and known issues: [Android nodes](./android).

### Install {#android-install}

1. Download the module, [cloudme-test-android.zip](https://www.cloud.me/dl/android/cloudme-test-android.zip), install it
   from storage under "Modules" in Magisk (or KernelSU, APatch) and restart the phone. The module holds the program for
   arm64 and armv7; the installer keeps the one for the phone's CPU and checks it against the checksums in the package.
   Magisk checks no module signature: compare the zip's sha256 (`sha256sum cloudme-test-android.zip`) with
   [SHA256SUMS](https://www.cloud.me/dl/android/SHA256SUMS) after downloading it.
2. Bind the phone in one of two ways:
   - **Token file**: after getting a token in My account, tap "Download token file"; the browser saves
     `cloudme-test-token.txt` in the phone's Download folder. The module reads it at boot, every little while, and when
     you tap the module's "Action" button in Magisk: the file must hold exactly one install token, and it is deleted as
     soon as it has been read (whatever it holds). Note that apps with "All files access" can read the files in the
     Download folder; the token works once, for 24 hours. If that worries you, use the command instead.
   - **Root shell** (`su` in Termux, or `adb shell su` from a computer):

     ```sh
     su -c 'sh /data/adb/modules/cloudme-test/cloudme-test.sh bind YOUR_TOKEN'
     ```

### Check {#android-check}

Tap the module's "Action" button in Magisk, or run:

```sh
su -c 'sh /data/adb/modules/cloudme-test/cloudme-test.sh status'
```

### Remove the token {#android-token}

The module does it: once the node has connected, or the center has rejected the token, the token is gone from the settings.

### Uninstall {#android-uninstall}

Remove the module in Magisk and restart the phone; `/data/adb/cloudme-test` is deleted, the node's identity included.

## After installing {#after-installing}

- "My nodes" in My account shows the node. New nodes run a **1-hour trial** that is reviewed automatically. A node
  that passes takes real tasks during a watch period, and the credits it earns in that period are paid once the
  watch ends (see the [node rules](./rules)).
- You can set daily and monthly traffic limits and working hours, pause at any time, or uninstall (which removes all files).
- The node only makes outgoing connections and listens on no port.
- To stop hosting a node, first uninstall it, then remove it under "My nodes" in My account. A removed node leaves the list, gets no
  more tasks and cannot connect again; its pending credits are checked as usual. To run a node on that device again, use a new token.

## Automatic upgrades {#automatic-upgrades}

The node installs new versions by itself, after checking their signature. When "My nodes" shows an upgrade as failed, or when you mount a
directory of your own: [Upgrades and directory permissions](./upgrades).
