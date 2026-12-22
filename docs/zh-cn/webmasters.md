# 站长：识别和屏蔽测速

## 识别

云测试的所有 HTTP 测试请求都带这个 User-Agent：

    CloudMeTest/<版本> (+https://www.cloud.me/bot)

用户自定义的 User-Agent 只会附加在后面，不会替换这个标识。请求来自分布在各地的志愿者和官方节点，没有固定的 IP 列表。

**DNS 解析器**：加密 DNS 测试像普通 DNS 客户端一样，向发起测试的人选定的解析器查询。走 HTTPS（DoH）时每次查询都带同样的 User-Agent：`POST` 一个 `application/dns-message`、带 `?dns=` 的 `GET`，或者对提供 JSON 接口的解析器发出带 `?name=` 和 `?type=` 的 `GET`。一次测试在同一条连接上最多查询 5 次，从不跟随跳转。DNS over TLS（DoT，用户没指定时为 853 端口）不带 User-Agent，和 PING、TCPing、路由追踪一样。

**TLS 检查**：一次 TLS 检查最多和服务器握手六次（一次 TLS 1.0 到 1.3 都可选，其余每个版本各一次），握手后不发任何数据；不用 STARTTLS 时还会发一个带上面 User-Agent 的 `HEAD /` 请求，从不跟随跳转。邮件服务器只由我们的官方节点用 STARTTLS 检查：节点发 `EHLO www.cloud.me`（IMAP 和 POP3 发能力查询和 STARTTLS 命令），从不发 `MAIL FROM`、`RCPT TO`，也不登录，握手后立即退出；从不使用 25 端口。按域名申请不被测同样适用于这类检查。

## 屏蔽

- **在你的服务器上**：按 User-Agent 里的 `CloudMeTest/` 拒绝即可，例如 nginx：

      if ($http_user_agent ~ "CloudMeTest/") { return 403; }

- **申请不被测**：在 DNS 加一条 TXT 记录 `_cloudme-test.<你的域名>`，或者在网站上放 `/.well-known/cloudme-test.txt`，证明域名是你的，然后在会员中心提交申请。审核通过后可以选择完全不测，或者限制频率。对解析器来说，这也管得到不带 User-Agent 的 DoT：申请对 DoH 网址或 DoT 主机在这个域名下的加密 DNS 测试同样有效。申请也管查询的域名：加密 DNS 测试不能查询这个域名下的名字。

## 我们的限制

不管是谁发起的，同一个目标默认每分钟最多 3000 个节点任务、同时最多 600 个；持续 PING 的上限更低。加密 DNS 测试的目标按解析器的主机计算。

## 举报滥用

如果你认为有人用云测试攻击或骚扰你的网站，请写信到 abuse@cloud.me，附上目标地址、时间（含时区）和请求里的 User-Agent。
