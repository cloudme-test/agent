---
pageClass: cmt-faq
---
# FAQ

## Why do some nodes show "timed out"? {#timeout}

They did not answer before the deadline (per-node timeout + 15 seconds). Timed-out nodes are not charged.

## Why are node IPs hidden? {#addresses}

To protect the volunteers who run nodes. Results show region, network and network type only.

## Are tests indexed by search engines? {#search-engines}

No. Result pages carry `noindex` and open only through their link.

## How do I test IPv6? {#ipv6}

PING, traceroute and MTR default to IPv4; choose IPv6 in the parameters, or use the "IPv6" tool.

## My quota ran out. {#quota}

Wait for the window to reset or use test credits; running a node earns credits.

## Does the API need two-step verification? {#two-step}

No. Create up to 5 API keys in My account; keys can be limited by scope and source IP.

## What is the difference between DoH, DoT and DoQ? {#doh-dot-doq}

All three carry ordinary DNS queries encrypted, so the networks in between
cannot read them or change them unnoticed. DoT (DNS over TLS) has its own port, 853, which makes it easy for a network to recognise and block;
DoH (DNS over HTTPS) sends the queries as HTTPS requests, usually on port 443 next to web traffic.
DoQ (DNS over QUIC) uses port 853 too, but over UDP: fewer round trips to connect, and one lost packet does not hold up the other queries. Testing them all shows
which one gets through where.

## Why does an encrypted DNS test show a first query and reused queries? {#first-query}

The first query includes opening the
connection and the TLS handshake: it is what a lookup costs a client that has to connect first. The reused queries run on
the connection that is already open, which is what a client that keeps its connection pays per lookup.

## What do "Suspected blocking", "Suspected interception" and "Filtered by the resolver" mean? {#verdicts}

Suspected blocking: the resolver cannot be reached from
that node's network, while other nodes reached it. Suspected interception: something between the node and the resolver answered the
TLS connection with another certificate. Filtered by the resolver: the resolver itself withheld or changed the answer by
its own policy.
See [Encrypted DNS](./guide/tools#encrypted-dns).

## What is full recursion? {#recursion}

Each node asks a one-time name, so the answer cannot come from a cache: you measure the
resolver's complete lookup and see where its queries leave from, as network and place only.

## I don't want my site tested. {#opt-out}

See [webmasters](./webmasters).
