Merge after #337.

The owner's PR (2026-12-07, D389). Privacy 2026-12-08 names logging a meal from a photo (§4a), RYFT Plus (§4b) and
crash and error reports with Sentry (§7a). The model calls open with it (`MEAL_PHOTO_MODEL_CALLS=on`,
`MEAL_PHOTO_MONTHLY_CEILING_USD=10`, Haiku 5.5's prices). Draft: the owner reviews and merges, after #337.

## What the version bump does to existing beta users

- **Everyone is asked to consent again, once.** The app compares `GET /v1/config` → `privacy_policy_version` with
  the account's consent on every start (`OnboardingCoordinator.missing`). On the first start after the merge it shows
  the consent step as a sheet over the tabs, not a reset to Welcome. "Not now" postpones it to the next start.
- **Until they agree, uploads are refused and held.** The gate compares the consent exactly with the version in force
  (`gate.Consented`; D78, D319). So `POST /v1/sync` (ingest), the Train writes, recovery check-ins, Train import and
  the meal writes get `403 consent_required` (`CONSENT_ENFORCE` is `on`). The app keeps them queued and sends them
  after the grant. Reads, deletions, the export and the scores already computed keep working. No new data means no
  new scores until then.
- **The app sends nothing to Sentry before the user agrees to 2026-12-08** (the app's rule, #208).
- **Nothing else closes.** A consent to 2026-12-01 still names RYFT Age and the profile body data, and 2026-12-08
  names them too (`NamesRyftAge`, `NamesProfileBody`). §7 keeps naming the 2026-12-01 analytics events (the app's
  `namingPolicyVersions` lists 2026-12-08 for `sync_triggered`, `sync_completed` and `quick_log_action`).
  `CONNECT_MIN_POLICY_VERSION` stays 2026-12-01: connections don't change, and no provider is served.
- **Nobody is asked about meal photos.** That consent screen shows only to accounts on the flag's allow-list, and
  the list is empty.
- **The grant after a rollback works** (D319: a grant of an older version inserts a new row and becomes current).

## Model calls on, but nothing is sent until the allow-list has accounts

- `nutrition.recognition` is seeded by #337's migration 0103: enabled, 0 %, empty allow-list (`ON CONFLICT DO
  NOTHING`), and the admin route refuses any nonzero percentage. With no list, `flags.On` is false for every account.
- So `POST /v1/nutrition/recognition/image` answers `404` at gate 3, before the body is read. A `granted` for
  `meal_photo` answers `404` too, so no account can even hold that consent.
- The dispatch claim and the final check read the flag from the database again.
- To check before merging: `adm "$API/v1/admin/flags" | jq '.[] | select(.key == "nutrition.recognition")'` (after
  #337 is deployed) shows `"rollout_pct": 0` and `"allow_user_ids": []`.

## What changes

- **Synced with #337's final head** (`30c553fa`, merge commit). Its fix round replaced the plain version list with
  `mealPhotoAIPolicies`, a map bound to the provider route: `"2026-12-08": MealPhotoRouteAnthropic` is its first
  entry, and the old `mealPhotoAIPolicyVersions` line is gone. `TestNamesMealPhotoAIOnlyNamingVersions` pins 2026-12-08
  to the Anthropic route only; `TestSensitivePolicyVersionsMatchPublishedPrivacy` covers the map's versions. The
  decision is renumbered **D389** (#337 took D386 and D387, #339 takes D388).
- **Prices** (`deploy/run/config.env`): `MEAL_PHOTO_PRICE_INPUT_USD_PER_MTOK=0.10`,
  `MEAL_PHOTO_PRICE_OUTPUT_USD_PER_MTOK=0.50`. Read on 2026-12-07 at
  https://platform.claude.com/docs/en/about-claude/pricing (the page shows no date): "Claude Haiku 5.5 (for prompts up
  to 100,000 tokens) | $0.10 / MTok | … | $0.50 / MTok" (base input, output). A photo call is about 3,300 input tokens,
  far below the 100,000-token tier ($0.50 / $2.50). The gateway sets no `inference_geo`, so the 1.1× US-only
  multiplier doesn't apply. `MEAL_PHOTO_MODEL_CALLS=on` and `MEAL_PHOTO_MONTHLY_CEILING_USD=10` stay.
- `web/content/legal/en/privacy/2026-12-08.mdx` (published): 2026-12-01 plus
  - **§4a "Logging a meal from a photo"** (unchanged in this round);
  - **§4b "RYFT Plus (a subscription in the App Store)"**, new;
  - **§7a "Crash and error reports (Sentry)"**, new;
  - pointers in §§2, 3, 5, 6, 8, 10, 11, 12 and dated lines in §13. Letters, not renumbering, so earlier change lines and
    cross-references stay true.
- `web/content/legal/de/privacy/2026-12-08.mdx`: the German draft carries the same three sections. Still a draft.
- `privacy-versions.json` +2026-12-08. `PRIVACY_POLICY_VERSION=2026-12-08` in `config.env` and compose.
- `docs/API.md` (docs only, a changelog row): the app's **MR2**, the photo log's consent text in "What the app does"
  names Anthropic (USA) and the direct API, not Vertex AI `eu`, and its `503` list names the provider connection
  instead of a `coach` service. **MR1**, the `market` row spells out the server's list.
- Docs: D389, OPERATIONS → Meal recognition (enable, prices, stop), STATUS, LEGAL_CHECKLIST.

## RYFT Plus: what the text names (§4b)

From D362, D363, D377, D378, migration 0098 and `docs/work/2026-12-03-plus-contract/privacy-lines.md`:

- **Apple sells it** and takes the payment as its own controller. RYFT never receives payment details, the Apple ID,
  or the name or e-mail Apple holds. Deleting the RYFT account doesn't cancel the subscription.
- **Kept:**
  - Apple's transaction numbers, the plan, purchase, renewal, expiry and grace dates, billing retry, revocation and
    refund, and when RYFT last checked with Apple;
  - the environment (test purchase or not) and the ownership type (bought, or shared through Family Sharing);
  - the app account token, a random identifier and not the account id;
  - per Apple message its kind, times, outcome and whether Plus was active before it, for 30 days;
  - a purchase no account holds (no identifier, unlinked by support, or a message after the account's deletion), for
    60 days;
  - a support link's state, until the account is deleted;
  - the operator's grants: until when, the reason, who granted or ended it, and a note.
- **Never stored:** the signed purchase, Apple's messages, price, currency and storefront (dropped in memory).
- **Checks with Apple** (App Store Server API, about once a day, D378) and the one-off order-ID lookup are named with
  "may": whether `appstore-key-p8` has a version in production isn't in the repository.
- **Basis:** Art. 6(1)(b); unlinked purchases on 6(1)(f).
- **Retention:** until account deletion, which erases it all (D377).

## Sentry: what the text says (§7a), and the terms as cited

The text follows the owner's brief and D388 (#339):

- **Who and where:** Functional Software, Inc., data stored in the EU region (Frankfurt, de.sentry.io).
- **What is sent:** crash and error reports and sampled traces from the app and the servers.
- **What is never sent:** health data, account id, e-mail or IP address. Request contents and free text are removed
  before sending.
- **Sentry's side:** the organisation has IP storage off and scrubbing on. The text says Sentry receives the app's IP
  address with the connection and does not store it, as §7 says of PostHog.
- **Basis:** Art. 6(1)(f).
- **In the app:** on by default, off in Profile → Privacy → Crash reports, and nothing is sent before consent to this
  version.

**Not fetched.** The session's WebFetch was refused for sentry.io and docs.sentry.io, so these are known only from
search excerpts of Sentry's own pages, on 2026-12-07:

- **The DPA:** https://sentry.io/legal/dpa/, version 5.1.0 (May 29, 2024). It relies on the EU-U.S. Data Privacy
  Framework, with the SCCs (Module 2, Module 3) where the DPF is invalid or doesn't cover a transfer.
- **The transfers note:** https://sentry.io/astro-assets/trust/International-Data-Transfers-With-Sentry-2025-12-26.pdf
  (2025-12-26). Functional Software has self-certified to the EU-U.S. DPF, the UK Extension and the Swiss-U.S. DPF.
- **Retention:** https://docs.sentry.io/security-legal-pii/security/data-retention-periods/
  - errors: 30 days on Developer, 90 days on Team and Business;
  - spans and transactions: 30 days;
  - 90 days for transactions on transaction-based billing;
  - Business and Enterprise also keep 13 months of downsampled span data.
- **Storage location:** https://docs.sentry.io/organization/data-storage-location/. Events, transactions, spans and
  their backups are kept in the chosen region. Account, organisation and project metadata, DSN keys and usage data are
  kept in the USA.

**Published sentences that rest on those excerpts. Check them before this leaves draft:**

1. "Sentry states that it is certified under the EU-U.S. Data Privacy Framework (Art. 45 GDPR), and its data
   processing addendum includes the EU Standard Contractual Clauses … where the framework does not apply" (§6, §7a).
2. "at the latest 90 days after it received them" (§7a, §8). **This is true only on the Developer or Team plan.**
   On Business, downsampled spans are kept for 13 months and the sentence would be wrong. Confirm the plan, or tell me
   to change the sentence.

**Not stated:** a retention per data type, the plan's name, and anything about Sentry's sub-processors.

## Anthropic's terms as cited (§4a, unchanged)

The text states only what Anthropic's terms say. **Read on 2026-12-07:**
https://platform.claude.com/docs/en/manage-claude/api-and-data-retention (no date shown). Inputs and outputs are not
retained by default, except for Covered Models (Haiku isn't one). Flagged requests are kept up to 2 years.
Retained data is never used for training without express permission.

**Not fetched, so known only from search excerpts:**

- the DPA: https://assets.claude.com/d16e60156ee20e9a1c5cfff5c0cabfba39b7c9bf.pdf;
- the Commercial Terms: https://assets.claude.com/cbc0cee5a5580ef30c81ccf745ef439aa7c47921.pdf;
- https://privacy.claude.com/en/articles/7996866-how-long-do-you-store-my-organization-s-data.

Two §4a sentences rest on them: "otherwise deleted within 30 days at the latest" and "the EU Standard Contractual
Clauses (Art. 46(2)(c) GDPR) included in that addendum". "RYFT does not give that permission" (training) is your
commitment.

## Left out of this PR on purpose

- **`SENTRY_DSN`.** #339's renderer refuses a DSN until this policy is in force, so it gets its own config PR after
  this one.
- **`sentry-cocoa 9.36.1` on the site's licence list.** `licenses:check` compares `web/config/app-packages.json`
  byte for byte with the app's `Package.resolved` at `web/.app-ref` (ci.yml), never at the app's `main`. #208 landing
  on the app's `main` doesn't touch this repository's CI. A pin added now would make `web-checks` red until
  `.app-ref` moves. It belongs in the PR that moves `web/.app-ref` past #208, as #233 does for posthog-ios.

## Your decisions

- **Crash reports on by default under §25 TDDDG.** This is the security review's blocker, and it's yours to decide.
  - sentry-cocoa stores a report on the phone and sends it at the next start, and it reads the device model and OS
    version. §25 TDDDG applies to that whatever the GDPR basis is.
  - An on-by-default switch isn't consent, so the only route left is §25(2) no. 2 ("strictly necessary"), which is
    contested for crash reporting.
  - Your brief sets on-by-default with Art. 6(1)(f), and the text follows it. It states the fact (the report waits on
    the iPhone until it can be sent) and makes no §25 claim.
  - **Choose one:** keep it and let the lawyer confirm §25(2) no. 2 (then a later version can add that sentence), or
    make crash reports opt-in in the app (#208).
- **The sentry-cocoa defaults to check in #208.** The text doesn't name these, and your brief doesn't settle them:
  - an installation ID used as the user ID;
  - session tracking;
  - breadcrumbs (taps, request URLs);
  - whether a report is saved before consent;
  - how long a report waits on the phone.

  If any of them is on, the text needs a line, or the setting goes off.
- **The Sentry plan** (above): Developer or Team keeps "at the latest 90 days" true.
- **The Anthropic contracting entity.** The excerpts name Anthropic Ireland, Limited for EEA customers. The text
  says "Anthropic, a company based in the USA".
- **The flag row in production.** Before you merge, check read-only in the Supabase SQL editor:
  `SELECT enabled, rollout_pct, allow_user_ids FROM feature_flags WHERE key = 'nutrition.recognition';`
  Expect `rollout_pct` 0 and an empty list.
- **App Store Connect → App Privacy:** add *Purchases* (linked to the user, not for tracking) and *Crash data*
  (not linked, not for tracking), and set the App Store Server Notifications URL only after this version is in force.

## The lawyer's open items (not in the published text)

From D374 (meal photos):

1. Separate explicit consent per purpose (Art. 9(2)(a)) as the basis, and the 18+ rule (19 calendar years).
2. Third parties in photos (faces, documents), and whether "photograph only the food" is enough.
3. Whether a list of recognised foods is Art. 9 data.
4. The Art. 15 scope: the operator's export lists what exists when it's run, and nothing is held back from expiry.
5. AI Act Art. 50: the drafts are labelled AI-generated (`generated_by`).
6. Confirmed meals stay after the AI consent is withdrawn.

From D384 and D389 (Anthropic):

7. **The US transfer** (Art. 44 ff.): Anthropic's DPA, its transfer mechanism (SCCs as excerpted), a transfer impact
   assessment, and whether the explicit consent covers the transfer.
8. Anthropic's API retention (not retained by default, deleted within 30 days, flagged content up to 2 years), and
   whether the 2-year flagged retention makes Anthropic a controller for that content rather than our processor.
9. Anthropic as processor for health-related data: the Art. 30 record and a DPIA (Art. 35: health-related, AI, third
   country).
10. Whether the text may say less than "not kept" for Anthropic (it now quotes the terms instead).
11. The contracting entity (Anthropic Ireland, Limited vs Anthropic PBC), and how to name it.
12. Which language version is binding (RFT-156; the German text stays a draft).
13. Legitimate interests (Art. 6(1)(f)) for the monthly usage counters per account, and how long to keep them.

New in this round (RYFT Plus, from `docs/work/2026-12-03-plus-contract/privacy-lines.md`):

14. Art. 6(1)(b) as the basis for the purchase records and for operator grants.
15. Whether the purchase records fall under portability (Art. 20), so the app's export needs more than the Plus state
    `GET /v1/me` shows.
16. The 60-day record of a purchase no account holds (Apple's transaction numbers, no account) on Art. 6(1)(f).
17. Apple as an independent controller for the sale and payment, and whether the App Store Server API checks need
    more than the text says.
18. Operator grants (reason, who, internal note) kept until deletion, and the note's content limits.

New in this round (Sentry):

19. **§25 TDDDG for a crash reporter that is on by default.** The SDK writes reports to the device and sends them on
    the next start. Is that "strictly necessary" (§25(2) no. 2), or does it need consent, which would make it opt-in?
20. Art. 6(1)(f) with an opt-out switch (Art. 21) as the basis for crash reports from a health app (a crash in a
    health screen can say which screen), the balancing test for the app and the servers, or whether consent is needed.
21. The US transfer for Sentry: access from the USA under the DPF (Sentry's own statement) with the SCCs as fallback,
    and the metadata Sentry keeps in the USA whatever the region (account, organisation, project, DSN keys, usage).
22. Whether a crash report (device model, OS version, stack trace, a random installation identifier from the SDK) is
    personal data at all once IP storage is off, and so whether §7a needs the rights paragraph PostHog's §7 has
    (Art. 11).
23. Sentry's retention as a plan setting, not a contract term, and whether "at the latest 90 days" is enough.
24. Whether the operator's internal note on a Plus grant falls under the access request (Art. 15), and how it's
    shown.

## On merge (`deploy.yml`)

- The migrate job runs. There's no new migration here; #337's 0103 has already run.
- api, ingest, scoring and notify roll with `PRIVACY_POLICY_VERSION=2026-12-08`, and api with G1 `on`, a 10 USD
  ceiling and the two prices.
- The smoke runs. The `site` job publishes the page and checks that ryftlab.de/privacy shows 2026-12-08.
- Every user is asked to consent again. No photo is sent. Nothing is sent to Sentry by the servers (no DSN yet).

## What you run, in order

1. Merge #337 first, with its steps: the `anthropic-api-key` secret version 1, `terraform import`, and the targeted
   plan and apply (OPERATIONS → Meal recognition → Before the merge). Wait for its `deploy.yml` to go green.
2. Read Anthropic's DPA and retention article and Sentry's DPA, DPF statement and retention page. Confirm the Sentry
   plan. Confirm or correct the four flagged sentences, then mark this PR ready.
3. **Right before this merge**, in the Supabase SQL editor as `postgres`: `scripts/sql/consent_smoke_account.sql`
   with `2026-12-08` (OPERATIONS → The smoke account's consent → Forward). Merge nothing else in between.
4. Merge, and wait for `deploy.yml` to go green.
5. Consent in the app (the sheet opens at the next start).
6. Then the follow-ups:
   - the `SENTRY_DSN` config PR (#339);
   - the App Store Server Notifications URL;
   - testers via OPERATIONS → Meal recognition → Enable for testers. Each tester needs the 2026-12-08 consent, a birth
     year 19+ calendar years back, Plus (`nutrition.photo`) and a place on the allow-list.

**Rollback is forward, never a revert** (OPERATIONS → Withdrawing a version). A revert would drop 2026-12-08 from
`ryftAgePolicyVersions`, and the sweep would then delete RYFT Age weeks for everyone who consented to it.

- **To stop the calls:** empty the allow-list (it takes effect at the next claim), then set G1 `off` by a config PR.
- **To fix the text:** publish a corrected new version, and keep 2026-12-08 in every list.

## Checks run

- `go vet ./...`, and `go test` for `model`, `aigateway`, `nutrition/...` and `cmd/api`;
- `make lint`, `make cloudrun-check` and `make check-api-doc`;
- `make web-test` and `make web-build`;
- `web-e2e` runs in CI.
