### Push decisions in notify

After #425 and the decision logging change ship, look for two INFO messages in notify:

- `push decision` shows the trigger, category, outcome, reason, calendar day and a list of device results in
  `apns`. A `scored` event logs the morning alert and logs a separate `REFRESH` decision when it reaches
  silent refresh delivery. `morning check` logs each candidate for its account's local today. `stale check`
  logs each stale candidate with a registered device on every tick, including outside sending hours and
  after the daily claim is taken. Expect those lines to recur on the 15-minute cadence.
- `push token dropped` shows the category, APNs environment, HTTP status and APNs reason when APNs reports
  a token gone (410, or 400 with `BadDeviceToken` or `DeviceTokenNotForTopic`). It covers standalone
  `/push/refresh` as well. If the binding was renewed, the store can keep it. Look for an existing
  `drop push token` warning when the cleanup write fails.

Both lines omit account, request, trace and device identifiers, tokens and notification content. Device
results take the form `sandbox:200`, `production:400:BadDeviceToken`, `sandbox:held` (a gate stopped the
device) or `sandbox:error` (a send error). `[]` means the attempt reached no per-device checks. An
unexpected environment is logged as `unknown`, an APNs reason outside Apple's documented codes as
`unrecognised`, and an invalid event day as `0001-01-01`. With several devices, any acceptance makes
the line `sent/accepted`. Otherwise the strongest gate wins: `push_disabled`, then `flag_unreadable`,
`no_consent`, `binding_busy`, `binding_changed`. A resend that a gate refused after APNs answered keeps
that answer in `apns` (for example `sandbox:403:ExpiredProviderToken`).

| Outcome | Meaning and what to check |
| --- | --- |
| `sent` | APNs accepted a submission. Check `apns` for the individual responses. Acceptance confirms receipt by APNs. |
| `skipped` | A gate or eligibility check ended the attempt. Use the reason to find the relevant condition. |
| `deferred` | The wait box or a later tick can pick it up. Check the next eligible attempt for the same day. |
| `failed` | A read, write or send failed, or every APNs answer refused the push. Check the reason before assuming there will be a retry. |

| Reason | Meaning and what to check |
| --- | --- |
| `accepted` | APNs accepted at least one device submission. Check for status 200. |
| `apns_unconfigured` | Notify has no APNs client. Check the key pin and the startup line `apns configured`. |
| `no_account` | Notify could no longer read the event's recipient. Check whether the account was deleted before delivery. |
| `no_device` | The recipient read found no registered push device. Check push registration and the app build's configuration. |
| `not_today` | The scored event day differs from the recipient's local today. Check event age and account time zone. |
| `muted` | The category is off in notification preferences. Check the corresponding toggle. |
| `quiet_hours` | The current time falls in quiet hours. A scored morning waits if quiet hours end today, a morning check can return on a later tick, and a stale check skips this tick. Check the local end time. |
| `outside_hours` | A tick is outside 10:00–21:00 for morning checks or 09:00–21:00 for stale checks. Check the local hour. |
| `no_score` | The daily score is missing or the morning check found the day had emptied. Check scoring and its latest write. |
| `no_recovery` | The scored event found a row with null Recovery. Check calibration and night data. |
| `already_claimed` | A sender already holds or settled the daily category claim. Check earlier decisions for that day and category. |
| `push_disabled` | The stored `push.enabled` row has `enabled: false`. Check the server kill switch (D416). |
| `flag_unreadable` | A flag read failed before delivery or while gating a device. Check Postgres availability and `push flag unavailable`. |
| `no_consent` | The current health grant could not authorize this send. Check for a withdrawal or a grant change since claim. |
| `binding_changed` | A loaded device binding no longer matches at send time. Check for re-registration or an account switch. |
| `binding_busy` | A device binding was locked, or the batch waited for a binding slot and deferred. Check database contention and APNs latency. |
| `apns_refused` | APNs answered and no device accepted. Use the status and reason to check registration, the target environment, the topic or provider credentials. |
| `apns_error` | An APNs send failed, or a retryable 429 or 5xx stopped delivery. Check APNs availability and the next retry. |
| `error` | Another delivery step failed, such as a score, claim or binding read. Check the existing notify error lines and Postgres. |

```bash
gcloud logging read 'resource.type="cloud_run_revision" AND resource.labels.service_name="notify" AND (jsonPayload.message="push decision" OR jsonPayload.message="push token dropped")' --project=ryftlab-prod --bucket=ryft-logs --location=europe-west1 --view=_AllLogs --freshness=1d --limit=50 --format='value(timestamp,jsonPayload.trigger,jsonPayload.category,jsonPayload.outcome,jsonPayload.reason,jsonPayload.day,jsonPayload.apns)'
```
