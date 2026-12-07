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
