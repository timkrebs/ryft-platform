## D464 — Journal and behavior writes need the health-data consent; both sync paths share one limit (2026-12-23)

**What.** From the 23 Dec security audit (read at `main` `c7d795fd`):

1. `PUT /v1/journal/{day}`, `PATCH /v1/behaviors` and `POST /v1/behaviors` go through `writeConsent`, the gate
   of the recovery (D300) and Train (D338) writes: without a current consent to the policy in force (never given,
   withdrawn, or to an older version) they answer `403 consent_required` before the body is read and store
   nothing. `CONSENT_ENFORCE=warn` acts as `on`; `off` serves. In the store each write first runs `lockGrant`
   in its transaction (`PutJournalDayUnder`, `SetBehaviorsEnabledUnder`, `SaveCustomBehaviorUnder`): the apply
   lock RevokeConsent takes, then the admitting grant checked again. So a write admitted before a withdrawal
   that commits after it stores nothing and answers the same 403.
2. `POST /v1/wearables/healthkit/sync` (the alias of `POST /v1/sync`, same handler) is the `sync` class of the
   per-user limit and shares the `/v1/sync` bucket. It was the default class, 10 a second, a way around the
   sync budget of 2 a second.

**Why.** Journal answers (alcohol, caffeine, illness), which behaviors a user tracks and a custom behavior's
name are health data. Every other health write needed the consent in force, and these three did not, so an
account that never consented, or withdrew, could still write a journal. Reads (`GET /v1/journal/{day}`,
`GET /v1/behaviors`, `GET /v1/behaviors/impact`) and `DELETE /v1/behaviors/{id}` stay open: seeing and
removing one's own data needs no consent.

**The app (checked first).** `docs/API.md` puts the consent step in onboarding before the journal, and the
app's `main` (`6c06bf8d`, read only) sends these writes once, online only, with no outbox
(`JournalStore.save`, `SettingsWrite`). A `403` shows the sheet's error with the answers still on it, or turns
the switch back, and `ConsentState` records the `consent_required` refusal, which brings back the consent step.
So no write is queued, retried or lost on the phone. A refused save is not sent again after a later grant;
the user saves again. No app change.

**The code comes from #435 and #437.** Those drafts (17 Dec) built the same gate on top of #432 (the
automatic erasure after a withdrawal, D442, still waiting on the privacy chain). Their handler, store and test
changes need nothing from #432: `lockGrant`, `recoveryGrant` and `recoveryConsentChanged` are on `main`. So
this PR carries them from `main`, with their comments rewritten not to cite the erasure. It adds a test for an
account that never consented. Once this PR merges, #435 and #437 are redundant. #432's comment in
`erase_health.go` that calls a journal save "not stopped" is then out of date and changes when #432 merges.

**Not changed.** No other route, no flag, config, migration, privacy text or policy version. The 403 is the
existing code, so the change is additive and the Swift mirror needs nothing.
