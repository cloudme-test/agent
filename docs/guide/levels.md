# Levels, medals and ranking

The more your nodes contribute, the higher your level as a node contributor. There are eight levels; medals and a public ranking come with them.
The page [Contributor level](https://www.cloud.me/account/level) shows your level, your score and what comes next.

## The levels {#levels}

| Level | Requirement | One-time reward | Shown |
|---|---|---|---|
| Level 1 · Bronze | One node that has passed its watch, online at least 90% of the last 7 days | — | You can join the community ranking |
| Level 2 · Silver | Score 60 | 500 test credits | — |
| Level 3 · Gold | Score 150 | 1,500 test credits | A personal link in the ranking |
| Level 4 · Platinum | Score 400 | 4,000 test credits | Your nickname can appear on the home page, higher levels first |
| Level 5 · Diamond | Score 1,000 | 10,000 test credits | A style of its own in the ranking |
| Level 6 · Master | Score 2,000 | 20,000 test credits | Your link on your nickname when the home page shows it |
| Level 7 · Grandmaster | Score 4,000 | 40,000 test credits | Thanks on the “About us” page |
| Level 8 · Legend | Score 8,000 | 80,000 test credits | Your nickname in the hall of fame, also after a lower level |

What each level gives in allowance, tests and monitors is in the [usage rules](./limits).

The reward is paid the first time you reach a level, for every level you pass, and expires after 180 days like other test credits. What is shown requires
you to take part in the ranking (see below). When your level goes down, it follows the lower level; only a place in the hall of fame stays.

## How the score is worked out {#score}

**The score** is what your nodes add up to over the last 30 days. A node's score is its days online that count, divided by 90% (at most 30),
times the factor of its type. 27 days online are therefore enough for the full score, and a restart now and then costs nothing.

| Type of node | Factor | Full score |
|---|---|---|
| Data center | 1 | 30 |
| Home broadband | 1.5 | 45 |
| Mobile network | 2 | 60 |

A phone moves between Wi-Fi and mobile data: every hour counts by the network the phone was on.

**What does not count**:

- Hours with a reliability below 80, and hours whose credits are withheld or were taken back.
- The watch of a new node. Once it has passed, its hours are added.
- On each day, more than 2 data center nodes of the same network (AS number) in the same country, and more than 2 nodes of the same subnet
  (IPv4 /24, IPv6 /48). The ones with the highest scores that day count.
- A day of a node whose subnet (IPv4 /24, IPv6 /48) counted for another account in the 90 days before. Two accounts on one subnet: it stays with
  the one that counted first. So nodes that you install again under another account begin to count there after 90 days.
  Mobile networks are left out, because a carrier puts strangers behind the same addresses. A phone on Wi-Fi is on the network of that Wi-Fi.

A node you removed still counts for the days it was online within the 30 days. How much a place lacks nodes and the IPv6 bonus matter for
credits only, not for the score.

The rule about other accounts is for the score only and does not change the credits a node earns. If you took over somebody else's node, or your server is in a data center where a stranger's
node is on the same subnet, write to us through the [contact page](https://www.cloud.me/contact) and we will look at it.

**Up and down**: the level is worked out once a day (UTC). As soon as your score is enough for a higher level, the next check gives it to you,
several levels at once if the score allows. When your score is too low for your level, you get an email on the first day; after 7 days in a row
you go down one level.

## Medals {#medals}

| Medal | What it is for | Grades |
|---|---|---|
| Steady | Days in a row with a contribution | 30 days · 100 days · 1 year · 3 years |
| Perfect month | Whole months online | 1 month · 3 months · 12 months |
| Footprint | Countries and regions with nodes | 3 countries and regions · 10 countries and regions · 20 countries and regions · 50 countries and regions |
| Tests run | Tests run for others in total | 10,000 tests · 100,000 tests · 1,000,000 tests · 10,000,000 tests |
| Pioneer | Places covered where nodes were missing | 1 place · 3 places · 10 places |
| Guide | Invited hosts whose nodes qualified | 1 host · 5 hosts · 20 hosts |
| All networks | Nodes in a data center, on home broadband and on a mobile network | — |
| Dual stack | One node with both IPv4 and IPv6 | — |
| Phone node | A node running on a phone | — |
| First node | The first node began to contribute | — |
| Founding contributor | One of the first node contributors | — |
| Annual contributor | Contributed on enough days of that year | — |
| Open source | Contributed to the open-source node software | — |
| Security | Helped make the service safer | — |

Medals are worked out once a day together with the level. You keep a medal when a node goes offline or is removed; confirmed cheating takes all of them away.

- For the days in a row, a day counts when one of your nodes was online and counted for at least 12 hours. One missing day does not break the row, two in a row do.
- A month counts when one node was online and counted for 99.5% of it (UTC).
- Countries, regions and kinds of network are those of the last 30 days.
- The first 100 node contributors have a number.
- The annual medal takes 180 days of contribution in that year; for 2026, the first year, any contribution is enough.
- Administrators give the medals for open source and security, with a reason.

## The ranking {#ranking}

The page [Community contributors](https://www.cloud.me/thanks) has three boards: the last 30 days (the same score as your level), all time, and newcomers
(the first 90 days from the first contribution). Each shows up to 100 contributors. Equal scores have the same place. The boards are updated once a day.

While fewer than 5 contributors take part, the page shows them without places.

## What others see {#public}

Nothing about you is public until you choose it in the [account settings](https://www.cloud.me/account/settings):

- **Nothing**: your name appears nowhere. You alone see your place on your level page.
- **Nickname and regions**: the page thanks you by your nickname, without level, score and medals. The page for hosts also shows the places of your nodes, down to the city.
- **Join the community ranking**: nickname, level, score, place, medals and the places of your nodes, down to the city. You choose up to three medals to show beside your nickname.

From level 3 on you can add one personal link (https). It appears once an administrator has approved it, and only its domain is shown.

Your email address, your account number and IP addresses are never shown. Because both public choices show the places of your nodes, others may be able to tell which nodes in the public list are yours; if you do not want that, choose **Nothing**. You can leave the ranking at any time; it takes effect within a minute.
