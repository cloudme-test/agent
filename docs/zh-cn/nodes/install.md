---
outline: 2
---
# 安装节点

[获取安装令牌](https://www.cloud.me/zh-cn/account/contribute){.cmt-get-token}

先在 [www.cloud.me](https://www.cloud.me/zh-cn/) 注册并验证邮箱，进入会员中心「贡献节点」，阅读并同意[节点规则](./rules)，拿到**一次性安装令牌**。
令牌 24 小时内有效、只能用一次。把下面命令里的「你的令牌」换成它。

<!-- open-source: on -->
节点程序是开源的：[github.com/cloudme-test/agent](https://github.com/cloudme-test/agent)。
<!-- open-source: end -->

## 按你的设备选择安装方式 {#choose}

| 你的设备 | 用哪种方式 |
|---|---|
| 带 systemd 的 Linux | [一条命令](#linux) |
| 想用 apt 或 dnf 管理的 Linux | [deb / rpm 软件包](#packages) |
| 装了 Docker | [docker run](#docker) 或 [Docker Compose](#compose) |
| 装了 Podman | [有 root](#podman) 或 [无 root](#podman-rootless) |
| Mac | [一条命令](#macos) | <!-- macos: on -->
| OpenWrt、ImmortalWrt 路由器 | [安装脚本](#openwrt) |
| 刷了梅林固件的华硕路由器 | [安装脚本](#merlin) |
| 已 root 的安卓手机 | [模块](#android) |

用安装脚本装的节点，第一次连上之后脚本就把令牌从配置里删掉；脚本等不到节点连上时，会告诉你令牌还存在哪里、怎么删。
自己写进配置的令牌（软件包、容器、LuCI 设置页）不会自动删除，下面每种方式都有「删除令牌」一步。

### 设备上还有别人的账号 {#token-file}

安装脚本运行时，设备上的每个用户都能看到它的命令行，包括里面的令牌。只有你一个人能登录的设备不用管这一点。
如果还有别人能登录，先把令牌放进只有你能读的文件：运行下面这条命令，粘贴令牌，按 Enter，再按 Ctrl+D。

```sh
(umask 077; cat > cloudme-token)
```

然后在下面各个安装脚本的命令里，把 `--token 你的令牌` 换成 `--token-file cloudme-token`，装完删掉这个文件。以 Linux 为例：

```sh
curl -fsSL https://www.cloud.me/dl/install.sh | sudo sh -s -- --token-file cloudme-token
rm cloudme-token
```

## Linux（systemd） {#linux}

需要 root 和 systemd。装好后以专用用户 `cloudme-test` 运行，只有 `CAP_NET_RAW` 一项权限，之后[自动升级](./upgrades)（升级包有签名校验）。

### 安装 {#linux-install}

```sh
curl -fsSL https://www.cloud.me/dl/install.sh | sudo sh -s -- --token 你的令牌
```

### 检查 {#linux-check}

节点连上后脚本会提示。以后运行 `cloudme-test-agent status`，显示 `"connected": true` 就是在线；日志用 `sudo journalctl -u cloudme-test` 看。

### 删除令牌 {#linux-token}

脚本会自动删除。如果脚本没等到节点连上就结束了，等节点在线后，去掉 `--token 你的令牌` 再运行一次安装命令即可。

### 卸载 {#linux-uninstall}

会删除全部文件，包括节点身份。

```sh
curl -fsSL https://www.cloud.me/dl/install.sh | sudo sh -s -- --uninstall
```

### 文件位置 {#linux-files}

一键脚本和软件包相同：

- `/etc/cloudme-test/`：设置，属主 root、属组 `cloudme-test`、权限 0750。`agent.conf` 和 `extra-ca.pem`（用了 `--extra-ca` 时）
  归 root，节点只能读、不能改。
- `/var/lib/cloudme-test/`：节点自己写的文件——节点身份 `identity.json`、流量计数，以及自动升级下载的程序 `bin/`。
  节点从这里运行升级后的程序，所以 `/var/lib` 所在的文件系统不能挂 `noexec`，否则升级会一直失败。
- `/run/cloudme-test/status.json`：运行状态。

## deb / rpm 软件包 {#packages}

和上面的一键脚本二选一，不要两种都用。

### 安装 {#packages-install}

Debian / Ubuntu：

```sh
sudo install -d -m 0755 /etc/apt/keyrings
curl -fsSL https://www.cloud.me/dl/keys/cloudme-test-packages.gpg | sudo tee /etc/apt/keyrings/cloudme-test.gpg >/dev/null
echo "deb [signed-by=/etc/apt/keyrings/cloudme-test.gpg] https://www.cloud.me/dl/apt stable main" | sudo tee /etc/apt/sources.list.d/cloudme-test.list
sudo apt update && sudo apt install cloudme-test-agent
```

RHEL / AlmaLinux / Rocky / Fedora：

```sh
sudo curl -fsSL -o /etc/yum.repos.d/cloudme-test.repo https://www.cloud.me/dl/rpm/cloudme-test.repo
sudo dnf install cloudme-test-agent
```

然后写入令牌并重启服务（软件包装好后服务已经启动，没有令牌时只是等着）：

```sh
echo 'CMT_TOKEN=你的令牌' | sudo tee -a /etc/cloudme-test/agent.conf >/dev/null
sudo systemctl restart cloudme-test
```

### 检查 {#packages-check}

运行 `cloudme-test-agent status`，显示 `"connected": true` 就是在线；日志用 `sudo journalctl -u cloudme-test` 看。

### 删除令牌 {#packages-token}

节点出现在会员中心「我的节点」之后：

```sh
sudo sed -i '/^CMT_TOKEN=/d' /etc/cloudme-test/agent.conf
```

### 卸载 {#packages-uninstall}

会删除全部文件，包括节点身份。

Debian / Ubuntu：

```sh
sudo apt remove cloudme-test-agent
```

RHEL / AlmaLinux / Rocky / Fedora：

```sh
sudo dnf remove cloudme-test-agent
```

<!-- open-source: on -->
## Docker {#docker}

镜像：`ghcr.io/cloudme-test/agent`（amd64、arm64、armv7）。源码：[github.com/cloudme-test/agent](https://github.com/cloudme-test/agent)。

### 安装 {#docker-install}

```sh
docker run -d --name cloudme-test-agent --restart=always --network host \
  --cap-drop=ALL --cap-add=NET_RAW --security-opt=no-new-privileges \
  -e TOKEN=你的令牌 -v cmt-data:/data ghcr.io/cloudme-test/agent:latest
```

`--network host` 和 `NET_RAW` 是 PING、路由追踪需要的。容器里的节点程序以 uid 377 运行（不是 root），只有 `NET_RAW` 一项权限。
升级包下载到 `/data` 卷里，重建容器不用重新拉镜像。请用命名卷（如上面的 `cmt-data`），新建时会自动归 377 所有；
如果一定要把主机目录挂到 `/data`，先 `sudo chown 377:377` 那个目录，不要把它设成 0777。启用了 SELinux 的主机，挂载时加 `:Z`
（`-v /srv/cloudme-test:/data:Z`）。

### 检查 {#docker-check}

```sh
docker exec cloudme-test-agent /usr/bin/cloudme-test-agent status
```

显示 `"connected": true` 就是在线。日志：`docker logs cloudme-test-agent`。

### 删除令牌 {#docker-token}

令牌留在容器的设置里（`docker inspect` 能看到）。节点出现在会员中心之后，不带令牌重建容器即可，节点身份在卷里：

```sh
docker rm -f cloudme-test-agent
docker run -d --name cloudme-test-agent --restart=always --network host \
  --cap-drop=ALL --cap-add=NET_RAW --security-opt=no-new-privileges \
  -v cmt-data:/data ghcr.io/cloudme-test/agent:latest
```

### 卸载 {#docker-uninstall}

卷里有节点身份，会一起删除。

```sh
docker rm -f cloudme-test-agent
docker volume rm cmt-data
```

启动时没写 `--name` 的容器，名字是 Docker 起的，用 `docker ps` 查看，再替换上面命令里的 `cloudme-test-agent`。

## Docker Compose {#compose}

### 安装 {#compose-install}

把下面的内容存为 `compose.yaml`：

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

在文件所在的目录里启动：

```sh
TOKEN=你的令牌 docker compose up -d
```

Compose 会把卷命名为 `<project>_cmt-data`（`<project>` 是 Compose 项目名，默认是目录名），和 `docker run` 用的
`cmt-data` 不是同一个卷：在两种方式之间切换，会得到一个新的节点身份。

### 检查 {#compose-check}

```sh
docker compose exec agent /usr/bin/cloudme-test-agent status
```

显示 `"connected": true` 就是在线。日志：`docker compose logs agent`。

### 删除令牌 {#compose-token}

节点出现在会员中心之后，不带 `TOKEN=...` 再运行一次。Compose 会去掉令牌重建容器，身份留在卷里：

```sh
docker compose up -d
```

### 卸载 {#compose-uninstall}

在同一个目录里运行（会删掉容器和卷，卷里有节点身份）：

```sh
docker compose down -v
```

## Podman（有 root） {#podman}

Podman 用同一个镜像。有 root 时功能完整；[没有 root](#podman-rootless) 时做不了路由追踪和 MTR。

### 安装 {#podman-install}

Podman 4.4 起可以用 Quadlet 文件把节点作为 systemd 服务运行。先把令牌写进只有 root 能读的文件：

```sh
sudo install -d -m 0755 /etc/cloudme-test
sudo install -m 0600 /dev/null /etc/cloudme-test/agent.env
echo 'TOKEN=你的令牌' | sudo tee /etc/cloudme-test/agent.env >/dev/null
```

把下面的内容存为 `/etc/containers/systemd/cloudme-test-agent.container`：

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

然后启动：

```sh
sudo systemctl daemon-reload
sudo systemctl start cloudme-test-agent
```

`[Install]` 一节让它每次开机自动启动（Quadlet 生成的服务不能用 `systemctl enable`）。升级后节点程序会退出，由 systemd 拉起新版本，
新版本存在 `cmt-data` 卷里。

### 检查 {#podman-check}

```sh
sudo podman exec cloudme-test-agent /usr/bin/cloudme-test-agent status
```

显示 `"connected": true` 就是在线。日志：`sudo journalctl -u cloudme-test-agent`。

### 删除令牌 {#podman-token}

节点出现在会员中心之后，删掉令牌再重启（身份在卷里）：

```sh
sudo sed -i '/^TOKEN=/d' /etc/cloudme-test/agent.env
sudo systemctl restart cloudme-test-agent
```

### 卸载 {#podman-uninstall}

卷里有节点身份，会一起删除。

```sh
sudo systemctl stop cloudme-test-agent
sudo rm /etc/containers/systemd/cloudme-test-agent.container /etc/cloudme-test/agent.env
sudo systemctl daemon-reload
sudo podman volume rm cmt-data
```

### 不用 systemd {#podman-single}

不用 systemd 的话，也可以用一条命令（参数和 Docker 相同）。升级后容器会自己重启，但主机重启后不会自动起来：

```sh
sudo podman run -d --name cloudme-test-agent --restart=always --network host \
  --cap-drop=ALL --cap-add=NET_RAW --security-opt=no-new-privileges \
  -e TOKEN=你的令牌 -v cmt-data:/data ghcr.io/cloudme-test/agent:latest
```

卸载：

```sh
sudo podman rm -f cloudme-test-agent
sudo podman volume rm cmt-data
```

## Podman（无 root，功能受限） {#podman-rootless}

没有 root 的用户也能运行节点，但功能少一些：**做不了路由追踪和 MTR**（无 root 的 Podman 拿不到原始套接字）；PING 要内核允许
容器的组使用 ping 套接字才能用。检查：

```sh
sysctl net.ipv4.ping_group_range
```

两个数要包含容器在主机上对应的组；`0 2147483647` 包含所有组。显示 `1 0`（不包含任何组）时，放开它：

```sh
echo 'net.ipv4.ping_group_range = 0 2147483647' | sudo tee /etc/sysctl.d/90-cloudme-test-ping.conf
sudo sysctl --system
```

### 安装 {#podman-rootless-install}

以那个用户的身份，把令牌和同样的 Quadlet 文件放进 `~/.config/containers/systemd/`，只有令牌文件不同：

```sh
mkdir -p ~/.config/containers/systemd
cd ~/.config/containers/systemd
install -m 0600 /dev/null cloudme-test-agent.env
echo 'TOKEN=你的令牌' > cloudme-test-agent.env
```

把下面的内容存为 `~/.config/containers/systemd/cloudme-test-agent.container`：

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

`EnvironmentFile` 不带目录时，指的是和服务文件放在一起的那个文件。启动，并让它在退出登录后、开机后也一直运行：

```sh
systemctl --user daemon-reload
systemctl --user start cloudme-test-agent
sudo loginctl enable-linger "$USER"
```

`sudo loginctl enable-linger`，以及上面检查提示需要时的 `net.ipv4.ping_group_range` 设置，是一次性的、需要管理员权限的步骤；
`systemctl --user` 要在那个用户自己的登录会话里运行，不能在 `su` 或 `sudo -u` 之后运行，否则连不上该用户的 systemd。

不用命名卷、改挂主机目录时，这个目录要在该用户的命名空间里属于 uid 377：以那个用户运行 `podman unshare chown 377:377 <目录>`
（直接 `chown 377:377` 给的是另一个用户）。启用了 SELinux 的主机加 `:Z`（`Volume=/srv/cloudme-test:/data:Z`）。

### 检查 {#podman-rootless-check}

```sh
podman exec cloudme-test-agent /usr/bin/cloudme-test-agent status
```

显示 `"connected": true` 就是在线。日志：`journalctl --user -u cloudme-test-agent`。

会员中心「我的节点」会提示这个节点做不了路由追踪和 MTR；改用[有 root 的方式](#podman)运行即可补全。

### 删除令牌 {#podman-rootless-token}

节点出现在会员中心之后，删掉令牌再重启：

```sh
sed -i '/^TOKEN=/d' ~/.config/containers/systemd/cloudme-test-agent.env
systemctl --user restart cloudme-test-agent
```

### 卸载 {#podman-rootless-uninstall}

以那个用户的身份运行。卷里有节点身份，会一起删除。

```sh
systemctl --user stop cloudme-test-agent
rm ~/.config/containers/systemd/cloudme-test-agent.container ~/.config/containers/systemd/cloudme-test-agent.env
systemctl --user daemon-reload
podman volume rm cmt-data
```

<!-- open-source: end -->

<!-- macos: on -->
## macOS {#macos}

适合一直开着的 Mac，例如 Mac mini。需要 macOS 13 或更高版本，Apple 芯片和 Intel 处理器都可以。安装脚本做了什么、睡眠、VPN 和隐私，见 [macOS 节点](./macos)。

### 安装 {#macos-install}

打开「终端」，粘贴下面的命令；提示输入密码时，输入这台 Mac 的管理员密码（输入时不会显示）：

```sh
curl -fsSL https://www.cloud.me/dl/macos/install.sh | sudo sh -s -- --token 你的令牌
```

只有安装脚本需要管理员权限。节点用自己的专用账号运行，没有管理员权限，之后[自动升级](./upgrades)（升级包有签名校验）。

### 绕过 VPN 安装 {#macos-real-line}

用下面的命令安装，节点走这台 Mac 自己的线路和公网 IP，开着 VPN 软件也一样。请不要用来绕过单位或学校的 VPN。能绕过哪些 VPN，见 [VPN 和代理软件](./macos#real-line)。

```sh
curl -fsSL https://www.cloud.me/dl/macos/install.sh | sudo sh -s -- --token 你的令牌 --real-line
```

已经装了节点的 Mac，去掉 `--token 你的令牌` 再运行即可。以后再运行安装脚本，这个选择保持不变。要关掉它，运行下面的命令：不需要令牌，节点和其他设置都保留。

```sh
curl -fsSL https://www.cloud.me/dl/macos/install.sh | sudo sh -s -- --no-real-line
```

### 检查 {#macos-check}

节点连上后脚本会提示。以后运行：

```sh
/Library/cloudme-test/bin/cloudme-test-agent status
```

显示 `"connected": true` 就是在线。日志：`/private/var/log/cloudme-test/agent.log`。

### 删除令牌 {#macos-token}

脚本会自动删除。如果脚本没等到节点连上就结束了，等节点在线后，去掉 `--token 你的令牌` 再运行一次安装命令即可。

### 卸载 {#macos-uninstall}

会删除全部文件（包括节点身份）、后台服务和专用账号。请在这台 Mac 的「终端」里运行；因为要删除账号，macOS 会询问是否允许「终端」管理这台电脑，请点「允许」。

```sh
curl -fsSL https://www.cloud.me/dl/macos/install.sh | sudo sh -s -- --uninstall
```
<!-- macos: end -->

## OpenWrt {#openwrt}

### 安装 {#openwrt-install}

仅限 OpenWrt 21.02：路由器连续运行超过 24 天的，先重启路由器，再安装节点、自己更新节点的软件包（用 opkg 或在 LuCI 里）或修改节点的设置；不重启的话，这个版本的系统无法启动节点程序。OpenWrt 22.03 及更高版本不受影响。

节点的软件包是 v2.4.1 或更高版本时，在这样的路由器上用 LuCI 或 `reload` 应用新设置，不会再让节点停止运行；新设置要等路由器重启后才生效。节点自动升级时不会更新软件包，要自己更新，见[更新方法](./upgrades#openwrt-package)。

用 SSH 登录路由器，以 root 运行：

```sh
wget -qO- https://www.cloud.me/dl/openwrt/install.sh | sh -s -- --token 你的令牌
```

脚本会按剩余空间选择装在闪存里的版本，或每次开机下载到内存里的版本（`--mode flash` 或 `--mode tmp` 可以强制指定其中一种）；加上 `--luci` 会同时安装 LuCI 设置页。
节点程序以专用用户 `cloudme-test` 在 ujail 里运行，只有 `CAP_NET_RAW` 一项权限。内存版每次开机下载程序时都先核对发布签名。

### 检查 {#openwrt-check}

```sh
cat /tmp/cloudme-test/status.json
```

显示 `"connected": true` 就是在线。日志：`logread -e cloudme-test`。装了 `--luci` 的，在「服务 > Cloud.me Test」页面也能看到。

### 删除令牌 {#openwrt-token}

脚本会自动删除。如果脚本没等到节点连上就结束了，或者令牌是在 LuCI 设置页里填的（要等你清空那一栏才会删除），运行：

```sh
uci delete cloudme-test.main.token
uci commit cloudme-test
/etc/init.d/cloudme-test reload
```

### 卸载 {#openwrt-uninstall}

会删除软件包、软件源和它的密钥，以及全部文件。

```sh
wget -qO- https://www.cloud.me/dl/openwrt/install.sh | sh -s -- --uninstall
```

## 梅林固件（Asuswrt-Merlin） {#merlin}

### 安装 {#merlin-install}

用路由器的管理员账号通过 SSH 运行。路由器的 CPU 必须是 ARMv7 或 ARM64，并且开启了 JFFS（系统管理 > 系统设置 > Persistent JFFS2 partition）。

```sh
curl -fsSL https://www.cloud.me/dl/merlin/install.sh | sh -s -- --token 你的令牌
```

梅林固件上节点程序以 root 运行：Asuswrt 没有给第三方程序用的专用用户和权限隔离。`/jffs` 要保持固件默认的属主和权限
（root、0755），不要放宽。

### 检查 {#merlin-check}

```sh
/jffs/addons/cloudme-test/cloudme-test.sh status
```

显示 `"connected": true` 就是在线。日志：`/tmp/cloudme-test/agent.log`。

### 删除令牌 {#merlin-token}

脚本会自动删除。如果脚本没等到节点连上就结束了，等节点在线后，去掉 `--token 你的令牌` 再运行一次安装命令即可。

### 卸载 {#merlin-uninstall}

会删除全部文件，以及 `/jffs/scripts/services-start` 里开机启动节点的那一行。

```sh
curl -fsSL https://www.cloud.me/dl/merlin/install.sh | sh -s -- --uninstall
```

## 安卓手机（需要 root） {#android}

用于测移动数据网络。需要已经 root 的手机（Magisk、KernelSU 或 APatch），安卓 8.0 及以上。

设置、耗电、流量、DNS 和已知问题见[安卓节点](./android)。

### 安装 {#android-install}

1. 下载模块：[cloudme-test-android.zip](https://www.cloud.me/dl/android/cloudme-test-android.zip)，在 Magisk（或 KernelSU、APatch）的「模块」里「从本地安装」，装完重启手机。模块里带了 arm64、armv7 两种程序，安装时只留下手机 CPU 对应的那个，并按包内的校验和检查程序是否完整。Magisk 不校验模块签名，下载后可以对照 [SHA256SUMS](https://www.cloud.me/dl/android/SHA256SUMS) 核对 zip 的 sha256（`sha256sum cloudme-test-android.zip`）。
2. 绑定，两种方式任选其一：
   - **令牌文件**：在会员中心拿到令牌后点「下载令牌文件」，浏览器把 `cloudme-test-token.txt` 存进手机的「下载」文件夹。模块在开机时、每隔一会儿、以及在 Magisk 里点模块的「操作」按钮时读取它：文件内容必须恰好是一个安装令牌，读到之后立即删除（不管内容对不对）。注意：有「所有文件访问」权限的应用能读到「下载」文件夹里的文件；令牌只能用一次、24 小时内有效，介意的话请用下面的命令。
   - **root 终端**（Termux 里先 `su`，或电脑上 `adb shell su`）：

     ```sh
     su -c 'sh /data/adb/modules/cloudme-test/cloudme-test.sh bind 你的令牌'
     ```

### 检查 {#android-check}

在 Magisk 里点模块的「操作」按钮，或者运行：

```sh
su -c 'sh /data/adb/modules/cloudme-test/cloudme-test.sh status'
```

### 删除令牌 {#android-token}

模块会自动删除：节点连上中心（或令牌被拒绝）后，令牌就从配置里删掉。

### 卸载 {#android-uninstall}

在 Magisk 里删除模块并重启手机，`/data/adb/cloudme-test` 会被整个删掉（包括节点身份）。

## 装好之后 {#after-installing}

- 会员中心「我的节点」里能看到节点状态。新节点先**试运行 1 小时**，到时自动审核。通过的节点进入观察期，照常接真实任务，这段时间赚的积分在观察期结束后结算（见[节点规则](./rules)）。
- 可以设置每日、每月流量上限和工作时段，也可以随时暂停或卸载；卸载会删除全部文件。
- 节点只往外连，不监听任何端口。
- 不想再托管时，先在设备上卸载，再到会员中心「我的节点」里移除这个节点。移除后它从列表里消失，不再接任务，也不能再连上来；待结算的积分照常核验。以后要在这台设备上再装节点，需要新的令牌。

## 自动升级 {#automatic-upgrades}

节点会自动安装新版本，安装前先校验签名。「我的节点」里显示升级失败，或者你要挂载自己的目录时，见[升级与目录权限](./upgrades)。
