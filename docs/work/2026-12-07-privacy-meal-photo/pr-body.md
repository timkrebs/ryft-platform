Merge after #337.

The owner's PR (2026-12-07, D386). Privacy 2026-12-08 names logging a meal from a photo, and the model calls open
(`MEAL_PHOTO_MODEL_CALLS=on`, `MEAL_PHOTO_MONTHLY_CEILING_USD=10`). Draft: the owner reviews and merges, after #337.

## What the version bump does to existing beta users

- **Everyone is asked to consent again, once.** The app compares `GET /v1/config` → `privacy_policy_version` with
  the account's consent on every start (`OnboardingCoordinator.missing`). On the first start after the merge it shows
  the consent step as a sheet over the tabs, not a reset to Welcome. "Not now" postpones it to the next start.
- **Until they agree, uploads are refused and held.** The gate compares the consent exactly with the version in force
  (`gate.Consented`; D78, D319). So `POST /v1/sync` (ingest), the Train writes, recovery check-ins, Train import and
  the meal writes get `403 consent_required` (`CONSENT_ENFORCE` is `on`). The app keeps them queued and sends them
  after the grant. Reads, deletions, the export and the scores already computed keep working. No new data means no
  new scores until then.
- **Nothing else closes.** A consent to 2026-12-01 still names RYFT Age and the profile body data, and 2026-12-08
  names them too (`NamesRyftAge`, `NamesProfileBody`). `CONNECT_MIN_POLICY_VERSION` stays 2026-12-01: connections
  don't change, and no provider is served.
- **Nobody is asked about meal photos.** That consent screen shows only to accounts on the flag's allow-list, and
  the list is empty.
- **The grant after a rollback works** (D319: a grant of an older version inserts a new row and becomes current).

## Model calls on, but nothing is sent until the allow-list has accounts

- `nutrition.recognition` is seeded by #337's migration 0103: enabled, 0 %, empty allow-list (`ON CONFLICT DO
  NOTHING`). With 0 % and no list, `flags.On` is false for every account.
- So `POST /v1/nutrition/recognition/image` answers `404` at gate 3, before the body is read. A `granted` for
  `meal_photo` answers `404` too, so no account can even hold that consent.
- The dispatch claim and the final check read the flag from the database again.
- The only caller of `aigateway` is the route's dispatch.
- Pinned by `TestMealPhotoD2_Gates` → "allow list": G1 on, flag at 0 % with no list, `404`, zero recorded outbound
  requests, nothing counted.
- To check before merging: `adm "$API/v1/admin/flags" | jq '.[] | select(.key == "nutrition.recognition")'` (after
  #337 is deployed) shows `"rollout_pct": 0` and `"allow_user_ids": []`.

## What changes

- `web/content/legal/en/privacy/2026-12-08.mdx` (published): 2026-12-01 plus **§4a "Logging a meal from a photo
  (alpha, only with your separate consent)"**, pointers in §§2, 5, 6, 8, 11 and 12, and a dated line in §13.
  - It's "4a" so no other section is renumbered. Earlier versions' change lines and the cross-references stay
    correct.
  - Sources: D370–D374, D384, D385 and the code on #337: the 0103 retention (quota 2 days, usage and consent history
    until deletion) and `photo_amount_unedited`.
- `web/content/legal/de/privacy/2026-12-08.mdx`: the German draft (never published) moves from 2026-12-01 and gets
  the same section. It stays a draft, as before.
- `privacy-versions.json` +2026-12-08. `PRIVACY_POLICY_VERSION=2026-12-08` in `config.env` and compose.
- `model.NamesMealPhotoAI` = `2026-12-08`, its first version. `NamesProfileBody` and `NamesRyftAge` add 2026-12-08.
  `TestSensitivePolicyVersionsMatchPublishedPrivacy` now covers the meal-photo list.
- `config.env`: `MEAL_PHOTO_MODEL_CALLS=on`, `MEAL_PHOTO_MONTHLY_CEILING_USD=10`. Compose keeps `off` (no key
  locally).
- Docs: D386, OPERATIONS → Meal recognition (enable and stop), the API.md changelog (no wire change), STATUS,
  LEGAL_CHECKLIST. Two web test pins move to the new German permalink.

## Anthropic's terms as cited

The published text states only what Anthropic's terms say. **Read on 2026-12-07:**

- https://platform.claude.com/docs/en/manage-claude/api-and-data-retention (the page shows no date).
  - "Conversation content (your prompts and Claude's outputs) is not retained by default; the exception is Covered
    Models, which require 30-day retention." Haiku isn't in the page's list of Covered Models (Fable and Mythos 5.x).
  - "if a chat or session is flagged, Anthropic may retain inputs and outputs for up to 2 years."
  - "Anthropic may retain data where required by law or where it has been flagged by Anthropic's automated trust and
    safety systems."
  - "Retained data is never used for model training without your express permission."

**Not fetched.** The session's WebFetch permission was refused for these three, so they're known only from search
excerpts of Anthropic's own pages, 2026-12-07:

- the DPA: https://assets.claude.com/d16e60156ee20e9a1c5cfff5c0cabfba39b7c9bf.pdf (SCCs Module 2/3, incorporated
  into the Commercial Terms);
- the Commercial Terms: https://assets.claude.com/cbc0cee5a5580ef30c81ccf745ef439aa7c47921.pdf ("Anthropic" =
  Anthropic Ireland, Limited for EEA customers);
- the retention article: https://privacy.claude.com/en/articles/7996866-how-long-do-you-store-my-organization-s-data
  (API inputs and outputs deleted within 30 days).

**Two published sentences rest on those excerpts. Read the PDFs before this leaves draft:**

1. "they are otherwise deleted within 30 days at the latest" (§4a), the conservative bound;
2. "For this transfer RYFT relies on the EU Standard Contractual Clauses (Art. 46(2)(c) GDPR) included in that
   addendum" (§4a, §6).

**Not stated, because I couldn't state it without inventing it:**

- an EU–US Data Privacy Framework certification of Anthropic;
- the contracting entity. The text says "Anthropic, a company based in the USA"; the excerpts name Anthropic Ireland,
  Limited for EEA customers;
- that the photo is "not kept" at Anthropic.

**"RYFT does not give that permission"** (training) is your commitment. Delete it if you don't make it.

## Your decisions (from the reviews)

- **The contracting entity (the security review's blocker, yours to check).** If your contract is with Anthropic
  Ireland, Limited, §4a and §6 should name it, for example: "Anthropic Ireland, Limited, which uses Anthropic PBC
  (USA); the photo is processed in the USA". Today they say "Anthropic, a company based in the USA".
- **RYFT Plus isn't named in any privacy version.** The route requires Plus (`nutrition.photo`), and testers get Plus
  from the operator. Choose one:
  - a Plus text in a later version;
  - `nutrition.photo` off in the Plus feature map for the alpha.
  I didn't work around it here.
- **The flag row in production.** 0103 seeds `nutrition.recognition` with `ON CONFLICT DO NOTHING`. Before you
  merge, check read-only in the Supabase SQL editor:
  `SELECT enabled, rollout_pct, allow_user_ids FROM feature_flags WHERE key = 'nutrition.recognition';`
  Expect `rollout_pct` 0 and an empty list.
- **The monthly usage counters** are kept until the account is deleted, on legitimate interests. A retention cap
  (for example 13 months) would be a code change in a later PR.
- **The app (D3)** must show the suggestions as AI-generated and ask on a separate screen before the first photo.
  §4a says it does.

## The lawyer's open items (not in the published text)

From D374:

1. Separate explicit consent per purpose (Art. 9(2)(a)) as the basis, and the 18+ rule (19 calendar years).
2. Third parties in photos (faces, documents), and whether "photograph only the food" is enough.
3. Whether a list of recognised foods is Art. 9 data.
4. The Art. 15 scope: the operator's export lists what exists when it's run, and nothing is held back from expiry.
5. AI Act Art. 50: the drafts are labelled AI-generated (`generated_by`).
6. Confirmed meals stay after the AI consent is withdrawn.

From D384, plus this PR:

7. **The US transfer** (Art. 44 ff.): Anthropic's DPA, its transfer mechanism (SCCs as excerpted), a transfer impact
   assessment, and whether the explicit consent covers the transfer.
8. Anthropic's API retention (not retained by default, deleted within 30 days, flagged content up to 2 years), and
   whether the 2-year flagged retention makes Anthropic a controller for that content rather than our processor.
9. Anthropic as processor for health-related data: the Art. 30 record and a DPIA (Art. 35: health-related, AI,
   third country).
10. Whether the text may say less than "not kept" for Anthropic (it now quotes the terms instead).
11. The contracting entity (Anthropic Ireland, Limited vs Anthropic PBC), and how to name it.
12. Which language version is binding (RFT-156; the German text stays a draft).
13. Legitimate interests (Art. 6(1)(f)) for the monthly usage counters per account, and how long to keep them.

## On merge (`deploy.yml`)

- The migrate job runs. There's no new migration here; #337's 0103 has already run.
- api, ingest, scoring and notify roll with `PRIVACY_POLICY_VERSION=2026-12-08`, and api with G1 `on` and a 10 USD
  ceiling.
- The smoke runs. The `site` job publishes the page and checks that ryftlab.de/privacy shows 2026-12-08.
- Every user is asked to consent again. No photo is sent.

## What you run, in order

1. Merge #337 first, with its steps: the `anthropic-api-key` secret version 1, `terraform import`, and the targeted
   plan and apply (OPERATIONS → Meal recognition → Before the merge). Wait for its `deploy.yml` to go green.
2. Read Anthropic's DPA and retention article and confirm or correct the two flagged sentences. Then mark this PR
   ready.
3. **Right before this merge**, in the Supabase SQL editor as `postgres`: `scripts/sql/consent_smoke_account.sql`
   with `2026-12-08` (OPERATIONS → The smoke account's consent → Forward). Merge nothing else in between.
4. Merge, and wait for `deploy.yml` to go green.
5. Consent in the app (the sheet opens at the next start).
6. When you want testers: OPERATIONS → Meal recognition → Enable for testers. Each tester needs the 2026-12-08
   consent, a birth year 19+ calendar years back, Plus (`nutrition.photo`) and a place on the allow-list.

**Rollback is forward, never a revert** (OPERATIONS → Withdrawing a version). A revert would drop 2026-12-08 from
`ryftAgePolicyVersions`, and the sweep would then delete RYFT Age weeks for everyone who consented to it.
- **To stop the calls:** empty the allow-list (takes effect at the next claim), then G1 `off` by a config PR.
- **To fix the text:** publish a corrected new version, and keep 2026-12-08 in every list.
