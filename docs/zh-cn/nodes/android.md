# 安卓节点

怎么安装、检查和卸载模块，见[安装节点](./install#android)。

## 文件和设置 {#settings}

节点以 root 运行，所有文件在 `/data/adb/cloudme-test`（只有 root 能进），模块更新不会丢失节点身份：

- `module.conf`：模块设置。`ONLY_CELLULAR=1`（默认）只在移动数据下工作，连着 Wi-Fi 时节点停止，回到移动数据再启动。家里已经有别的节点（路由器、电脑或另一台手机）时请保持 1：设成 `ONLY_CELLULAR=0` 后，手机连家里 Wi-Fi 会和那个节点共用同一个 IPv4 地址，同一个 IPv4 上的两个节点会进人工审核。`WAKELOCK=charging`（默认）充电时保持手机唤醒，`always` 一直保持（更耗电），`off` 不保持（息屏后节点会掉线）。改完运行 `su -c 'sh /data/adb/modules/cloudme-test/cloudme-test.sh restart'`。
- `agent.conf`、`identity.json`：节点设置和身份；`run/`：运行状态和日志（`agent.log`、`supervisor.log`）；`bin/`：自动升级下载的程序。

升级模块不会覆盖 `/data/adb/cloudme-test/module.conf`，你改过的设置都会保留：这个文件只在第一次安装模块时复制过去。新版本的设置说明见模块目录里的 `/data/adb/modules/cloudme-test/module.conf`。

## 耗电 {#battery}

不充电、息屏时，手机照常休眠。从 v2.0.0 起，节点大约每 25 秒让手机醒一下保持连接，有测试任务时也会叫醒手机，所以节点能一直在线；更早的版本在这段时间里大多是离线的。这样会多用一点电。设成 `WAKELOCK=off` 后，节点不再叫醒手机，手机一休眠节点就会掉线。设成 `WAKELOCK=always`，手机完全不休眠，会明显增加耗电。

## 运行状态 {#status}

在 Magisk 里点模块的「操作」按钮，或运行 `su -c 'sh /data/adb/modules/cloudme-test/cloudme-test.sh status'`。其中 `network:` 一行末尾的 `private_dns=`（`off`、`opportunistic`、`hostname`）表示手机现在在这个网络上是否在用专用 DNS（部分手机叫「私人 DNS」），不是手机里的设置值：设成「自动」但网络下发的 DNS 不支持 DNS over TLS 时，显示 `off`。

## 流量 {#traffic}

安卓节点默认每月最多用 **2 GB** 流量，可以在会员中心「我的节点」里改，最高 30 GB；每日上限默认不设。

## DNS {#dns}

节点自己的域名解析用当前网络（运营商）下发的 DNS，不走手机的「专用 DNS」，不管它设成哪种模式：设成「专用 DNS 提供商主机名」时，节点自己的解析和用「节点本地 DNS」的 DNS 测试，用的也都是网络下发的 DNS，不是专用 DNS 服务器。网络下发的 DNS 里，只用这个网络有路由能到达的那些（运营商把 IPv6 的 DNS 排在前面、网络却只有 IPv4 时也能解析）；连不上的就换下一个，节点自己的解析遇到不应答的也会换下一个。网络没有下发 DNS，或者下发的都不应答时，节点连接中心用的解析会改用公共 DNS（223.5.5.5、1.1.1.1），测速任务不会改用。

## v2.0.0 之前的模块 {#channel}

安卓节点从 v2.0.0 起进入正式频道（stable）。之前它在测试频道（beta），模块会在 `agent.conf` 里写上 `CMT_CHANNEL=beta`，上面一行是 `# CMT_CHANNEL_SET_BY=installer`；v2.0.0 及以后的模块会去掉这两行。装过旧模块的，重新下载模块、直接覆盖安装即可，手机还是原来那个节点。你自己在 `agent.conf` 里设的频道不会被改动。

## 已知问题 {#known-issues}

- 运营商 DNS 全部失败时，节点自己的解析会改用公共 DNS 2 分钟；如果所在网络拦截公共 DNS，重连最多慢 2 分钟，手机休眠时更久。
- 手机更新系统后可能会失去 root。这时节点会一直离线；重新 root 手机后，节点会自己恢复。如果 root 时清空了手机，节点的身份也没了：先在会员中心「我的节点」里移除旧节点，再用新的令牌重新安装节点。
