# 升级与目录权限

节点会自动下载、校验签名并安装新版本。自动升级对目录权限的要求：节点只会启动「从根目录到升级目录，每一级都属于 root 或节点自己的用户、且所属群组和其他用户都不可写」的升级程序（升级目录的上级可以是属于 root、设了粘滞位的目录，例如 `/tmp`）；不满足时不安装、不启动升级，继续使用当前版本，会员中心「我的节点」里这次升级显示为失败，`cloudme-test-agent status` 显示 `unsafe_bin_dir`（更早的版本显示 `download_failed`），日志写明是哪一级目录不安全。

## 各种安装方式的要求 {#directories}

- **梅林固件**：升级目录是 `/jffs/addons/cloudme-test/bin`，节点以 root 运行。固件默认 `/jffs`、`/jffs/addons` 属 root、权限 0755，满足要求；请不要把 `/jffs`、`/jffs/addons`、`/jffs/addons/cloudme-test` 改成 0777 或 0775，也不要改成其他用户所有。
<!-- open-source: on -->
- **Docker**：请用命名卷，例如 `-v cmt-data:/data`。容器里只看得到挂载点本身，看不到主机上它的上级目录，检查的是容器里的 `/`、`/data` 和 `/data/bin`。所以如果把主机目录绑定挂载到 `/data`，这个目录必须属于 root 或容器里运行节点的用户，且所属群组和其他用户不可写（0777、0775 都会被拒绝）；例外是属于 root、设了粘滞位的目录（例如权限 1777 的 `/tmp`）。
- **Podman**：和 Docker 相同。无 root 的 Podman 挂主机目录时，「容器里运行节点的用户」是你的用户命名空间里的 uid 377：用 `podman unshare chown 377:377 <目录>` 把目录交给它。
<!-- open-source: end -->
<!-- macos: on -->
- **macOS**：升级目录是 `/private/var/db/cloudme-test/bin`，属于节点的专用账号，无需手动处理；请不要改动 `/private/var/db/cloudme-test` 的属主和权限。
<!-- macos: end -->
- **OpenWrt**：`/tmp/cloudme-test` 由 init 脚本创建并交给 `cloudme-test` 用户，无需手动处理。
- **安卓**：升级目录是 `/data/adb/cloudme-test/bin`，节点以 root 运行。安卓的 `/data` 属于系统用户 `system`（uid 1000）、所属群组可写（0771），这是系统的默认设置，节点对这一级目录接受它；其他人可写仍然拒绝，再往下的每一级仍按上面的要求检查。

## deb / rpm 软件包 {#packages}

用软件包装的节点同样自己升级（有签名校验）：新版本下载到 `/var/lib/cloudme-test/bin` 并从那里运行，不经过 apt / dnf，
所以同样要求 `/var/lib` 不挂 `noexec`。apt / dnf 升级软件包时换掉的是 `/usr/bin/cloudme-test-agent`，启动时运行两者中较新的那个。

<!-- macos: on -->
## macOS：哪些改进要重新安装才有 {#macos-install-again}

升级换的是节点正在运行的程序，换不了安装脚本放在 `/Library/cloudme-test/bin` 里的那个：只有管理员能改它。所以，用 2.2.0 版安装的 Mac，要[重新运行安装脚本](./install#macos-install)（不需要令牌），才能用上 2.3.0 版的下面三项。节点和设置都保留。

- 选项 [`--real-line`](./macos#real-line)。
- 磁盘满了、无法记录新版本的启动时，不启动新版本，先继续运行原来的版本。没有重新安装的话，万一新版本有问题，节点可能一直离线，直到磁盘腾出空间。
- 手动运行的命令 `/Library/cloudme-test/bin/cloudme-test-agent`：程序没有运行时，`status` 会说明；`run` 拒绝以 root 身份启动。

其余的都随升级自动更新。
<!-- macos: end -->

## OpenWrt 21.02：哪些改进要更新软件包才有 {#openwrt-package}

升级换的是节点正在运行的程序，换不了安装时用的 OpenWrt 软件包，而启动脚本在软件包里。所以在 OpenWrt 21.02 上，[连续运行很久的路由器](./install#openwrt-install)需要 2.4.1 或更高版本的软件包。查看已安装的软件包版本：

```sh
opkg list-installed | grep cloudme-test
```

更新时重新运行安装脚本，不需要令牌。路由器连续运行超过 24 天的，先重启路由器；不重启的话，只要节点还在运行，安装脚本就不做任何改动，并会说明原因。

```sh
wget -qO- https://www.cloud.me/dl/openwrt/install.sh | sh
```

装了 LuCI 设置页的，加上 `--luci` 运行，会同时更新这个页面：

```sh
wget -qO- https://www.cloud.me/dl/openwrt/install.sh | sh -s -- --luci
```

节点的身份和设置都保留，只会离线几秒钟。如果 opkg 提示配置文件 `/etc/config/cloudme-test` 不一样，这不是错误，你的设置不会变。

## 版本有问题时 {#rollback}

某个版本有问题时，我们只能让 7 天内装上它的节点回滚到之前的版本；超过 7 天的不再回滚，而是发布修复后的新版本，节点照常自动升级。

每次开机都把程序下载到内存的 OpenWrt 路由器，会重新下载之前的版本；重启后也继续用它，直到修复后的新版本发布，或者这 7 天过去。
