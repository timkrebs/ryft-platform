# D1 review (2026-12-07)

The api-contract-owner wrote the first draft (T2). The lead made these fixes before review: a 5 MiB body (4 MiB couldn't
carry the base64 of a 3 MiB JPEG), a replay recognised before the quota and the image (the draft answered a replay
`429`), a `503` retried once, and the Go type renamed to `AIConsentPurposeState` to match the Swift mirror.

## Code review (T3)

| # | Sev | Finding | Disposition |
| --- | --- | --- | --- |
| CR1 | should | Changelog and D370's first list still put the quota before the body | Fixed: both now follow the gate table |
| CR2 | should | A replay that arrives while the first request is still being answered was undefined | Fixed: D2 writes an admission row (unique on account + `client_request_id`) together with the quota count. A replay while it runs gets `503` with `Retry-After: 5`, and the app keeps replaying until 45 s |
| CR3 | should | A missing or all-zero `client_request_id` decoded as the zero UUID | Fixed: `422` (row 10) |
| CR4 | should | `Image []byte` made bad base64 a `400` at decode time and decoded the image on a replay | Fixed: `Image string`, decoded at row 13 (`422 image_unsupported`) |
| CR5 | should | D370 and API.md disagreed on what a tombstone keeps | Fixed with S4 |
| CR6–8 | nit | Replay wording, the expired example's lead-in, "every gate before the body" | Fixed |
| CR9 | nit | `purpose: 7` was `400`, not `422` | Fixed: `Purpose json.RawMessage`, D367 r2's precedent |
| CR10 | nit | `canonical()` in CheckFixtures lowercases every string | Fixed: lowercases UUID-shaped strings only |
| CR11 | nit | D371's "(4 MiB)" read as the JPEG's size | Fixed |

## Security and privacy review (T4)

| # | Sev | Finding | Disposition |
| --- | --- | --- | --- |
| S1 | **blocker** | A `declined` sent during the model call deletes the drafts, and then the returning answer writes a new one | Fixed: D367's rule. The draft is stored under the account's lock only while the admission row and both admitting grants are still current. Otherwise nothing is stored, the quota still counts, and the answer is `403 ai_consent_required` (or `consent_required`) |
| S2 | should | Decoding 16.7 MP on `api` (512 Mi, concurrency 40) can exhaust memory | Fixed: long edge ≤ 2048 px and ≤ 4,194,304 px; at most 2 decodes per instance (`503` with `Retry-After` otherwise); a daily cap on `422 image_unsupported` (20, then `429 recognition_quota`) |
| S3 | should | "Not kept" described only RYFT's side | Fixed in D371: prompt caching for the system prompt only, never the image. Vertex AI data caching off for the project and Google's abuse-monitoring logging checked: both are owner/D2 items |
| S4 | should | Tombstones kept `consumed_at`, `meal_type`, `timezone`, `language` and `input_method` | Fixed: those fields are nullable now and `null` on every tombstone (`generated_at` too) |
| S5 | should | A gate refusal sent before the upload is read can surface as a lost connection, and the app then resends | Fixed (D2 requirement): drain the body (≤ 5 MiB, no parsing) before answering, and test it through the load balancer |
| S6 | should | A free-form BCP 47 tag reached the prompt | Fixed: only languages the catalog serves (`de`, `en` today), normalised, no private-use or extensions; `market` from the server's ISO list |
| S7 | should | Model text needs D368's V9 character rule | Fixed: NFKC; control, zero-width and bidi characters make the answer `failed invalid_answer`. The app shows the text as plain text with data detectors off |
| S8 | nit | Unique replay key; merge per purpose; Cloud Armor logging `NORMAL` (its JSON parsing reads the base64 image) | Fixed in D370, D372 and D371 (D2/infra requirement) |
| — | answer | A `declined` with an unknown purpose answering `422` | Accepted. Later: record a `declined` for any well-formed purpose |

**B — the export (the reviewer's call, brief 5.5):** **No.** The wording is taken into D374 as given.

**C — lawyer items:** (1) explicit consent per purpose (Art. 9(2)(a)) as the basis, and the 18+ rule; (2) third parties
in photos (faces, documents): the basis, and whether an "only the plate" hint is enough; (3) whether Google's Cloud DPA
covers Model Garden partner models, whether Anthropic is a listed sub-processor, and whether there is any access from
outside the EU; (4) the wording of "not kept", given Google's caching and abuse logging; (5) whether a list of
recognised foods is Art. 9 data; (6) the Art. 15 scope; (7) AI Act Art. 50, labelling drafts as AI-generated; (8)
confirmed meals stay after the AI consent is withdrawn.

## Re-verification (narrow, both reviewers)

The api-contract-owner applied the fixes to API.md, the Go types and the Swift check; the lead applied them to
DECISIONS.

- **Security:** S1–S8 fixed, no new blocker. One new should-fix: the **admission row had no defined lifetime**
  (a failure after admission, a withdrawal during the call, a crashed instance). The code reviewer found the same.
  Fixed in D370 and API.md: the row is deleted with its draft and rolled back with the count on a failure before
  anything left. A row without a draft past the route's budget is answered as `failed` `timeout`, still counted.
  Grants are compared by revision. Row 11 names the in-flight `503`.
- **Code:** CR1–CR11 fixed. The reviewer's own runs of vet, the tests and check-api-doc were refused, so the lead ran
  them and all are green. New: API.md still called the export open (line 1291 and the changelog), and "always 204 for
  any purpose" read wrong next to the `422` for an unknown purpose. Both fixed.
- Lead's run after the last fixes: `go vet ./...`, `go test ./internal/model/`, `make check-api-doc`,
  `scripts/pkgmap.sh --check` and `gofmt -l` are all clean. The contract owner's `make check-swift` passed its
  offline fixture part; the live-stack step needs a stack.

## Codex r1 (fix round 1 of at most 2, 2026-12-07)

All seven findings checked against the code and the contract; none disputed. Lead decisions:

- **H1 (health consent bypassed under `CONSENT_ENFORCE=off`).** Confirmed: `cmd/api/recovery.go:80`, the meal-write
  rule, serves the write under `off`. Gate 6 becomes G7's rule: the health-data grant to the version in force,
  **whatever `CONSENT_ENFORCE` says**. The admission takes the account's consent lock (the one every withdrawal takes)
  and records both grant revisions; the gateway checks both again at dispatch, so a withdrawal that commits first sends
  nothing. Pinned D2 case: zero outbound requests with `CONSENT_ENFORCE=off`, `warn` and `on` for a missing and a stale
  health grant.
- **H2 (a resend after withdrawal and a new grant uploads again).** The request carries `ai_consent_revision`, the
  `ai_consents.meal_photo.revision` the app read when the user took the photo. It must be the current revision after
  the replay check, at the admission and at dispatch, else `409 consent_changed`. A withdrawal of the health-data
  consent also replaces that revision (the choice stays). After any `403` or `409` the app never resends that
  `client_request_id`: a new photo needs the user's action and a new key. Pinned D2 cases: a withdrawal and a new grant
  for either consent, then a resend with the old key, means zero outbound requests and `409 consent_changed`. The same
  after the 7-day clean-up.
- **H3 (confirm against discard or withdrawal).** The confirm runs as one transaction under the account's lock. It
  checks the draft's ownership, `ready` state, expiry and the health-data consent, inserts the meal and replaces the
  draft with its `confirmed` tombstone. Both race orders and a crash are pinned.
- **M4 (recovered timeout draft).** Amended differently from the recommendation: the admission row stores the draft
  `id` and the five echoes from the first request, so a recovered `failed`/`timeout` draft keeps the wire rule
  (echoes non-null on `failed`). Codex proposed null echoes, but that would break the invariant the app relies on.
  The data is what the draft would hold anyway, and it is erased with it.
- **M5 (two 503 rules).** One rule: after any `503` on this route the app resends the same request after `Retry-After`
  while the resend starts within 45 s of the first send, then stops. A closed gateway switch answers
  `Retry-After` ≥ 60, so the app stops at once. A connection still open 45 s after the first send is abandoned and
  not resent.
- **M6 (nutrient claims in model text).** The nutrient ban covers every model-authored text: a number with an energy
  unit, or a nutrient name together with a number, in `label`, `assumptions`, `alternatives` or `clarifications`
  fails the whole answer as `invalid_answer`. The check is a pure function with pinned de/en fixtures.
- **M7 (access export vs expiry).** D374 now says when the export is captured: at the operator's run, on the day the
  request is verified. It holds nothing back from expiry, withdrawal or deletion. A draft that expires before the run
  appears as its tombstone (7 days). Pinned case: a request one minute before `expires_at` with the run after it.
  Still a lawyer item (the Art. 15 scope).

### Security re-review of the r1 amendments (security-privacy-reviewer)

- **Blocker (H2):** a `503` for "coach unreachable" rolls the admission back even if `coach` already sent to Vertex,
  so the resend uploads again. **Fix:** `sent_at` on the admission row, set in the dispatch transaction. Rollback only
  while it is null; otherwise the request ends as a `failed` draft and stays counted.
- H1: no privacy version in force must refuse (`n2rConsent` passes under `off` with an empty version,
  nutrition.go:340). The dispatch re-check should use COACH.md's full bound-at-dispatch rule.
- H2: a new health-data grant (without a withdrawal) must replace the revision too. API.md "is then a new request"
  needs "subject to row 11a".
- H3: pin that a confirm replay on a `confirmed` tombstone answers `200` before the expiry check.
- M4: the admission row's echoes outlive a discard (7 days). Clear them when the draft is stored.
- M5: bound "a few seconds" (≤ 10 s), and pin the route budget at ≤ 35 s so a recovered draft arrives inside 45 s.
- M6: needs a proximity rule. Keep "2 Eiweiß", "1 TL Zucker", "eine Prise Salz", "Milch 1,5 % Fett",
  "Protein-Riegel, 60 g". Refuse "25 g KH", "2 BE", "Brennwert", "Kilokalorien", "fünfundneunzig Kalorien".
- M7: the export uses `GET`'s served view. State the clean-up's frequency.
- Contradictions: D370 still says "lost and replays". The `consent_changed` table row does not list `POST …/image`.
  Nothing says who rolls back the count when a withdrawal comes before the send.

### Narrow re-verification (security-privacy-reviewer) and close-out

All seven are closed, with no new blocker. The two points the contract owner left open were decided by the lead:
a grant change between the admission and the send is `409 consent_changed`, nothing sent and nothing counted, and
a connection abandoned at 45 s offers "try again" as a new request. Three follow-ups were applied:

- **H2 medium:** `api` rolls back only on `coach`'s definite "not written". Any outcome that is unknown after the
  write counts as sent.
- **M6:** "a 60 g protein bar" is pinned as refused. "about 30 % carbs" is pinned as kept on purpose. The rule lists
  `μg` in its NFKC form.
- The reviewer withdrew its "API.md:114 does not list the image route": the r1 diff already had it.

Checks: `go vet ./...`, `go test ./internal/model/ ./cmd/api/`, `gofmt -l`, `make check-api-doc` and
`scripts/pkgmap.sh --check` are green. The offline fixture part of `make check-swift` is green (contract owner); its
live part needs a stack.

## Codex r2 (the last fix round, 2026-12-07)

Four findings, none disputed and none needs a redesign. All are amended in place and pinned for D2:

- **[high] The dispatch marker can roll back after Vertex has the photo.** True: `sent_at` was set in the same
  transaction that wrote to Vertex, so an abort after the write left the row looking unsent, and a second delivery
  of the internal dispatch passed every check. **Amended:** `sent_at` becomes a **dispatch claim** (`claimed_at`),
  committed in its own transaction before any byte leaves. The dispatch names the admission by its draft `id`, and
  any dispatch that finds the row already claimed stops there. The final check (both grant revisions, the flag and
  the diary gate, G1–G3) stays under the lock while the request is written. Once the claim is committed nothing is
  rolled back. Pinned: abort after the provider received the request, then the same dispatch again, gives one
  outbound request in total.
- **[medium] An alpha shutoff after admission can still send.** True: the dispatch re-check left out row 3.
  **Amended:** the claim and the final check read `nutrition.recognition` and the diary gate for the account from
  the store. A closed gate is `404` without a `code`, with nothing sent and the count taken back. Pinned at both points.
- **[medium] An admission without a draft keeps meal metadata past expiry.** True: the scrub and the purge were tied
  to the draft. **Amended:** the admission row has deadlines of its own. Its echoes are cleared 24 hours after the
  admission whether or not a draft exists, and a row without a draft is deleted 7 days after the admission. A replay
  after 24 hours gets an `expired` tombstone. The operator export lists admission rows through the same filter.
  Pinned: a crash and no replay.
- **[medium] The no-resend rule conflicts with App Attest renewal.** True: row 1 refuses before anything is read.
  **Amended:** an explicit exception for `403 app_attest_required`: renew, then send once more with the same body,
  `client_request_id` and `ai_consent_revision`, as long as the resend starts within 45 s of the first send. The
  no-resend rule stays for every other `403` and every `409`. Pinned: a row-1 refusal leaves no admission and no
  count, and the resend after renewal is admitted as a first request.

### Security review of the r2 amendments (security-privacy-reviewer)

All four findings are closed in intent. New points:

- **[high] The final check has no deadline.** A claimed row could wait on the lock past the 35 s budget. By then
  the recovered `timeout` draft has been answered, so a later send, together with the user's "try again", sends
  the photo twice. **Fix:** the claim and the final check also require that no draft exists yet and that the time
  is still within the admission time plus the budget. Pinned.
- **[medium] Two owners for the take-back, and the wrong day.** **Fix:** one owner. The count is taken back only
  by the transaction that deletes the row, and only when that delete removed it. The row records the day it counted
  against. A withdrawal after the claim keeps the count, and so does a final check that finds no row.
- **[low]** State that the draft `id` is new for each admission.
- The beta gate is not re-checked at dispatch: the reason is now stated. The Swift comment at API.md:7821 still had
  the old no-resend rule. "Nothing is rolled back once claimed" contradicted the final check's refusal. API.md
  listed only `409` and `404` for the final check's refusals.

### Narrow re-verification of the r2 follow-ups (security-privacy-reviewer) and close-out

All three points are closed: the send deadline, one owner for the take-back, and a new draft `id` for each
admission. No blocker is left. The reviewer found two leftover contradictions in gate row 14, and the lead fixed
both:

- A `409` at dispatch counts after a withdrawal that commits after the claim.
- A `503` is also the final check's own refusal for G1 or G2.

The only remaining mentions of `sent_at` are the two history notes in D370.

Checks: `go vet ./...`, `go test ./...`, `make check-api-doc` and `git diff --check` are green. Docs only, so no
smoke run was needed.
