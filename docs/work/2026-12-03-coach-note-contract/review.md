# C1 review (RFT-169)

Round 1, 2026-12-03, on the uncommitted branch `docs/coach-note-contract`. Both reviewers: **no blockers**.

## code-reviewer

| # | Severity | Finding | Verified (before fixing) | Action |
| --- | --- | --- | --- | --- |
| CR1 | should-fix | API.md `coach.enabled` text shows the AI consent only while the flag is on and `plus` non-null: no withdrawal after the flag goes off | Holds (same as SP1) | Fixed: Profile → Privacy shows the choice whenever `ai_consent` is non-null |
| CR2 | should-fix | `today.recommendation` is not a gate: a note could be written for a brief the account cannot read; no answer before today's morning input | Holds | Fixed: G4 needs both flags; `POST` `404` when either is off; before the morning input `200` `none`, nothing queued |
| CR3 | should-fix | Errors → `invite_required` exemption list lacks `GET /v1/coach/notes` and a `declined` | Holds | Fixed |
| CR4 | should-fix | Validator vs examples: German example one sentence (V5); `ein`/`eine` are articles (V3); V6 bans "rest" on `build` against P4 | Holds | Fixed: second sentence; articles exempt; V6 yields to P4 on a `REST` day |
| CR5 | should-fix | plan.md "touches none of the lines they change" is wrong: the withdrawal line (#324), Screens row (#323), changelog tops; #324's "No field asks the entitlement." contradicts `plus` after a clean merge | Holds | plan.md corrected; the PR body names the resolution (append "except `plus` (D366)" to #324's sentence when the second PR merges) |
| CR6 | should-fix | Reason order gives an under-19 Free user `plus_required` (an upsell they cannot use) | Holds | Fixed: `age` first, in D366, API.md, COACH.md |
| CR7 | nit | COACH.md cites D379 (only on #324) | Holds | Fixed: cites D361's due moment |
| CR8 | nit | `pending` has no expiry | Holds | Fixed: back to `none` when the work fails or after 10 minutes |
| CR9 | nit | API.md:16 open/closed summary lacks the AI choice | Holds | Fixed |
| CR10 | nit | Swift `CoachNotePost.language` is a `String`, the doc says closed | Holds | Fixed: a closed Swift enum |
| CR11 | nit | D369 names "`cmd/api`'s example test", which #324 moves | Holds, harmless | Reworded to "the brief's example test" |

## security-privacy-reviewer

| # | Severity | Finding | Verified (before fixing) | Action |
| --- | --- | --- | --- | --- |
| SP1 | should-fix | = CR1 (Art. 7(3)) | Holds | Fixed (CR1) |
| SP2 | should-fix | No D319 guard: a slow `granted` after a `declined` restores the grant | Holds | Fixed: `granted` gets D319's revision check, `409 consent_changed` (existing code; its Errors row widened); a `declined` is never refused |
| SP3 | should-fix | Pending work keeps only the AI grant; a health-consent withdraw-and-regrant during a call passes G7 | Holds | Fixed: the pending record keeps both grant ids; the writer needs both to be the same current grants |
| SP4 | should-fix | "Recording with G1 live" is a model path that skips G4–G10; `recorded` must not run on Cloud Run | Holds | Fixed: a separate recorder that reads only the repo's synthetic set, no database, never deployed; `recorded` refused in Cloud Run (C2's `check_cloudrun.py` row) |
| SP5 | should-fix | Status periods and `athlete_status` would reach the model, against P6 | Holds | Fixed: no status in the input (no `status_*` reasons, no `athlete_status`, no status periods in the snapshot) |
| SP6 | should-fix | One grant would cover several AI purposes | Holds | Fixed: a grant counts for a feature only while its version names that feature (`NamesCoachAI` per feature); Ask and the photo need their own naming |
| SP7 | should-fix | Art. 7(4): Plus is paid and the note needs consent | Holds | Fixed: the Plus introduction says the note needs a separate AI consent; Plus is never conditional on it |
| SP8 | should-fix | API.md promises "run by Google … in the EU" beyond what RYFT can know | Holds | Fixed: Google as the processor on Vertex AI's `eu` endpoint, Anthropic as the model's developer, the rest to the privacy text |
| SP9 | should-fix | Vertex request-response logging and audit payloads off; no `user_id`/labels; never log Vertex error bodies | Holds | Fixed in COACH §2/§7 (C2 and Terraform check it) |
| SP10 | nit | Length limits for `policy_version`/`app_version` | Holds | Fixed: 32 and 64 characters, else `422` |
| SP11 | nit | Validator: URLs, markdown, control characters | Holds | Fixed: V9 |
| SP12 | nit | Merge drops the source's pending note work | Holds | Fixed (D367) |
| SP13 | nit | AI-choice history and budget counters in the access export | Holds | Fixed (D367: the operator's access export) |
| SP14 | nit | Cache only the system prompt | Holds | Fixed (COACH §2) |

## Re-verify (security-privacy-reviewer, narrow)

SP1–SP9 and SP11–SP14 resolved. New issues from the fixes, all verified and fixed:

| # | Severity | Finding | Action |
| --- | --- | --- | --- |
| RV1 | should-fix | SP10's `422` on lengths contradicted "a `declined` is always accepted" | A `declined` is never refused: the server cleans and cuts the strings and records it; `422` for a `granted` only |
| RV2 | should-fix | D319's check covers only the read-to-write window; a delayed `granted` after a `declined` passes | Claim narrowed; the app sends a `granted` only as the direct answer, once, online, never queued or retried; the `consent_changed` row tells the app what to do for the AI choice |
| RV3 | should-fix | COACH §5: the status paragraph split the input table | Moved below the table |
| RV4 | nit | "V1–V8" after V9 was added | V1–V9 |

Left for later (recorded, not a C1 change): one grant covers every feature its version names, so a user cannot say
yes to the note and no to Ask under one version; C5/Ask decide whether each AI product gets its own choice.

## Privacy text lines for the January version (from SP)

The purpose (a daily note) and basis (Art. 9(2)(a)), separate from the health-data consent; Google (Vertex AI, `eu`)
as the processor and Anthropic as the model's developer, Google's sub-processors and any access from outside the EU,
whether prompts are kept for abuse monitoring or caching; the data sent (codes, numbers, dates, 28 days) and what is
never sent; the stored notes, 400 days, the deletion triggers, and that data already sent cannot be recalled; the AI
label, not medical advice, 18 and over by stated birth year, how to withdraw, the export.

## Codex r1 (2026-12-04): verification and re-review of the amendment (commit a76aa10a)

All seven Codex findings hold (verified against the text; table in the PR body). Re-review of the amendment:

code-reviewer: no blockers. CR1 the ready example names no Signal-family phrase (V7 vs VC3); CR2 VC7's German
"wie an jedem Tag deines Plans" trips V10 triggers, and no brief example is the German note's input; CR3 the
dispatch lock spans connect/TLS; CR4 "your intake averaged −640" reads as negative intake; CR5 Plus still a plain
gate at API.md brief `plus` row, the POST answers paragraph, COACH two-orders note, D366/D368 lines; CR6 the build
example's deficit is `none`, not `active`; CR7 superseded text unmarked (D366 freshness, D367 window, D368 input,
V1–V9 mentions, the ease example's prose); CR8 the sick-day test's banned `deficit_paused` is legit elsewhere.

security-privacy-reviewer: SP-B1 (blocker) the snapshot's behaviour-impact results can carry journal states
(`sick`, `travel`) and custom behaviours (user-typed names); SP2 omitting only `protective` leaks by absence, and a
journal-sick protective day's delta/yesterday still go; SP3 Go's HTTP client can resend a POST after the lock
(GetBody); SP4 `declined` waits on a DB tx across network I/O: state timeouts, test a stalled dispatch; SP5 the
pending record's id must be random; SP6 normalise text (NFKC), reject zero-width/non-Latin, add medical words and
comparison claim words; SP7 the status day's `paused` row still says a status covered it; SP8 AC4 malformed
revision; SP9 HMAC the fingerprint; SP10 the revision random.

Resolution (same commit as the Codex r1 fixes): CR1 Comparison/Average phrases name their signals (V7, lexicon);
CR2 German clause dropped, VC7 on the calibrating example, German rest-day seeds; CR3/SP3/SP4 token, request and
connection prepared outside the lock, only check + write inside (2 s), no client resend (no GetBody), GW6b/GW6c,
the withdrawal's lock wait ≥ 5 s; CR4 "your balance against your plan averaged"; CR5 Plus mentions follow the
feature map; CR6 VC5 says `none`; CR7 superseded text marked in D366–D368, V1–V10; CR8 `deficit_paused` banned only in
today's brief, `fuel_low` / `underfueled_yesterday` kept with the reason. SP-B1 snapshot behaviours allow-listed
(no custom, no journal sickness/travel); SP2 `deficit_reason` never sent, the day after a protective day reduced;
SP5 random pending-record id; SP6 NFKC, zero-width and non-Latin rejected, medical words and comparison triggers;
SP7 status days left out entirely (privacy text says so); SP8 AC4 malformed revisions; SP9 HMAC fingerprint; SP10
random revision. Left: the ease brief example's prose "640 kcal a day under the plan for 3 days" is main's text
(#316) and #324 carries it too; changing it here would conflict, so C2 fixes it with the examples it updates.

Privacy text lines added: days a status covered are not sent to the model; the snapshot's behaviours are named
built-in ones only.

Narrow re-verify (security-privacy-reviewer) of the fix: B1, 2, 3 and 7 closed. New: a protective day's and the
day-after's guardrail `changed: deficit_paused` still pointed at the left-out day (medium), and the journal-sick
fixture checked too little (low). Fixed: those rows drop `deficit_paused` from `changed` (and `fuel.delta`,
`yesterday`), `reasons` is an allow-list of codes, the third fixture checks every forbidden string; the privacy line
adds "nor what they changed in the day after".

## Codex r2 (2026-12-04, the architect's; the last round)

| # | Sev | Finding | Holds? | Amendment |
| --- | --- | --- | --- | --- |
| 1 | high | Later days carry a status: `ref(d)` reads D332's protective plan, so `fuel_low`, `underfueled_yesterday` and the three-day fuel term (and through them the stance, range and deficit) keep a sick day for three days | Yes (`SCORING.md` → `ref(d)`, Fuel term) | COACH §5: a *shaped* day (counted status, protective variant, plan reason `protective`); the status lookback d − 3 … d; any shaped day in today's lookback → no call, `unavailable` `recent_pause` (new open value, API.md + Swift); decision rows by the same lookback; fields outside it listed (load, recovery, `avail`, confidence…). SD1–SD7 (D − 1, D − 2, D − 3, D − 4, D − 10, journal-sick, recheck) |
| 2 | high | The delivery carries only account and day; an old message could drive a replacement record | Yes (COACH §7 "Pub/Sub carries the account and the day") | COACH §3 "The delivery names its record": the pending id in the message, resolved by id only; a gone record → ack, nothing sent. GW9 |
| 3 | high | `revision *string` fails on a number; schema requires the key; Swift omits nil | Yes (`model.AIConsentPost`, snapshot) | `json.RawMessage` `omitempty`, `GrantRevision()` (1–64 chars, no control char) for `granted` only; schema regenerated; Go tests for absent/null/number/object/10k and the omit; Swift fixture check for an omitted key; API.md examples (absent, numeric) |
| 4 | medium | "over the last ⟨n⟩" false when D − 2 incomplete; below-plan signal phrase approved from `fuel_low` alone | Yes (`days3` counts qualifying days; the fuel term fires from `avail`/tag) | Average: "across the ⟨n⟩ days you logged in full"; "under your plan" needs `fuel_low` in `reasons` with a negative value; "your fuel is low for your training" for the other triggers; trigger words widened. VC9, VC10; the ready example and its Swift check |
| 5 | medium | The absent key's "the routes 404" hides the export | Yes (API.md overview) | Names `POST /v1/coach/note` only; `GET /v1/coach/notes` keeps exporting (API.md, COACH §3); GW8 asserts it |

No Codex r3 (the brief); the architect reads the diff.
