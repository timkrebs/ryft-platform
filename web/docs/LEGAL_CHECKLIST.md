# Legal checklist: the legal pages as RYFT runs today

**Not legal advice.** This list says where each open point is, what it needs and, where the answer is a fact
about the RYFT system, that fact and where it was checked. Legal conclusions (bases, roles, whether a DPO is
required, which authority, liability, law, what a partner agreement means) are yours and your reviewer's. The
texts change only with your answers.

As of 2026-11-26; checked against platform `main` `4bca49d` and the app at `ea52758`. The source of every
sentence in the new texts is `docs/work/2026-11-26-legal-partners/facts.md`; the partner programs are in
`…/partners.md`. The previous version of this list (2026-10-21, the AWS era) is in git history.

Files (English only, web D18): `content/legal/en/privacy/{2026-10-20,2026-10-26,2026-11-26}.mdx`,
`…/terms/{2026-10-20,2026-11-26}.mdx`, `…/support.mdx`, `…/impressum.mdx`. The German privacy notice for the app
beta is a separate item with counsel and not part of this list.

**Revised 2026-11-27.** The user's rule since then: legal questions don't block work. The most conservative sound
text is published now, open points stay `TODO(user)` (or a PR note), and a lawyer reviews it later (Linear RFT-155).
The revision brings the privacy text to today's RYFT (App Attest in `warn`, the no-watch morning check-in, BLS 4.0,
usage analytics; D290, "Amended 2026-11-27"). Sources: `docs/work/2026-11-26-legal-partners/revision-2026-11-27.md`.

**No `TODO(user)` renders on the site (decided 2026-11-27).** The 27 markers (24 in the content files: privacy
2026-11-26: 18, terms 2026-11-26: 2, Impressum: 3, support: 1; 3 in `messages/en.json`) were all page text except
`beta.missingEmail`, which shows only in a build without `SUPPORT_EMAIL` (`deploy.yml` refuses that build). They are
now tracked here (U1-U15) instead of on the pages: the Impressum names RYFT and the support email, with a postal
address for service on request by email, and no personal details; privacy §1 and terms §1 name "the provider named in the legal notice"; the transfer sentences keep
the facts the markers carried (Google's DPF certification and SCCs, Supabase's SCCs); Art. 77 names the member state
where you live or work; the rest of the markers were dropped with no replacement sentence (nothing invented). `/support`
no longer shows a response time (U12), and `/licenses` names "the provider named in the legal notice" as the rights
holder. The older pages have none.

**Corrected 2026-12-09 (editorial, no new version).** Since #350 (D429) every APNs payload carries `ryft.account`, the recipient's account UUID. Privacy 2026-12-08 §6 (EN, and the German draft) now says so in the Apple bullet, with the two sentences written in #345 and approved by the owner on 2026-12-09. The version stays 2026-12-08, `privacy-versions.json` and `PRIVACY_POLICY_VERSION` don't move, and nobody is asked to consent again. The text as consented to before the correction stays in git history, as with the 2026-11-27 changes (D290 item 3). Privacy 2026-12-17 carries the same sentences (#345).

---

## 0. Your personal details stay off the internet (decided 2026-10-21)

You don't want your name, home address, personal email or phone publicly available. So none of them goes into
the new texts, this repository's new files, variables or commits, and the spots that need them are
`TODO(user)`: the Impressum (provider, second contact, § 18(2) MStV), terms 2026-11-26 §1 and privacy 2026-11-26
§1.

- **What the spots need** (for your reviewer): the controller's identity and contact (Art. 13(1)(a) GDPR); a
  name and an address that can be served (§ 5(1) no. 1 DDG); a second fast way of contact besides email
  (§ 5(1) no. 2 DDG); the person responsible for the content (§ 18(2) MStV); the applicant's company details,
  which both partner programs ask for (partners.md G1, G4, S1, S2: Suunto speaks of companies and
  organisations only).
- **The usual ways** to meet them without private details: a business or service address that accepts legal
  mail; a company (e.g. a UG) as provider, controller and partner applicant; for the second contact, whatever
  the reviewer accepts in place of a private phone. The site has no forms by design.
- **Already published, now removed:** privacy 2026-10-20 and 2026-10-26 §1 and terms 2026-10-20 §1 carried your
  name and home address, and the Impressum on `main` carries them and your phone. This PR replaces them on the three
  archived pages with "[Provider details removed on 2026-11-27; the provider is named in the current legal
  notice.]" (wording otherwise unchanged; the original stays in git history as the record of consents, D290 item 3). The Impressum is a single page: this PR removes them
  from it, and offers a postal address for service on request by email. It is incomplete under § 5 DDG until a
  business or service address exists (Linear RFT-156 A1; U1, U5, U6). Git keeps the history either way.
- **App Store, later:** Apple asks EU sellers to declare trader status under the Digital Services Act; for
  traders the store shows an address, phone and email. TestFlight doesn't ask.

## 1. The setup the texts describe (facts, with sources)

| # | Fact | Source |
| --- | --- | --- |
| F1 | The services run on Google Cloud in europe-west1 (Cloud Run, Pub/Sub, Scheduler, Secret Manager, Logging, Monitoring, Cloud Trace API on, DNS), behind a global load balancer with Cloud Armor | `infra/gcp/variables.tf:15`, `project.tf:8-33`, `gates.auto.tfvars:16`; D216, D217, D242 |
| F2 | The site is a static export on Firebase Hosting (project `ryftlab-site`): no cookies, no analytics, no access log of RYFT's | D233; web D19, D20 |
| F3 | Supabase in Frankfurt holds the database and the sign-in | `deploy/run/config.env:76`; `docs/SUPABASE.md:11`; D49 |
| F4 | AWS, Vault, RabbitMQ and Grafana Cloud are gone | D246, D3, D236 |
| F5 | Sign-in is Sign in with Apple or Google. **Your setting of 2026-11-26** (email auth off); the app at ea52758 still has the email screens and no Google sign-in, the platform has no Google path | facts.md, rows 1-2 |
| F6 | Mail for `support@ryftlab.de` is Microsoft 365, subscribed through GoDaddy; no sign-in emails are sent any more | D214, D239; your setting |
| F7 | The food diary exists on the platform and is dark (`nutrition.diary_enabled` and `nutrition.enabled` at 0 %); the app has no nutrition screen. CGM, N2R and coaching are dark too and left to a later version | D265-D280; migrations 0043-0052; facts.md |
| F8 | The food catalog is USDA FoodData Central (Foundation, SR Legacy), Open Food Facts and, since 2026-11-27, the BLS 4.0 of the Max Rubner-Institut (CC BY 4.0, imported; twins of curated staples left out). The attribution is on `/licenses` (Data sources); privacy §6, terms and support name it | D296; `scripts/etl/transform.py`; `docs/architecture/nutrition/06-data-source-licensing.md` |
| F9 | Usage analytics: PostHog EU Cloud (eu.i.posthog.com), opt-in, a random installation id, Profile → Privacy → Share usage analytics; the events, IP discarded and no location derived, the EU Standard Contractual Clauses in PostHog's DPA, 12 months. Privacy §7 is the app's text (`app/docs/ANALYTICS.md`) | D231; app `docs/ANALYTICS.md`; the user's answers of 2026-11-27 |
| F10 | Report a problem: Profile → About → Report a problem; diagnostics on by default, no health values | app ea52758 `Ryft/Features/Profile/ReportProblemView.swift:313, 325-346` |
| F11 | Export: account, days, workouts, sessions, manual entries; no journal, nutrition or connections | app ea52758 `Ryft/Features/Profile/DataExport.swift:14-33` |
| F12 | Deletion: everything, the Supabase user, the Apple grant, the connections at the providers (30 days of retries) | `backend/internal/store/store.go:163-192`; `docs/API.md:940-965`; D249, D257 |
| F13 | Garmin and Suunto connections: a foundation against a fake provider only; off in production | `backend/internal/connect/doc.go:18-19`; `deploy/run/config.env:52, 56`; `docs/API.md:997` |
| F14 | Minimum age 16 (terms 2026-10-20 said 13) | `backend/internal/scoring/maxhr.go:9`; app ea52758 `OnboardingSteps.swift:311` |
| F15 | App Attest goes to `warn`: a request without a valid check is logged (`reason`, `app_build`, route group, request identifier; no account, key or token) and still answered; `on` refuses it. Privacy §3 says both | `docs/OPERATIONS.md` §17.4; D245, D247 |
| F16 | The no-watch morning check-in is in the code behind a flag that is off; the app does not offer it yet. Privacy §2, §3, §5, §9, §12 carry the text of the implementation's privacy section; the parts that need the version describing N2R and coaching are not in it | D291-D295, D299; `docs/work/2026-11-26-no-watch-recovery/implementation.md` → Privacy |

## 2. Only you can answer (numbered; the marker in brackets)

| # | Where | What is needed |
| --- | --- | --- |
| U1 | Impressum "Provider", terms §1, privacy §1 | Provider and controller: name (or company) and an address for service, the same in all three (section 0) |
| U2 | privacy §1 | Whether a data protection officer is required (Art. 37 GDPR, § 38 BDSG); the text says none is designated |
| U3 | privacy §5, §7 | The review of every legal basis listed (the text proposes them), including the consent for usage analytics (Art. 6(1)(a) GDPR, § 25(1) TDDDG) |
| U4 | privacy §9 | The competent supervisory authority (follows from U1) |
| U5 | Impressum "Contact" | A second fast way of contact that is not your phone |
| U6 | Impressum § 18(2) MStV | The person responsible for the content |
| U7 | privacy §3, §6 (two markers) | **Google sign-in:** set it up in Supabase and ship it in the app before this version goes into force; then confirm what Google shares and Google's role. Until then the text promises a sign-in that doesn't exist, and email accounts made before 2026-11-26 can't sign in (support says nothing about them: your call) |
| U8 | privacy §4 | Garmin's and Suunto's role (source on the user's instruction, not processors, as the text says) once the agreements are read |
| U9 | privacy §5 | The basis for the App Attest key on the iPhone (§ 25 TDDDG) |
| U10 | privacy §6 (Google Cloud, Firebase, Supabase, Microsoft) | The transfer bases and terms, as the reviewer words them; the DPAs accepted in each console. PostHog is answered (2026-11-27): the DPA is accepted and the basis is the EU Standard Contractual Clauses (Art. 46(2)(c) GDPR; module 2 of the 2021/914 clauses). PostHog Inc.'s certification under the EU-U.S. Data Privacy Framework could not be confirmed, so the text does not name it. The reviewer may still reword it |
| U11 | privacy §6, §8 | Console facts: Cloud Trace storage and retention; Supabase log retention and its auth records; the Microsoft tenant's data location; GoDaddy's access to the mailboxes; how long support emails are kept. PostHog's are answered (2026-11-27): the IP address is discarded and no location is derived, session recording is not used (no screen recordings), retention is 12 months, and deleting an account does not reach the events because their random id is not linked to it (Art. 11 GDPR) |
| U12 | `messages/en.json` `legal.contact.responseTodo` (not this PR's file) | The response time shown on `/support` |
| U13 | terms 2026-11-26 | That the changed terms are announced in the app before they apply (terms §12 says so; the app has no such notice at ea52758) |
| U14 | `deploy/run/config.env` `CONNECT_MIN_POLICY_VERSION` | **Decided 2026-11-27:** the consent cutoff moves to 2026-11-26 in this PR (D259; `docs/OPERATIONS.md` → Moving the consent cutoff: it moves when a change touches health-data processing, which this one does; D290 item 9). No connection is live, so it has no effect today |
| U15 | the legal review as a whole | The questions of `docs/work/2026-11-20-privacy-c2/anwalt.md` (PR #228) that still apply, plus: describing features that are not yet available in a policy put into force (privacy §2); English only for Art. 9 consent |

## 3. Facts the texts depend on that need a fix elsewhere (not legal questions)

| # | What | Where |
| --- | --- | --- |
| P1 | The support page's step list says "Under Data, tap Export my data"; the app has no Data group, the button is "Export data" below the groups | `web/messages/en.json` `legal.steps.export` (PR A's area); app ea52758 `ProfileView.swift:502-506`, `DataExport.swift:6` |
| P2 | The screenshot's alt text names "Change password", which no longer applies | `web/messages/en.json` `legal.steps.alt` |
| P3 | The app still offers email sign-up, login and password reset | app ea52758 `Ryft/Auth/AuthService.swift:93-113`; an app change |
| P4 | `docs/SUPABASE.md` still describes email accounts as a sign-in method | platform docs |
| P5 | The deletion test counts no nutrition or coaching table (deletion relies on FK cascades) | `backend/internal/store/delete_test.go:74-91` |
| P6 | The in-app export leaves out journal, nutrition and connections (the text says "on request") | app ea52758 `DataExport.swift`; `GET /v1/me/nutrition-export` exists, unused |
| P7 | No guard refuses a `TODO(user)` in a published page: this PR's pages pass every check with 24 markers. A check that fails CI on `TODO(user)` in a `status: published` page would block this merge, against the rule of 2026-11-27 (open points stay `TODO(user)`) | `web/tests/legal.test.ts:104-107` (only drafts); proposal, not done here |
| P8 | The "Garmin [device model]" attribution in the app's screens and export, once connections ship | partners.md G9 |

## 4. The version (D290)

`2026-11-26` is the new privacy version: page, `privacy-versions.json`, `PRIVACY_POLICY_VERSION` in
`deploy/run/config.env` and `docker-compose.yml`, in one PR. It is `status: published` (with a date in `effective`), because `scripts/check_policy_in_force.sh` (CI's manifests job, against the base) refuses a PR
that moves the version to a page that is not published. **The merge puts it into force:** api and ingest roll
with the new version, the site job ships the page and checks that `/privacy` shows it, and every user is asked to
consent again before the next upload. The version stays `2026-11-26` after the revision of 2026-11-27: it was never
in force anywhere, so the id is re-used. `effective` is `2026-11-27` (the planned merge day) on privacy and terms;
no guard ties it to the version id (`legal.test.ts` only wants a date; the live check reads the "Version" line). 2026-10-20 and
2026-10-26 keep their pages and words. Terms move to 2026-11-26 the same way (no guard; 2026-10-20 stays at
`/terms/2026-10-20`).

**2026-11-28 (D315, draft #274): D304's bundled version.** Privacy only (terms stay 2026-11-26). Against
2026-11-26: §2, §3, §5, §8 name resting energy, heart rate recovery and body weight from Apple Health, the profile's
goal, sex and weight and what is computed from them and from training (D306-D311); §7 names the sync events (app
#137) and the Quick log action (D314); §13 a dated change line. No new `TODO(user)`. `CONNECT_MIN_POLICY_VERSION`
moves to 2026-11-28 (health processing changed). Merge order and the gate line: D315.

**2026-12-01 (D337): RYFT Age.** Privacy only (terms stay 2026-11-26). Against 2026-11-28: §2, §3 name RYFT Age
(its inputs, an estimate in years, not a diagnosis) and the heart-zone minutes per day with heart-rate minutes outside
sleep, and the new uses of birth year, sex, weight and the morning check-in; §5 the legal basis; §8 the weekly values
(at most 52) and their deletion at a withdrawal or a profile change; §9 the export; §11 adults only (19 calendar years
after the birth year); §12 not a diagnosis; §13 a dated change line. No new `TODO(user)`. The version joins
`model.NamesRyftAge` and `model.NamesProfileBody`; `CONNECT_MIN_POLICY_VERSION` moves to 2026-12-01 (a new purpose).
Before the merge, the smoke account's consent moves forward (OPERATIONS.md → `consent_smoke_account.sql`).

**2026-12-08 (D389, the owner's PR after #337): meal photos, Sentry, RYFT Plus.** Privacy only (terms stay 2026-11-26). Against
2026-12-01: a new §4a, logging a meal from a photo (alpha, adults, a separate consent; what is sent to Anthropic, USA,
and what is not; the photo never stored; drafts 24 h, markers and request records 7 days; AI labelling; photograph
only the food; Anthropic's retention and the transfer as its terms state them); pointers in §§2, 5, 6, 8, 11, 12; §13
a dated change line. **§4b RYFT Plus** (Apple as seller and its own controller; the purchase facts RYFT keeps, the
purchase identifier, the checks with Apple, operator grants; Art. 6(1)(b), unlinked purchases on 6(1)(f); until
deletion, Apple's message records 30 days, unlinked purchases 60 days) and **§7a Sentry** (EU region; what the app and
the servers send and never send; the app's reports opt-in on consent, Art. 6(1)(a) and § 25(1) TDDDG, off by
default, asked with this version and changeable in Profile → Privacy → Crash reports; the servers' own on Art. 6(1)(f);
the transfer, and at most 30 days on the Developer plan, as Sentry's pages state them), with pointers in §§2, 3, 5, 6, 8. §7 keeps the 2026-12-01 events. No new `TODO(user)`;
the lawyer's items are listed in the PR, not in the text. The version joins
`mealPhotoAIPolicies` (its first, on the Anthropic route), `NamesProfileBody` and `NamesRyftAge`; `CONNECT_MIN_POLICY_VERSION` stays
2026-12-01 (connections unchanged). The German draft moves to 2026-12-08. Before the merge, the smoke account's
consent moves forward (OPERATIONS.md → `consent_smoke_account.sql`).

**2026-12-17 published 2026-12-10 (D432).** English is published. German remains a draft pending
counsel’s decision on the binding language (RFT-156). Its alias redirects to the English policy.
The approved §2 wording in each language is:

- EN: “RYFT is available as a beta through TestFlight: first to a small group of testers, then as a public beta. A feature can be switched on for some accounts before others.”
- DE: „RYFT ist als Beta über TestFlight verfügbar: zuerst für eine kleine Gruppe von Testerinnen und Testern, danach als öffentliche Beta. Eine Funktion kann für einzelne Konten früher eingeschaltet werden als für andere.“

Two corrections before publication, in both languages: §9 points to §4a (not §10) for the meal-photo drafts and
request records, and §3 gives the heart-zone minutes to adults "who consented to a version of this policy that
describes them" (it said "this version"; 2026-12-01 and 2026-12-08 grants count too).

U14 is answered. The connection consent cutoff moves to 2026-12-17 under D259 because health processing
changes, including what a Garmin connection delivers. All open counsel items carry forward.

**2026-12-17 (D421, web D29): public beta draft, prepared 2026-12-08.** EN and DE have draft permalinks with
no effective date. `/privacy` and the running consent version stay 2026-12-08. §3 completes F16 (check-in
bedtime for N2R and check-in readiness for coaching), names GPS, live Bluetooth heart rate, tracker setup,
training import exercises, hydration and sex for Strain. §4 names the Garmin connection. §§4a–4e cover the
correction memory, Plus purchase history, the Nutrition pilot and sex as a coaching input, the daily brief,
athlete status, decision history, guardrail notification and separate AI coach note. §§5, 6, 8, 9 and 13 carry
the corresponding bases, recipients, retention, rights and change line. §7 keeps the Quick log event and names the
beta's opt-in analytics events (meal photo, hydration, coach, opened notifications, morning check-in, Plus, onboarding
step results, the new screens; the owner's approval of 2026-12-08). §§6–8 say PostHog deletes events after at most
12 months, currently after 30 days (the owner checked the plan on 2026-12-08).
The naming lists and the draft are in D421. An answer by disclosure below records what the notice says.
Contract checks, implementation checks and counsel's legal judgments stay open where listed.

| Item | Answer by disclosure or open |
| --- | --- |
| U1 | Open. Controller's legal identity and service address. |
| U2 | Open. DPO assessment. |
| U3 | Answered by disclosure in 2026-12-17 §§4a, 4e, 5, 7 and 7a for the proposed bases and separate choices. Counsel's review of those bases remains open. |
| U4 | Open. Competent supervisory authority. |
| U5 | Open. Second contact channel. |
| U6 | Open. Person responsible for site content. |
| U7 | Answered by disclosure in 2026-12-17 §§3 and 6 for Google sign-in's availability and conditional data flow. App and Supabase setup, actual fields and role, and earlier email accounts remain open. |
| U8 | Open. 2026-12-17 §§4 and 6 keep 2026-12-08's wording (Garmin delivers on the user's instruction under its own terms, not as RYFT's processor; Suunto only through Apple Health). D257 leaves Garmin's role to phase 2: the agreement and the role are counsel's. |
| U9 | Open. App Attest device-storage basis under §25 TDDDG. §5 gives RYFT's GDPR basis. |
| U10 | Answered by disclosure in 2026-12-17 §§4a, 4e, 6 and 7a for the stated cloud routes and transfer terms. Accepted DPAs, processor chains, transfer bases and Microsoft terms remain open as applicable. |
| U11 | Open. Trace, auth and support retention and mailbox access. The earlier PostHog facts remain disclosed in §§6–8. |
| U12 | Open. Support response-time decision. |
| U13 | Open. App notification of amended terms. |
| U14 | Answered at publication (D432). The connection cutoff moves to 2026-12-17. |
| U15 | Answered by disclosure in 2026-12-17 §§2, 4c–4e for the planned beta features and the separate note consent. Counsel's C2 questions, advance disclosure and language for Art. 9 consent remain open. |
| P1 | Open. Support export steps. |
| P2 | Open. Screenshot alt text. |
| P3 | Open. Legacy email sign-up, login and reset screens. |
| P4 | Open. Supabase documentation about email accounts. |
| P5 | Open. Deletion test coverage. Actual retention and erasure are disclosed in §8. |
| P6 | Answered by disclosure in 2026-12-17 §§4b, 8 and 9 for access on request and the account-data services. App export coverage remains open. |
| P7 | The EN draft follows the 2026-11-27 rule. The proposed published-page marker guard remains open. |
| P8 | Open. Garmin model attribution in the app and export. |

Lawyer items 1–25 below use the numbering in
[`pr-body.md`](../../docs/work/2026-12-07-privacy-meal-photo/pr-body.md). The accompanying
[`review.md`](../../docs/work/2026-12-07-privacy-meal-photo/review.md) points are carried forward below.

| Item | Answer by disclosure or open |
| --- | --- |
| 1 | Answered by disclosure in 2026-12-17 §§4a, 4e, 5 and 11. Counsel to confirm the consent design and adult cutoff. |
| 2 | Answered by disclosure in 2026-12-17 §4a (photograph only the food). Sufficiency for third parties remains open. |
| 3 | Open. Classification of recognised foods under Art. 9. |
| 4 | Answered by disclosure in 2026-12-17 §§4a and 9 (records available at the time of the request). Review of Art. 15 scope remains open. |
| 5 | Answered by disclosure in 2026-12-17 §§4a and 4e (AI labelling). Confirm Art. 50 compliance. |
| 6 | Answered by disclosure in 2026-12-17 §§4a and 8 (confirmed meals stay after withdrawal). |
| 7 | Answered by disclosure in 2026-12-17 §§4a and 6 for the meal-photo route and stated SCCs. Verify the DPA, transfer mechanism, assessment and consent coverage. |
| 8 | Answered by disclosure in 2026-12-17 §4a for the stated API retention. Confirm current terms and the role for flagged content. |
| 9 | Open. Processor due diligence, Art. 30 record and DPIA. |
| 10 | Answered by disclosure in 2026-12-17 §4a as a description of Anthropic's terms. Counsel to confirm wording. |
| 11 | Open. Anthropic contracting entity. |
| 12 | Open. Binding language. The German front matter and existing marker record its draft status. |
| 13 | Answered by disclosure in 2026-12-17 §§4a, 5 and 8 (per-account cost, proposed basis and period). Balancing and retention review remain open. |
| 14 | Answered by disclosure in 2026-12-17 §§4b and 5 (proposed contract basis). Counsel review remains open. |
| 15 | Answered by disclosure in 2026-12-17 §§4b and 9 (access to Plus purchase history). Art. 20 scope and app export remain open. |
| 16 | Answered by disclosure in 2026-12-17 §§4b, 5 and 8 (60 days and proposed legitimate interest). Balancing remains open. |
| 17 | Answered by disclosure in 2026-12-17 §§4b and 6 (Apple as seller and controller, status checks and order linking). Confirm scope under Apple's terms. |
| 18 | Answered by disclosure in 2026-12-17 §§4b, 8 and 10 (operator grants, note and retention). Limits on note content remain open. |
| 19 | Answered by disclosure in 2026-12-17 §§5 and 7a (separate crash-report opt-in and §25 basis). Counsel to confirm validity and the app's switch and pending-report behavior. |
| 20 | Answered by disclosure in 2026-12-17 §§5 and 7a (server purpose and proposed legitimate interest). Balancing remains open. |
| 21 | Answered by disclosure in 2026-12-17 §§6 and 7a for the stated DPF and SCC basis. Verify Sentry terms, certification and US metadata. |
| 22 | Open. Sentry identifiability and Art. 11 rights. |
| 23 | Answered by disclosure in 2026-12-17 §§7a and 8 for the stated 30-day ceiling. Verify the plan, contract and wording. |
| 24 | Answered by disclosure in 2026-12-17 §§4b and 9 for access to operator grants. Counsel to confirm access to the internal note and its presentation. |
| 25 | Answered by disclosure in 2026-12-17 §§3, 5, 6, 8, 9 and 12 (sticker and drink data, Apple Health, Firebase request, guide and account export). Counsel to review Art. 9, URL identifiability, wording and device permissions. |

Additional open checks from the meal-photo review include the Sentry SDK's installation ID, sessions,
breadcrumbs, pre-consent storage and device retention, the provider terms cited from excerpts, the deployed
model and production flag settings, and App Store privacy answers for purchases and crash data. Verify the
C2 request-record schedule, processor terms and training settings, the app's GPS and strap storage paths,
the Garmin partner scope and terms, and the M12 setting default and small-count disclosure. The M12 rate
table has no account identifier. Its threshold limits disclosure and does not establish legal anonymisation.

### Recognition memory and correction rates (D397–D406)

**Lawyer item.** Does Art. 9 GDPR permit “Learn from my corrections” to default on for accounts with a
current, separate meal-photo AI consent and health-data consent, or must the account expressly opt in to
recognition memory? Review the disclosure for correction counts, including the risk that a rare label
could identify a person to someone who already knows their eating habits. Keep
`nutrition.recognition_memory` off until counsel answers and the owner approves the disclosure for publication.

**English draft**

When “Learn from my corrections” is on and you have given the applicable consents, RYFT can remember the
catalog food and amount you chose for a label in a meal-photo suggestion. This helps RYFT rank suggestions
for your account. We delete a remembered selection 12 months after you last corrected it or used it again
by confirming a personal suggestion. You can erase your recognition memory in the app. Turning off
learning, withdrawing either consent or deleting your account also erases it. The memory is available in
your nutrition export and stays within RYFT's catalog matching.
We separately count how often suggestions are kept, changed, removed or added, by day, food label and
language, without account identifiers. We collect these counts independently of your learning setting to
assess meal-photo suggestions. Only authorised operators can see totals for a date range. Counts below five
are suppressed and daily counters are deleted after 400 days.

**Deutscher Entwurf**

Wenn „Aus meinen Korrekturen lernen“ aktiviert ist und du die erforderlichen Einwilligungen erteilt
hast, kann sich RYFT merken, welches Lebensmittel aus dem Katalog und welche Menge du zu einer
Bezeichnung in einem Mahlzeitenfoto-Vorschlag ausgewählt hast. Damit kann RYFT die Vorschläge für
dein Konto besser sortieren. Wir löschen eine gespeicherte Auswahl zwölf Monate nach deiner letzten
Korrektur oder Bestätigung des persönlichen Vorschlags. Du kannst diese Daten in der App löschen. Wenn
du das Lernen ausschaltest, eine der beiden Einwilligungen widerrufst oder dein Konto löschst, werden die
Daten ebenfalls gelöscht. Du findest sie in deinem Ernährungsexport. RYFT verwendet den Erkennungsspeicher
ausschließlich für die Suche im Katalog.
Wir zählen getrennt davon pro Tag, Lebensmittelbezeichnung und Sprache, wie oft Vorschläge übernommen,
geändert, entfernt oder ergänzt werden. Dabei speichern wir keine Kontokennungen. Wir erheben diese
Zahlen unabhängig von deiner Lerneinstellung, um die Mahlzeitenfoto-Vorschläge zu bewerten. Nur
autorisierte Mitarbeitende können Summen für einen Zeitraum abrufen. Werte unter fünf werden
ausgeblendet. Die täglichen Zähler werden nach 400 Tagen gelöscht.

## 5. Before the merge, and after

Since 2026-11-27 (the user's rule): the pages are published as they are, and the open points below do not block the
merge. The `TODO(user)` markers stay in the text until the user answers; a lawyer reviews the published texts later
(Linear RFT-155).

1. `npm run check:policy`, `npm run brand`, `npm test`, the build, the e2e tests, all green in CI.
2. `CONNECT_MIN_POLICY_VERSION` is decided (U14: 2026-11-26); the merge asks every user to consent again.
3. Mark the PR ready and merge; the merge deploys (D290 lists the order).

Open after the merge, none of it blocking: U1-U15 (every `TODO(user)` resolved in the content files and U12 in
`messages/en.json`), the legal review (RFT-155), and Google sign-in live in the app (U7), or the text changed to
say what is live.
