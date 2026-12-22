# 安装节点

先在 [www.cloud.me](https://www.cloud.me/zh-cn/) 注册并验证邮箱，进入会员中心「贡献节点」，阅读并同意[节点规则](./rules)，拿到**一次性安装令牌**。
令牌 24 小时内有效、只能用一次。用安装脚本（Linux、OpenWrt、梅林）装的节点，第一次连上之后脚本就把令牌从配置里删掉；
脚本等不到节点连上时，会告诉你令牌还存在哪里、怎么删。自己写进配置的令牌（deb / rpm 软件包、LuCI 设置页）
不会自动删除，各节写了它存在哪里、怎么删。

## Linux（systemd）

```sh
curl -fsSL https://www.cloud.me/dl/install.sh | sudo sh -s -- --token 你的令牌
```

需要 root 和 systemd；装好后以专用用户 `cloudme-test` 运行，只有 `CAP_NET_RAW` 一项权限，之后自动升级（升级包有签名校验）。卸载：

```sh
curl -fsSL https://www.cloud.me/dl/install.sh | sudo sh -s -- --uninstall
```

文件位置（一键脚本和软件包相同）：

- `/etc/cloudme-test/`：设置，属主 root、属组 `cloudme-test`、权限 0750。`agent.conf` 和 `extra-ca.pem`（用了 `--extra-ca` 时）
  归 root，节点只能读、不能改。
- `/var/lib/cloudme-test/`：节点自己写的文件——节点身份 `identity.json`、流量计数，以及自动升级下载的程序 `bin/`。
  节点从这里运行升级后的程序，所以 `/var/lib` 所在的文件系统不能挂 `noexec`，否则升级会一直失败。
- `/run/cloudme-test/status.json`：运行状态。

### 用软件源安装（deb / rpm）

也可以用软件包安装，和上面的一键脚本二选一，不要两种都用。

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

然后把令牌写进 `/etc/cloudme-test/agent.conf`，一行 `CMT_TOKEN=你的令牌`，再运行 `sudo systemctl restart cloudme-test`
（软件包安装完成后服务已经启用并启动，没有令牌时只是等着）。这行不会自动删除：节点出现在会员中心「我的节点」之后，
用 `sudo sed -i '/^CMT_TOKEN=/d' /etc/cloudme-test/agent.conf` 删掉它。

用软件包装的节点同样自己升级（有签名校验）：新版本下载到 `/var/lib/cloudme-test/bin` 并从那里运行，不经过 apt / dnf，
所以同样要求 `/var/lib` 不挂 `noexec`。apt / dnf 升级软件包时换掉的是 `/usr/bin/cloudme-test-agent`，启动时运行两者中较新的那个。

<!-- open-source: on -->
## Docker

```sh
docker run -d --restart=always --network host \
  --cap-drop=ALL --cap-add=NET_RAW --security-opt=no-new-privileges \
  -e TOKEN=你的令牌 -v cmt-data:/data ghcr.io/cloudme-test/agent:latest
```

`--network host` 和 `NET_RAW` 是 PING、路由追踪需要的。容器里的节点程序以 uid 377 运行（不是 root），只有 `NET_RAW` 一项权限。
升级包下载到 `/data` 卷里，重建容器不用重新拉镜像。请用命名卷（如上面的 `cmt-data`），新建时会自动归 377 所有；
如果一定要把主机目录挂到 `/data`，先 `sudo chown 377:377` 那个目录，不要把它设成 0777。启用了 SELinux 的主机，挂载时加 `:Z`
（`-v /srv/cloudme-test:/data:Z`）。

令牌留在容器的设置里（`docker inspect` 能看到）。节点出现在会员中心之后，去掉 `-e TOKEN` 重建容器即可（身份在卷里）：
`docker rm -f <容器>`，再用上面的命令（不带 `-e TOKEN=...`）启动。

### Docker Compose {#docker-compose}

同样的参数写成 `compose.yaml`：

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

在文件所在的目录里运行 `TOKEN=你的令牌 docker compose up -d` 启动。节点出现在会员中心之后，不带 `TOKEN=...` 再运行一次
`docker compose up -d`：Compose 会去掉令牌重建容器，身份留在卷里。

Compose 会把卷命名为 `<project>_cmt-data`（`<project>` 是 Compose 项目名，默认是目录名），和 `docker run` 用的
`cmt-data` 不是同一个卷：在两种方式之间切换，会得到一个新的节点身份。卸载：在同一个目录里运行 `docker compose down -v`
（会删掉容器和卷，卷里有节点身份）。

## Podman {#podman}

Podman 用同一个镜像。有 root 时功能完整；没有 root 时做不了路由追踪和 MTR。

### 有 root（推荐） {#podman-rootful}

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
新版本存在 `cmt-data` 卷里。节点出现在会员中心之后，删掉令牌再重启（身份在卷里）：

```sh
sudo sed -i '/^TOKEN=/d' /etc/cloudme-test/agent.env
sudo systemctl restart cloudme-test-agent
```

不用 systemd 的话，也可以用一条命令（参数和 Docker 相同）。升级后容器会自己重启，但主机重启后不会自动起来：

```sh
sudo podman run -d --name cloudme-test-agent --restart=always --network host \
  --cap-drop=ALL --cap-add=NET_RAW --security-opt=no-new-privileges \
  -e TOKEN=你的令牌 -v cmt-data:/data ghcr.io/cloudme-test/agent:latest
```

卸载：运行 `sudo systemctl stop cloudme-test-agent`，删掉两个文件（`/etc/containers/systemd/cloudme-test-agent.container` 和
`/etc/cloudme-test/agent.env`），运行 `sudo systemctl daemon-reload`，再 `sudo podman volume rm cmt-data`（卷里有节点身份）。

### 无 root（功能受限） {#podman-rootless}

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

节点出现在会员中心之后删掉令牌（`sed -i '/^TOKEN=/d' ~/.config/containers/systemd/cloudme-test-agent.env`），再运行
`systemctl --user restart cloudme-test-agent`。会员中心「我的节点」会提示这个节点做不了路由追踪和 MTR；改用上面有 root 的方式运行即可补全。

不用命名卷、改挂主机目录时，这个目录要在该用户的命名空间里属于 uid 377：以那个用户运行 `podman unshare chown 377:377 <目录>`
（直接 `chown 377:377` 给的是另一个用户）。启用了 SELinux 的主机加 `:Z`（`Volume=/srv/cloudme-test:/data:Z`）。

卸载：以那个用户的身份运行 `systemctl --user stop cloudme-test-agent`，删掉两个文件
（`~/.config/containers/systemd/cloudme-test-agent.container` 和 `~/.config/containers/systemd/cloudme-test-agent.env`），
运行 `systemctl --user daemon-reload`，再 `podman volume rm cmt-data`（卷里有节点身份）。

<!-- open-source: end -->

## OpenWrt

```sh
wget -qO- https://www.cloud.me/dl/openwrt/install.sh | sh -s -- --token 你的令牌
```

脚本会按剩余空间选择装在闪存里的版本，或每次开机下载到内存里的版本（`--mode flash` 或 `--mode tmp` 可以强制指定其中一种）；加上 `--luci` 会同时安装 LuCI 设置页。
节点程序以专用用户 `cloudme-test` 在 ujail 里运行，只有 `CAP_NET_RAW` 一项权限。内存版每次开机下载程序时都先核对发布签名。

令牌存在 `/etc/config/cloudme-test` 里（权限 0600，只有 root 能读）。在 LuCI 设置页里填的令牌，要等你清空那一栏才会删除；
也可以运行 `uci delete cloudme-test.main.token; uci commit cloudme-test`。

## 梅林固件（Asuswrt-Merlin）

```sh
curl -fsSL https://www.cloud.me/dl/merlin/install.sh | sh -s -- --token 你的令牌
```

梅林固件上节点程序以 root 运行：Asuswrt 没有给第三方程序用的专用用户和权限隔离。`/jffs` 要保持固件默认的属主和权限
（root、0755），不要放宽。

## 安卓手机（需要 root）

用于测移动数据网络。需要已经 root 的手机（Magisk、KernelSU 或 APatch），安卓 8.0 及以上。

安卓节点从 v2.0.0 起进入正式频道（stable）。之前它在测试频道（beta），模块会在 `agent.conf` 里写上 `CMT_CHANNEL=beta`，上面一行是 `# CMT_CHANNEL_SET_BY=installer`；v2.0.0 及以后的模块会去掉这两行。装过旧模块的，重新下载模块、直接覆盖安装即可，手机还是原来那个节点。你自己在 `agent.conf` 里设的频道不会被改动。

1. 下载模块：[cloudme-test-android.zip](https://www.cloud.me/dl/android/cloudme-test-android.zip)，在 Magisk（或 KernelSU、APatch）的「模块」里「从本地安装」，装完重启手机。模块里带了 arm64、armv7 两种程序，安装时只留下手机 CPU 对应的那个，并按包内的校验和检查程序是否完整。Magisk 不校验模块签名，下载后可以对照 [SHA256SUMS](https://www.cloud.me/dl/android/SHA256SUMS) 核对 zip 的 sha256（`sha256sum cloudme-test-android.zip`）。
2. 绑定，两种方式任选其一：
   - **令牌文件**：在会员中心拿到令牌后点「下载令牌文件」，浏览器把 `cloudme-test-token.txt` 存进手机的「下载」文件夹。模块在开机时、每隔一会儿、以及在 Magisk 里点模块的「操作」按钮时读取它：文件内容必须恰好是一个安装令牌，读到之后立即删除（不管内容对不对）。注意：有「所有文件访问」权限的应用能读到「下载」文件夹里的文件；令牌只能用一次、24 小时内有效，介意的话请用下面的命令。
   - **root 终端**（Termux 里先 `su`，或电脑上 `adb shell su`）：

     ```sh
     su -c 'sh /data/adb/modules/cloudme-test/cloudme-test.sh bind 你的令牌'
     ```

   节点连上中心（或令牌被拒绝）后，令牌会从配置里删掉。

节点以 root 运行，所有文件在 `/data/adb/cloudme-test`（只有 root 能进），模块更新不会丢失节点身份：

- `module.conf`：模块设置。`ONLY_CELLULAR=1`（默认）只在移动数据下工作，连着 Wi-Fi 时节点停止，回到移动数据再启动。家里已经有别的节点（路由器、电脑或另一台手机）时请保持 1：设成 `ONLY_CELLULAR=0` 后，手机连家里 Wi-Fi 会和那个节点共用同一个 IPv4 地址，同一个 IPv4 上的两个节点会进人工审核。`WAKELOCK=charging`（默认）充电时保持手机唤醒，`always` 一直保持（更耗电），`off` 不保持（息屏后节点会掉线）。改完运行 `su -c 'sh /data/adb/modules/cloudme-test/cloudme-test.sh restart'`。
- `agent.conf`、`identity.json`：节点设置和身份；`run/`：运行状态和日志（`agent.log`、`supervisor.log`）；`bin/`：自动升级下载的程序。

不充电、息屏时，手机照常休眠。从 v2.0.0 起，节点大约每 25 秒让手机醒一下保持连接，有测试任务时也会叫醒手机，所以节点能一直在线；更早的版本在这段时间里大多是离线的。这样会多用一点电。设成 `WAKELOCK=off` 后，节点不再叫醒手机，手机一休眠节点就会掉线。设成 `WAKELOCK=always`，手机完全不休眠，会明显增加耗电。

查看状态：在 Magisk 里点模块的「操作」按钮，或运行 `su -c 'sh /data/adb/modules/cloudme-test/cloudme-test.sh status'`。其中 `network:` 一行末尾的 `private_dns=`（`off`、`opportunistic`、`hostname`）表示手机现在在这个网络上是否在用专用 DNS（部分手机叫「私人 DNS」），不是手机里的设置值：设成「自动」但网络下发的 DNS 不支持 DNS over TLS 时，显示 `off`。

升级模块不会覆盖 `/data/adb/cloudme-test/module.conf`，你改过的设置都会保留：这个文件只在第一次安装模块时复制过去。新版本的设置说明见模块目录里的 `/data/adb/modules/cloudme-test/module.conf`。

流量：安卓节点默认每月最多用 **2 GB** 流量，可以在会员中心「我的节点」里改，最高 30 GB；每日上限默认不设。

节点自己的域名解析用当前网络（运营商）下发的 DNS，不走手机的「专用 DNS」，不管它设成哪种模式：设成「专用 DNS 提供商主机名」时，节点自己的解析和用「节点本地 DNS」的 DNS 测试，用的也都是网络下发的 DNS，不是专用 DNS 服务器。网络下发的 DNS 里，只用这个网络有路由能到达的那些（运营商把 IPv6 的 DNS 排在前面、网络却只有 IPv4 时也能解析）；连不上的就换下一个，节点自己的解析遇到不应答的也会换下一个。网络没有下发 DNS，或者下发的都不应答时，节点连接中心用的解析会改用公共 DNS（223.5.5.5、1.1.1.1），测速任务不会改用。

卸载：在 Magisk 里删除模块并重启，`/data/adb/cloudme-test` 会被整个删掉（包括节点身份）；再到会员中心删除这个节点。

### 已知问题（安卓）

- 运营商 DNS 全部失败时，节点自己的解析会改用公共 DNS 2 分钟；如果所在网络拦截公共 DNS，重连最多慢 2 分钟，手机休眠时更久。

## 装好之后

- 会员中心「我的节点」里能看到节点状态。新节点先**试运行 1 小时**，到时自动审核。通过的节点进入 72 小时的观察期，照常接真实任务，这段时间赚的积分在观察期结束后结算（见[节点规则](./rules)）。
- 可以设置每日、每月流量上限和允许运行的时段，也可以随时暂停或卸载；卸载会删除全部文件。
- 节点只往外连，不监听任何端口。

## 自动升级

节点会自动下载、校验签名并安装新版本。自动升级对目录权限的要求：节点只会启动「从根目录到升级目录，每一级都属于 root 或节点自己的用户、且所属群组和其他用户都不可写」的升级程序（升级目录的上级可以是属于 root、设了粘滞位的目录，例如 `/tmp`）；不满足时不安装、不启动升级，继续使用当前版本，会员中心「我的节点」里这次升级显示为失败，`cloudme-test-agent status` 显示 `unsafe_bin_dir`（更早的版本显示 `download_failed`），日志写明是哪一级目录不安全。

- **梅林固件**：升级目录是 `/jffs/addons/cloudme-test/bin`，节点以 root 运行。固件默认 `/jffs`、`/jffs/addons` 属 root、权限 0755，满足要求；请不要把 `/jffs`、`/jffs/addons`、`/jffs/addons/cloudme-test` 改成 0777 或 0775，也不要改成其他用户所有。
<!-- open-source: on -->
- **Docker**：请用命名卷，例如 `-v cmt-data:/data`。容器里只看得到挂载点本身，看不到主机上它的上级目录，检查的是容器里的 `/`、`/data` 和 `/data/bin`。所以如果把主机目录绑定挂载到 `/data`，这个目录必须属于 root 或容器里运行节点的用户，且所属群组和其他用户不可写（0777、0775 都会被拒绝）；例外是属于 root、设了粘滞位的目录（例如权限 1777 的 `/tmp`）。
- **Podman**：和 Docker 相同。无 root 的 Podman 挂主机目录时，「容器里运行节点的用户」是你的用户命名空间里的 uid 377：用 `podman unshare chown 377:377 <目录>` 把目录交给它。
<!-- open-source: end -->
- **OpenWrt**：`/tmp/cloudme-test` 由 init 脚本创建并交给 `cloudme-test` 用户，无需手动处理。
- **安卓**：升级目录是 `/data/adb/cloudme-test/bin`，节点以 root 运行。安卓的 `/data` 属于系统用户 `system`（uid 1000）、所属群组可写（0771），这是系统的默认设置，节点对这一级目录接受它；其他人可写仍然拒绝，再往下的每一级仍按上面的要求检查。

某个版本有问题时，我们只能让 7 天内装上它的节点回滚到之前的版本；超过 7 天的不再回滚，而是发布修复后的新版本，节点照常自动升级。
