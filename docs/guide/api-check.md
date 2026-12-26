# API check

Send a request to your own HTTP API from our nodes and check the answer: status code, time, headers, text and JSON fields.
Open the [API check](https://www.cloud.me/api-check); you need an account.

For now, API checks run only on our official nodes: community nodes never receive one. They cannot be used for monitors, batch or
comparison tests yet.

## What it is for {#use}

- **Does it work from elsewhere?** Your API answers at your desk. Here you see whether it answers from other places too, and how long that takes.
- **Is the answer right?** A status code of 200 says little. A check looks into the answer, for example whether the JSON field `status` is `ok`.
- **What do others get after a change?** Run the same request again after a release, a move or a new firewall rule.

It is no load test: each node sends the request once.

## Your first check {#start}

1. Choose the method and enter the full address, such as `https://api.example.com/v1/orders`.
2. Add what the request needs: headers, sign-in details (bearer token, user and password, or a header of your own) and, with POST, PUT, PATCH
   or DELETE, a body.
3. Add checks if “the status code is between 200 and 399” is not enough for you. That condition holds only while you have no check of your own.
4. Select **Trial run**. The request goes out from one node.
5. If the answer is what you expect, choose more nodes on the result page and send it again.

**Paste cURL** fills in the form from a command you have already. The command is read in your browser and sent nowhere. The page lists what it
could not take over: a file, for example (`-d @order.json`), whose content you paste instead, or `-k`, because certificates are always checked.

Two names in the parameters of the address, in header values and in the body are replaced by every node:

| Name | Becomes |
|---|---|
| <span v-pre>`{{$uuid}}`</span> | an ID of its own on every node, for example for an idempotency key |
| <span v-pre>`{{$timestamp}}`</span> | the time in seconds |

## Checks {#checks}

| What | Conditions |
|---|---|
| Status code | is one of these codes or ranges, such as `200,201` or `200-299` |
| Total time | is at most so many milliseconds |
| Response header | is present, equals, contains |
| Response text | contains, does not contain |
| JSON field | is present, equals, does not equal, contains, is greater than, is less than |

- A JSON field is named by its path, such as `data.items[0].id`. A key with a dot in it is written `["a.b"]`. There are no wildcards.
- The node judges the answer itself. Only its first 2 MB are looked at; a check on a JSON field of a longer answer does not pass.
- A node has passed when there is an answer and every check holds.

## Reading the result {#result}

| Shown | What it means |
|---|---|
| Check failed | The server answered, but at least one check does not hold. The result shows what was received |
| Request failed | There is no answer: the name does not resolve, the connection is refused, or the certificate is not valid for the host |
| Sent, no answer | The whole request went out, but nothing came back. The server may have carried it out |
| Not known whether sent | The node did not report, so the server may have received the request |

After one of the last two, look at your server before you send the request again.

Only you can open the result. The link shows others nothing, and it cannot be shared.

## Requests that can change data {#writes}

GET, HEAD and OPTIONS may go to any public address. POST, PUT, PATCH and DELETE can change something on the server, so they have stricter rules:

- They go only to a domain you have verified ([below](#domains)), and only over HTTPS with a certificate that is valid for the host.
- Each node sends the request at most once and never repeats it, not even after an error. With 3 nodes your API receives it 3 times, so
  the page asks you first when you choose more than one node.
- A redirect is not followed: it is the answer.
- The User-Agent cannot be changed. The request also has the header `X-CloudMe-Test`. Its value is the same in the requests of every node of one test, and the result page shows it, so that you can find them in your logs. It is not the ID of the test, and it opens nothing.

Send them only to a service you have the right to use in this way, and start with one node, best with a test environment.

## Verify a domain {#domains}

Open [My domains](https://www.cloud.me/account/domains), add the domain, and choose how to prove that it is yours:

| | DNS record | File on the website |
|---|---|---|
| Where | TXT record `_cloudme-test-verify.<domain>` | `https://<host>/.well-known/cloudme-test-verify.txt` |
| Content | `cmt-verify=<token>` | the token alone |
| Covers | the domain and every name below it | this one host only, on port 443 |

The page shows your token. Then select **Verify**. A new DNS record can take some minutes until it is visible.

- Every account has a token of its own, so several people can verify the same domain.
- The file has to be there over HTTPS, without a redirect. We fetch it with the User-Agent `CloudMeTest-verify`, from changing addresses: a
  firewall must let it through.
- Names under which anybody can get one, such as `com.cn` or `github.io`, are refused. Your own name below them is fine.
- If the owner of a domain has asked us [not to test it](../webmasters), it stays untested, even if you have verified it.
- The beginning of an answer can be kept only for a verified domain, also with GET.

### Leave the record or file in place {#proof}

We look for it once a day.

- **It is gone**: from then on, requests that can change data are refused. Put it back and select **Verify**. If it is missing on 3 days in a row,
  the domain is suspended and you get an email.
- **We cannot tell**, because your DNS or your website does not answer: nothing changes for now. But before a request that can change data goes
  out, we must have seen the record or file within the last 48 hours. If that was longer ago, we look once more at that moment. If we find it, the
  request goes out; if not, it is refused, and you try again when your DNS or website answers. After 7 days without a clear look, the domain is suspended.

Other tests of the domain are not affected by any of this.

## Limits {#limits}

| What | Limit |
|---|---|
| Points | 3 per node |
| Nodes | 1 unless you choose more, up to the number of your [plan](./limits); at most 10 for a request that can change data |
| Tests that can change data | 10 a minute for an account |
| Requests that can change data | 30 a minute to one domain with all names below it, all accounts together |
| Address | 2,048 characters |
| Headers | 20, each value up to 1,024 characters |
| Body | 16 KB |
| Checks | 10 |
| Timeout | 1 to 30 seconds, 10 unless you change it |
| Redirects | none unless you allow them, at most 5; only within the domain of the address and never from HTTPS to HTTP |
| Verified domains | 20 for an account |

Some headers cannot be set: `Host`, those about the connection, and those that lead to another host, path or method than the address and method you chose.

## What is kept, and for how long {#kept}

| What | How long |
|---|---|
| What you send: path and parameters of the address, header values, sign-in details, body, and what your checks look for | encrypted, until 24 hours after the test has ended |
| What servers answer: header values, redirects, the values your checks found, and the beginning of the text | encrypted, 7 days |
| Everything else: method, host, names of the headers, status codes, times, and whether the checks passed | like your other tests |

- The beginning of the text comes back only if you turn on **Keep the start of the response**: up to 4 KB from each node.
- A copy of the answer that is not encrypted also stays in an internal queue for up to 24 hours. Encrypted database backups hold the encrypted copies for about 5 to 6 weeks longer.
- For 24 hours you can run the test again without filling it in again. After that you complete the address and enter header values, sign-in details, body and expected values anew.
- The result shows header values, sign-in details, the body and the values of the address’s parameters as `***`. Your browser does not store them either, so they are gone after a reload.

Best use a key made for testing, with as few permissions as possible.

## With the API {#api}

An [API key](../api/) with the permission “Run tests” can start an API check. The address is the one target, everything else is in `api`:

```sh
curl https://www.cloud.me/api/v1/tests \
  -H "Authorization: Bearer $CMT_API_KEY" \
  -H 'Content-Type: application/json' \
  -d '{
    "kind": "api",
    "targets": ["https://api.example.com/v1/health"],
    "api": {
      "method": "GET",
      "checks": [
        {"type": "status", "op": "in", "want": "200"},
        {"type": "json", "name": "status", "op": "eq", "want": "ok"}
      ]
    }
  }'
```

All fields and the reasons for a refusal are in the reference: [Start a test](../api/tests#create-test). Domains are verified on the website only;
[a key can list them](../api/account#list-domains). What servers answered is given only to keys with the permission “Run tests”: a key that can only read
sees the status codes, the times and whether the checks passed. With the header `Idempotency-Key` a request that is sent twice by mistake starts one test only.
