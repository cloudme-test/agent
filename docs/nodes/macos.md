# macOS nodes

How to install, check and remove the node: [Install a node](./install#macos).

## What you need {#requirements}

- macOS 13 or later, on a Mac with Apple silicon or an Intel processor. The installer picks the right program. We have tried the node on
  macOS 13, 15 and 27 with Apple silicon, but not yet on a real Intel Mac: if something does not work there, please write to support@cloud.me.
- The password of an administrator of the Mac, for installing and for uninstalling.
- A Mac that stays on and awake, such as a Mac mini: [a sleeping Mac earns nothing](#sleep).

## What the installer does {#installer}

`sudo` asks for the administrator's password because the installer adds a background service to the system. Only the installer runs with
administrator rights, never the node. It makes:

- the account and the group `_cloudmetest`, hidden and without a login: the node runs as this account;
- the service `me.cloud.test-agent` (`/Library/LaunchDaemons/me.cloud.test-agent.plist`), which starts the node when the Mac starts and
  whenever it stops;
- `/Library/cloudme-test/`: the program (`bin/`), its settings (`etc/`) and its current status (`run/`);
- `/private/var/db/cloudme-test/`: the node's identity, its traffic counters and the versions it upgrades itself to. No other account can read it;
- `/private/var/log/cloudme-test/`: the log.

The node has no window and no icon in the menu bar, and the installer changes no setting of the Mac. macOS lists the service as
`cloudme-test-agent` among the login items (System Settings > General); while its switch there is off, the node does not run.

[Uninstalling](./install#macos-uninstall) deletes all of this. Run it in Terminal on the Mac itself: over SSH, macOS does not let the script delete the
account `_cloudmetest`, unless "Allow full disk access for remote users" is on under System Settings > General > Sharing > Remote Login. The script
then deletes everything else and says what is left. One empty folder that macOS itself made for the temporary files of the account always stays.

If you delete the account `_cloudmetest` by hand and macOS gives its number to another account, the installer asks for a new token and the Mac becomes a
new node: that other account could have read the old node's key.

## Not notarized by Apple yet {#notarization}

This first version for macOS is not notarized: Apple has not checked it.

- **With the install command** you notice nothing of it. macOS asks for the notarization of files that carry a download mark, which browsers set
  and `curl` does not. The installer compares the size and the SHA-256 of the program with the published ones, and the node installs an upgrade only
  with our release signature.
- **If you download the program with a browser** and open it, macOS refuses to run it and says that it cannot check it for malicious software.
  Use the install command instead. There is no need to change the security settings of the Mac.

For the same reason some versions of macOS note beside the entry among the login items that the developer is not identified.

## Sleep {#sleep}

While the Mac sleeps the node is offline: it runs no tests and earns no credits, neither for tasks nor for hours online. When the Mac is set to fall
asleep by itself the installer says so, but it leaves the setting to you. The short moments in which a sleeping Mac wakes up by itself are not enough
for a steady node:

- **Desktop Mac**: System Settings > Energy (Energy Saver in macOS 13), turn on "Prevent automatic sleeping when the display is off".
- **MacBook on its power adapter**: System Settings > Battery > Options, turn on "Prevent automatic sleeping on power adapter when the display is off".
  With the lid closed a MacBook normally sleeps all the same.

When the Mac wakes, the node connects again by itself. A test that was running when the Mac fell asleep is cancelled; nothing it measured is reported. The display may turn off; that
does not disturb the node.

When FileVault is on, the disk stays locked after a restart until somebody logs in; the node comes back only then.

## VPN and proxy apps {#vpn}

- The node measures over the connection the Mac uses. With a VPN for the whole Mac that is the VPN's: the node's IP address, place and ISP are then those
  of the VPN, and its results say nothing about your own line. Exits of VPNs and proxies are looked for when a node joins, and suspicious ones go to
  manual review (see the [node rules](./rules#trial)). On a Mac that is always on a VPN, let the node [go around it](#real-line), or run no node
  there.
- The node does not use the proxy set in System Settings.
- In DNS tests the "Node resolver" is the Mac's default DNS server, read anew for every test. When a VPN or proxy app sets that server, the test shows
  the answers of the app.
- Some proxy apps answer DNS queries with made-up addresses (fake IP, 198.18.0.0/15). The node marks such answers in the results, and it downloads no
  upgrade from such an address: exempt `www.cloud.me` in the app.

### The Mac's own line, also while a VPN is on {#real-line}

Installed [with `--real-line`](./install#macos-real-line), the node sends everything over the Mac's own line (Ethernet or Wi-Fi) and never over the VPN.
Our servers then see your real public IP address, and the results are those of your own line. Your other apps go on using the VPN.

| VPN | Does the node get around it? | What the node does |
|---|---|---|
| sing-box, mihomo (TUN mode) | Yes | Uses the Mac's own line |
| OpenVPN, wg-quick, with all traffic in the VPN | No | Is offline while the VPN is on, and connects again by itself after that |
| A VPN app with its kill switch on | No | Is offline while the VPN is on, and back within about a minute after that |
| A VPN in the router | No effect | Runs, but with the VPN's exit |

We tried these four programs over IPv4 on macOS 13, 15 and 27. We have not tried other VPN apps, VPNs for some networks only, IPv6, or a Mac that an organization manages.

- **Do not use it with a VPN of your employer or school.** On a Mac that an organization manages, the installer refuses the option. It cannot recognize
  every such VPN: whether yours is one is for you to know. When macOS
  gives no clear answer whether an organization manages the Mac, the node stays offline and asks again.
- `status` ([how to run it](./install#macos-check)) shows `"real_line"`: the name of the line, such as `"en0"`, or `"unavailable: …"` with the reason. In that case
  the node is offline and `"phase"` is `"no_real_line"`. The node cannot
  tell a kill switch from a firewall or a provider that blocks our servers, and it tries again at least once a minute. With its next
  connection it tells our servers the reason in one word, which they do not store.
- On a Mac with two connections, such as Ethernet and Wi-Fi, the node takes the first one in macOS's own order (System Settings > Network > "Set Service
  Order") that reaches the internet, and the next one when that goes away. To allow only one, name it in `agent.conf`, for example `CMT_REAL_LINE=en1`, and
  [restart the node](#settings).
- For DNS, the node then asks only the server that macOS lists for that line (from the router, or entered by hand for that connection), whatever a VPN or
  proxy app has set for the Mac. If that server is a program on the Mac itself (127.0.0.1), the line counts as unavailable. These queries are
  not encrypted, even when DNS over HTTPS or DNS over TLS is set up in macOS, so that server sees which names the node looks up: those of test targets and of our
  own servers, never names you look up yourself. Encrypted DNS tests stay encrypted, and your other apps keep your encrypted DNS.
- At most once an hour the node compares the exit of the Mac's own line with the usual one, on a page of our gateway address. With a VPN on, our servers then
  see the VPN's address too, as with any visit; the Mac stores neither address and reports neither. When they are the same, `status` and the log say
  `No other exit found (the VPN may be in the router)`.

## What the node sees, and what it never tests {#privacy}

- The node runs without administrator rights, as an account of its own. It does not read your files, and it does not look at your other apps or
  at what you do online. It reads no serial number, computer name, user name, Wi-Fi name or hardware address. What it reports about the Mac is listed under [Hosted nodes](../privacy#hosted-nodes-what-the-agent-reports).
- It never tests your home network: a target with an address of the Mac's own networks is refused on the Mac. When the node cannot tell which
  networks those are, it refuses every target. The addresses and routes it reads for this stay on the Mac.
- It only makes outgoing connections and listens on no port.

## Tests {#tests}

A Mac runs website speed, PING, TCPing, DNS, encrypted DNS (DoH, DoT, DoQ), TLS checks, traceroute and MTR tests. For IPv6 the Mac
needs an IPv6 connection. Which of them the node may run you decide in "My nodes", as for every node.

- In website tests a Mac shows the DNS time its own system took. When a name was looked up shortly before, that time is close to 0, because macOS
  remembers it. DNS tests ask the server directly and are not affected.
- When macOS says that the name of a test's target does not exist, the node asks the network's DNS server once more, unencrypted, to find out why. It
  does not do this when DNS over HTTPS or DNS over TLS is set up in macOS; it cannot recognize iCloud Private Relay. This only ever concerns the names
  of test targets, never the names you look up yourself.
- macOS limits how many ICMPv6 messages it takes in per second; the limit differs between Macs. When a node runs many IPv6 traceroutes at the same moment, some
  answers can be lost, and a hop can then show loss that is not on the path. In our test with paths of 15 hops, 8 traceroutes at once lost nothing. Over IPv4 we
  have seen no such loss.

## Settings and log {#settings}

- Limits are best set in "My nodes" in My account. Settings on the Mac itself are in `/Library/cloudme-test/etc/agent.conf`. After a change, restart the node:

  ```sh
  sudo launchctl kickstart -k system/me.cloud.test-agent
  ```

- The log is `/private/var/log/cloudme-test/agent.log`; the node keeps it small by itself. The last lines:

  ```sh
  tail -n 50 /private/var/log/cloudme-test/agent.log
  ```
