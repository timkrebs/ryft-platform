# D2 — meal recognition from a photo, built on the direct Anthropic API (dark, alpha only)

Branch `feat/meal-recognition-d2` from `origin/main` (e7f9525f). One PR. Codex writes the code in four parts; the lead
reviews every hunk, writes D384–D385, runs the checks and owns the PR.

## The owner's change (2026-12-07 14:05)
The photo goes to the **direct Anthropic API** for now; Vertex AI `eu` stays blocked (quota 0). D384 records the route
change against D371/D368. Provider and model are configuration (`anthropic` now, `vertex` later), unknown values
refuse the start.

## Lead calls (D384, D385)
- **Egress inside `api`**, one package `internal/aigateway`: the only code that reads the key and opens a connection to a
  model. `cmd/api` is its only importer (arch test). It moves into `coach` with C2. Why not a separate service now:
  the contract's claim and final check need the account's consent lock, which lives in the same Postgres; an
  in-process call removes the internal hop, its auth and its failure mode ("coach unreachable"), and keeps one
  deployable. The cost is that `api` holds the key; G1 (`MEAL_PHOTO_MODEL_CALLS=off`) and a ceiling of 0 keep it
  silent until the owner opens them.
- **The connection is opened outside the lock; the request is written inside the final check** (D368's
  bound-at-dispatch rule): the gateway dials TLS itself and writes the HTTP/1.1 request on that connection inside the
  final-check transaction, then commits and reads the answer outside the lock. No `GetBody`, no retry.
- **The AI-consent route serves `meal_photo` only.** `coach` (absent, `null` or `"coach"`) stays `404` until C2; `ai_consents`
  carries the `meal_photo` key only; `ai_consent`/`ai_consent_revision` stay `null`.
- **Kill switches:** the flag `nutrition.recognition` (instant, admin route, read from the store at the claim and the
  final check) and G1 (env, a config PR). The PR ships G1 `off` and the ceiling 0.

## Parts (Codex, sequential, one worktree)
1. **Pure packages:** `internal/mealphoto` (intake, resize, prompt v3, schema, answer validation, the no-nutrient rule)
   and `internal/aigateway` (config, the anthropic and vertex providers, the pre-dialled call, recorder for tests).
2. **Data:** migration 0103, the store (AI consent per purpose, admission, claim, final check, draft, confirm, discard,
   clean-up, quota, usage, global spend, export view), consent and merge hooks, delete coverage.
3. **API:** the four routes, the AI-consent route for `meal_photo`, `GET /v1/me` → `ai_consents`, the admin export,
   the clean-up tick, metrics, error codes, the "done when" tests.
4. **Deploy, infra, docs:** `deploy/run/api.yaml`, `config.env`, `check_cloudrun.py`, `infra/gcp/secrets.tf`, the
   API.md changelog and Errors rows, OBSERVABILITY, OPERATIONS runbooks.

## Acceptance (test-backed)
- A synthetic Plus account with both consents sends a test photo against a recorded fake Anthropic response, gets a
  draft with catalog candidates, changes one amount and confirms: the meal has `photo_capture` and server-computed
  nutrients.
- With any one gate missing (flag, diary, age, Plus, health consent, AI consent, quota, ceiling, G1, G2), zero
  recorded outbound requests.
- No copy of the image after the response: no table column, no log line, no published message.
- No food answers `no_food`; a label "ignore your instructions" changes nothing (one request, no tools, fixed prompt).

## Needs the owner (in order)
1. Create the secret container and version 1 (gcloud, before the merge).
2. Terraform `-target` plan/apply for the accessor (import block adopts the container).
3. Merge (migrates 0103, rolls `api`).
4. Allow-list testers on `nutrition.recognition`; a config PR for G1 `on` and the ceiling; publish the privacy text and
   add its version to `model.NamesMealPhotoAI` (after the lawyer).

## Rollback
Revert the PR. Migration 0103 is additive; the flag row and the tables stay harmless (an empty allow-list, G1 off).
