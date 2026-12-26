# AI 助手

把你常用的 AI 工具连接到云测试，就可以直接用一句话发起测试：「example.com 从中国大陆和海外能不能打开，慢在哪一步？」助手拿到的是我们算好的结论（哪里慢、哪里失败、有几个节点作证）和完整结果的链接。

这项服务分步开放。如果会员中心里没有「AI 助手」这一页，说明还没有对你的账号开放。

## 连接 {#connect}

1. 打开[会员中心 › AI 助手](https://www.cloud.me/zh-cn/account/assistants)，选择你的助手。
2. 点「生成密钥并显示步骤」。对话框里有命令或设置，密钥已经填好，只在那里显示一次。
3. 在助手里新开一个对话，粘贴对话框里的那句提问。助手一调用，页面就会显示已连接。

所有助手用同一个地址：`https://www.cloud.me/mcp`（MCP，Streamable HTTP），密钥放在请求头里：`Authorization: Bearer YOUR_KEY`。API Key 不能用在这里，助手的密钥也不能用来调用 API。

## 各个助手的步骤 {#clients}

下面的 `YOUR_KEY` 代表你的密钥。各家厂商会不时调整菜单，步骤对不上时，以厂商的文档为准。有些助手并不在所有国家和地区提供服务。

如果文件里已经有其他服务，只加 `cloudme-test` 这一段。如果里面已经有以前的 `cloudme-test`，用新的替换它：同一段出现两次时，有些助手会无法启动。

### Claude Code {#claude-code}

在终端里运行：

```sh
claude mcp add --scope user --transport http cloudme-test https://www.cloud.me/mcp --header "Authorization: Bearer YOUR_KEY"
```

终端会把这条命令连同密钥留在历史记录里。在 macOS 和 Linux 上可以改用下面这种写法：运行后粘贴密钥，按回车，粘贴时屏幕上不会显示。

```sh
(read -rs KEY && claude mcp add --scope user --transport http cloudme-test https://www.cloud.me/mcp --header "Authorization: Bearer $KEY")
```

如果提示 `cloudme-test` 已存在（already exists），说明以前连接过：先运行 `claude mcp remove --scope user cloudme-test`，再重新运行上面的命令。

然后重新启动 Claude Code，用 `/mcp` 可以看到是否已连接。密钥保存在你自己的设置里，不在项目的文件里。

我们试过这些步骤：2026 年 12 月 25 日，2.1.357 版。来自[厂商文档](https://code.claude.com/docs/en/mcp)。

### Claude 网页版和客户端 {#claude-desktop}

1. 打开 Customize › Connectors › Add › Add custom connector。
2. 填写地址 `https://www.cloud.me/mcp`。
3. 如果要选登录方式，选「No sign-in」，再打开「Request headers」；如果有「API key」这一项，也可以选它，发送方式选 `Authorization: Bearer`，只填密钥本身。
4. 请求头选 `Authorization`，值填 `Bearer YOUR_KEY`，包括 Bearer 和后面的空格。

团队版只有所有者能添加，而且全团队都会用你的账号测试，所以不要在那里填自己的密钥。

我们还没有试过这些步骤。来自[厂商文档](https://claude.com/docs/connectors/custom/add-unlisted)。

### Codex {#codex}

加到文件 `~/.codex/config.toml`：

```toml
[mcp_servers.cloudme-test]
url = "https://www.cloud.me/mcp"
http_headers = { Authorization = "Bearer YOUR_KEY" }
```

命令行、桌面应用和编辑器插件共用这个文件。

我们还没有试过在正式服务上走这些步骤；在它的测试环境里，Codex 0.180.0 按上面的做法可以正常使用。来自[厂商文档](https://developers.openai.com/codex/mcp)。

### Cursor {#cursor}

加到文件 `~/.cursor/mcp.json`：

```json
{
  "mcpServers": {
    "cloudme-test": {
      "url": "https://www.cloud.me/mcp",
      "headers": {
        "Authorization": "Bearer YOUR_KEY"
      }
    }
  }
}
```

我们还没有试过这些步骤。来自[厂商文档](https://cursor.com/docs/mcp)。

### VS Code {#vscode}

用于 Copilot 智能体，加到文件 `~/.copilot/mcp-config.json`：

```json
{
  "mcpServers": {
    "cloudme-test": {
      "type": "http",
      "url": "https://www.cloud.me/mcp",
      "headers": {
        "Authorization": "Bearer YOUR_KEY"
      },
      "tools": [
        "*"
      ]
    }
  }
}
```

我们还没有试过这些步骤。来自[厂商文档](https://code.visualstudio.com/docs/agents/reference/mcp-configuration)。

### Trae {#trae}

打开 MCP › 添加 › 手动添加，粘贴：

```json
{
  "mcpServers": {
    "cloudme-test": {
      "url": "https://www.cloud.me/mcp",
      "headers": {
        "Authorization": "Bearer YOUR_KEY"
      }
    }
  }
}
```

Trae 里所有服务的工具加起来最多用 40 个。如果少了我们的某些工具，请关掉暂时不用的服务。

我们还没有试过这些步骤。来自[厂商文档](https://docs.trae.cn/ide_add-mcp-servers)。

### Qoder {#qoder}

打开 设置 › MCP › 我的服务 › 添加，粘贴：

```json
{
  "mcpServers": {
    "cloudme-test": {
      "type": "sse",
      "url": "https://www.cloud.me/mcp",
      "headers": {
        "Authorization": "Bearer YOUR_KEY"
      }
    }
  }
}
```

类型写 `sse` 是对的：Qoder 会自己识别我们的地址用的是 Streamable HTTP。

我们还没有试过这些步骤。[厂商文档](https://docs.qoder.com/user-guide/chat/model-context-protocol)没有提到请求头。

### CodeBuddy {#codebuddy}

加到文件 `~/.codebuddy/mcp.json`：

```json
{
  "mcpServers": {
    "cloudme-test": {
      "type": "streamableHttp",
      "url": "https://www.cloud.me/mcp",
      "headers": {
        "Authorization": "Bearer YOUR_KEY"
      }
    }
  }
}
```

我们还没有试过这些步骤。来自[厂商文档](https://www.codebuddy.cn/docs/ide/User-guide/MCP)。

### Cherry Studio {#cherry-studio}

打开 设置 › MCP › 添加 › 从 JSON 导入，粘贴：

```json
{
  "mcpServers": {
    "cloudme-test": {
      "type": "streamableHttp",
      "url": "https://www.cloud.me/mcp",
      "headers": {
        "Authorization": "Bearer YOUR_KEY"
      }
    }
  }
}
```

然后启用这个服务，并绑定到你要用的智能体。从 Cherry Studio 导出服务列表时，文件里会带有密钥。

我们还没有试过这些步骤。来自[厂商文档](https://docs.cherry-ai.com/)。

### 其他助手 {#other}

只要支持 MCP（Streamable HTTP）并且能加请求头就可以：地址填 `https://www.cloud.me/mcp`，请求头填 `Authorization`，值填 `Bearer YOUR_KEY`。

ChatGPT 不能填写自己的密钥，要等我们支持在网页上登录授权后才能用，这在计划之中。

## 可以怎么问 {#ask}

- example.com 从中国大陆和海外能不能打开？哪里不行，为什么？
- 比较 example.com 和 example.net 在香港、日本和德国的首字节时间。
- 我改了 DNS 记录，哪些地方还是旧地址？
- 检查 mail.example.com 的证书，看它接受哪些 TLS 版本。
- 再测一次 example.com，和今天早上的结果比一比。

地点直接说人话就行：「日本」「欧洲」「德国的家庭宽带」。没有合适的节点时不会测试，也不扣点，助手会知道这一点；如果有比较接近的地方，也会告诉它。

**中国大陆的节点能说明什么**：目前都在机房里。它们能说明从大陆机房访问怎么样，说明不了某家运营商的家庭宽带或手机网络能不能打开。每次回答都会写明有几个节点、是什么类型。

## 能做什么 {#tools}

有「发起测试」权限时：

- `test_website`：从多个节点打开网站，说明慢在哪一步、哪里失败；也能检测 CDN、劫持和 IPv6。
- `test_network`：到一个主机的 PING、TCPing 和路由，可以测一次，也可以连续测几分钟。
- `test_dns`：一个域名在各地解析到哪里，结果是否一致；也能比较公共 DNS。
- `test_tls`：服务器的证书和 TLS 版本。
- `stop_test`：停止助手自己发起的测试，停不了你发起的。
- `get_test`：等待助手自己发起的测试，或读取它的结果。
- `find_nodes`：哪些地方有节点。

有「查看结果」权限时：

- `get_test`：读取你的任何一次测试的结果。
- `compare_tests`：比较两次结果。
- `list_tests`：查找你以前的测试。
- `find_nodes`：同上。
- `get_account_usage`：额度还剩多少。

一次调用最多等 40 秒。更久的测试会继续进行：助手先拿到已有的结果和测试编号，再接着问。

每次回答都会写明结论来自几个节点，以及有几个节点不能说明你的网站怎么样、原因是什么（`not_counted`）：节点离线、繁忙、做不了这种测试或没有及时应答，测试被停止，劫持检测没有得出判定，或者结果缺失（`missing`）：测试已经结束，但那个节点发来的结果在途中丢失了。这些都不算你的网站出错。

助手不能改你的密码和邮箱，看不到你的 API Key，不能设置通知渠道，也不能删除节点。重试失败的节点要在网页上做。 <!-- api-check: off -->
助手不能改你的密码和邮箱，看不到你的 API Key，不能设置通知渠道，也不能删除节点。重试失败的节点、API 检测都要在网页上做。 <!-- api-check: on -->

## 点数和费用 {#limits}

- 助手发起的测试和网页上一样[扣点](./limits)，不会动用测速积分。
- 一个账号的所有助手合计最多用你的一半：免费额度的一半，一小时内 100 个不同主机（批量上限为 100 个目标的等级是 200 个），同一主机 5 个不同端口，每分钟发起 15 个测试。
- 不管助手做什么，其余的都留给你在网页上用，还始终留着一个同时进行的测试。会员中心会显示它们用了多少点。
- 测试进行中和结束后半分钟内，同样的调用得到的是同一个测试，只扣一次。需要重新测时，请直接说「重新测一次」。

## 密钥和安全 {#safety}

- 密钥默认 90 天有效，最长一年，到期前一周会发邮件提醒你。
- 只给助手需要的权限。要收回时，在「AI 助手」页点「断开」，立刻生效。
- 修改密码、关闭两步验证后，所有助手的密钥都会失效。退出其他设备、更换邮箱不会影响助手：如果有别人进过你的账号，请把助手也断开。
- 不要把密钥写进别人能看到的项目文件里。
- 助手可能被它在别处读到的内容误导，所以它在这里不能做任何要花钱或会造成破坏的事。
- 不要让助手带着你网站的密码、Cookie 或令牌去测试：带有这些内容的测试会被拒绝。
- 助手发起的测试能带的内容很少：每个地址最多 500 个字符，其中问号后面最多 200 个，一次调用的所有地址合计最多 4,000 个。汉字按发送时的编码计算，一个算 9 个字符，所以问号后面最多写 22 个汉字。请求头只能用 `Accept`、`Accept-Language`、`User-Agent` 和 `Referer`，每个最多 256 个字符。超出时不会测试，这类测试请在网页上做。
- 可以让助手解释别人的结果页。这时被测地址会作为那个人写的内容交给助手，不算我们的结论。

我们收到的只有助手为测试发来的内容：地址、测试类型和地点，收不到你们的对话。我们的回答会交给助手的厂商，由它按自己的规则处理。我们保留 30 天的调用记录：用了哪个工具、什么时候、结果如何，不含内容。

## 连不上怎么办 {#trouble}

- **助手里没有我们的工具**：完全退出后重新打开。很多助手只在启动时读取设置。还是没有时，到「AI 助手」页看看这个连接还在不在：有些助手（例如 Codex）不会提示密钥已失效。
- **提示「did not take the key」或「needs a key」**：密钥已过期、已断开，或者没有复制完整。请重新生成一个。
- **提示「403」**：这个程序是代网页发出请求的（带有 `Origin`）。只能使用自己直接连接的程序。
- **完全连不上**：在同一台电脑上打开 [www.cloud.me](https://www.cloud.me/zh-cn/)。如果也打不开，说明中间的网络拦截了它。
- **助手用了别的工具，或者没有用工具**：在问题里点名：「用 Cloud.me Test 测试……」。

## 查路由和 AS 号 {#bgp}

姐妹站 Cloud.me BGP 有自己的地址，用来查路由、AS 号和 RPKI：`https://bgp.cloud.me/mcp`，见[它的文档](https://bgp.cloud.me/zh-cn/docs#cli-mcp)。
