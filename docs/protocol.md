# Agent protocol

<!-- open-source: on -->

The agent is open source under the Apache-2.0 license; the repository is `github.com/cloudme-test/agent` and the protocol is defined in its `proto/` directory (Go types and JSON Schema). In short:

<!-- open-source: end -->
<!-- open-source: off -->

This is a summary of the protocol between the nodes and the gateways:

<!-- open-source: end -->

1. **Registration** (first start only): the agent generates its own Ed25519 key and posts the one-time install token, the
   public key, its version, platform, operating system and architecture to `https://www.cloud.me/api/agent/register`,
   which returns the node id. From then on it authenticates with that key; the token is not used again.
2. **Start**: the agent reads `https://www.cloud.me/api/agent/bootstrap` (or its cached copy) for the gateway list and the fallback entry point.
3. **Pick a gateway**: it measures latency and connects to the fastest: `wss://<gateway>/v1/ws`. If names do not work it
   connects to the gateways' IP addresses (certificates checked by public-key pin), and only then to the fallback.
4. **Handshake**: `hello` (node id, version, platform, operating system, architecture, channel, CPU or board model, total memory,
   capabilities, the results not yet confirmed as delivered and the most recent failed upgrade) → nonce → the agent signs it
   with its key → `welcome` and its configuration.
   From version 1.5 the agent may list the protocol features it supports in `hello` (`features`). For an agent that lists
   `handshake_park`, a gateway that cannot reach the center for a moment does not refuse the handshake at once: it sends
   `park` (`max_ms` is how much longer this connection may wait, 20 seconds in all by default, repeated every 5 seconds)
   and, once the center answers again, goes on in the same connection: after `hello` with the nonce, after the signature
   with a new nonce that the agent signs once more. If the center is not back in time, the gateway refuses as before.
   Agents that do not list the feature, and gateways that do not know it, work as before.
5. **Tasks**: the agent checks each task (capabilities, limits, target policy) and answers `ack`, then `result` (the
   measurement and the 1-minute load at the end of the task; a failed task carries an error `code` and, from version
   1.0.1, possibly a finer `reason`, for example `tls_reset`: TCP connected, then the connection was reset during the TLS
   handshake. `code` keeps its meaning, and a receiver that does not know a `reason` goes by `code`); after the gateway
   has stored it, it answers `result_ack`. From version 1.2, ping and DNS results take the receive time of each
   answer from the kernel's receive stamp where the kernel gives one, and say so in `rx_clock` (`kernel`, `user` or
   `mixed`), so a busy node does not add its own scheduling delay to the round trip.
   Until then the agent keeps the result and resends it after reconnecting. Protocol version 1.3 adds optional result
   fields: `rx_clock` on traceroute, MTR and TCPing results; `tcp_rtt_us`, the kernel's own measurement of the TCP
   connect's round trip, next to the times of TCPing and of the HTTP connect; `verified` and `leaf_spki` (the SHA-256 of
   the leaf certificate's public key) on the TLS session of an HTTP result; and on encrypted DNS results
   `bootstrap_class`, how the node's own resolver answered for the resolver's host name, with the addresses of that
   answer (the resolver's, never the node's; they are not shown) when connecting to them failed and, from 1.3.1, when
   every address it could test lies in its own network (`refused_local`: the resolver runs a server in the node's
   hosting network; no verdict); and on DNS results
   `synthetic`: the node's own resolver answered with an address of a fake-IP resolver or a local NAT64 (198.18.0.0/15,
   64:ff9b:1::/48), and the records are sent as they came (older agents failed such a lookup with `internal`; agents that
   send the flag report the capability `dns_synthetic`). The center keeps such an answer only where it is exactly its
   own answer for a one-time name, and counts every other one as a failure on the node, as before. An agent that does
   not send them and a receiver that does not know them work as before. From version 2.4.0, a timing with a `dns_ms` can
   have two more fields. `dns_wait_ms` is how long the node had waited for its own name servers before it asked the
   question that was answered; that time is in neither `dns_ms` nor `total_ms`. `dns_clock` says what `dns_ms` is when it
   is not simply the time from the question to the answer: `answer`, the waiting is taken out; `unsure`, it may hold
   waiting that cannot be told apart; `earlier`, there was no lookup, because an earlier request of the same test had the
   address. In a DNS test with the node's own resolver, `dns_wait_ms` stands beside `time_ms`, and `system_server` is the
   place of the server that answered, a number from 2, left out when it was the first. The addresses of the node's name
   servers are never sent.
6. **Heartbeat** every 25 seconds: 1-minute load, memory in use, tasks running, size of the results waiting to be sent,
   how long the agent has been running, traffic today and this month, and the limit in effect. From version 1.2, about
   once an hour (and once after start) a heartbeat also carries the agent's self-measurement in an optional `perf` field:
   the number of CPUs, the CPU time of a TLS handshake and of parsing a response header, the scheduling delay, the
   overshoot of a 1 ms sleep and the load during the measurement. The center uses it to estimate how much the node's own
   processing may have added to its results. Version 2 of the self-measurement (`"v": 2`) also carries the tail of the
   scheduling delay: its 99th percentile and the share of samples later than 1 ms. The center accepts versions 1 and 2.
   From version 2.4.0, the first heartbeat of a session, the first after each change and one about every hour carry the
   state of the name servers the node uses in an optional `dns` field, `{"v": 1, "servers": [...]}`. For each server: its
   place in the list (`n`, from 1), where it is (`net`: `loopback`, `private` or `public`), its `state` (`ok`, it answers;
   `lossy`, 5 percent or more of at least 20 questions lost; `silent`, no answer), the questions it
   was `asked` in the last hour, how many of them were `lost`, and the median time of an answer (`ms`, left out when there
   was none). It holds no address and none of the names that were looked up. A gateway that does not know the field
   ignores it.
7. **Upgrades**: signed upgrade information; the agent verifies the signature before replacing itself.
8. **Latency probes**: once soon after it starts and then about every 6 hours, the agent opens a short connection `wss://<gateway>/v1/rtt-probe` to every
   gateway of its list (the one it is connected to included): it sends `hello` (without the result ids and the upgrade
   report), signs the gateway's nonce and waits for the gateway to close. The signed message differs from the session
   handshake's, so neither signature can stand in for the other. The gateway measures and records the round trip; the
   agent measures and reports nothing. Until a gateway has accepted a probe, a failed one is repeated sooner, at first after about 15 minutes.
9. **Gateway list changes**: the configuration carries the list's version; when it changes the agent fetches the bootstrap
   again and, if needed, moves to a new gateway at a random moment within tens of minutes.

**Test kinds and capabilities.** A task names its kind: `http`, `ping`, `tcping`, `dns`, `trace`, `mtr`, `ping_stream`,
`tcping_stream`, `pollution_probe` and, from version 1.2.0, `doh` and `dot` (DNS over HTTPS and DNS over TLS: the target
is the resolver, the query name and type are parameters). Each kind's parameters and result have a JSON Schema (for
example `params-doh.json` and `result-doh.json`). In `hello` the agent lists its capabilities, such as `ipv6`, `http3`
and `raw_socket`; from 1.2.0 it always reports `doh` and `dot`, and the center sends those kinds only to agents that
report them (a DoH query over HTTP/3 also needs `http3`). From 1.3.0 there is also `doq` (DNS over QUIC, RFC 9250: the
parameters of `dot`, the result of the encrypted DNS kinds, the capability `doq`, server builds only), which the center
sends only to agents that report `doq`. From version 1.3.0 the agent also runs `tls`, a TLS inspection of a server (the
target is `host[:port]`): one handshake offering TLS 1.0 to 1.3, whose session, certificate chain, stapled OCSP
response and signed certificate timestamps it reports as received, then one handshake per other TLS version offered
alone, at most six handshakes in all. With the `starttls` parameter (`smtp`, `imap` or `pop3`) each connection first
asks the mail server to start TLS; the agent introduces itself in SMTP as `www.cloud.me`, sends no mail, no address and
no login, and says goodbye right after the handshake. The center sends `starttls` tasks to official nodes only, and
`tls` tasks only to agents that report the capability `tls`. The configuration lists the kinds the node accepts
(`allowed_kinds`; an empty list stands for every kind but the official-only ones, which have to be named); the agent refuses any other kind, and ignores kinds in the list that it does
not know.

<!-- api-check: on -->
**API checks.** From version 2.1.0 the agent also runs `api`, a request of a member to their own HTTP API (the target is the URL; method, headers, body and
checks are parameters). The capability is `api`; builds for routers do not have it. The agent judges the checks itself and reports whether each holds,
whether the whole request went out and, if asked, the first 4 KB of the answer's text. A task whose request can change data has the mark `once`:
the agent sends such a request at most once and never repeats it after an error, and it refuses the task with `stale_task` if it was issued before the
agent started or more than 15 seconds ago.
<!-- api-check: end -->

**Kind classes.** The center decides which kinds go into a node's configuration. Default kinds run on every node whose
owner has not restricted the kinds, and a new default kind reaches such a node as soon as its agent supports it; an
owner who ticked a list of kinds keeps exactly that list. Opt-in kinds run on a community node only when its owner
ticked them, and official-only kinds never run on community nodes.
Today every kind is a default kind (`doq` and `tls` included). <!-- api-check: off -->
Today `api` is the only official-only kind, and every other kind is a default kind. <!-- api-check: on -->
Single tasks
that must stay on official nodes, such as an HTTP request or a DoH URL that carries credentials, are routed per task.

Before any task the agent checks the target: private and reserved addresses and its own local network are refused (a
name that also points to a private or reserved address is not tested at all; from 1.3.1 an address of the node's own
network is left out and the name is tested on its other public addresses), and every
HTTP request's User-Agent starts with `CloudMeTest/` (DoH queries included; they never follow redirects). An encrypted DNS
task connects only to the resolver address it checked.

What the agent reports, what of it is public and how long it is kept: [Privacy and data retention](./privacy).
