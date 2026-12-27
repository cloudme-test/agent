# Privacy and data retention

A short summary of how Cloud.me Test handles data; the formal privacy policy and terms of service are linked in the
website footer and take precedence.

- **Who we are**: Cloud.me Test is run by the Cloud.me Test Operations Team, which is responsible for your personal
  information (the "controller" in GDPR terms).
- **Guest IPs**: rate limiting uses salted hashes only; raw IPs stay in the abuse log for 7 days.
  A test that you start before you confirm your email address counts toward the guest allowance of your network, so it is kept with your account and with
  this hash, for as long as the test itself.
- **Sign-ups**: for each sign-up or change of email address we keep the time, the domain of the address (never the whole
  address), country, network operator and what the automatic check decided, with salted hashes of the IP address, its network
  range and the email address, for 90 days.
  When somebody signs up or changes their email address, we may look up the domain of the address, never the address itself,
  through Cloudflare's public DNS resolver, to see whether it can receive email.
- **Emails**: for each email somebody asks us for (to sign up, to confirm an address, to set a new password) and each notice about
  an account we keep the time, the kind of email and whether it came back, with salted hashes of the email address and of the network
  range the request came from, for 31 days, only to limit how many emails can be caused to one address,
  from one network and in total. The address itself stays in these records only until the email is sent, for a day at most.
- **Signing in with GitHub**, where it is offered: we ask GitHub only to read your email addresses. We keep your GitHub account's ID, its verified
  primary address and when it was linked. The first time, a code sent to that address confirms that it is yours; until you enter it, what we read
  waits for at most 30 minutes; each code we send starts this time again.
- **Signing in with Apple**, where it is offered: we ask Apple only for your name and email address. When you create an account with Apple, the name you share becomes its display name, which you can change. We keep the ID Apple gives us, the address (your own or a
  hidden one that Apple passes mail on from), whether it is hidden and still passes mail on, when it was linked and when you last signed in with Apple, and one encrypted token whose only use is to withdraw our access at
  Apple when you unlink Apple or delete your account. If you delete your Apple account and nothing else signs in to your account here, it is deleted after 30
  days, without exception.
- **Node IPs**: stored in the node table, in the node's history of location changes and in our verification records,
  which keep the address a node shows when it reaches our verification servers (for how long: the table under
  "Hosted nodes: what the agent reports" below); a node's addresses are visible to its owner and the administrators only.
  Test results never store a node's IP, only its id, location and ISP and its load when it ran the task.
- **Encrypted DNS tests**: the resolver and the query name are stored as test parameters, like the name of a DNS test,
  and kept as long as the test. In full recursion mode our authoritative DNS server sees the address of the resolver
  that asks for each node's one-time name and holds it in memory for at most 48 hours; with the results we store only
  its network (ASN) and place (country, region, city), never the address or an EDNS Client Subnet, and only a "hidden"
  mark when it is in the node's own network. When the TLS connection to the resolver does not verify (a device in the
  node's network may have answered it), only the certificates' validity is kept, never their subject, issuer or names;
  of a verified certificate we drop the addresses and names that only exist in a local network.
<!-- api-check: on -->
- **API checks**: only you can open their results. What you send and what servers answer is kept encrypted in our database, and only for a short time (see the table below).
  A copy of the answer that is not encrypted also stays in an internal queue for up to 24 hours. For now, API checks run only on our official nodes.
<!-- api-check: end -->
- **Deleting an account**: email and other personal data are removed, past tests become anonymous, and results are kept
  until their normal expiry.
- **Where data lives**: on our servers in several regions (Asia, North America, later Europe), replicated between them.
- **Age**: you must be at least 16 to create an account; testing as a guest, without an account, is not affected. We may
  delete accounts created by people under 16.
- **Cookies**: the site itself sets only these cookies: the sign-in cookie `__Host-cmt_session` (valid for up to 30
  days, ended when you sign out), `__Host-cmt_fresh`, set with it when you sign in and again each time you save a change or start a test,
  which holds only its expiry time and the signature for this sign-in and lets our servers in another region recognise you right after you sign in
  and show you what you have just changed (valid for 60 seconds,
  removed when you sign out), `__Host-cmt_oauth` for signing in with an outside account such as Google (valid for 10 minutes), `__Host-cmt_newcomer`, where signing in with GitHub or Apple is offered, while your first such sign-in waits for you to confirm your address or the new account (a random value, valid for 30 minutes; each code we send starts this time again), `__Host-cmt_pk` for signing in with a passkey where it is offered (a random value, valid for 10 minutes), the language
  cookie `cmt_lang`, which holds the language you chose with the language menu of the site or of the docs or, while you are signed in,
  the language saved in your account (valid for one year, readable by scripts on the page, not used for anything else),
  and the theme cookie `cmt_theme`, which holds the site theme saved in your account (Dark, Light or Match
  system), so that the site opens in that theme. It is set when you sign in, and when you open the site or change the
  theme while signed in; it is removed when your account has no theme saved and when you delete your account, and not
  when you sign out (valid for one year, readable by scripts on the page, not used for anything else).
  One more, the sign-out cookie `cmt_out`, holds only the time of the last sign-out in this browser, so that a form filled in before then is not
  shown again. It is set when you sign out, when you delete your account, and when you sign out of another of our sites on cloud.me and of this
  site with it, and not when a sign-in merely expires (valid for one year, replaced at the next sign-out, sent only to www.cloud.me, readable by
  scripts on the page, not used for anything else).
  Three more are for all our sites on cloud.me, such as Cloud.me BGP: `cm_theme` and `cm_lang` hold the theme and the
  language you chose last and when you chose them (valid for one year, readable by scripts on the page; while you are
  signed in, a newer choice is also saved to your account), and `cm_auth` says only that this browser may be signed in
  (valid for up to 30 days, not readable by scripts on the page, removed when you sign out). While you sign in to such a
  site with your account, or sign out of it, `__Host-cmt_sso` (30 minutes) or `__Host-cmt_sso_lo` (10 minutes) holds a
  random value by which we find your request again.
  Cloudflare and its Turnstile human verification may set cookies for security, as described in Cloudflare's own
  documentation. None of them are used for advertising or cross-site tracking. The docs site
  shares your theme and your language with the main site, and choosing another one there changes that same choice: the theme is kept in your browser
  and in the cookie `cm_theme`, the language in the cookies `cmt_lang` and `cm_lang`. It sets no other cookies; your search settings are kept in your
  browser only. To open the docs in your language, our server reads the cookies `cm_lang` and `cmt_lang` and the languages your browser asks for (the
  `Accept-Language` header).

| Data | Kept for |
|---|---|
| Accounts whose email address nobody verifies | 30 days after the sign-up, unless there is a node, points, a linked outside account or the like |
| Guest tests | the period set for guests, at most 180 days |
| Member tests | by membership tier, at most 180 days |
| What you send in an API check | encrypted, until 24 hours after the test has ended | <!-- api-check: on -->
| What servers answer to an API check, also the beginning of their text if you ask for it | encrypted, 7 days | <!-- api-check: on -->
| Encrypted copies of both in the encrypted database backups | about 5–6 weeks longer | <!-- api-check: on -->
| Domains you verify | until you remove them or delete your account; one that an administrator has suspended, until you delete your account | <!-- api-check: on -->
| Raw monitor results | 30 days |
| Monitor 5-minute and 1-hour summaries | 13 months |
| Node health and verification results | 90 days |
| Cheating cases and node review reports | 2 years after the case is closed (appeals, repeated cheating) |
| Node online and earnings statistics | 40 days |
| Node-to-gateway latency | 30 days |
| Point deductions | 1 year |
| Test credit ledger | 2 years (balances are not affected) |
| Credit lots and opening totals needed for a balance | while the account exists; voided when it is deleted, erased 2 years later |
| Reward records | 2 years (financial records, like the credit ledger) |
| Referral relationships | while the account exists and 2 years after it is deleted |
| Demand statistics (a salted IP hash for guests, the account ID for members) | 35 days |
| ID of an unlinked outside account, such as Google (so it is not linked back automatically) | until you link it again or delete your account |
| Server logs (with account IDs and masked email addresses) | rolling, usually a few days |
| Connections of AI assistants (name, kind, permissions, a hash of the key, times) | until 90 days after they end | <!-- assistants: on -->
| Calls of AI assistants (time, tool, how it ended, points, the test's number; not what was asked) | 30 days | <!-- assistants: on -->
| Database backups | about 5–6 weeks |

## Hosted nodes: what the agent reports

The agent reports only what measuring and scheduling need (the fields are defined in the [agent protocol](./protocol)):

- **First registration**: the one-time install token, the public key the node generated itself, the agent version, the
  platform (Linux, a container, OpenWrt, Merlin, Android), the operating system and the CPU architecture. From then on the node <!-- macos: off -->
  platform (Linux, macOS, a container, OpenWrt, Merlin, Android), the operating system and the CPU architecture. From then on the node <!-- macos: on -->
  authenticates with its own key; the token is not used again.
- **Every connection to a gateway and every latency probe**: the node id, agent version, platform, operating system,
  architecture, release channel, CPU or board model (from `/proc/cpuinfo`; ARM boards usually report the board), total <!-- macos: off -->
  architecture, release channel, CPU or board model (from `/proc/cpuinfo`; ARM boards usually report the board; on a Mac the name of its chip), total <!-- macos: on -->
  memory and the tests it can run; a connection also lists the results not yet confirmed as delivered and the most recent
  failed upgrade (versions and reason). From 1.5 on the agent also lists the fingerprints of the release keys it accepts
  (to check the signature of an upgrade; public information), and a node installed from an OpenWrt package the version
  of that package.
  An agent in a container also says which container engine runs it and whether it runs without root.
- **A heartbeat every 25 seconds**: the 1-minute load average, memory in use, tasks running, size of the results waiting
  to be sent, how long the agent has been running, traffic used today and this month, and which limit currently keeps it
  from taking tasks. Load and memory are those of the whole machine, in a Docker container usually those of the host.
  At start and about every hour after that, the agent (1.2 and later) measures itself: a few hundred milliseconds,
  preferably while it is idle, the CPU part at low priority (on a Mac at normal priority), sent with the next heartbeat. It reports the number of CPUs;
  the CPU time of the client side of a TLS 1.3 handshake (X25519MLKEM768 key exchange, one ECDSA P-256 signature check,
  and checking a chain of two RSA-2048 certificates) and of parsing an HTTP response header; how late a waiting task notices that data has arrived (the
  scheduling delay: the median, the 90th and 99th percentiles, and the share of delays over 1 ms); how much a 1 ms sleep overshoots; and the load during the test.
  At the start of a connection, after each change and about every hour, the agent (2.4.0 and later) also reports the state of the name servers the node
  uses: for each its place in the list, whether it is on the machine itself, in a private network or public, whether it answers, how many questions it
  was asked and how many got no answer in the last hour, and its median time. It sends neither their addresses nor the names it looked up.
- **Every test result**: the measurement itself and the 1-minute load average at the end of the task.
  Results of agents from 2.4.0 on also say how long the node waited for its own name servers and, in a DNS test with the node's own resolver,
  which server in the list answered when it was not the first. They hold no address of these servers.
<!-- macos: on -->
- **On a Mac** with [`--real-line`](./nodes/macos#real-line) on, after the node was offline because it could not use the Mac's own line: the reason in one word, such
  as `blocked`, with its next connection, and with it that the option is on. It names neither the line nor the VPN, and we do not store it.
<!-- macos: end -->
- **What the gateways see themselves**: the node's public IP address when it connects and at each latency probe, and the round-trip time to it (once
  soon after it starts and then about every 6 hours, the node opens a short signed latency probe to every gateway; a probe carries no measurement data).

The agent does not report the machine's host name or the MAC addresses of its network interfaces; it uses the local
network's addresses only on the node, to refuse testing its own local network. Before a result is stored or forwarded,
the servers also remove what it reveals about the node's own network: the node's public IPv4 address and its IPv6 /64
become `[node]`; the first traceroute hop (the owner's own router) and hops with non-public addresses lose their
address; a DNS test sent to the system resolver shows `system` instead of the resolver's address; and the resolver
egress of a full recursion test is hidden when it is in the node's public IPv4 address or its IPv6 /64.

Like any server the node contacts, the target of a test sees the node's public IP address. For an encrypted DNS test that
is the resolver's operator, who also sees the query name, as with any DNS client. The node never sends credentials to a
resolver: resolver addresses that carry an account ID or a token (in a DoH URL's path or query, or in a DoH or DoT host
name) run on official nodes only.

On a Mac, when macOS says that the name of a test's target does not exist, the node asks the network's DNS server once more, unencrypted, and that server then sees the name ([details](./nodes/macos#tests)). It never does this with names you look up yourself. With [`--real-line`](./nodes/macos#real-line) on, the node looks up every name this way, unencrypted, even when encrypted DNS is set up in macOS: that server then sees the names of test targets and of our own servers. <!-- macos: on -->

With `--real-line` on, a Mac also opens a page of our gateway address (`agent.cloud.me/cdn-cgi/trace`) twice, once over its own line and once the usual way, to find out whether the option makes a difference: after it has connected, after its line has changed, and then once an hour; never more than once an hour. When no gateway answers, it tries an encrypted connection to our site (`www.cloud.me`), without sending a request, over its own line and, if that fails, the usual way, about once a minute. With a VPN on, our servers then see the VPN's address too, as with any visit. The request for the page names the agent and its version, but holds no node ID, token or cookie. The Mac compares the two addresses itself, stores neither and reports neither. <!-- macos: on -->

**What is public**: anyone with the link to a test result sees, for each node that ran it, its id, country or region and
city, ISP, ASN, network type (data center, home broadband, mobile network), the tests it can run, the 1-minute load at the end of the task
(`load1`), and, for a node that has measured itself, how much the node's own processing may have added to each result,
estimated from the node's self-test and that load (`overhead`: the total, and its parts: the CPU time of the TLS
handshake, the CPU time of parsing the response and the scheduling delay). Two marks are derived from them: `weak_cpu`
when the estimate is at least 5 ms and at least 10% of the result's main time (traceroute and MTR, which have no main
time: at least 5 ms), and `high_load` when the load is at least the node's number of CPUs (a node that has not measured
itself: 2 or more on routers, 8 or more on other nodes). The node list and the node distribution page show the same
location, ISP and online information. The number of CPUs is not shown as such, but `high_load` and the estimate can give
it away, and while the node is not busy the parts of the estimate are the times its self-test measured (to 0.1 ms). CPU
and board models, memory, traffic, running times and node IP addresses are never shown.

| Node data | Kept for |
|---|---|
| The node's addresses (public IPv4 and IPv6) | while the node exists; cleared when the node or the account is deleted |
| The node's device information: platform, operating system, architecture, CPU or board model, total memory, agent version, package version, release channel, capabilities, the release keys it accepts, the most recent failed upgrade, the latest self-test (only the latest is kept; the queue between the gateways and our database also holds each one for up to 24 hours) and its time, and the limits you set | while the node exists; cleared when the node or the account is deleted |
| The node's history of location changes: the new and the previous public IP address, the location derived from it | 90 days, the latest entry of each node stays with the node; deleting the node or the account erases the addresses in it |
| The address a node showed when it reached our verification servers, in the verification records | 90 days; erased when the node or the account is deleted |
| Which network range (IPv4 /24 or IPv6 /48, mobile networks left out) counted for the contributor level on a day, and for whom: a salted hash of the range and a second one that stands for the account, no address and no account ID | 90 days, also after the node or the account is deleted, because a range counts for one account within 90 days |
| What stays after a node is deleted: its id, owner, public key, location and ISP, creation and deletion times and the like | with the node's record, for financial records, appeals and preventing abuse |
| Status, recorded every minute: online or not, 1-minute load, memory in use, tasks running, latency to the gateway, and the node program's running time since its last start (used to detect restart loops after an update) | 90 days |
| The other heartbeat values: size of waiting results, traffic counters, limit in effect | not stored; only the latest is held in memory and is gone about 90 seconds after the node goes offline |
| The load in test results, and (from version 1.2) the estimate of the node's own share made when the result is stored, with its marks | with the test result (at most 180 days; raw monitor results 30 days); not cleared when the node is deleted |
| Node-to-gateway latency (the shortest round trip of each day) | 30 days |

## Users in the European Economic Area (GDPR)

The service is open to users in the EEA, and the GDPR applies to how we process their personal information:

- The purpose and legal basis of each kind of processing (performing our agreement with you, our legitimate interests,
  your consent, a legal obligation) and how long data is kept are set out in the privacy policy.
- You can access, correct and erase your personal information, restrict or object to its processing, get a copy of
  your data and withdraw your consent at any time; write to privacy@cloud.me to do so, and we answer within one month.
  You can also complain to your local data protection supervisory authority.
- Cloudflare, Google (Google Workspace) and Resend process data for us under their data processing agreements and
  transfer it out of the EEA under the EU standard contractual clauses.
- We have not appointed an EU representative (Article 27(2) GDPR: occasional, small-scale processing with no special
  categories of data and low risk); we will review this if the number of users in Europe grows significantly or once our
  European data center is in service.

## Governing law

The terms of service are governed by the laws of the Hong Kong Special Administrative Region, and the courts of Hong Kong
have jurisdiction; this does not affect the rights the law where you live gives you as a consumer.

Requests to see, correct or delete personal data, and any other privacy requests, go to privacy@cloud.me.
