# AI assistants

Connect the AI tool you already use, and it can run tests here when you ask for them in your own words: "Does example.com open from mainland China
and from abroad, and which step is slow?" The assistant gets the conclusion from us (where it is slow, where it fails, how many nodes say so) and a
link to the full result.

The service opens step by step. If My account has no page "AI assistants", it is not open to your account yet.

## Connect one {#connect}

1. Open [My account › AI assistants](https://www.cloud.me/account/assistants) and choose your assistant.
2. Press "Create a key and show the steps". The window has the command or the settings with your key in them. The key is shown only there, once.
3. Start a new conversation in the assistant and paste the question from the window. As soon as the assistant has called, the page says so.

The address is the same for every assistant: `https://www.cloud.me/mcp` (MCP over Streamable HTTP). It takes a key in the request header
`Authorization: Bearer YOUR_KEY`. An API key does not work there, and an assistant's key does not work for the API.

## Steps for each assistant {#clients}

In the steps below, `YOUR_KEY` stands for your key. The makers move their menus now and then; where the steps no longer fit, the maker's page is right.
Some makers do not offer their assistants in every country or region.

If the file you add to has other servers already, add only the part `cloudme-test`. If that part is there already, from an earlier key, put the new one in its
place: with the part twice, some assistants do not start at all.

### Claude Code {#claude-code}

Run in a terminal:

```sh
claude mcp add --scope user --transport http cloudme-test https://www.cloud.me/mcp --header "Authorization: Bearer YOUR_KEY"
```

Your terminal keeps this command, with the key, in its history. On macOS and Linux this form does not: run it, paste the key and press Enter. Nothing
shows while you paste.

```sh
(read -rs KEY && claude mcp add --scope user --transport http cloudme-test https://www.cloud.me/mcp --header "Authorization: Bearer $KEY")
```

If it says that `cloudme-test` already exists, from an earlier key, run `claude mcp remove --scope user cloudme-test` first, then the command again.

Then start Claude Code again; `/mcp` shows whether it is connected. The key is kept in your own settings, not in a project's file.

We have tried these steps with version 2.1.357, on 25 December 2026. From the [maker's documentation](https://code.claude.com/docs/en/mcp).

### Claude, on the web and as an app {#claude-desktop}

1. Open Customize › Connectors › Add › Add custom connector.
2. Enter the address `https://www.cloud.me/mcp`.
3. If you are asked how to sign in, choose "No sign-in" and open "Request headers"; or choose "API key", if it is offered, and let it be sent as
   `Authorization: Bearer`, with the key alone.
4. As a request header, choose `Authorization` and enter `Bearer YOUR_KEY`, with the word Bearer and the space.

On a team's plan only its owner can add a connector, and everybody in the team would then use your account: do not add your own key there.

We have not tried these steps yet. From the [maker's documentation](https://claude.com/docs/connectors/custom/add-unlisted).

### Codex {#codex}

Add to the file `~/.codex/config.toml`:

```toml
[mcp_servers.cloudme-test]
url = "https://www.cloud.me/mcp"
http_headers = { Authorization = "Bearer YOUR_KEY" }
```

The command line, the desktop app and the editor extension share this file.

We have not tried these steps with the public service yet; with a test copy of it, Codex 0.180.0 worked as described. From the [maker's documentation](https://developers.openai.com/codex/mcp).

### Cursor {#cursor}

Add to the file `~/.cursor/mcp.json`:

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

We have not tried these steps yet. From the [maker's documentation](https://cursor.com/docs/mcp).

### VS Code {#vscode}

For the Copilot agent, add to the file `~/.copilot/mcp-config.json`:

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

We have not tried these steps yet. From the [maker's documentation](https://code.visualstudio.com/docs/agents/reference/mcp-configuration).

### Trae {#trae}

Open MCP › Add › Configure Manually and paste:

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

Trae uses at most 40 tools of all your servers together: switch off servers you do not need if some of ours are missing.

We have not tried these steps yet. From the [maker's documentation](https://docs.trae.cn/ide_add-mcp-servers).

### Qoder {#qoder}

Open Settings › MCP › My Servers › Add and paste:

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

The type `sse` is right: Qoder finds out by itself that our address speaks Streamable HTTP.

We have not tried these steps yet. The [maker's documentation](https://docs.qoder.com/user-guide/chat/model-context-protocol) does not mention request headers.

### CodeBuddy {#codebuddy}

Add to the file `~/.codebuddy/mcp.json`:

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

We have not tried these steps yet. From the [maker's documentation](https://www.codebuddy.cn/docs/ide/User-guide/MCP).

### Cherry Studio {#cherry-studio}

Open Settings › MCP › Add › Import from JSON and paste:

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

Then switch the server on, and give it to the assistant you talk to. When you export your servers from Cherry Studio, the key is in the file.

We have not tried these steps yet. From the [maker's documentation](https://docs.cherry-ai.com/).

### Other assistants {#other}

Any program that speaks MCP over Streamable HTTP and can send a request header will do. Enter the address `https://www.cloud.me/mcp`, the header
`Authorization` and the value `Bearer YOUR_KEY`.

ChatGPT cannot send a key of yours; it will work once signing in on a web page is possible here. That is planned.

## What to ask {#ask}

- Does example.com open from mainland China and from abroad? Where does it fail, and why?
- Compare the time to first byte of example.com and example.net in Hong Kong, Japan and Germany.
- I have changed my DNS records. Which places still see the old address?
- Check the certificate of mail.example.com and the TLS versions it accepts.
- Test example.com again and compare it with this morning's result.

Name places as you would to a person: "Japan", "Europe", "home connections in Germany". Where there is no node that fits, nothing is tested and nothing is
charged; the assistant is told so and, where there are some, which places come closest.

**What the nodes in mainland China can say**: at present they stand in data centers. They show how a site opens from a data center in mainland China, not how it
opens on a home or mobile connection of a particular operator. Every answer says how many nodes there were and of what kind.

## What it can do {#tools}

With the permission **Run tests**:

- `test_website` opens a website from many nodes and says which step is slow and where it fails. It also checks CDN, hijacking and IPv6.
- `test_network` runs ping, TCPing and routes to a host, once or over some minutes.
- `test_dns` shows what a name resolves to in many places, and whether the answers agree. It also compares public resolvers.
- `test_tls` checks the certificate and the TLS versions of a server.
- `stop_test` stops a test the assistant started, never one of yours.
- `get_test` waits for a test the assistant started, or reads its result.
- `find_nodes` says which places have nodes.

With the permission **See results**:

- `get_test` reads the result of any test of yours.
- `compare_tests` compares two results.
- `list_tests` finds your earlier tests.
- `find_nodes`, as above.
- `get_account_usage` says how much of your allowance is left.

A call waits up to 40 seconds. A test that takes longer goes on: the assistant gets what there is and the number of the test, and asks again.

Every answer says on how many nodes it stands, and how many say nothing about your site and why (`not_counted`): a node was offline or busy, could not do the
test or did not answer in time, the test was stopped, a hijacking check came to no verdict, or the result is `missing`: the test is over and what that node
sent was lost on the way to us. None of them counts as a failure of your site.

It cannot change your password or email address, see your API keys, set up notification channels or remove nodes.
Retrying the failed nodes of a test is for the website as well. <!-- api-check: off -->
Retrying the failed nodes of a test and the API check are for the website as well. <!-- api-check: on -->

## Limits and costs {#limits}

- Tests that an assistant starts cost the same [points](./limits) as on the website. Test credits are never used for them.
- All assistants of an account together get at most half of what you may use: half of the points of your free quota, 100 different hosts within an hour (200
  on plans with batches of 100 targets), 5 different ports of one host within an hour, and 15 new tests a minute.
- The rest stays yours on the website, and so does one test at a time, whatever an assistant does. My account shows how many points they used.
- While a test runs, and for half a minute after, the same call gets the same test and is charged once. Ask for a new test if you want one.

## Keys and safety {#safety}

- A key works for 90 days unless you choose otherwise, for a year at most. We write to you a week before it ends.
- Give an assistant only the permissions it needs. To end its access, press "Disconnect" on the page AI assistants: it ends at once.
- A new password ends every assistant's key, and so does switching two-step verification off. Signing out your other devices or changing your email address
  does not: if a stranger was in your account, disconnect the assistants as well.
- Never put the key into a file of a project that others can see.
- An assistant can be misled by what it reads elsewhere. That is why it cannot do anything here that costs money or destroys something.
- Do not give an assistant passwords, cookies or tokens of your site to test with: a test that contains some is refused.
- An assistant can send little along with a test. An address has at most 500 characters, at most 200 of them after the question mark, and all addresses of one
  call together have at most 4,000. They count as they are sent: a Chinese character counts as nine. The only request headers are `Accept`, `Accept-Language`, `User-Agent` and `Referer`, each with at most 256 characters.
  With more, nothing runs: such tests are for the website.
- You can have a result page of somebody else explained. The assistant then sees the tested address as text from that person, not as part of our result.

What we receive is what the assistant sends for a test: the address, the kind of test, the places. We do not receive your conversation. What we answer goes to
the maker of your assistant, under the maker's own rules. We keep which tool was called, when and how it ended for 30 days, without its content.

## It does not work {#trouble}

- **The assistant has no tools from us**: close it completely and start it again. Many read their settings only when they start. If that does not help, look on the
  page AI assistants whether the connection is still in the list: some assistants, Codex for one, do not say that a key has ended.
- **"did not take the key" or "needs a key"**: the key has expired, was disconnected, or was not copied completely. Create a new one.
- **"403"**: the program sends its request on behalf of a web page (with an `Origin`). Only programs that connect by themselves can be used.
- **No connection at all**: open [www.cloud.me](https://www.cloud.me/) on the same computer. If that does not open either, a network in between blocks it.
- **The assistant uses another tool, or none**: name us in the question: "Use Cloud.me Test to …".

## Routes and AS numbers {#bgp}

Our sister site Cloud.me BGP has an address of its own for questions about routes, AS numbers and RPKI: `https://bgp.cloud.me/mcp`. See
[its documentation](https://bgp.cloud.me/docs#cli-mcp).
