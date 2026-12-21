# Public iPhone beta waitlist · backend operations

**Owner review only.** No approval, credentials, activation or live test is implied by this change.
The web switch and the API mode are independent. Changing a site variable cannot start API delivery.
Migration 0118 adds isolated storage. The default revision has no signup, confirmation or mail.
Expiry and withdrawal remain available even with no mail configuration.

## Before collection

1. Obtain owner approval of the bilingual notice `wl-2026-12-21`, form, both emails, recipients,
   processors, retention and launch date. Check provider log retention and the actual database backup policy.
   Do not use the app consent or change its privacy version.
2. Follow [mail provisioning](WAITLIST-MAIL.md) and [deployment preflight](WAITLIST-DEPLOY.md).
   Pin Secret Manager versions for `WAITLIST_TENANT_ID`, `WAITLIST_CLIENT_ID`, `WAITLIST_CLIENT_SECRET`
   and `WAITLIST_SENDER_OBJECT_ID` to the API only in `collect` and `launch`. The sender ID must match
   the Exchange scope's shared mailbox `ExternalDirectoryObjectId`. Keep the enterprise application
   object ID separate. Keep values out of the web build, shell history,
   logs and source control. The default manifest requires none of them. A missing referenced secret
   can block a Cloud Run revision before Go starts. Verify access before adding pins.
3. Ship approved revisions through the existing reviewed main deployment workflow only. Verify migration
   0118 and a healthy API tick before collecting. Enable `collect` on the API first. Confirm the serving
   revision and mode before enabling the separate site build switch. Do not mix collecting and launching
   revisions. Stop collection on the site and drain stale API revisions before launch.
4. The checked-in HTTPS URL map in `infra/gcp/edge.tf` routes all paths on `api.ryftlab.de` to the API.
   The public mux registers the exact paths outside `/v1`. Existing Cloud Armor and service limits apply.
   No path rewrite, CORS relaxation, WAF exception, login, account, app token or cookie is needed.
   With owner authorization, validate the deployed edge using the non-delivering checks below before
   exposing the form. A private service URL does not verify public host routing.

## API controls

| `WAITLIST_MODE` | Behavior |
| --- | --- |
| Unset, `off`, `cleanup`, unknown mode or invalid mail configuration | Only removal and scheduled purge. No signup or confirmation route. |
| `collect` with provisioned mail | Accept signup, send confirmation, accept confirmation and withdrawal, purge expired entries. |
| `launch` with provisioned mail and valid link | Close signup, honor still-valid confirmation and removal links, dispatch confirmed entries and purge. An invalid link falls back to cleanup. |

- Both sending modes require a nonzero sender GUID in 8-4-4-4-12 hexadecimal form, either case,
  without whitespace and distinct from the tenant and client IDs. Missing or malformed values
  leave only withdrawal and purge enabled. Verify the mailbox during provisioning because the API
  performs no directory lookup.
- Launch requires a separate owner decision after verifying the public beta is open and its TestFlight invite works.
  Set `WAITLIST_TESTFLIGHT_URL` to the same public link as the site. Its exact form is
  `https://testflight.apple.com/join/` followed by 1–64 ASCII letters or digits. No port, query, fragment,
  extra slash or user information. Neither a link alone nor the web beta flag triggers delivery.
- First launch reservation permanently closes database admission, including an empty queue or exhausted
  mail budget. Switching to `collect` later cannot re-enroll recipients. Never reset that marker or
  replay a restored campaign. Pause by turning off the web form and rolling the API to `cleanup` or
  `off`. Drain old revisions. A request already handed off cannot be recalled.
- The API tick runs every 15 minutes. Its separate purge step runs before external provider work and
  needs no mail credentials. Launch uses the remaining budget after app jobs, at most 12 seconds and
  12 attempts per tick. The theoretical maximum is 48 recipients per hour at normal tick cadence.
  Allow for slower delivery, outages and confirmations still pending. Stop introducing new addresses
  early enough for the final 24-hour confirmation window and the remaining queue.

## Protocol and retention

- Only `POST /waitlist/subscribe` from `https://ryftlab.de`. A native UTF-8 URL-encoded body of
  at most 2 KiB contains one ASCII mailbox, `locale=en` or `de`, `notice=wl-2026-12-21` and optionally
  empty `website`. No query. A filled trap triggers no mail. The site must send the origin.
- `GET /waitlist/confirm?lang=de` and `GET /waitlist/remove?lang=en` illustrate the only query key.
  Either language works on either page. The email appends an independent random 256-bit capability
  after `#`. A CSP-hashed script removes the fragment from history and fills a hidden field.
  GET and HEAD never inspect or change a row. A button submits only `token` to the same path by POST
  with exact origin `https://api.ryftlab.de`. The two form pages use `strict-origin` to preserve the
  browser Origin header. Result pages use `no-referrer`. All are non-cacheable. No address or token
  belongs in a path or query.
- Only `ryft_api` has runtime access to the private RLS tables. The lowercase mailbox is the unique
  key. The entry records purpose, notice, language, request and confirmation times, SHA-256 token
  digests and transient dispatch timestamps. No IP, account key, raw capability, analytics event or
  health data is stored in this list. Existing edge infrastructure can retain technical request logs
  including IPs on denials, preview matches or server errors. Keep request bodies, SQL parameters and
  provider responses out of diagnostics.
- New requests, duplicates, filled traps and confirmation provider failures share an HTTP 200 page
  and a 1.5-second response floor. Slow external calls can still affect latency. A fixed warning reports
  failed confirmation submissions without recipient or error data. No automatic resend. Duplicates
  cannot change the mailbox, language, original links or expiry. Check spam, then try a fresh signup
  after 24 hours plus the next purge interval if collection is still open. A shared database budget
  admits at most 12 new mail reservations per one-minute window across instances. A busy signup
  returns 429 with `Retry-After: 60`. Storage errors return 503 with retry guidance.
- Unconfirmed entries expire at 24 hours. Successful confirmation consumes its own digest only.
  All eligibility ends at **2027-01-19 00:00 UTC** (01:00 CET), even during OAuth. No extension.
  The next successful purge removes expired rows. Withdrawal deletes the matching row immediately.
  Support requests require verification of mailbox control and an authorized operator using a bound
  parameter against the exact canonical address. Never include a mailbox in SQL text or logs. Keep
  app accounts and other data untouched.

## Dispatch and incident handling

Each launch attempt first commits a claim. A second transaction locks the recipient and rechecks
existence and the clock before handoff. A withdrawal that wins this lock prevents dispatch. The
send holds only that recipient lock and shares an eight-second maximum across OAuth and Graph,
bounded by the campaign cutoff and remaining tick time. Graph acceptance does not guarantee delivery.

- Success or any ambiguous submission outcome deletes the entry. This includes a timeout or non-202
  response after starting the Graph request. A lost commit or process exit leaves either no row or a
  durable claim that cannot be retried. Purge removes abandoned claims after 15 minutes. A crash
  before handoff can therefore cost a delivery. Never replay a claim or restore recipients to recover it.
- Only a direct `waitlistmail.Retryable` result proving no submission began permits another attempt.
  The claim is released with a one-hour cooldown. The next eligible tick checks consent and cutoff
  again. A failure stops this batch. Investigate fixed API warnings and the `waitlist launch` and
  `waitlist purge` tick errors. Pause on recurring failures and check provisioning, grants and provider
  health without collecting addresses or request payloads.
- Monitor aggregate counts with an authorized read-only session. After the cutoff, verify zero rows.
  If cleanup stalls, restore the tick and database access on a revision containing 0118 support with
  mail off. Keep the purge running until empty. Follow the mail guide to retire access. No rollback to
  a pre-waitlist binary while entries remain.

```sql
SELECT count(*) AS total,
       count(*) FILTER (WHERE confirmed_at IS NULL) AS pending,
       count(*) FILTER (WHERE claimed_at IS NOT NULL) AS claimed,
       count(*) FILTER (WHERE retry_at > now()) AS cooling_down
FROM ryft_waitlist.entries;
```

## Verification

Run from `backend/` with cached dependencies and `RYFT_TEST_POSTGRES_URL` pointing **only** to a
disposable local PostgreSQL 17 cluster. Tests create isolated databases and use synthetic mailboxes
and fake mail. No cloud calls are required.

```sh
GOPROXY=off go test -race -count=1 -run '^TestWaitlist' ./internal/db ./internal/store ./cmd/api
GOPROXY=off go test -race -count=1 ./internal/waitlistmail
```

In an isolated browser rehearsal intercept all network traffic. Verify both locales, fragment removal,
no request on opening, explicit POST with the API origin, and no tracking. For an authorized future
edge check use only GET without a fragment and POST with an **empty** body. Removal GET should return
200 in all modes. Confirmation GET returns 200 with mail enabled and 404 when off. Empty signup POST
with the correct site origin returns 400 with mail enabled and 404 when off. A missing or foreign
origin returns 403 on enabled POST routes. Stop if redirects, policy violations or missing origins
appear. Do not submit a real address or weaken origin validation.
