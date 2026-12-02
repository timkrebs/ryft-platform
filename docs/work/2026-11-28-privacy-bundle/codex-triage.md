# Codex adversarial review of #274 at 881d2cd: verification and triage (2026-11-29, D322; numbered D318 before the merge with main)

Codex ran read-only and could not run the Go tests. Each finding was checked against the code by
platform-lead. A = fixed in #274, B = real but outside #274, C = needs the user (conservative default
taken), R = rejected.

| # | Finding | Verified | Class | What was done |
| --- | --- | --- | --- | --- |
| 1 | Smoke fails after the traffic switch | **Confirmed.** `gate.Consented` is an exact match on the newest unrevoked consent. `smoke_auth.py require_consent`, `smoke_prod.sh` and `consent_smoke_account.sql` all say "the gate takes any unrevoked consent" and only warn. With only 2026-11-26, the post-rollout sync gets 403 and deploy.yml rolls back. The SQL never makes a version the newest, so switching back after a rollback does nothing. | A | The preflight (before the migration) and the post-rollout smoke now fail on any version mismatch. The SQL makes the given version the smoke account's only current consent, so it can switch forward and back. Tests and OPERATIONS updated. The operator sequence is in #274's body. |
| 2 | Lock-out after a rollback | **Confirmed.** `GrantConsent` inserts nothing while an unrevoked row of that version exists, and the newest (2026-11-28) still decides. The old API answers 204 and keeps answering 403 on every sync. | B, **must land and be deployed before #274** (the rollback target must contain it) | #276 (D319): a grant is a no-op only when its version is already the newest. |
| 3 | Site vs API order, and the consent UI | **Partly confirmed.** `site` and `deploy` run in parallel after `ci`. `/privacy` always shows the newest page, while the API advertises `/privacy`. A versioned page (`/privacy/<version>`) exists but is not advertised. The old app's summary omits the new types. The new processing itself is not reachable yet: `sync.fitness_types` is off, and sex/weight need the new build. | A (sequence) + B (versioned URL) + C (old-build consent) | The sequence checks the site before relying on the API, and rolls the site back with the services. Brief B-3 below. C-1 below. |
| 4 | Coaching pilot uses Apple Health weigh-ins | **Confirmed, and it predates #274.** `HealthKitBodyMassAllowed` (Nutrition pilot) stores `body_mass` under 2026-11-26, and `readWeights` feeds it into the coaching energy model. Both texts say coaching is not part of the version. #274 does not change it. | B (brief B-4) + C-2 | Not a blocker for #274. |
| 5 | A flag-off drops HealthKit history | **Confirmed in code** (`dropGated` returns 200 and counts the samples under `ignored.unknown_type`). It is pre-existing (#267). It bites only when an account is removed from `sync.fitness_types` while its app still caches `true`. | B (brief B-5) | Not before #274. **Before** anyone is turned on in `sync.fitness_types`, or the rule holds: never turn an account off. |
| 6 | Art. 6 basis, erasure after withdrawal | **Confirmed.** §5 names only Art. 9(2)(a). §8 keeps the data after withdrawal until the account is deleted, the same as in 2026-11-26. | A (Art. 6(1)(a) added; erasure on request within one month stated) + C-3 | Automatic erasure on withdrawal is a product decision; brief B-6. |
| 7 | Analytics policy gate, sync timing text | **Partly confirmed.** API.md's line is an instruction to the app, not a client check; app #137 has no policy-version check. The spinner-phase timing is Codex's reading of #137; the local app checkout cannot confirm it. | A (API.md says how the app gates; §7 says "how long the app showed the sync as running") + B for the app | Brief for ios-lead: gate the new events on `privacy_policy_version >= 2026-11-28` from `/v1/config`, and confirm the timing matches §7 before the app ships them. |
| 8 | Sync anchors and device ID in logs | **Confirmed.** `nutrition.wearable_sync_cursors` (device, stream, sequence, opaque anchor; cascades on account delete) and ingest's `"sync"` log line (`device` plus counts). | A | §3 Devices names the sync position; Technical logs name the installation identifier and the record counts of a sync. |

## C: the user's questions (the conservative default is in force until answered)

- **C-1.** Does a 2026-11-28 consent given in an older build, whose summary omits the new types, cover those
  types? **Default: no.** The build that first uses resting energy, heart-rate recovery, body weight, sex or
  weight shows its updated consent list and records a new grant. `sync.fitness_types` stays off until that
  build is the one testers run.
- **C-2.** May the Nutrition pilot's coaching use Apple Health weigh-ins before a policy names coaching?
  **Default: no** for anyone but the operator's own accounts. Keep the pilot allowlist at the operator's
  accounts until a coaching text exists.
- **C-3.** After a withdrawal, erase health data automatically, or on request? **Default: on request, within
  one month** (Art. 12(3), 17(1)(b)), done by the operator, as stated in §8. Automatic erasure is brief B-6.

## B: briefs for later

- **B-2**: #276, ready; it merges and deploys before #274.
- **B-3** (gitops + api-contract-owner): advertise the versioned page `https://ryftlab.de/privacy/<PRIVACY_POLICY_VERSION>`
  as `privacy_policy_url`, and have the app open exactly that URL. Make the site job publish before the
  services' traffic switch, or have the deploy job wait for the live check of the new version. Not before #274.
- **B-4** (backend + scoring): gate the coaching model's use of `samples.body_mass` on a consent to a version
  that names coaching. Until then, use only `wearable_weights`/manual weight, or nothing. Have API.md
  distinguish the pilot's `body_mass` from the Fitness gate. Test the pilot with 2026-11-26 consent.
- **B-5** (backend + api-contract-owner): a stream the server refuses must not look accepted. Either return a
  per-stream refusal that keeps the app's anchor, or acknowledge per stream so the app advances only on that
  acknowledgement. Test a flag change between the config fetch and the upload.
- **B-6** (database-engineer + backend): an erasure of health data (raw samples, profile sex/weight, derived
  rows) on withdrawal or on request, without deleting the account. Add a runbook in OPERATIONS until it is
  automatic.
- **B-7** (ios-lead): see finding 7.
