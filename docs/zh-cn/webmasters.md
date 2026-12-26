# 站长：识别和屏蔽测速

## 识别

云测试的所有 HTTP 测试请求都带这个 User-Agent：

```txt
CloudMeTest/<版本> (+https://www.cloud.me/bot)
```

用户自定义的 User-Agent 只会附加在后面，不会替换这个标识。请求来自分布在各地的志愿者和官方节点，没有固定的 IP 列表。

<!-- api-check: off -->
请求只在用户发起测试、或者用户设置的监控执行时发出；节点不会自己爬取网页，也不回传网页正文。HTTP 测试只用 GET 或 HEAD，最多跟随 5 次跳转，最多下载 2 MB 正文，不提交表单。
<!-- api-check: end -->
<!-- api-check: on -->
请求只在用户发起测试、或者用户设置的监控执行时发出；节点不会自己爬取网页。HTTP 测试只用 GET 或 HEAD，最多跟随 5 次跳转，最多下载 2 MB 正文，不提交表单，也不回传网页正文。

**API 检测**：会员可以发送自己填写的请求，只从我们的官方节点发出。发往会员没有验证过的域名时，只能是不带请求体的 GET、HEAD 或 OPTIONS；这时响应的正文不会传回，只传回会员要检查的 JSON 字段的值，每个最多 256 字节。如果是会员自己验证过的域名，会员还可以选择传回每个响应正文的前 4 KB，保留 7 天，只有这位会员能看到。POST、PUT、PATCH 和 DELETE 只发往会员自己验证过的域名（TXT 记录 `_cloudme-test-verify.<域名>`，或者文件 `/.well-known/cloudme-test-verify.txt`），而且只走 HTTPS。这类请求的 User-Agent 始终是我们的标识，不能修改，另外带有请求头 `X-CloudMe-Test`，同一次测试的请求都带同一个值；写信给我们时附上它，我们就能查到是哪次测试。按域名申请不被测同样适用于 API 检测，即使有会员验证过这个域名。
<!-- api-check: end -->

<!-- assistants: on -->
**AI 助手**：会员也可以让 AI 助手发起测试。它们和其他测试的特征一样，适用同样的限制，不被测的申请对它们同样有效。
<!-- assistants: end -->

**DNS 解析器**：加密 DNS 测试像普通 DNS 客户端一样，向发起测试的人选定的解析器查询。走 HTTPS（DoH）时每次查询都带同样的 User-Agent：`POST` 一个 `application/dns-message`、带 `?dns=` 的 `GET`，或者对提供 JSON 接口的解析器发出带 `?name=` 和 `?type=` 的 `GET`。一次测试在同一条连接上最多查询 5 次，从不跟随跳转。DNS over TLS（DoT）和 DNS over QUIC（DoQ）用 853 端口（用户另外指定的除外；DoT 走 TCP，DoQ 走 UDP），不带 User-Agent，和 PING、TCPing、路由追踪一样。

**TLS 检测**：一次 TLS 检测最多和服务器握手六次（一次 TLS 1.0 到 1.3 都可选，其余每个版本各一次），握手后不发任何数据；不用 STARTTLS 时还会发一个带上面 User-Agent 的 `HEAD /` 请求，从不跟随跳转。邮件服务器只由我们的官方节点用 STARTTLS 检查：节点发 `EHLO www.cloud.me`（IMAP 和 POP3 发能力查询和 STARTTLS 命令），从不发 `MAIL FROM`、`RCPT TO`，也不登录，握手后立即退出；从不使用 25 端口。按域名申请不被测同样适用于这类检查。

## 屏蔽

- **在你的服务器上**：按 User-Agent 里的 `CloudMeTest/` 拒绝即可，例如 nginx：

  ```nginx
  if ($http_user_agent ~ "CloudMeTest/") { return 403; }
  ```

- **申请不被测**：在 DNS 加一条 TXT 记录 `_cloudme-test.<你的域名>`，或者在网站上放 `/.well-known/cloudme-test.txt`，证明域名是你的，然后在[申请不被测](https://www.cloud.me/zh-cn/optout)页面提交申请。审核通过后可以选择完全不测，或者限制频率。对解析器来说，这也管得到不带 User-Agent 的 DoT 和 DoQ：申请对 DoH 网址、DoT 或 DoQ 主机在这个域名下的加密 DNS 测试同样有效。申请也管查询的域名：加密 DNS 测试不能查询这个域名下的名字。

## 我们的限制

不管是谁发起的，同一个目标默认每分钟最多 3000 个节点任务、同时最多 600 个；持续 PING 的上限更低，部分大型网站和 CDN 厂商的测试域名上限更高。加密 DNS 测试的目标按解析器的主机计算。

## 举报滥用

如果你认为有人用云测试攻击或骚扰你的网站，请写信到 abuse@cloud.me，附上目标地址、时间（含时区）和请求里的 User-Agent。
