# Cloud.me Test Agent

Open-source measurement agent for [Cloud.me Test](https://www.cloud.me) (云测试 / 雲測試).
Runs on Linux, macOS, Docker, Podman, OpenWrt, Asuswrt-Merlin and rooted Android phones. Licensed under Apache-2.0.

Documentation: https://www.cloud.me/docs/

## Official downloads

Cloud.me Test publishes the agent in these places only:

- `https://www.cloud.me/dl/`: the installers, the binaries, the Android module and the signed package repositories;
- `ghcr.io/cloudme-test/agent`: the Docker and Podman image;
- `https://github.com/cloudme-test/agent`: the source code.

A build from anywhere else is not ours, and we cannot say what it does. Releases are signed with the Ed25519 key whose
public half is `keys/release-ed25519.pub`, and the agent checks that signature before it upgrades itself. The license covers
the code, not the name (Apache-2.0, section 6): please give a modified version a name of its own.

## Install

Get a one-time install token in the member center ("Contribute a node"). The agent
needs it only once: when it first connects, the node gets an identity of its own,
which it uses from then on. The installer scripts below (Linux, macOS, OpenWrt, Merlin)
delete the token from the device as soon as the agent has connected; if it has not
connected by the time the script stops waiting, the script says where the token is
still stored and how to remove it. Where you put the token in yourself (deb and rpm
packages, Docker, Podman, the LuCI page), it stays until you remove it, as described below.
While an installer script runs, every user of the machine can see its command line, with
the token. Where others can log in, write the token into a file only you can read and use
`--token-file <file>` instead of `--token <token>` (all four scripts have it).
The node's status, limits and settings are then managed in the member center under
"My nodes". The installers below install the current stable build for your CPU and
wait until the agent has connected. The scripts that download the program themselves
(Linux, macOS, Merlin) check its size and SHA-256 first; package repositories are signed.
Later upgrades are downloaded and signature-checked by the agent itself.

### Linux (systemd)

```sh
curl -fsSL https://www.cloud.me/dl/install.sh | sudo sh -s -- --token <token>
```

Installs `/usr/local/bin/cloudme-test-agent`, a dedicated `cloudme-test` user and the
`cloudme-test` systemd service. The settings are in `/etc/cloudme-test` (root's: the agent
can read them, not change them), what the agent writes (its identity, traffic counters and
the upgrades it runs from `bin/`, so not on a `noexec` file system) in `/var/lib/cloudme-test`. Uninstall (removes every file, the user and the service):

```sh
curl -fsSL https://www.cloud.me/dl/install.sh | sudo sh -s -- --uninstall
```

**deb and rpm packages** from signed repositories are an alternative to the script (do not
use both on one machine; the packages refuse to install while the script's installation
is there, and the script refuses to run while a package is installed):

```sh
# Debian, Ubuntu
sudo mkdir -p /etc/apt/keyrings
curl -fsSL https://www.cloud.me/dl/keys/cloudme-test-packages.gpg | sudo tee /etc/apt/keyrings/cloudme-test.gpg >/dev/null
echo "deb [signed-by=/etc/apt/keyrings/cloudme-test.gpg] https://www.cloud.me/dl/apt stable main" | sudo tee /etc/apt/sources.list.d/cloudme-test.list
sudo apt update && sudo apt install cloudme-test-agent

# Fedora, RHEL and relatives
sudo curl -fsSLo /etc/yum.repos.d/cloudme-test.repo https://www.cloud.me/dl/rpm/cloudme-test.repo
sudo dnf install cloudme-test-agent
```

The agent waits until you add the token: put `CMT_TOKEN=<token>` into
`/etc/cloudme-test/agent.conf`, run `sudo systemctl restart cloudme-test`, and delete the
line again once the node shows up in the member center. Uninstall with
`sudo apt remove cloudme-test-agent` or `sudo dnf remove cloudme-test-agent` (this deletes
every file, including the node identity).

### macOS

macOS 13 or later, on Apple silicon or Intel. Run it in Terminal:

```sh
curl -fsSL https://www.cloud.me/dl/macos/install.sh | sudo sh -s -- --token <token>
```

Installs a LaunchDaemon (`me.cloud.test-agent`) that starts at boot and runs under an account
of its own, `_cloudmetest`, which is hidden and has no login. Only the script needs an
administrator's password; the agent never runs as root. Running the script again without
`--token` repairs the installation and keeps the node's identity and settings.

- `/Library/cloudme-test`: the program (`bin`), the settings (`etc/agent.conf`, root's: the
  agent can read them, not change them) and `run/status.json`.
- `/private/var/db/cloudme-test`: what the agent writes, its identity, traffic counters and
  upgrades.
- `/private/var/log/cloudme-test/agent.log`: the log, which the agent keeps small itself.

```sh
/Library/cloudme-test/bin/cloudme-test-agent status              # no sudo needed
sudo launchctl kickstart -k system/me.cloud.test-agent           # restart after editing agent.conf
```

A Mac that sleeps is offline as a node. The script says so when the Mac is set to sleep by
itself on mains power, and names the setting; it does not change it. With FileVault on, the node comes
back after a restart only when somebody has logged in once. macOS lists the agent as
`cloudme-test-agent` under System Settings > General > Login Items (Login Items & Extensions on
some versions); turned off there, it does not run. Some versions add "Item from unidentified
developer.", because the program is not registered with Apple.

Uninstall (removes every file, the service, the account and the group):

```sh
curl -fsSL https://www.cloud.me/dl/macos/install.sh | sudo sh -s -- --uninstall
```

Run this one in Terminal on the Mac itself and allow it when macOS asks whether Terminal may
administer your computer: that is about deleting the account. Over SSH macOS does not ask and
keeps the account, unless "Allow full disk access for remote users" is turned on (System
Settings > General > Sharing > Remote Login); the script then says that the account is left
and exits with status 1. macOS itself keeps one empty folder that it had made for the account's
temporary files (`/private/var/folders/...`) and lets nobody delete it; the script names it.

### Docker

```sh
docker run -d --name cloudme-test-agent --restart=always --network host \
  --cap-drop=ALL --cap-add=NET_RAW --security-opt=no-new-privileges \
  -e TOKEN=<token> -v cmt-data:/data ghcr.io/cloudme-test/agent:latest
```

Images exist for amd64, arm64 and armv7. The agent runs as uid 377 (not root) with `NET_RAW`
as its only capability. Upgrades are stored in the `cmt-data` volume, so you never need to
pull a new image; use a named volume (a host directory mounted at `/data` instead must be
`chown 377:377`, not mode 0777). The token stays in the container's settings (it
shows in `docker inspect`). Once the node shows up in the member center you can drop it:
the identity is in the volume, so recreate the container without `-e TOKEN`:

```sh
docker rm -f cloudme-test-agent
docker run -d --name cloudme-test-agent --restart=always --network host \
  --cap-drop=ALL --cap-add=NET_RAW --security-opt=no-new-privileges \
  -v cmt-data:/data ghcr.io/cloudme-test/agent:latest
```

`docker exec cloudme-test-agent /usr/bin/cloudme-test-agent status` shows whether the node is connected.
Uninstall: remove the container (`docker rm -f cloudme-test-agent`; a container started without
`--name` has another name, see `docker ps`), then the volume (`docker volume rm cmt-data`), which
holds the node identity.

With Docker Compose, the same settings in a `compose.yaml`:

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

`TOKEN=<token> docker compose up -d` starts it; once the node shows up in the member center, `docker compose up -d`
without `TOKEN=` re-creates the container without the token.

Compose names the volume `<project>_cmt-data` (`<project>` is the Compose project name, by default the name of the
directory). It is not the `cmt-data` volume of `docker run`, so switching between the two starts a new node identity.
To uninstall, run `docker compose down -v` in the same directory (it removes the container and the volume, which holds
the node identity).

### Podman

The same image runs under Podman. With root (Podman 4.4 or later) the node runs as a systemd service from a Quadlet
file: put the token into `/etc/cloudme-test/agent.env` (one line `TOKEN=<token>`, mode 0600, owned by root) and save
this as `/etc/containers/systemd/cloudme-test-agent.container`:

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

```sh
sudo systemctl daemon-reload
sudo systemctl start cloudme-test-agent
```

The `[Install]` section starts it at every boot; after an upgrade the agent exits and systemd starts the new version
from the `cmt-data` volume. Once the node shows up in the member center, delete the `TOKEN=` line and run
`sudo systemctl restart cloudme-test-agent`.

Without root, the same unit goes into `~/.config/containers/systemd/cloudme-test-agent.container` with
`EnvironmentFile=cloudme-test-agent.env` (a token file next to it, mode 0600) and `WantedBy=default.target` (a user's
systemd has no `multi-user.target`); start it with
`systemctl --user daemon-reload && systemctl --user start cloudme-test-agent` and keep it running after logout with
`sudo loginctl enable-linger <user>`. Rootless Podman gives no raw socket, so such a node cannot run traceroute or MTR,
and PING works only when `net.ipv4.ping_group_range` includes the container's group (`0 2147483647` includes every
group). A host directory at `/data` is given to uid 377 with `podman unshare chown 377:377 <directory>`. Every step is
in the install guide: https://www.cloud.me/docs/nodes/install

### OpenWrt (and ImmortalWrt)

```sh
wget -qO- https://www.cloud.me/dl/openwrt/install.sh | sh -s -- --token <token>
```

The script adds the signed Cloud.me Test package feed for your router's CPU and installs
the agent with opkg (OpenWrt 24.10 and older) or apk (25.12 and newer). Options:

- `--luci` also installs the LuCI settings page (Services > Cloud.me Test). A token you
  enter there stays in the settings until you clear the field.
- `--mode flash|tmp` keeps the program in flash, or downloads it into RAM at every boot
  (routers with little flash). The default, `auto`, picks by the free space in `/overlay`.
- `--set OPTION=VALUE` sets an option of `/etc/config/cloudme-test` before the first start
  (for example `--set traffic_month_mb=30720`).

The packages depend on `ca-bundle`, `procd-ujail` and (for `--luci`) `luci-base`, which come
from the official OpenWrt feeds, so the router must be able to reach `downloads.openwrt.org`.

Uninstall (removes the packages, the feed and keys, and every file):

```sh
wget -qO- https://www.cloud.me/dl/openwrt/install.sh | sh -s -- --uninstall
```

**Setting up the feed by hand.** `<arch>` is the agent architecture of your router
(`amd64`, `arm64`, `armv7`, `armv6`, `mips_softfloat`, `mipsle_softfloat`, `mips64`,
`mips64le`, `riscv64` or `386`); the installer prints it with `--print-arch`. `386` is
for x86 routers with SSE2 (`DISTRIB_ARCH` `i386_pentium4`); `i386_pentium-mmx` (x86
legacy, Geode) is not supported.

```sh
# opkg (OpenWrt 24.10 and older)
wget -O /tmp/cloudme-test-opkg.pub https://www.cloud.me/dl/keys/cloudme-test-opkg.pub
cp /tmp/cloudme-test-opkg.pub /etc/opkg/keys/$(usign -F -p /tmp/cloudme-test-opkg.pub)
echo "src/gz cloudme_test https://www.cloud.me/dl/openwrt/ipk/<arch>" >> /etc/opkg/customfeeds.conf
opkg update && opkg install cloudme-test-agent

# apk (OpenWrt 25.12 and newer)
mkdir -p /etc/apk/keys /etc/apk/repositories.d
wget -O /etc/apk/keys/cloudme-test-apk.pem https://www.cloud.me/dl/keys/cloudme-test-apk.pem
echo "https://www.cloud.me/dl/openwrt/apk/<arch>/packages.adb" >> /etc/apk/repositories.d/customfeeds.list
apk update && apk add cloudme-test-agent
```

`cloudme-test-agent-tmp` (program downloaded into RAM at boot) can be installed instead of
`cloudme-test-agent`; the two exclude each other. `luci-app-cloudme-test` adds the LuCI page.
Then set the token and start the agent:

```sh
uci set cloudme-test.main.token=<token>
uci commit cloudme-test
/etc/init.d/cloudme-test restart
```

Once the node shows up in the member center, remove the token again:
`uci delete cloudme-test.main.token; uci commit cloudme-test; /etc/init.d/cloudme-test reload`.

### Asuswrt-Merlin

```sh
curl -fsSL https://www.cloud.me/dl/merlin/install.sh | sh -s -- --token <token>
```

Run it over SSH with the router's admin account, on an ARMv7 or ARM64 router with JFFS
turned on (Administration > System > Persistent JFFS2 partition) and a CA certificate
bundle (the installer checks for one and says what to do when it is missing; with
Entware: `opkg install ca-bundle`, because `ca-certificates` alone does not provide the
single bundle file the agent needs). It installs
into `/jffs/addons/cloudme-test`, turns on "JFFS custom scripts" and adds one line (marked
`# cloudme-test`) to `/jffs/scripts/services-start`, so the agent starts at every boot.
When the only bundle is Entware's (on a USB drive that is often mounted after the router
has started its services), the installer keeps a copy of it on JFFS, so the agent can
verify the center's certificate right after a reboot. Upgrades are kept on `/jffs` too.
The agent runs as root there (the firmware has no dedicated users for add-ons); keep `/jffs`
as the firmware has it (root, 0755). Manage it with
`/jffs/addons/cloudme-test/cloudme-test.sh start|stop|restart|status`; the log is
`/tmp/cloudme-test/agent.log`. Uninstall (removes every file and the boot line, nothing else):

```sh
curl -fsSL https://www.cloud.me/dl/merlin/install.sh | sh -s -- --uninstall
```

## Development

The agent is one Go module and builds on its own (Go 1.27 or later):

```sh
go build ./cmd/cloudme-test-agent
go test ./...
```

The tests expect Linux and root with the NET_RAW capability, for example a `golang` container:
`docker run --rm -v "$PWD":/src -w /src golang:1.27 go test ./...`. The scripts in `packaging/` build and test the
packages in the maintainers' CI and need files that are not in this repository.

This repository is published as snapshots of the maintainers' source tree. Pull requests are welcome: a merged change is
carried over into that tree and stays in the next snapshot.

## Troubleshooting

- **"install token was rejected"**: the token is single-use and expires. Create a new one
  in the member center and run the installer again.
- **Upgrades are not applied; the log or the `last_error` of `cloudme-test-agent status`
  says `upgrade download blocked: resolver returned a reserved address (fake-ip DNS?)`**:
  a fake-ip DNS (for example OpenClash in fake-ip mode) answers for `www.cloud.me` with an
  address from the reserved fake range (198.18.0.0/15), and the agent refuses to download
  an upgrade from such an address. Exempt the domain `www.cloud.me` from the fake-ip DNS
  (for OpenClash, add it to the list of domains that get real addresses). The installed
  version keeps working in the meantime.
- Anything else: support@cloud.me
