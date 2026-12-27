# Rules and rewards

## What runs {#what-runs}

The node runs website speed, PING, TCPing, DNS, encrypted DNS (DoH, DoT, DoQ), TLS checks, traceroute, MTR and similar tests against
targets chosen by users. You can limit its traffic, working hours and test types in My account. **To earn credits
and be approved automatically, allow HTTP, DNS and TCPing tests**; a node that blocks any of them earns nothing and can
only be approved by hand.

Test types come in three classes:

- **Default**: runs on every node whose host has not restricted the test types. A new default type reaches your node once
  it runs an agent version that has it. If you ticked a list of types, your node keeps exactly that list and a new type
  stays off until you tick it; ticking every type counts as not restricted.
- **Opt-in**: heavier types (more traffic or cost for you) that run on a community node only when its host ticks them.
  None yet.
<!-- api-check: off -->
- **Official only**: never runs on community nodes. None yet; tasks that must stay on our own nodes for their
  parameters, such as requests that carry credentials, are sent there task by task.
<!-- api-check: end -->
<!-- api-check: on -->
- **Official only**: never runs on community nodes. So far only the [API check](../guide/api-check); other tasks that must stay on our own nodes for their
  parameters, such as requests that carry credentials, are sent there task by task.
<!-- api-check: end -->

Encrypted DNS (DoH, DoT and DoQ) is a default type: from agent 1.2.0 (DoQ from 1.3.0, server installs only) your node runs
it unless you restricted the test types. To switch it off, untick DoH, DoT and DoQ under "My nodes" in My account (or, in the node's
local settings, list the types you allow in `CMT_ALLOWED_KINDS` without `doh`, `dot` and `doq`). It is not one of the types required for credits and
automatic approval.

The TLS check is a default type too: from agent 1.3.0 your node runs it unless you restricted the test types (untick it,
or leave `tls` out of `CMT_ALLOWED_KINDS`). A task makes at most six TLS handshakes with the server the user names. Its
STARTTLS variant, which talks to mail servers, runs on our official nodes only, never on yours.

## Joining and the trial {#trial}

- Automatic checks: network type (data center, home, mobile); exits are checked for VPNs and proxies (they do not measure the
  local network) and suspicious ones go to manual review; one node per public IPv4 (addresses of a mobile network aside, see below), IPv6 counted per /64; clock and capabilities.
  On a Mac the node can [go around a VPN](./macos#real-line).
- 1-hour trial (counted from the node's first time online): the node only runs comparison tasks whose results are not shown to
  users; they are compared with trusted nodes nearby while availability, success rate, clock and verification results are
  measured. Then the trial is reviewed automatically:
  - **Passed**: the node goes live and its watch period begins (see below).
  - **Not enough results yet**: the node keeps collecting results and is checked again every few minutes, for up to 6 hours
    after the current try started; if there are still not enough results then, an administrator reviews it.
  - **Something to fix**: the node's availability was too low, too many of its tests failed, or its clock is off. The node
    runs the trial again (at most 3 tries) and we email you what to fix: keep the node connected, make sure its tests can
    succeed (no firewall or filter blocking its outgoing HTTP, DNS, TCPing and ping, and a stable connection), and keep its
    clock synced (turn on NTP). A new try starts when the node next connects, so time offline does not use up tries. If the
    last try fails too, an administrator reviews the node.
  - **Rejected**: fabricated results, a location that is physically impossible, or a second node of yours on the same IPv6
    /64 (installed twice). The node is suspended; you can appeal in My account.
  - **Manual review**: anything unclear, such as results that look suspicious but are not conclusive, and the limits below.
- Watch period (currently at least 1 hour): a node that went live automatically runs real tasks and earns credits, but
  - it gets more verification tasks than other nodes;
  - the credits it earns during the watch are held and paid once the watch ends, which takes that time and enough checked
    verification tasks (currently 30; about 8 hours in all as a rule); if our verification is temporarily unavailable, the credits stay held until it is
    back and has checked the node, and until then the node is not picked for tests that ask for a province, an ISP or a
    particular node;
  - it only runs HTTP, DNS, TCPing and ping tasks, and it is not used to check other nodes. HTTP, DNS and TCPing must stay allowed until the
    watch is over, because the verification uses them; you can pause the node at any time.
- When the watch finds fabricated results, the node is suspended and its held credits are forfeited (an approved appeal
  returns them). When it finds a location that is physically impossible (a wrong IP location database can cause this too),
  the node is suspended but its credits stay held until an appeal or an administrator decides.

## Limits on new nodes {#limits}

- New nodes per account: nodes on trial, waiting for review without ever having gone live, or in their watch period, plus
  unused install tokens, are limited to 10 at a time; to 20 once one of your nodes has finished its watch period (or was
  approved by an administrator) and the account has no cheating case. For 30 days after a node of yours was rejected for
  fabricated results or an impossible location, failed its watch, or a cheating case was opened against the account, the
  limit is 1, and a new node that passes its trial still goes to manual review.
- When many nodes from one place go live automatically, the next ones go to manual review: currently once 2 nodes from one
  IPv4 /24 (/48 for IPv6-only nodes) have done so within 7 days, or 10 nodes on one data-center network (ASN) within a day.

The numbers in this section and the one above are the current values and may change.

## Android phone nodes {#android-phone-nodes}

A rooted Android phone can be a node (see [install a node](./install)); phones add measurements from mobile networks.
These rules apply to them in addition:

- **The rate follows the network of the address, as for every node**: the node type (data center, home broadband,
  mobile network) depends only on the class of the network (ASN) of the IP address the phone connects from: data
  center 1×, home broadband 1.5×, mobile network 2×; the "mobile network" filter uses the same type. What the phone
  reports about its network (mobile data or Wi-Fi), and whether it is an emulator, play no part in rates or picks;
  "My nodes" in My account shows the reported network as a note. When a phone moves to another network (from
  home broadband to mobile data, say), its type follows the address.
- A phone's node name gives its place and the type "Phone", without the carrier: a change of network or carrier
  neither renames nor renumbers it. The carrier it is on now is shown with the node.
- The node's module runs the node only on mobile data by default and stops it on Wi-Fi; `ONLY_CELLULAR=0` in the
  module's `module.conf` runs it on any network.
- **Public IPv4**: on an address of a mobile network (carriers put many devices behind one address), nodes of different
  owners may share an IPv4, phones and nodes on other platforms alike; on home broadband, data center and unclassified
  networks it is one node per IPv4. An owner's nodes may not share one on any network. Credits are still shared out per
  IPv4 /24, as for every node.
- A phone on a data center's network (an ASN of the data center class) fails its trial automatically
  (platform_mismatch), and one that comes to such a network after going live, by a VPN too, goes to review. Community nodes
  cannot run on x86_64 (amd64) Android, which is for emulators.
- Otherwise a phone that moves after going live goes to review only when its new address lies in another place by the pricing
  rules (another province on the mainland; elsewhere another first-level subdivision or city, as nodes are priced
  there) or in another country. Another carrier, network (ASN) or city in the same place is no move: the node's
  carrier and network details follow the network it connects over, and its place shown stays.
- Traffic: at most 2 GB a month by default, which you can change in "My nodes" up to 30 GB; no daily limit by default.

## Verification {#verification}

The system sends verification tasks from time to time, more often during the trial and the watch period; nodes cannot tell
them from normal tasks. After the trial, a share of real tasks is also run by trusted nodes nearby for comparison.
Automatic penalties need clear evidence (for example changed HTTPS content); anything else goes to a human. A node whose
reliability score drops too low is paused and runs the trial again after it recovers.

## Your duties as a host {#your-duties-as-a-host}

Hosting a node means you accept the website's terms of service. What they ask of hosts, in short:

- The tasks your node receives and their test data (the targets and parameters of the tasks, request contents, measurements) are only for
  running those tasks: **do not disclose them** (publish them, pass them on, or keep copies and share them) and **do not
  tamper with them** (change how the node measures, or fake or alter results).
- If you do, you lose your eligibility to host nodes (your nodes are disabled, or your account is suspended); where our
  checks confirm cheating, the credits concerned are also taken back (everything earned from 30 days before the case was
  opened; see the terms of service).

## Rewards {#rewards}

Completed tasks earn test credits, which you can spend when your quota runs out; qualifying contributors get the "node
contributor" plan (see [usage rules](../guide/limits)). Credits are booked every hour as pending and arrive automatically
after 48 hours if verification passes during that time (a new node's credits from its watch period arrive once the watch
ends); they expire 180 days after arriving, oldest first. How they are worked
out, with the current values: [the rates](#rates). Tests you start yourself and tests that pick your own node by name earn nothing.

### The rates {#rates}

- For each task completed: points × scarcity × the factor of the node type × reliability ÷ 100.
- For each hour online, a base amount as well: the base amount × scarcity × the factor of the node type.

| What | Current value |
|---|---|
| Points | what the test costs per node for whoever starts it (see [usage rules](../guide/limits)) |
| Scarcity | 0.5 to 5, worked out every hour from supply and demand, higher where nodes are lacking; the values of all places are on the [node map](https://www.cloud.me/nodes#gaps) |
| Data center | 1 |
| Home broadband | 1.5 |
| Mobile network | 2 |
| A node with IPv6 | adds 0.1 to the factor of its type |
| Base amount per hour online | 0.5 |
| Hours with a reliability below 60 | earn nothing |
| More than 2 nodes in one IPv4 /24 or IPv6 /48 | share what 2 nodes would earn |

These values may change.

## Privacy {#privacy}

Only you and the administrators can see your node's IP: "My nodes" in My account shows it, and so does the API to a key of yours with the scope
"Manage nodes". Nobody else sees it, not on the website, through the API or in share links.

The public node list (on the website and through the API, never with IPs) shows the test types your node takes whenever it does not take every type: the types you ticked in My account, and during the watch period only HTTP, DNS, TCPing and ping.

Your node does not test addresses in your LAN; traceroute and MTR show the hops on your side of the network as hidden; and
when a DNS lookup through the node's own resolver gets an answer that points into your network (a private, loopback,
0.0.0.0 or other address of your network, or a local name such as .lan or .local), the answer is withheld and only marked
as hidden.
Two things remain visible: an internal name under a public suffix (such as db.example.com) still returns its TXT records,
and whether it exists internally can be told; and if your router answers every query to port 53 itself, a resolver the
user chose is in fact answered by your router, and those answers are not checked.

Like any server your node contacts, the target of a test sees your node's public IP address. For an encrypted DNS test
that is the resolver's operator, who also sees the query name, as with any DNS client; on the network path only the
server name (SNI) is visible. Your node never sends credentials to a resolver (private resolver addresses, with an
account ID or a token in the DoH URL or the host name, run on official nodes only), and its DoH requests carry the
`CloudMeTest/` User-Agent. In full recursion tests, where the resolver's queries come from is shown as network and
place only, and not at all when it is your own network (a resolver you run). When the TLS connection to a resolver does
not verify (for example a TLS proxy in your network answered it), the result shows only why, the key's hash and the
certificate's validity, never its subject, issuer or names.
