# Referência da API

Gerada a partir da especificação OpenAPI. Não edite. Especificação: [openapi.yaml](https://www.cloud.me/api/v1/openapi.yaml)

OpenAPI 3.1.0 · Cloud.me Test API 1.0.0

## `GET /api/v1/account`

The signed-in user's profile; takes a newer cm_lang or cm_theme into it

Returns the signed-in user's profile. This read may write: the request's cm_lang and cm_theme cookies (the language and theme the user chose last, on this site or on bgp.cloud.me, as `&lt;choice>.&lt;Unix seconds>`) are merged into the account here. Of several cookies of the name the newest valid one is picked (a time up to a day ahead of the server's clock is valid, the first one counts at the same time). It becomes the account's language or theme first, with the cookie's time, when it is later than the account's own choice of that setting and not more than 5 minutes ahead of the server's clock, and the profile returned is the one after that write; an account that never chose a theme takes any valid cm_theme. When the one picked is more than 5 minutes ahead, nothing is merged this time and no older cookie is taken in its place. An invalid or older cookie changes nothing. The server never sets, rewrites or deletes cm_lang or cm_theme. Single sign-on being on or off makes no difference.

**Respostas**

- `200` OK
- `default` Error

## `PATCH /api/v1/account`

Change language, time zone, display name or theme

**Corpo da requisição**：`UpdateAccountRequest`

**Respostas**

- `200` OK
- `default` Error

## `GET /api/v1/account/api-keys`

List the API keys

**Respostas**

- `200` OK
- `default` Error

## `POST /api/v1/account/api-keys`

Create an API key (shown once)

**Corpo da requisição**：`CreateAPIKeyRequest`

**Respostas**

- `201` Created
- `default` Error

## `DELETE /api/v1/account/api-keys/{id}`

Revoke an API key

**Parâmetros**

| Nome | Local | Obrigatório | Descrição |
|---|---|---|---|
| `id` | path | sim |  |

**Respostas**

- `204` No Content
- `default` Error

## `GET /api/v1/account/appeals`

The caller's appeals

**Respostas**

- `200` OK
- `default` Error

## `POST /api/v1/account/appeals`

Appeal against withheld or clawed-back credits

**Corpo da requisição**：`AppealRequest`

**Respostas**

- `201` Created
- `default` Error

## `GET /api/v1/account/community/profile`

Thanks page settings

**Respostas**

- `200` OK
- `default` Error

## `PUT /api/v1/account/community/profile`

Change thanks page settings

**Corpo da requisição**：`CommunityProfile`

**Respostas**

- `200` OK
- `default` Error

## `GET /api/v1/account/connected-sites`

The sites this account signed in to through single sign-on

Each site with what it can get of the account: name and interface language always, the email address only when the user agreed to it at a sign-in, the membership tiers only when a sign-in granted them and the main site offers them. Never cached.

**Respostas**

- `200` OK
- `default` Error

## `GET /api/v1/account/credits`

Test credit balance and ledger, newest first

**Parâmetros**

| Nome | Local | Obrigatório | Descrição |
|---|---|---|---|
| `limit` | query | não |  |
| `cursor` | query | não | next_cursor of the previous page |
| `kind` | query | não |  |
| `status` | query | não |  |

**Respostas**

- `200` OK
- `default` Error

## `GET /api/v1/account/credits/export`

Export the whole test credit ledger as CSV (UTF-8 with BOM)

**Parâmetros**

| Nome | Local | Obrigatório | Descrição |
|---|---|---|---|
| `kind` | query | não |  |
| `status` | query | não |  |

**Respostas**

- `200` CSV file
- `default` Error

## `POST /api/v1/account/delete`

Delete the account (personal data is removed, tests become anonymous)

**Corpo da requisição**：`ConfirmRequest`

**Respostas**

- `204` No Content
- `default` Error

## `POST /api/v1/account/email/change`

Ask to change the email address; a confirmation link goes to the new one

**Corpo da requisição**：`ChangeEmailRequest`

**Respostas**

- `202` Accepted
- `default` Error

## `POST /api/v1/account/email/confirm`

Confirm the new email address with the emailed token

**Corpo da requisição**：`TokenRequest`

**Respostas**

- `204` No Content
- `default` Error

## `GET /api/v1/account/identities`

Sign-in methods: password, linked Google account

**Respostas**

- `200` OK
- `default` Error

## `DELETE /api/v1/account/identities/google`

Unlink the Google account (only with a password set)

**Corpo da requisição**：`ConfirmRequest`

**Respostas**

- `204` No Content
- `default` Error

## `POST /api/v1/account/identities/google/link`

Start linking a Google account

Returns Google's authorization URL; navigate the browser there. The round trip must end in this session.

**Corpo da requisição**：`GoogleLinkStartRequest`

**Respostas**

- `200` OK
- `default` Error

## `POST /api/v1/account/mfa/disable`

Turn two-step verification off

**Respostas**

- `204` No Content
- `default` Error

## `POST /api/v1/account/mfa/enable`

Turn two-step verification on and get the recovery codes

**Corpo da requisição**：`ConfirmRequest`

**Respostas**

- `200` OK
- `default` Error

## `POST /api/v1/account/node-tokens`

Get the install token of a community node

`node_limit` (409, `details.limit`): the account has as many new nodes (on trial, in a first review, in the watch after going live, plus unused install tokens) as it may have.

**Corpo da requisição**：`NodeTokenRequest`

**Respostas**

- `201` Created
- `default` Error

## `GET /api/v1/account/nodes`

The caller's nodes: status, reliability, scarcity, credits (about three hours behind), limits

**Respostas**

- `200` OK
- `default` Error

## `PATCH /api/v1/account/nodes/{id}`

Pause or resume a node, change its limits, or choose its district

**Parâmetros**

| Nome | Local | Obrigatório | Descrição |
|---|---|---|---|
| `id` | path | sim |  |

**Corpo da requisição**：`UpdateNodeRequest`

**Respostas**

- `200` OK
- `default` Error

## `GET /api/v1/account/nodes/{id}/districts`

The districts (places within the node's city) the caller may choose for its node (v1.4)

**Parâmetros**

| Nome | Local | Obrigatório | Descrição |
|---|---|---|---|
| `id` | path | sim |  |

**Respostas**

- `200` OK
- `default` Error

## `POST /api/v1/account/passkeys/register/begin`

Start adding a passkey

**Corpo da requisição**：`ConfirmRequest`

**Respostas**

- `200` OK
- `default` Error

## `POST /api/v1/account/passkeys/register/finish`

Finish adding a passkey

**Corpo da requisição**：`PasskeyFinishRequest`

**Respostas**

- `201` Created
- `default` Error

## `PATCH /api/v1/account/passkeys/{id}`

Rename a passkey

**Parâmetros**

| Nome | Local | Obrigatório | Descrição |
|---|---|---|---|
| `id` | path | sim |  |

**Corpo da requisição**：`PasskeyRenameRequest`

**Respostas**

- `200` OK
- `default` Error

## `DELETE /api/v1/account/passkeys/{id}`

Delete a passkey

**Parâmetros**

| Nome | Local | Obrigatório | Descrição |
|---|---|---|---|
| `id` | path | sim |  |

**Corpo da requisição**：`ConfirmRequest`

**Respostas**

- `204` No Content
- `default` Error

## `POST /api/v1/account/password`

Change the password

**Corpo da requisição**：`ChangePasswordRequest`

**Respostas**

- `204` No Content
- `default` Error

## `POST /api/v1/account/recovery-codes/regenerate`

Replace the recovery codes

**Respostas**

- `200` OK
- `default` Error

## `GET /api/v1/account/referral`

Invitation link

**Respostas**

- `200` OK
- `default` Error

## `POST /api/v1/account/referral/claim`

Name the inviter of this new account (within claim_days of signing up, see get-referral)

**Corpo da requisição**：`ReferralClaim`

**Respostas**

- `204` No Content
- `default` Error

## `GET /api/v1/account/security`

Passkeys, two-step verification and recovery code status

**Respostas**

- `200` OK
- `default` Error

## `GET /api/v1/account/sessions`

Recent sign-ins

**Respostas**

- `200` OK
- `default` Error

## `POST /api/v1/account/sessions/sign-out-others`

Sign out of all other devices

Ends every other session of the account and keeps the one making the request. Each ended session that had signed in to a connected site (bgp.cloud.me) gets its own back-channel logout there, so the site's session on this device is kept.

**Respostas**

- `200` OK
- `default` Error

## `GET /api/v1/alerts`

List the alerts of the caller's monitors, newest first

**Parâmetros**

| Nome | Local | Obrigatório | Descrição |
|---|---|---|---|
| `monitor_id` | query | não |  |
| `state` | query | não | Only alerts in this state; absent: both |
| `cursor` | query | não |  |
| `limit` | query | não | Page size; 0 or absent: 50, at most 200 |

**Respostas**

- `200` OK
- `default` Error

## `GET /api/v1/announcements`

Site notices in force

**Respostas**

- `200` OK
- `default` Error

## `POST /api/v1/auth/login`

Sign in with email and password

**Corpo da requisição**：`LoginRequest`

**Respostas**

- `200` OK
- `default` Error

## `POST /api/v1/auth/logout`

Sign out

**Respostas**

- `204` No Content
- `default` Error

## `POST /api/v1/auth/mfa/begin`

Start the passkey step of signing in

**Respostas**

- `200` OK
- `default` Error

## `POST /api/v1/auth/mfa/finish`

Finish the passkey step of signing in

**Corpo da requisição**：`MFAFinishRequest`

**Respostas**

- `200` OK
- `default` Error

## `POST /api/v1/auth/mfa/recovery`

Finish signing in with a recovery code

**Corpo da requisição**：`RecoveryLoginRequest`

**Respostas**

- `200` OK
- `default` Error

## `GET /api/v1/auth/oauth/google/callback`

Google sends the browser back here

Not for API clients. Always answers 302 to the page /account/oauth-result with the outcome in the fragment: result=signed_in|signed_up|mfa_pending|linked|reauthed, or error=&lt;code> and reason=&lt;reason>; return_to when known.

**Parâmetros**

| Nome | Local | Obrigatório | Descrição |
|---|---|---|---|
| `code` | query | não | Authorization code from Google |
| `state` | query | não |  |
| `error` | query | não | Set by Google when the user cancelled |

**Respostas**

- `302` Found
- `default` Error

## `POST /api/v1/auth/oauth/google/reauth`

Start re-verifying the session with the linked Google account

Returns Google's authorization URL; navigate the browser there. The round trip must end in this session and with the linked Google account; the callback then redirects to the result page with result=reauthed. Answers 409 conflict with details.reason not_linked (no Google account is linked), mfa_enabled (use a passkey) or has_password (the account has a password, and an account with a password re-verifies with it: POST /auth/reauth/password). The callback ends the same way, on the result page with error=conflict and reason=has_password, when a password was set while the browser was at Google.

**Corpo da requisição**：`GoogleReauthStartRequest`

**Respostas**

- `200` OK
- `default` Error

## `POST /api/v1/auth/oauth/google/start`

Start signing in (or up) with Google

Returns Google's authorization URL; navigate the browser there. Sets a cookie that binds the round trip (10 minutes) to this browser.

**Corpo da requisição**：`GoogleLoginStartRequest`

**Respostas**

- `200` OK
- `default` Error

## `POST /api/v1/auth/password/forgot`

Email a password reset link

**Corpo da requisição**：`ForgotPasswordRequest`

**Respostas**

- `202` Accepted
- `default` Error

## `POST /api/v1/auth/password/reset`

Set a new password with the emailed token

**Corpo da requisição**：`ResetPasswordRequest`

**Respostas**

- `204` No Content
- `default` Error

## `POST /api/v1/auth/reauth/begin`

Start a passkey re-verification for sensitive actions

**Respostas**

- `200` OK
- `default` Error

## `POST /api/v1/auth/reauth/email/begin`

Email a re-verification code (accounts without a password or two-step verification)

Answer to reauth_required with details.method = email. The 6-digit code works for 10 minutes, once, with at most 5 attempts, in this session only.

**Respostas**

- `200` OK
- `default` Error

## `POST /api/v1/auth/reauth/email/finish`

Finish the emailed re-verification (valid for 5 minutes)

**Corpo da requisição**：`ReauthCodeRequest`

**Respostas**

- `200` OK
- `default` Error

## `POST /api/v1/auth/reauth/finish`

Finish the passkey re-verification (valid for 5 minutes)

**Corpo da requisição**：`MFAFinishRequest`

**Respostas**

- `200` OK
- `default` Error

## `POST /api/v1/auth/reauth/password`

Re-verify the session with the account password

For accounts with a password and without two-step verification. Updates the session in place: the same session cookie keeps working. Answers 409 conflict with details.reason mfa_enabled (use a passkey: POST /auth/reauth/begin) or no_password (use Google: POST /auth/oauth/google/reauth). Every attempt, right or wrong, counts against the same per-session limit as the password of any sensitive action.

**Corpo da requisição**：`ReauthPasswordRequest`

**Respostas**

- `200` OK
- `default` Error

## `POST /api/v1/auth/register`

Create an account and send the verification email

**Corpo da requisição**：`RegisterRequest`

**Respostas**

- `202` Accepted
- `default` Error

## `POST /api/v1/auth/resend-verification`

Send the verification email again

**Respostas**

- `202` Accepted
- `default` Error

## `POST /api/v1/auth/verify-email`

Confirm the email address with the emailed token

**Corpo da requisição**：`TokenRequest`

**Respostas**

- `204` No Content
- `default` Error

## `POST /api/v1/ban-appeals`

File a banned account's appeal (the token is used up; rate_limited during the cooldown after a rejection)

**Corpo da requisição**：`BanAppealRequest`

**Respostas**

- `201` Created
- `default` Error

## `POST /api/v1/ban-appeals/link`

Mail a banned account a new appeal link (always 204)

**Corpo da requisição**：`AppealLinkRequest`

**Respostas**

- `204` No Content
- `default` Error

## `POST /api/v1/ban-appeals/status`

State of a banned account's appeal (token of the emailed link; a used one still works until it expires)

**Corpo da requisição**：`BanAppealStatusRequest`

**Respostas**

- `200` OK
- `default` Error

## `GET /api/v1/channels`

List notification channels

**Respostas**

- `200` OK
- `default` Error

## `POST /api/v1/channels`

Add a notification channel

**Corpo da requisição**：`ChannelRequest`

**Respostas**

- `201` Created
- `default` Error

## `PATCH /api/v1/channels/{id}`

Change a notification channel

**Parâmetros**

| Nome | Local | Obrigatório | Descrição |
|---|---|---|---|
| `id` | path | sim |  |

**Corpo da requisição**：`ChannelUpdate`

**Respostas**

- `200` OK
- `default` Error

## `DELETE /api/v1/channels/{id}`

Delete a notification channel

**Parâmetros**

| Nome | Local | Obrigatório | Descrição |
|---|---|---|---|
| `id` | path | sim |  |

**Respostas**

- `204` No Content
- `default` Error

## `POST /api/v1/channels/{id}/test`

Send a test notification

**Parâmetros**

| Nome | Local | Obrigatório | Descrição |
|---|---|---|---|
| `id` | path | sim |  |

**Respostas**

- `200` OK
- `default` Error

## `POST /api/v1/channels/{id}/verification`

Email a new verification code to an email channel

**Parâmetros**

| Nome | Local | Obrigatório | Descrição |
|---|---|---|---|
| `id` | path | sim |  |

**Respostas**

- `202` Accepted
- `default` Error

## `POST /api/v1/channels/{id}/verify`

Verify an email channel with its code

**Parâmetros**

| Nome | Local | Obrigatório | Descrição |
|---|---|---|---|
| `id` | path | sim |  |

**Corpo da requisição**：`ChannelVerifyRequest`

**Respostas**

- `200` OK
- `default` Error

## `GET /api/v1/community/gaps`

Gap heat map: scarcity coefficient of every location; top lists the ten scarcest

**Respostas**

- `200` OK
- `default` Error

## `GET /api/v1/community/gaps/{key}/history`

Hourly scarcity coefficient of one location over 30 days

The key is a location_key of the gap table (GET /community/gaps) under the current rules: CN-GD, HK, US|5368361, IN-MH, IN|0 (URL-encode the bar: US%7C5368361). A key of an earlier version is answered as follows.

- A mainland key with an operator, a province or CN, a bar and one of telecom, unicom, mobile, cbn, cernet, bgp, other (CN-GD|telecom, CN|other), is folded to its province (CN-GD, CN); the location_key of the answer is the folded key.
- A city key of a country or region priced by subdivision (IN|1275339, ZA|7302797) answers 400 invalid_request, with details.field key and, when it is known, details.use: the key to ask for instead (IN-MH). It comes from the nodes in that city, or else from the place data of the city; without either, details has no use.
- Any other key answers 400. A key of the current rules that nobody tracks answers 200 with no points.

Before the hour the current rules took over, the curve of a key only the current rules write (CN-GD, IN-MH) is a merged estimate: seeds, the largest published value of the keys it takes over, not a value that was published then. The curve of a key both versions write (HK, US|5368361, IN|0) before that hour is the earlier release's own published values.

**Parâmetros**

| Nome | Local | Obrigatório | Descrição |
|---|---|---|---|
| `key` | path | sim | Location key of the current rules, URL-encoded (CN-GD, IN-MH, US%7C5368361); a mainland key of an earlier version (CN-GD%7Ctelecom) is folded to its province |

**Respostas**

- `200` OK
- `default` Error

## `GET /api/v1/community/reports`

Months with a community report

**Respostas**

- `200` OK
- `default` Error

## `GET /api/v1/community/reports/{month}`

Monthly community report

**Parâmetros**

| Nome | Local | Obrigatório | Descrição |
|---|---|---|---|
| `month` | path | sim |  |

**Respostas**

- `200` OK
- `default` Error

## `GET /api/v1/community/thanks`

Thanks page

**Respostas**

- `200` OK
- `default` Error

## `POST /api/v1/csp-report`

Report Content-Security-Policy violations (sent by browsers)

Browsers send these reports on their own when the policy of a www.cloud.me page blocks something (`report-uri`: one `application/csp-report` object; `report-to`: an `application/reports+json` list, of which `csp-violation` reports count). Each report is counted by its directive and the kind of address it blocked (inline, eval, this site, Cloudflare, a browser extension, another site, ...); nothing else of it is kept. At most 16 KiB and 20 reports a request, 60 requests a minute per address.

**Respostas**

- `204` No Content
- `default` Error

## `GET /api/v1/encdns/resolvers`

Public resolver presets of the encrypted DNS tests

Well-known public resolvers with their DoH URL (a `doh` target) and DoT host (a `dot` target), in display order. Any other resolver can be tested as well; a private one (an account's DoH URL or DoT host) runs on official nodes only.

**Respostas**

- `200` OK
- `default` Error

## `GET /api/v1/monitors`

List the caller's monitors and free allowance

**Parâmetros**

| Nome | Local | Obrigatório | Descrição |
|---|---|---|---|
| `cursor` | query | não |  |
| `limit` | query | não |  |

**Respostas**

- `200` OK
- `default` Error

## `POST /api/v1/monitors`

Create a monitor

**Corpo da requisição**：`MonitorRequest`

**Respostas**

- `201` Created
- `default` Error

## `GET /api/v1/monitors/{id}`

Get a monitor

**Parâmetros**

| Nome | Local | Obrigatório | Descrição |
|---|---|---|---|
| `id` | path | sim |  |

**Respostas**

- `200` OK
- `default` Error

## `PUT /api/v1/monitors/{id}`

Replace a monitor's definition (enabled absent keeps the current value; true also resumes a paused monitor)

**Parâmetros**

| Nome | Local | Obrigatório | Descrição |
|---|---|---|---|
| `id` | path | sim |  |

**Corpo da requisição**：`MonitorRequest`

**Respostas**

- `200` OK
- `default` Error

## `DELETE /api/v1/monitors/{id}`

Delete a monitor

**Parâmetros**

| Nome | Local | Obrigatório | Descrição |
|---|---|---|---|
| `id` | path | sim |  |

**Respostas**

- `204` No Content
- `default` Error

## `POST /api/v1/monitors/{id}/cert-baseline`

Accept the certificate keys a tls monitor's nodes see now: the cert_changed alert closes and the baseline is learned anew

The open cert_changed alert closes without a notice (details.closed baseline_accepted), the baseline is cleared and learned again from the next runs (at least 3 runs and 1 hour), and runs already claimed no longer count for the rule. Paused and disabled monitors can do it too. 409 conflict with details.reason no_cert_changed_rule when the monitor has no cert_changed rule.

**Parâmetros**

| Nome | Local | Obrigatório | Descrição |
|---|---|---|---|
| `id` | path | sim |  |

**Respostas**

- `204` No Content
- `default` Error

## `POST /api/v1/monitors/{id}/maintenance-windows`

Add a maintenance window (no alerts during it)

**Parâmetros**

| Nome | Local | Obrigatório | Descrição |
|---|---|---|---|
| `id` | path | sim |  |

**Corpo da requisição**：`MaintenanceWindowRequest`

**Respostas**

- `201` Created
- `default` Error

## `DELETE /api/v1/monitors/{id}/maintenance-windows/{window_id}`

Delete a maintenance window

**Parâmetros**

| Nome | Local | Obrigatório | Descrição |
|---|---|---|---|
| `id` | path | sim |  |
| `window_id` | path | sim |  |

**Respostas**

- `204` No Content
- `default` Error

## `GET /api/v1/monitors/{id}/runs`

List a monitor's runs, newest first (8 days)

**Parâmetros**

| Nome | Local | Obrigatório | Descrição |
|---|---|---|---|
| `id` | path | sim |  |
| `before` | query | não | next_cursor of the previous page |
| `limit` | query | não |  |

**Respostas**

- `200` OK
- `default` Error

## `GET /api/v1/monitors/{id}/stats`

Availability and latency chart of a monitor

**Parâmetros**

| Nome | Local | Obrigatório | Descrição |
|---|---|---|---|
| `id` | path | sim |  |
| `from` | query | não | RFC 3339, from 0001-01-01T00:00:00Z to 9999-12-31T23:59:59Z (outside that 400 invalid_request with details.field query.from, since v1.5); default 24 hours before to (0001-01-01T00:00:00Z is the same as leaving it out); at most 13 months ago (earlier is moved up) |
| `to` | query | não | RFC 3339, from 0001-01-01T00:00:00Z to 9999-12-31T23:59:59Z (outside that 400 invalid_request with details.field query.to, since v1.5); default now (0001-01-01T00:00:00Z is the same as leaving it out), and a later time is now. A from not before to (after these defaults): 400 invalid_request with details.field query.to (before v1.5 it named from) |

**Respostas**

- `200` OK
- `default` Error

## `GET /api/v1/monitors/{id}/tls-certs`

The certificates a tls monitor's nodes got, and its cert_changed baseline

At most 100, newest first, keys and validity only (the names are on a run's page). current: seen by the newest run that recorded certificates; as_of, expires_at and days_left come from those and are absent without any. Test IDs of runs older than 30 days are left out. Other kinds: no certificates. baseline is present when the monitor has a cert_changed rule.

**Parâmetros**

| Nome | Local | Obrigatório | Descrição |
|---|---|---|---|
| `id` | path | sim |  |

**Respostas**

- `200` OK
- `default` Error

## `GET /api/v1/nodes`

List public nodes (no IP addresses)

**Respostas**

- `200` OK
- `default` Error

## `POST /api/v1/optout`

Ask for a site not to be tested

**Corpo da requisição**：`OptOutRequest`

**Respostas**

- `201` Created
- `default` Error

## `POST /api/v1/optout/verify`

Check the ownership proof of an opt-out request

**Corpo da requisição**：`OptOutVerify`

**Respostas**

- `200` OK
- `default` Error

## `GET /api/v1/site`

Public site settings for the web UI (default theme, Turnstile site key)

**Respostas**

- `200` OK
- `default` Error

## `GET /api/v1/sso/pending`

The sign-in request of a site that waits in this browser

A site (bgp.cloud.me) sent the browser here to sign in. The browser's cookie of that request names it: the answer says which site and which page the request was sent to, so that the sign-in pages can show where the user is going. 404 not_found when no request waits (none was made, it was finished or cancelled, or its 30 minutes are over). Never cached; no cookie is written or removed.

**Respostas**

- `200` OK
- `default` Error

## `GET /api/v1/tests`

List the caller's tests (history)

**Parâmetros**

| Nome | Local | Obrigatório | Descrição |
|---|---|---|---|
| `kind` | query | não |  |
| `target` | query | não | Part of a target (see target_match), as the targets read in the list: query values and fragments are *** there (since v1.5), so a search finds parameter names, paths and hosts but never a hidden value |
| `target_match` | query | não | How target matches the targets as they read (query values and fragments ***): substring (default): anywhere in any target; prefix: the start of the first target, case-insensitive; exact: the whole first target, case-insensitive. Without from, substring and prefix searches cover only the last 90 days (target_window_from says so), and so does an exact search with a ? or #; any other exact search covers the whole history. To search the whole history, pass an early from other than 0001-01-01T00:00:00Z (which counts as no from), such as 0001-01-01T00:00:01Z |
| `from` | query | não | Created at or after (RFC 3339), from 0001-01-01T00:00:00Z to 9999-12-31T23:59:59Z; outside that 400 invalid_request with details.field query.from (since v1.5). A from after to (or equal to it) is an empty list, not an error. 0001-01-01T00:00:00Z is the same as leaving it out: a substring or prefix search of target (or an exact one with a ? or #) then covers only the last 90 days; for the whole history pass an early non-zero time such as 0001-01-01T00:00:01Z |
| `to` | query | não | Created before (RFC 3339), from 0001-01-01T00:00:00Z to 9999-12-31T23:59:59Z; outside that 400 invalid_request with details.field query.to (since v1.5). A to before from (or equal to it) is an empty list, not an error. 0001-01-01T00:00:00Z is the same as leaving it out |
| `cursor` | query | não | next_cursor of the previous page |
| `limit` | query | não | 0 = 20 |
| `monitor_id` | query | não | Only the runs of this monitor; without it monitor runs are not listed |

**Respostas**

- `200` OK
- `default` Error

## `POST /api/v1/tests`

Start a test

Nodes that are offline, paused, over a traffic limit or unable to run the test are left out, and so are nodes without room for the test's tasks under their concurrency limit (16 tasks at once on a server, 4 on a router, or less if the host set it lower). Named nodes that are left out are skipped; the test runs on the rest.

- `no_nodes_available` (503): no online node matches the selection.
- `nodes_busy` (503): nodes match, but every one of them is at its concurrency limit right now. Try again after `details.retry_after_sec` seconds, also sent as `Retry-After`.

A continuous ping or TCPing test holds one task per node on its target for the whole run, with no exception for a test alone there: one that needs more than its target takes (the target's concurrency limit, or a per-minute limit some sites ask for) is refused at once with 422 `too_many_nodes`, `details.reason` `stream_nodes_over_target_limit` and `details.max` the nodes it takes (since v1.5; before, `target_rate_limited` on every attempt). Choose at most that many nodes.

A local name (a single label, or a name under a local-use suffix such as .lan, .local or .home.arpa) is refused in every kind, as a target or as a name in params: 422 `target_forbidden`, `details.reason` `local_name`, `details.field` the field it is in. An http or cdn test with `params.resolve_ip` may name a local host: the node connects to that address without resolving the name. Since v1.5; before, dns, hijack, tls, the encrypted DNS kinds and dnscompare answered 400 `invalid_request` for such names.

The center keeps count of the tasks every node runs, but its three regions and its monitor runs (four senders) see each other's newest tasks only with the node's next report, at most 25 seconds later. When several of them fill the same node in that time it may get up to 3 x its limit more tasks than it takes; the node then refuses them (`node_busy`). Such tasks are sent again only while the operators have this turned on (it is off by default); then, in a paid random pick where each node runs one task, such a task goes once to another matching node with room (never a node known to be the requester's own) while its deadline allows; otherwise, and for tests on named nodes or one's own, it goes once more to the same node when that node's next report shows room. A task goes out at most three times in all. Only a task that runs is charged; one still refused ends `rejected` with code `node_busy` and is not charged. Within each location's share a random pick takes nodes whose own limit is below the tasks the test sends each node at once (a router takes 4; an IPv6 readiness check sends up to about 16) only after the nodes that take them all; such a node, picked or named, runs what fits and refuses the rest the same way.

**Corpo da requisição**：`CreateTestRequest`

**Respostas**

- `201` Created
- `503` `no_nodes_available`, `nodes_busy` (with `Retry-After`), `maintenance` (with `Retry-After` when the wait is known) or `not_open`
- `default` Error

## `GET /api/v1/tests/{id}`

Get a test and its results

**Parâmetros**

| Nome | Local | Obrigatório | Descrição |
|---|---|---|---|
| `id` | path | sim |  |
| `offset` | query | não | Results to skip |
| `limit` | query | não | Results per page; 0 = 1000 |

**Respostas**

- `200` OK
- `default` Error

## `PATCH /api/v1/tests/{id}`

Share or unshare a test

**Parâmetros**

| Nome | Local | Obrigatório | Descrição |
|---|---|---|---|
| `id` | path | sim |  |

**Corpo da requisição**：`UpdateTestRequest`

**Respostas**

- `200` OK
- `default` Error

## `POST /api/v1/tests/{id}/cancel`

Stop a running test

**Parâmetros**

| Nome | Local | Obrigatório | Descrição |
|---|---|---|---|
| `id` | path | sim |  |

**Respostas**

- `204` No Content
- `default` Error

## `GET /api/v1/tests/{id}/events`

Stream test events (SSE): replays persisted results, then live events

Server-sent events of one test. Anyone with the test ID may read it.

Every connection, with or without Last-Event-ID, first replays all persisted results, one event per task_id (the same entries get-test shows), then forwards live events until the test is done. Event names: `ack`, `progress`, `result`, `node_timeout`, `done`, `error`.
- `result` and `node_timeout` carry their task_id as the SSE event id; `ack` and `progress` are live only and never replayed.
- Clients de-duplicate by task_id, and a later event for the same task_id wins: a `result` replaces an earlier `node_timeout` placeholder of that task_id (for example the center's outcome, replayed after a reconnect); a `node_timeout` never replaces a result.
- `done` carries the test summary; the stream ends after it.
- `error` carries an Error body and is sent once, before the stream closes, when it cannot start or continue. Branch on its `code` only: not_found, forbidden and unauthorized are final; any other code (rate_limited with details.retry_after_sec, not_implemented, internal) means reconnect with back-off.
- A comment line (": keep-alive") is sent at least every 15 seconds.
- Node addresses are removed from live frames as from stored results.
- Targets and the URLs of HTTP results read as get-test has them: each query value and the fragment are `***` (since v1.5).

**Parâmetros**

| Nome | Local | Obrigatório | Descrição |
|---|---|---|---|
| `id` | path | sim |  |
| `Last-Event-ID` | header | não | Accepted on reconnect; every connection replays all persisted results, de-duplicate them by task_id |

**Respostas**

- `200` OK
- `default` Error

## `GET /api/v1/tests/{id}/export`

Export a test's results (CSV for Excel, or JSON)

Anyone with the test ID may export it, like get-test. CSV (the default) is UTF-8 with a byte order mark, so Excel opens it directly; it is streamed, so a test of any size can be exported, one row per result, node names in `lang`. A text cell that a spreadsheet could take as a formula starts with a quote. JSON is the same document as get-test with every result in `results`; a test with more than 20000 results or 100000 route hops answers `export_too_large` (413), export it as CSV instead. Each caller may export 10 times a minute (`rate_limited`); a server that is already streaming several CSV exports also answers `rate_limited` (see `retry_after_sec`). A client must keep reading: a download that stalls for 10 seconds is cut off, and a CSV the server cannot finish after it has started is cut off too (the connection is closed without the end of the body), so check that the download completed. Targets (the CSV's target and resolver columns too) and the URLs of HTTP results read as get-test has them: each query value and the fragment are `***` (since v1.5); the center keeps the originals to run the test. Never indexed (`X-Robots-Tag: noindex`).

**Parâmetros**

| Nome | Local | Obrigatório | Descrição |
|---|---|---|---|
| `id` | path | sim |  |
| `format` | query | não |  |
| `lang` | query | não | Language of node names (CSV) |

**Respostas**

- `200` CSV (UTF-8 with BOM, streamed) or JSON (the test detail with every result; at most 20000 results, else export_too_large)
- `default` Error

## `GET /api/v1/usage`

Quota usage of the caller: two windows and, for members, test credits

**Respostas**

- `200` OK
- `default` Error
