# Android nodes

How to install, check and remove the module: [Install a node](./install#android).

## Files and settings {#settings}

The node runs as root and keeps everything in `/data/adb/cloudme-test` (root only), so a module update keeps the node's
identity:

- `module.conf`: the module's settings. `ONLY_CELLULAR=1` (default): the node works on mobile data only, stops on Wi-Fi
  and starts again on mobile data. Keep it when another node already runs at home (a router, a computer, another
  phone): with `ONLY_CELLULAR=0` the phone would share that node's IPv4 address on the home Wi-Fi, and two nodes on one
  IPv4 address go to a manual review. `WAKELOCK=charging` (default) keeps the phone awake while it is charging,
  `always` all the time (uses more battery), `off` never (the node goes offline when the screen is off). After a change
  run `su -c 'sh /data/adb/modules/cloudme-test/cloudme-test.sh restart'`.
- `agent.conf`, `identity.json`: the node's settings and identity; `run/`: its status and logs (`agent.log`,
  `supervisor.log`); `bin/`: the programs automatic upgrades download.

A module upgrade keeps `/data/adb/cloudme-test/module.conf` as it is, your changes included: the file is copied there
only when the module is first installed. The settings and notes of the new version are in the module's own copy,
`/data/adb/modules/cloudme-test/module.conf`.

## Battery {#battery}

On battery with the screen off the phone sleeps as usual. From v2.0.0 on the node wakes it for a moment about every
25 seconds to stay connected, and for its tests, so it stays online; earlier versions were offline most of that time.
This uses some battery. With `WAKELOCK=off` the phone is left alone, and the node goes offline whenever the phone sleeps.
With `WAKELOCK=always` the phone does not sleep at all, which uses noticeably more battery.

## Status {#status}

Tap the module's "Action" button in Magisk, or run `su -c 'sh /data/adb/modules/cloudme-test/cloudme-test.sh status'`.
Its `network:` line ends with `private_dns=`: whether the phone uses Private DNS on that network right now (`off`,
`opportunistic`, `hostname`), not what is set: with "Automatic" it says `off` while the network's DNS servers do not
support DNS over TLS.

## Traffic {#traffic}

An Android node uses at most **2 GB** a month by default; change it in "My nodes" in My account, up to
30 GB. There is no daily limit by default.

## DNS {#dns}

The node resolves names with the DNS servers of the current network (the carrier's), not with the phone's Private DNS,
whatever its mode: also with "Private DNS provider hostname", the node's own lookups and DNS tests with the "Node
resolver" use the network's DNS servers, not the private DNS server. Of those it uses the ones the network has a route
to (an IPv4-only mobile network whose carrier names IPv6 servers first still resolves); it goes on with the next one
when one cannot be reached, and the node's own lookups also pass over one that does not answer. When the network names none, or none of them answers, the node's own connections to the center use
public resolvers (223.5.5.5, 1.1.1.1); measurements never do.

## Modules from before v2.0.0 {#channel}

The Android node is in the stable channel from v2.0.0 on. Before that it was in the beta channel, and the module wrote `CMT_CHANNEL=beta` into `agent.conf`, with the line `# CMT_CHANNEL_SET_BY=installer` above it. The module of v2.0.0 or later takes these two lines out. If you installed an earlier one, download the module again and install it over the old one; the phone stays the same node. A channel you set yourself in `agent.conf` is left as it is.

## Known issues {#known-issues}

- When all of the carrier's DNS servers fail, the node's own lookups use public DNS servers for 2 minutes. On a network
  that blocks public DNS servers, reconnecting can then take up to 2 minutes longer, and longer while the phone sleeps.
- An Android system update can remove root. The node then stays offline until the phone is rooted again; after that it starts by itself. If the phone was wiped for it, the node's identity is gone: first remove the old node under "My nodes" in My account, then install the node again with a new token.
