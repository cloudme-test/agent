---
aside: false
pageClass: cmt-wide
---
# Usage rules and plans

**Points** = nodes × the test type's weight, times the number of targets for batch tests. The page shows the number of nodes and the cost before you start.
For example, an encrypted DNS test (DoH, DoT or DoQ) weighs 2: 50 nodes cost 100 points, and a batch of 3 resolvers on 50
nodes 300.

## Quota {#quota}

Quota comes in two windows: **5 hours** and **7 days**. When either runs out, test credits are used instead (node contributors
earn them, see [rules and rewards](../nodes/rules)). The website shows what is left in both windows and when they reset; every API
response carries `X-Quota-5h-Remaining`, `X-Quota-5h-Reset`, `X-Quota-7d-Remaining`, `X-Quota-7d-Reset`.

## What each plan allows {#plans}

Initial values; they may change. `GET /api/v1/usage` returns the ones that apply to you: your limits (`limits`) and the points each test
type costs per node and target (`points`).

| Plan | 5-hour quota | 7-day quota | Nodes per test | Traceroute/MTR nodes | Concurrent tests | Batch targets | Monitors / min interval / nodes each | API | History |
|---|---|---|---|---|---|---|---|---|---|
| Guest | 200 | 1,000 | 50 | 5 | 1 | no batches | no monitors | no | share links only, 30 days |
| Member | 1,000 | 6,000 | 200 | 20 | 3 | 20 | 5 / 5 min / 10 | yes | 30 days |
| Node contributor, level 1 (Bronze) | 3,000 | 20,000 | all | 50 | 5 | 50 | 20 / 1 min / 30 | yes | 90 days |
| Node contributor, level 2 (Silver) | 4,000 | 27,000 | all | 50 | 6 | 50 | 30 / 1 min / 30 | yes | 90 days |
| Node contributor, level 3 (Gold) | 6,000 | 40,000 | all | 100 | 8 | 100 | 50 / 1 min / 50 | yes | 180 days |
| Node contributor, level 4 (Platinum) | 8,000 | 55,000 | all | 100 | 10 | 100 | 80 / 1 min / 80 | yes | 180 days |
| Node contributor, level 5 (Diamond) | 12,000 | 80,000 | all | 100 | 15 | 100 | 150 / 1 min / 100 | yes | 180 days |
| Node contributor, level 6 (Master) | 16,000 | 110,000 | all | 100 | 20 | 100 | 200 / 1 min / 100 | yes | 180 days |
| Node contributor, level 7 (Grandmaster) | 24,000 | 160,000 | all | 100 | 25 | 100 | 250 / 1 min / 100 | yes | 180 days |
| Node contributor, level 8 (Legend) | 40,000 | 250,000 | all | 100 | 30 | 100 | 300 / 1 min / 100 | yes | 180 days |
| VIP 1 | 2,000 | 12,000 | 500 | 50 | 5 | 50 | 10 / 5 min / 20 | yes | 90 days |
| VIP 2 | 5,000 | 30,000 | all | 100 | 10 | 100 | 30 / 1 min / 50 | yes | 180 days |
| VIP 3 | 10,000 | 60,000 | all | 100 | 10 | 100 | 100 / 1 min / 100 | yes | 180 days |

If you qualify for several plans, each item takes the higher value.
How node contributors get to a level is on the page [Levels, medals and ranking](./levels).

**Protecting tested sites**: whoever starts the tests, one target gets at most 3,000 node tasks per minute and 600 at a time
by default; continuous PING has a lower limit.

**Different hosts and ports**: within any hour a member can test up to 200 different hosts (400 on plans with batches of 100
targets), a guest 30, and everyone at most 10 different ports of one host. `www.example.com` and
`example.com` count as one host, a host you tested within the hour counts once, and monitors do not count. A test over the limit is not
started; the message says from when it can be.

<!-- api-check: on -->
**API checks**: 3 points per node. A request that can change data goes out from at most 10 nodes and has limits of its own (see [API check](./api-check#limits)).
<!-- api-check: end -->
