# Usage rules and plans

**Points** = nodes × the test type's weight, times the number of targets for batch tests. The page shows the cost before you start.
For example, an encrypted DNS test (DoH or DoT) weighs 2: 50 nodes cost 100 points, and a batch of 3 resolvers on 50
nodes 300.

Quota comes in two windows: **5 hours** and **7 days**. When either runs out, test credits are used instead (node contributors
earn them, see [rules and rewards](../nodes/rules)). The website shows what is left in both windows and when they reset; every API
response carries `X-Quota-5h-Remaining`, `X-Quota-5h-Reset`, `X-Quota-7d-Remaining`, `X-Quota-7d-Reset`.

Initial values; they may change, the website shows the current ones.

| Plan | 5-hour quota | 7-day quota | Nodes per test | Traceroute/MTR nodes | Concurrent tests | Batch targets | Monitors / min interval / nodes each | API | History |
|---|---|---|---|---|---|---|---|---|---|
| Guest | 200 | 1,000 | 50 | 5 | 1 | no batches | no monitors | no | share links only, 30 days |
| Member | 1,000 | 6,000 | 200 | 20 | 3 | 20 | 5 / 5 min / 10 | yes | 30 days |
| Node contributor | 3,000 | 20,000 | all | 50 | 5 | 50 | 20 / 1 min / 30 | yes | 90 days |
| VIP 1 | 2,000 | 12,000 | 500 | 50 | 5 | 50 | 10 / 5 min / 20 | yes | 90 days |
| VIP 2 | 5,000 | 30,000 | all | 100 | 10 | 100 | 30 / 1 min / 50 | yes | 180 days |
| VIP 3 | 10,000 | 60,000 | all | 100 | 10 | 100 | 100 / 1 min / 100 | yes | 180 days |

If you qualify for several plans, each item takes the higher value.

**Protecting tested sites**: whoever starts the tests, one target gets at most 3,000 node tasks per minute and 600 at a time
by default; continuous PING has a lower limit.
