# Tools and parameters

| Tool | What it measures |
|---|---|
| Website (HTTP) | One request from each node: DNS, connect, TLS, first byte, total time, status and redirects. The total covers the last hop; each redirect's time is listed separately |
| API check | A request of your own (method, headers, sign-in details, body) to your HTTP API, and whether the answer passes your checks: status code, time, headers, text and JSON fields (see [API check](./api-check)) | <!-- api-check: on -->
| Ping | ICMP round trip and loss |
| Continuous ping | One ping a second for 1 to 30 minutes (1 by default), or until you press Stop test: latency and loss over time. Every started minute is charged |
| TCPing | TCP connect time to a port |
| Continuous TCPing | The same with a TCP connection to a port every second |
| DNS | What each node's local resolver returns (at most 256 records per section; an answer that points into the node's own network is only marked as hidden) |
| Traceroute | Every hop to the target |
| MTR | Traceroute plus loss, latency and jitter per hop |
| CDN | Which CDN the addresses seen in each place belong to |
| Hijack check | Whether DNS answers or page content are tampered with |
| IPv6 | Whether the target resolves, connects and serves complete pages over IPv6: full, partial or none |
| Encrypted DNS (DoH, DoT, DoQ) | DNS queries to a resolver over DNS over HTTPS, DNS over TLS or DNS over QUIC from each node: connect, TLS, the first query and the queries on the open connection, the certificate and the answer; whether the resolver is blocked, intercepted or filters the answer (see [Encrypted DNS](#encrypted-dns)) |
| Resolver comparison | Several resolvers asked for the same name from each node: how fast each one answers and whether the answers agree |
| TLS | A server's TLS from each node: the version, cipher, ALPN and key exchange it gets, the certificate chain and whether it verifies, the stapled OCSP response, certificate transparency timestamps, HSTS, and which of TLS 1.0 to 1.3 the server accepts; also for mail servers with STARTTLS (see [TLS check](#tls-check)) |

The IPv6 readiness check cannot be used for monitors yet.

**Common parameters**

- **Address family**: PING, continuous PING, traceroute and MTR use IPv4 unless you choose IPv6 explicitly.
- **Node selection**: choose continents, then countries and regions (Hong Kong, Macau and Taiwan are listed on their own
  in Asia; mainland China can be narrowed to provinces and ISPs). Nodes are filtered by your choice, then spread evenly
  over locations (usually country × city; province × network in mainland China).
- **Deadline**: the per-node timeout plus 15 seconds; nodes that have not answered by then are marked "timed out".
- **Stop**: closing the page does not cancel a test; the Stop button does (mostly for continuous ping and continuous TCPing).

**Targets we refuse**: private and reserved addresses (written as IPs or ranges), domains on public malware lists, our own
infrastructure, and domains whose owners asked not to be tested (see [webmasters](../webmasters)).

Each failed node shows why: timeout, node offline, refused by the target, DNS failure, blocked by policy, node limit reached.
Only successful nodes are charged. A task refused for the node limit is not sent to another node (see
[API: busy nodes](../api/#busy-nodes)).

## Encrypted DNS {#encrypted-dns}

The Encrypted DNS tool tests a resolver rather than a website: each node sends DNS queries to it over DNS over HTTPS
(DoH, RFC 8484), DNS over TLS (DoT, RFC 7858) or DNS over QUIC (DoQ, RFC 9250); the switch at the top of the page chooses which. A batch test takes
several resolvers, one per line; a compare test puts two resolvers side by side.

**The target is the resolver**

- **DoH**: the resolver's `https://` URL, for example `https://dns.example.com/dns-query`. A URL template ending in
  `{?dns}` is accepted (the template part is dropped), and a URL without a path gets `/dns-query`. A user name or
  password in the URL is not accepted. Redirects are never followed: a 3xx answer is the result.
- **DoT and DoQ**: `host[:port]`, a domain or an IP address; the port defaults to 853 (TCP for DoT, UDP for DoQ).
  DoQ runs only on nodes that support it: server installs, not routers.
- The page offers well-known public resolvers; you can also enter your own. The rules for targets we refuse and the
  per-target limits apply to the resolver's host.
- A resolver address that looks private runs on official nodes only, like HTTP tests that carry credentials: a DoH URL
  with an account ID or a token in its path or with extra query parameters, and a DoH, DoT or DoQ host under a resolver
  service's per-account domain or whose first label looks like a token (16 or more hex digits, a UUID, or 20 or more
  letters and digits mixed).

**Query parameters**

- **Name and type**: a public domain name (for PTR, a public IP address) and the record type: A (default), AAAA,
  CNAME, MX, NS, TXT, SRV, PTR, CAA, SOA, HTTPS, SVCB, DS or DNSKEY. The name is checked like a target: names we refuse
  to test, and domains whose owners asked not to be tested, cannot be queried either (see
  [webmasters](../webmasters)).
- **Queries**: 1–5 (default 2), sent one after the other on one connection. The first includes the TCP and TLS
  handshakes; the others reuse the open connection, which is what a client that keeps its connection pays per lookup.
- **DO and CD**: set the DNSSEC OK bit (ask for the DNSSEC records) and the Checking Disabled bit (ask the resolver not
  to validate).
- **NSID**: asks which server answered (RFC 5001), which shows the anycast instance. **Padding**: pads the query to a
  multiple of 128 bytes (RFC 7830, RFC 8467). The website turns both on; through the API they are off unless you set
  them.
- **Timeout**: 1–15 seconds for the whole task, every query included (default 10).
- **DoH only**: the method, POST (`application/dns-message`, the default), GET (`?dns=`) or JSON (the
  `application/dns-json` API some resolvers offer; it has no EDNS, so NSID, padding and extended errors do not apply);
  the HTTP version, auto, 1.1, 2 or 3 (HTTP/3 runs only on nodes that support it: server installs, not routers); and a
  bootstrap IP address to connect to instead of resolving the URL's host.
- **DoT and DoQ**: the TLS name, sent as SNI and checked against the certificate. By default it is the host when the host
  is a domain; for an IP address without a TLS name no SNI is sent and the certificate must be valid for that address.

**Full recursion (no cache)**

With this option each node asks a one-time name under our measurement zone instead of the name you entered, so no
answer can come from a cache: the time is the resolver's full recursive lookup, and the answer can be checked exactly.
Our authoritative DNS server also sees where the resolver's queries come from. The result shows that egress for each
node as its network (ASN) and place (country, region, city) only, never an address and never an EDNS Client Subnet,
and hides it when it is in the node's own network (a resolver the node's host runs). Full recursion cannot be used for
monitors yet.

**What each node measures**

- Resolving the resolver's own host name with the node's resolver (not needed for an IP address or a bootstrap IP),
  the connect (for HTTP/3 the QUIC handshake), the TLS handshake, the first query (including the handshakes: the
  test's latency) and each query on the reused connection.
- The protocol (HTTP/1.1, HTTP/2, HTTP/3, DoT or DoQ), TLS version, cipher and ALPN, the certificate chain, whether it
  verified (and if not, why) and a hash of the leaf certificate's key. A connection that does not verify is a finding
  too, but its certificate may come from a device in the node's own network: for such a connection only why it failed,
  the key hash and the validity dates are kept, never the certificate's subject, issuer or names. A verified
  certificate keeps its names, except addresses and names that only exist in a local network. They are shown only
  when its key is one the resolver is known to use (or, without such a reference, the key most nodes of the test
  reported); otherwise the page says "certificate differs (possible TLS inspection)" or "certificate not confirmed by
  other nodes", because an inspection certificate the node trusts (a company's, an antivirus') would name its network.
- For DoH: the HTTP status, the Content-Type, the size of the body and whether the resolver offers HTTP/3 (Alt-Svc).
- The answer: the response code (NXDOMAIN, SERVFAIL and the like are results, not failures), the flags (AD and the
  others), the records (at most 256), Extended DNS Errors (RFC 8914), the NSID and whether the answer was padded.

**Verdicts**

The result page compares the nodes of the test and gives each one a verdict:

| Verdict | Meaning |
|---|---|
| Consistent (`ok`) | The answer was checked against the baseline (in full recursion mode, against the exact answer we expect) and matches it |
| Suspected blocking (`blocked`) | The resolver is not reachable from this node, while other nodes of the test reached it: the port refused the connection, connecting to the address timed out, the connection was reset once the TLS server name (SNI) was sent, or DoH got an HTTP block (403 or 451, or a page instead of a DNS answer) |
| Suspected interception (`intercepted`) | The TLS session was not the resolver's: the certificate did not verify and its key is not one the resolver presents, that is neither a key our official nodes saw nor one that verified on at least two nodes of the test in other networks than this node's. A failed check alone is not enough (some routers have outdated root certificates), and an expired certificate never counts (a router's clock may be wrong) |
| Filtered by the resolver (`filtered`) | The resolver itself withheld or rewrote the answer by its own policy: an Extended DNS Error Blocked, Censored, Filtered or Prohibited, NXDOMAIN for a name the baseline resolves, or a sinkhole address such as 0.0.0.0 |
| Inconsistent answer (`inconsistent`) | The answer is outside the baseline and not in the same network or CDN |

The baseline is what the name's authoritative servers and public resolvers answer when the test starts (A and AAAA
queries); in full recursion mode it is the exact answer we expect. An answer that could not be checked (another record
type, no baseline, an empty answer, SERVFAIL or REFUSED) gets no verdict rather than "Consistent". When no node gets an
answer, no node gets "Suspected blocking" either: the resolver may just be down for everyone. "Suspected interception" needs only a key the
resolver is known to present, so it can still be found then. Each resolver also gets a summary: nodes that got an
answer, the median first query and the median reused query, consistent answers out of those that could be checked, the
verdicts, whether HTTP/3 was offered, and a health score from 0 to 100 (availability 50 %, latency of the reused queries
30 %, consistency 20 %, left out when no answer could be checked; for display only). Nodes that got the same answer are
grouped, so you can see where the answer differs.

**Points and monitors**: an encrypted DNS test costs 2 points per node. DoH, DoT and DoQ can be monitors, with the alert
rules "Failed nodes", "Latency over threshold" (the first query including the handshakes), "Certificate expiring" (the
resolver's certificate) and "DNS answers changed".

## TLS check {#tls-check}

The TLS check inspects a server's TLS from each node. The target is `host[:port]`, a domain or an IP address; the port
defaults to 443. Each node makes one handshake offering TLS 1.0 to 1.3, then one handshake per other version offered
alone (at most six in all), and sends a `HEAD /` request without following redirects to read the
`Strict-Transport-Security` header (not on ports that do not speak HTTP, such as 993 or 465, nor with STARTTLS).

- **TLS name** (optional): sent as SNI and checked against the certificate; by default the host when it is a domain.
- **STARTTLS**: SMTP, IMAP or POP3 first, then TLS (default ports 587, 143 and 110). These tests run on our official
  nodes only; the node introduces itself in SMTP as `www.cloud.me`, sends no mail and no login, and leaves right after
  the handshake. Port 25 is not offered. Nodes whose hosting provider blocks outbound mail ports
  (DigitalOcean blocks 25, 465 and 587) are left out of a check to such a port; the node count and the result say so.

The result shows, per node, the version, cipher, ALPN and key exchange group, whether the chain verifies, the leaf
certificate's expiry, the OCSP status and HSTS, and in the details the chain, the OCSP response and the certificate
transparency timestamps. A summary per server counts which versions the nodes found accepted, refused or could not tell
(middleboxes on some networks break old versions; that is not the server's answer), and groups the nodes by the leaf
certificate they got, so an edge that still serves an old certificate stands out. Certificate names follow the same
rule as encrypted DNS: they are shown only for a key confirmed by our own nodes or by most of the test's nodes in other
networks.

**Points and monitors**: a TLS check costs 3 points per node. A TLS check can also be a monitor, at the same points per
run; monitor runs send no request for the HSTS header, so their test pages show no HSTS. The alert rules:

- "Failed nodes": a node fails only when the handshake does not complete (no connection, a timeout, STARTTLS failing); a
  chain that does not verify is not a failure.
- "Latency over threshold": the TLS handshake time. The monitor's latency chart is the handshake time too.
- "Certificate expiring": the earliest expiry of the leaf certificates the nodes got.
- "Certificate key changed": the first 3 runs (and at least an hour) learn the keys the server uses; after that, a node
  that gets a key outside them alerts. When the certificate gets a new key (many renewals do), accept the current
  certificate on the monitor's overview and the keys are learned again from the next run; changing the server, port, TLS
  name, STARTTLS or the nodes also starts the learning over.
- "Certificate does not verify": the chain does not verify on nodes whose key is confirmed (wrong name, unknown issuer
  or an invalid chain; an expired certificate is "Certificate expiring"'s).
- "Hijacking, poisoning or blocking detected": a node got a key unlike the reference that does not verify, possibly TLS
  inspection. The keys official nodes get are the reference, so with official nodes only it never fires; STARTTLS
  monitors cannot have this rule.

The shortest interval for a mail server's monitor (STARTTLS, or port 110, 143, 465, 587, 993 or 995) is 5 minutes. The
monitor's overview also lists the leaf certificates the nodes got: their validity, when each was first and last seen, and on how
many nodes it verified.
