# Webmasters: identify and block

## Identify

Every HTTP test request from Cloud.me Test carries this User-Agent:

```txt
CloudMeTest/<version> (+https://www.cloud.me/bot)
```

A user's own User-Agent is only appended; it never replaces this token. Requests come from volunteer and official nodes in
many places, so there is no fixed IP list.

<!-- api-check: off -->
Requests are only sent when a user starts a test or when a monitor a user set up runs; nodes never crawl pages on their own and do not
send page content back. HTTP tests use GET or HEAD only, follow at most 5 redirects, download at most 2 MB of the body and never
submit forms.
<!-- api-check: end -->
<!-- api-check: on -->
Requests are only sent when a user starts a test or when a monitor a user set up runs; nodes never crawl pages on their own. HTTP tests
use GET or HEAD only, follow at most 5 redirects, download at most 2 MB of the body, never submit forms and do not send page content back.

**API checks**: a member can send a request of their own, from our official nodes only. To a domain the member has not verified it is a
GET, HEAD or OPTIONS request without a body. From such a domain, nothing of the answer's text is sent back but the values of JSON fields the member checks, at most 256 bytes each.
From a domain the member has verified, the first 4 KB of the text of each answer are sent back too if the member asks for them; only that member can see them, for 7 days.
POST, PUT, PATCH and DELETE go only to a domain the member has verified, with a TXT record at `_cloudme-test-verify.<domain>` or a file
at `/.well-known/cloudme-test-verify.txt`, and only over HTTPS. The User-Agent of these requests is always ours, unchanged, and they have the header
`X-CloudMe-Test`, whose value is the same in all requests of one test: if you write to us, name it, and we can find the test. A request not to be tested for a domain covers API checks too, even if a member has verified the domain.
<!-- api-check: end -->

<!-- assistants: on -->
**AI assistants**: a member can also let an AI assistant start tests. They look like every other test and keep to the same limits, and a request not to be tested covers them too.
<!-- assistants: end -->

**DNS resolvers**: encrypted DNS tests query a resolver the user names, like any DNS client. Over HTTPS (DoH) each query
carries the same User-Agent: a `POST` of `application/dns-message`, a `GET` with `?dns=`, or, for resolvers with a
JSON API, a `GET` with `?name=` and `?type=`. A test sends at most 5 queries on one connection and never follows a
redirect. DNS over TLS (DoT, TCP) and DNS over QUIC (DoQ, UDP), on port 853 unless the user gives another, carry no User-Agent, like PING, TCPing and
traceroute.

**TLS checks**: a TLS check makes at most six TLS handshakes with the server (one offering TLS 1.0 to 1.3, then one
per other version) and sends nothing over them; without STARTTLS it also sends one `HEAD /` request with the User-Agent
above, never following a redirect. Mail servers are checked with STARTTLS from our official nodes only: the node says
`EHLO www.cloud.me` (IMAP and POP3: the capability and STARTTLS commands), never sends `MAIL FROM`, `RCPT TO` or a
login, and quits right after the handshake; port 25 is never used. A request not to be tested for a domain covers these
checks too.

## Block

- **On your server**: refuse requests whose User-Agent contains `CloudMeTest/`, for example in nginx:

  ```nginx
  if ($http_user_agent ~ "CloudMeTest/") { return 403; }
  ```

- **Ask not to be tested**: prove the domain is yours with a DNS TXT record `_cloudme-test.<your domain>` or a file at
  `/.well-known/cloudme-test.txt`, then file the request under
  [Opt out of testing](https://www.cloud.me/optout). Once approved, the domain can be excluded
  completely or rate limited. For a resolver this covers DoT and DoQ, which have no User-Agent, as well: the request applies to
  encrypted DNS tests whose DoH URL or whose DoT or DoQ host is on that domain. It also applies to the names a test asks for: an
  encrypted DNS test cannot query a name under a domain that is excluded.

## Our own limits

Whoever starts the tests, one target gets at most 3,000 node tasks per minute and 600 at a time by default; continuous PING
has a lower limit; some large sites and the test domains of CDN providers have higher ones. For encrypted DNS tests the target is the resolver's host.

## Report abuse

If you believe someone uses Cloud.me Test to attack or harass your site, write to abuse@cloud.me with the target, the time
(with time zone) and the User-Agent of the requests.
