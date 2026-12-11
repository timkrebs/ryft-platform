# Privacy 2026-12-17 scope review

RFT-220 · D433 · 10 December 2026

**Lead's correction (after round 2).** The change notes for 2026-12-08 and 2026-11-28 in Section 13 record what
those versions changed. They are restored verbatim. The "Revised" entries below for those two notes no longer apply.
Only the note for 2026-12-17 itself is narrowed. The security-privacy review found nothing blocking in the backend.
It asked for the confirm route to answer the flag's 404 before the naming 403, which is fixed.
The code review of #375 and #376:
- Fixed: the published-version guard in `account_test.go` exempts only 2026-12-17, so any later version must decide.
- Fixed in #375: the cross-PR conflict (the standalone `n2rRecompute` read the real pilot list).
- Left open: no notify test for a version outside `NamesCoachBrief`. Reading the code shows `morning()` runs unconditionally.
- Left open: `TestBetaScopeWrites` has no `CONSENT_ENFORCE=off` case.
- Left open: the new `ErrConsentRequired` in `n2r_guidance.go` maps to a 500 if reached. Today it can't be reached.

## Owner decisions before publication

- Should athlete status ship? Section 4d retains the status, its dates, Trends and the Strain target. The switch shares the coach flag.
- Please confirm removal of both direct wearable connections. Apple Health sources remain covered.
- Should section 4b and its related disclosures remain? The draft describes App Store purchases and operator grants generally. It makes no promise that beta testers can buy Plus. The purchase flag is off.
- No new `TODO(user)` was needed. The German front matter and existing counsel question about the binding language remain.

## Consent and naming lists

| Use | Result under 2026-12-17 |
| --- | --- |
| Profile body, athlete status, RYFT Age, sex for Strain | Retained in `profileBodyPolicyVersions`, `athleteStatusPolicyVersions`, `ryftAgePolicyVersions` and `sexInStrainPolicyVersions`. |
| Decision history, nutrition pilot, sex for coaching, public meal photos | Removed from `coachDecisionPolicyVersions`, `nutritionPilotPolicyVersions`, `sexInCoachingPolicyVersions` and `mealPhotoPublicPolicyVersions`. These lists are empty. |
| Meal-photo provider and hydration | Removed from `mealPhotoAIPolicies`, `hydrationPolicyVersions` and the smoke fixture `HYDRATION_POLICIES`. Their published 2026-12-08 entries remain. |
| Food diary | `NamesFoodDiary` retains all six published versions. An unlisted serving policy refuses meal, custom food, favorite, submission and calorie-goal writes, including confirming a photo draft as a meal. Stored diary days, catalog lookups, exports and erasure keep their existing access rules. |
| Direct connections | `NamesDirectConnections` lists 2026-12-01 and 2026-12-08, the published versions from the configured cutoff. The serving version gates new connections and pushes. The inbox and consumer also require a listed grant at or above the configured minimum. Stored connections can still be listed and disconnected. |
| Daily coach brief | `NamesCoachBrief` retains all six published versions for the base brief and its notification routing. Nutrition guidance and the coaching briefing use the separate pilot list. |
| Coach AI consent | The API only implements the meal-photo purpose. The coach purpose already returns 404. There is no coach AI naming list in this checkout. |

In `backend/cmd/api/beta.go`, `postConsent` returns 422 for a version other than the one in force before calling `GrantConsentSeen`. Removing the unpublished draft from a list therefore revokes no grant. Hydration writes require a serving version that names hydration in every consent-enforcement mode. The published ledger ends at 2026-12-08. A hypothetical cutover also closes image admission for an allow-listed account retaining an older meal-photo AI grant, and keeps diary writes, new direct connections, direct uploads and the daily brief outside the draft scope.

## Tests

- **Consent and retained uses.** `TestUnpublishedBetaConsentRefused` calls the consent handler with the published version configured. `TestBetaScopeWrites` exercises hydration, N2R, the diary and both brief routes with flags enabled. `TestCoreBetaKeepsProfileStatusAndAge` exercises the profile, status and adult Age endpoints. The policy table has positive cases for all four retained uses. Existing Strain calibration covers its sex-specific weighting.
- **Model admission.** `TestDraftStopsAllowListedMealPhotoWithPreviousAIGrant` covers both the refused new grant and upload under a retained AI grant, including the photo counter and a zero-call recorder. `TestMealPhotoRollout`, `TestMealPhotoPublicPolicyGrant`, `TestRecognitionPolicyPublicGrant`, `TestRecognitionPublicPolicyAdmissionAndDispatch` and `TestRecognitionAdmissionReadsLiveRollout` now distinguish an enabled percentage rollout from consent to it. Published allow-list coverage and the claim and final-send rechecks remain.
- **Coach and direct writes.** `TestCoachProducerAsNotifyRole` checks the queue and decision history under the draft and keeps its positive service-role case separately. `TestCoachingPolicyRollbackKeepsSexNeutral` also denies database access to the profile during the draft refusal. `TestApplyDirectRechecksConsentAfterParsing` now covers a new grant to the draft while an earlier grant is still active, both for incoming data and for an earlier pending delivery.
- **Old naming assertions.** `TestSensitivePolicyVersionsMatchPrivacyPages`, `TestNamesCoachDecisions`, `TestNamesMealPhotoAIOnlyNamingVersions`, `TestNamesMealPhotoPublic`, `TestNutritionPilotRequiresNamingPolicy` and `TestScoringRuntimeGatesDecisionLogByServingPolicy` now expect the draft exclusions. `TestAPIPolicyRollbackClosesDraftUses` retains its explicit draft grant.
- **Positive fixtures.** The API nutrition harness, ingest body-mass tests, coach day and guardrail delivery fixtures use an explicit test-only naming policy for successful pilot operations. The glucose, recovery bedtime, webhook-to-briefing and evaluation tests retain their positive coverage independently of the real draft.
- **Legal text.** The English and German legal tests check the morning check-in, status, the 400-day window and the absence of the removed feature vocabulary. The existing draft and alias checks remain.
- **Round two coverage.** `TestBetaScopeNamingListsMatchPublishedVersions` checks the three new lists against the published ledger and exercises the draft, an unlisted January version and an empty version. `TestDraftDiaryReadsAndErasure` seeds a stored meal and checks POST 403 with `consent_required`, GET 200 with one meal, and DELETE 204. `TestBetaScopeWrites` also covers photo confirmation. `TestHydrationConsentMustNameHydration` exercises on, warn and off.
- **Direct connections.** `TestUnnamedConnectionPolicyPreservesStateAndDisconnect` covers start, confirm, listing and disconnection across cutover. `TestUnnamedServingPolicyRefusesDirectPushAndQueuedItem` checks both draft and January pushes and queued work against an older naming grant. The cutoff tests cover unlisted grants and a stricter configured minimum. Existing connection and pilot fixtures use listed versions where a positive path needs them.
- **Verification.** Formatting, Go vet, lint, Cloud Run manifest checks, the web tests and the web build passed. Vitest reported 439 passed and 39 skipped. The naming-list and ingest cutoff/refusal tests passed. PostgreSQL-backed tests, including the diary cutover, skipped without a throwaway database. The full Go suite failed on local listener binds, including a lifecycle test timeout. The same sandbox restriction prevents Hosting emulator E2E. The requested backend search found no new matches against HEAD.

## Files changed in round two

| Non-test file | Change |
| --- | --- |
| `backend/internal/model/account.go` | Defined the food diary, direct connection and daily brief naming lists, exposed the connection versions to SQL and moved the unpublished-grant proof above the lists. |
| `backend/cmd/api/nutrition.go` | Applied the diary naming check and current-consent gate to routes that write diary data. |
| `backend/cmd/api/meal_photo_routes.go` | Required a diary-naming serving policy before confirming a draft as a meal. |
| `backend/cmd/api/hydration.go` | Checked the serving version for writes even with consent enforcement off. |
| `backend/cmd/api/connections.go` | Used the connection naming list for provider availability and OAuth admission while retaining access to stored connections and disconnection. |
| `backend/cmd/ingest/connect.go` | Checked the serving version for pushes and rechecked both the serving version and the account grant when consuming queued records. |
| `backend/internal/store/inbox.go` | Tested the current grant against the naming array and configured cutoff at inbox admission. |
| `backend/internal/store/direct.go` | Rechecked the current and admitting grants against the naming array under the inbox lock, including the legacy receive-time path. |
| `backend/internal/store/n2r_guidance.go` | Checked the serving pilot policy before the briefing or guidance reads nutrition data. |
| `backend/internal/coach/day.go` | Required a current grant to a policy covering the base daily brief. |
| `backend/internal/notify/coach.go` | Used the daily brief list to choose the morning notification and guardrail path. |
| `docs/API.md` | Documented the diary write refusal and retained read, export and erasure behavior in the D433 changelog row. |
| `docs/status/2026-12-10-privacy-1217-beta-scope.md` | Recorded round two and outstanding verification. |
| `docs/work/2026-12-10-privacy-1217-beta-scope/review.md` | Updated naming lists, tests, verification and the round-two file inventory. |

## English sentence changes

The entries below reproduce the original wording of every removed or shortened sentence, grouped by the original section. Replacement text appears directly after its source group. Headings are identified separately.

### 2. What RYFT is

**Original**

> The beta includes the morning check-in and drink logging (Section 3), the food diary, glucose imports and Nutrition-to-Recovery and coaching pilot (Section 4c), and the daily coach brief and athlete status (Section 4d).

> GPS recording and live heart rate apply once activity recording is available in your app (Section 3).

> The beta plans to offer Garmin direct connections and the AI coach note.

> Their processing applies where available in your app version (Sections 4 and 4e).

> The coach note needs RYFT Plus and its own consent (Section 4e).

> Logging a meal from a photo needs its own consent too (Section 4a).

**Revised**

> The beta includes the morning check-in (Section 3).

### 3. What we process

**Original**

> **Your account:** an account identifier; how you sign in, with Sign in with Apple or with your Google account; the email address and name that Apple or Google shares with RYFT (with Sign in with Apple possibly a private relay address from Apple, and your name only if you share it); with Google also your Google account identifier and, if your Google profile has one, the link to your profile picture, which Supabase stores with your sign-in (Sign in with Google is not offered yet; this describes it once the app offers it); for Sign in with Apple a token, stored encrypted, which we use only to revoke the sign-in when you delete your account; the beta invite code you redeemed, if any; your time zone; when you last used the app.

**Revised**

> **Your account:** an account identifier; how you sign in, with Sign in with Apple or with your Google account; the email address and name that Apple or Google shares with RYFT (with Sign in with Apple possibly a private relay address from Apple, and your name only if you share it); with Google also your Google account identifier and, if your Google profile has one, the link to your profile picture, which Supabase stores with your sign-in; for Sign in with Apple a token, stored encrypted, which we use only to revoke the sign-in when you delete your account; the beta invite code you redeemed, if any; your time zone; when you last used the app.

**Original**

> **Health data from Apple Health**, only the types you allow: heart rate, heart rate variability (SDNN), resting heart rate, respiratory rate, blood oxygen (SpO₂), VO₂ max, active energy, steps, sleep (in bed, asleep, core, deep, REM, awake), workouts (type, start and end, average and maximum heart rate, energy, distance), and, resting (basal) energy, heart rate recovery (how far your heart rate drops in the minute after exercise) and body weight; the identifier Apple Health gives each record (so that no record is counted twice), and the names and bundle identifiers of the apps and devices that recorded them.

**Revised**

> **Health data from Apple Health**, only the types you allow: heart rate, heart rate variability (SDNN), resting heart rate, respiratory rate, blood oxygen (SpO₂), VO₂ max, active energy, steps, sleep (in bed, asleep, core, deep, REM, awake), workouts (type, start and end, average and maximum heart rate, energy, distance), and resting (basal) energy, heart rate recovery (how far your heart rate drops in the minute after exercise) and body weight; the identifier Apple Health gives each record (so that no record is counted twice), and the names and bundle identifiers of the apps and devices that recorded them.

**Original**

> RYFT also computes your training load (cardio, from heart rate and rated workouts, and muscular, from strength training; the last 7 days against the last 28), how recovered each muscle group is after strength training, your net energy for a day (the food you logged against your active and resting energy; resting energy from Apple Health or, without it, estimated from your weight, birth year and sex), your VO₂ max with its change over 7 days, your heart rate recovery and your active time.

**Revised**

> RYFT also computes your training load (cardio, from heart rate and rated workouts, and muscular, from strength training; the last 7 days against the last 28), how recovered each muscle group is after strength training, your VO₂ max with its change over 7 days, your heart rate recovery and your active time.

**Original**

> RYFT uses your sex and weight to estimate your resting energy when Apple Health has none (above) and, for RYFT Age, to compare your VO₂ max with what is typical for your age, sex and weight, and your goal to choose what the app suggests and to pre-fill the food diary's training goal.

**Revised**

> RYFT uses your sex and weight for RYFT Age to compare your VO₂ max with what is typical for your age, sex and weight, and your goal to choose what the app suggests.

**Removed**

> The separate use of sex in the coaching plan is described in Section 4c.

**Original**

> It compares your estimate with your usual and looks for explanations in the previous day’s journal and meals.

**Revised**

> It compares your estimate with your usual and looks for explanations in the previous day’s journal.

**Removed**

> Without a measured sleep onset, a reported bedtime can replace the planned bedtime in the evening’s nutrition and recovery calculations.

> When overnight heart-rate variability and its baseline are insufficient, coaching uses the check-in to assess readiness and adapt the plan (Section 4c).

**Removed**

> **Food diary:** the meals you log (when, your time zone and the day, the type of meal, how you entered it, a name and notes you write, and per food its name, brand, amount and portion and the nutrient values at the time you saved it), foods you create yourself, foods you suggest for the shared catalog, and your calorie goal with its earlier values.

> RYFT computes daily nutrient totals and a nutrition score from them.

> What you search for and the barcodes you scan are used to find foods and are not stored.

> The Nutrition-to-Recovery and coaching pilot is described in Section 4c.

> **Drinks:** you log a drink by hand or by touching an NFC sticker with your iPhone.

> A sticker holds only a web link with a random identifier (`https://ryftlab.de/h/…`); it holds no name and no health data.

> RYFT stores the stickers you set up in your account (name, volume, drink type and mode); your drink logs (time, amount, drink type, caffeine and the hydration amount RYFT computes from them); and, for each log written to Apple Health, the identifier of that Apple Health entry, so that undoing the log can remove it there too.

> With your permission in iOS, RYFT writes water and caffeine to Apple Health, and reads the water other apps wrote there to show your daily total; you can change these permissions in iOS Settings at any time.

> The daily guide uses your current weight (a default of 2.5 litres without it) and, if you are enrolled in Nutrition-to-Recovery and hold current health-data consent, an estimate of sweat loss using workout minutes and the profile’s sweat rate or its default.

> This is a guide value.

> RYFT keeps drink logs and sticker settings with your account and offers an account export (Sections 8 and 9).

> The signed-in app resolves a sticker for your account.

> The fallback at ryftlab.de/h/… is a static page in English and German with no analytics.

> Firebase Hosting receives the web request, including the address of the page and your IP address (Section 6).

> The page itself does not read the sticker identifier.

> **GPS recording.** Once activity recording is available in your app, RYFT uses your location with your iPhone’s permission, only during an activity recording, including when its screen is locked, to calculate distance, pace, splits and elevation on the phone.

> RYFT does not use your location outside a recording, in the background or otherwise.

> Saving the route is your choice for each activity.

> If you save it, RYFT first removes, on the iPhone, the points inside the privacy zones you set (the zones themselves stay on the iPhone and are never uploaded, exported or logged).

> It then stores the route with the activity on your iPhone and, when the activity is saved to your RYFT account, on the RYFT servers, as health data like the rest of the activity; with your permission it can also write the trimmed route to Apple Health.

> Deleting the activity or your account deletes the route RYFT holds, on the iPhone and on the servers.

> Deleting the activity also removes the workout and route that RYFT wrote to Apple Health.

> An Apple Health copy can remain after you delete the account and can be removed in Apple Health.

> **Live Bluetooth heart rate.** Once activity recording is available in your app, RYFT can read and display heart rate during a recording from a compatible chest strap you connect.

> RYFT processes the readings on your iPhone and stores the time and heart rate of each sample with the activity, on your iPhone and, when the activity is saved to your RYFT account, on the RYFT servers.

> They are health data, stored and deleted like heart rate from Apple Health, under the same consent (Section 5).

> If a tracker’s own app writes heart rate there, those readings can reach RYFT through the usual Apple Health sync if you allow it.

### 4. Direct connections to Garmin and Suunto

Entire section removed.

**Removed**

> You can connect Garmin directly where the connection is available in your app version.

> You start the link in RYFT, sign in at Garmin and grant access there.

> The app shows what RYFT will read before you connect.

> Suunto data still reaches RYFT through Apple Health (Section 3).

> A direct Suunto connection is not available.

> **What Garmin delivers.** RYFT receives the sleep stages and times Garmin records and overnight heart rate variability (RMSSD) for sleep, recovery and readiness.

> It receives data from the time you connect onwards, within the permissions you grant.

> The direct coaching relay is separate and does not receive Garmin workouts (Section 4c).

> **What RYFT keeps.** RYFT stores Garmin’s account identifier, the permissions you granted, connection and last-delivery times, and the access and refresh tokens.

> The tokens are encrypted in RYFT’s database (Section 6).

> Only the service that links and disconnects accounts has the key in Google Cloud Secret Manager.

> The service that receives data does not have the tokens.

> A delivery is kept until processed.

> A delivery that cannot be processed is kept for up to 14 days in total.

> The record of a processed or dropped delivery (kind, record identifier, checksum and times) is kept for 30 days after processing or dropping it.

> The imported readings are kept as health data.

> New deliveries require the health-data consent described in Section 5.

> **Disconnecting.** You can disconnect in RYFT or revoke access in Garmin.

> RYFT then deletes the records that came through the connection and recalculates the affected scores.

> Disconnecting in RYFT or deleting your RYFT account also asks Garmin to end RYFT’s access.

> If that cannot be confirmed at once, RYFT retries for up to 30 days, keeping the encrypted tokens and the identifiers needed for the retry, then deletes them.

> Data from the same device that reached RYFT separately through Apple Health follows the Apple Health deletion rules.

> **Garmin’s role.** Garmin delivers your data on your instruction under its own terms and privacy policy; it does not process data for RYFT.

### 4a. Logging a meal from a photo (only with your separate consent)

Entire section removed.

**Removed**

> Adults with access to the meal-photo feature in RYFT Plus can choose to log a meal from a photo (Section 11).

> RYFT asks for a separate consent before sending a photo.

> **What happens:** you take or choose a photo of your meal in the app.

> RYFT's server checks the photo, removes its metadata (such as where and when it was taken) and makes a new copy of it, at most 1,568 pixels on its long side.

> Only that copy is sent, with the language and the country of the food catalog you use, to an AI model by Anthropic (Claude), which suggests which foods and drinks the photo shows and roughly how much of each.

> RYFT then looks these suggestions up in its own food catalog.

> The model never supplies nutrient values: they come from the catalog, as when you search.

> Nothing is added to your food diary until you have checked the suggestions, changed, removed or added foods, and confirmed.

> **What is not sent:** your account identifier, name or email address, your device, or any other data RYFT holds about you.

> Apart from what the photo itself shows, nothing in the request tells Anthropic who you are.

> **Photograph only the food.** A photo can show more than your plate: people, faces, documents or your surroundings.

> Please point the camera at the food and drinks only.

> The model is instructed to describe food and drinks only, never a person.

> **The suggestions come from AI.** They are generated by an AI model, and the app marks them as AI-generated.

> They can be wrong or incomplete, and the amounts are estimates: check them before you confirm.

> **Who receives the photo:** Anthropic, a company based in the USA, which provides the Claude models through its API and processes the photo on RYFT's behalf, as RYFT's processor, under the data processing addendum that is part of RYFT's contract with Anthropic.

> The photo is processed outside the EU, in particular in the USA.

> For this transfer RYFT relies on the EU Standard Contractual Clauses (Art. 46(2)(c) GDPR) included in that addendum.

> Anthropic's terms say that API inputs and outputs (here the photo and the model's answer) are not retained by default; that Anthropic may keep them where the law requires it, and for up to 2 years if its automated safety systems flag a request as violating its usage policy; and that they are otherwise deleted within 30 days at the latest.

> They also say that data Anthropic keeps is never used to train its models without RYFT's express permission.

> RYFT does not give that permission.

> **What RYFT keeps:** RYFT never stores the photo.

> It exists only in the memory of the server while your request is answered and is not written to the database, the logs or anywhere else.

> The suggestions are kept as a draft for 24 hours, so that you can check them: the recognised foods and drinks with their amounts, the model's assumptions, alternatives and questions, how sure it was, the matching catalog foods, the meal's time, time zone and type, the language, whether you took or chose the photo, which model made the suggestions and when, and, if it failed, why.

> When the draft expires, or earlier when you confirm or discard it, its content is deleted, and a marker (its identifier, its state, when it was made and expires, and, after a confirm, which meal it became) stays until 7 days after the photo was sent, so that the app can tell you what happened to it; then the marker is deleted too.

> So that a request whose answer was lost is never sent twice, RYFT keeps a record of each request, without the photo; the meal details and the country in it are deleted once the draft is stored, or about 24 hours after the request, and the record 7 days after the request.

> Your account has a daily limit for photos (normally 20) and a separate daily limit for images RYFT could not accept for analysis.

> RYFT keeps a daily count for each limit and deletes these counts 2 days after the day they count.

> There is also a shared monthly spending limit across all accounts.

> To keep track of the feature's cost, RYFT keeps per month how many requests were made for your account and their technical cost (the amount of text the model read and wrote, and the price), until you delete your account (legitimate interests, Art. 6(1)(f) GDPR).

> RYFT also keeps your choice on this consent and its history (granted or withdrawn, when, under which version of this policy and with which app version), until you delete your account, to be able to show it (Art. 7(1) GDPR).

> **A confirmed meal** is a meal in your food diary like any other (Section 3), kept and deleted like the rest of the diary (Section 8).

> It is stored with the fact that it was logged from a photo (whether you took or chose it) and, for each food, whether you kept the suggested amount unchanged.

> **The legal basis is your separate, explicit consent** (Art. 6(1)(a) with Art. 9(2)(a) GDPR), which RYFT asks for on its own screen before your first photo, apart from your consent to health data processing (Section 5), which this feature needs as well.

> It is voluntary: if you say no, you can still log every meal by search, barcode or by hand.

> You can withdraw it at any time in the app (Profile → Privacy).

> Withdrawing stops sending photos at once and deletes your drafts, their markers and the request records.

> A photo already on its way is not recalled, but its suggestions are not stored.

> Meals you have already confirmed stay in your food diary until you delete them.

> Withdrawing your consent to health data processing deletes the same data too.

> Withdrawing does not affect the lawfulness of what was processed before.

> **Your rights** (Section 9): drafts are not part of the app's export; meals you confirmed are part of your food diary.

> On request, we tell you which drafts, markers and request records exist at that time, with your choices on this consent and their history, the daily counts and the monthly request counts and costs.

> **Learning from corrections.** The correction setting starts on where it is available.

> While it is on and the meal-photo and health-data consents are current, RYFT remembers when you change a suggested food or amount.

> It keeps the recognised label and language with the food and amount you chose, how often you chose it and when it was last used.

> It uses this memory to rank suggestions for you on RYFT’s servers.

> The memory does not go to the model or train it.

> You can switch learning off in the app or erase the memory.

> RYFT deletes unused memory after 12 months and also erases it when you switch learning off, withdraw either consent or delete your account.

> While learning is on, RYFT also counts corrections each week (Monday to Sunday, UTC), per food in the catalog (or one fixed "other" group) and language, by outcome: kept, food changed, amount changed, removed or added.

> Each account counts at most once per count.

> RYFT keeps track of which accounts contributed to each count so that each counts once and its contribution can be removed if the account is erased.

> RYFT deletes the list of accounts behind a week's counts when the scheduled cleanup finalizes that week after it ends.

> Until then, your stored contributions are included in your account export on request.

> After the cleanup, RYFT keeps only the totals, without account identifiers or text you entered.

> The operator sees a week's counts only after the cleanup finalizes it and only if at least 20 accounts contributed that week.

> A count is hidden when fewer than 5 accounts are in it or fewer than 5 of that week's accounts are outside it.

> RYFT deletes the totals after 400 days.

### 4c. Nutrition-to-Recovery, glucose imports and coaching

Entire section removed.

**Removed**

> RYFT processes pilot data when the pilot is enabled for your account and you have given health-data consent to the current privacy policy that describes it.

> **Nutrition-to-Recovery (N2R).** If you enrol, RYFT uses your food diary, body weight, the settings you supply (such as your planned bedtime, next workout and sweat rate), workout dates and load, sleep timing, overnight heart-rate variability and resting heart rate to estimate how food and workout timing relate to your next morning’s recovery.

> It uses your reported bedtime when measured sleep onset is missing and can use your check-in to assess readiness.

> RYFT estimates energy and carbohydrate needs, shows the evidence it has, and suggests food from its catalog.

> **Glucose and weight imports.** You can import timestamped readings from a continuous glucose monitor into your account.

> RYFT uses these readings to estimate how glucose changed around meals and include that evidence in your nutrition scores.

> You can erase the readings separately.

> RYFT uses body weight you enter or permit it to read from Apple Health for your current weight and coaching weight trend.

> Weight readings from Apple Health follow the sync and deletion rules in Sections 3 and 8.

> **Training-to-Nutrition coaching.** With an adult goal profile, RYFT uses your goals, training and planned sessions, calorie and nutrient intake, weight trend, height, birth year, optional body fat and feedback such as effort or digestive discomfort.

> It uses the sex you entered to estimate resting energy, account for workout physiology and estimate energy availability for your coaching plan.

> RYFT uses these estimates to set energy and nutrient targets and adjust the plan based on the evidence available.

> **Scheduled processing.** Regular jobs on RYFT’s servers pair a day’s food and training records with the next morning’s readings, update estimates from repeated observations and save nightly inputs and results.

> A separate scheduled step saves dated coaching forecasts and plans and records outcomes, including whether the plan was followed, to check and adjust the calculations.

> These records are tied to your account.

> The jobs check for current consent before working on your data.

> See Section 8 for deletion.

> **Partner relays.** The hosted Nutrition pilot receives no data through the Garmin or Suunto coaching relays.

> Those relay routes are disabled in the hosted service and used only with test fixtures.

> Garmin’s direct sleep and heart-rate variability connection is described in Section 4.

### 4d. Daily coach brief, athlete status and decision history

Heading shortened to **Athlete status**.

**Removed**

> **Your brief.** RYFT uses your recovery, recent training load and, when available, nutrition and sleep information to suggest a daily training range, food targets and a sleep window.

> It shows the reasons and confidence for the plan, actions to take and how the previous day went.

> With your current health-data consent, RYFT calculates the brief from your records when you open it.

**Removed**

> Reporting sickness also puts the nutrition plan into its protective mode, which pauses calorie reductions and applies a minimum carbohydrate target.

**Original**

> **Coach decision log.** RYFT saves one daily snapshot of what the brief recommended, its reasons and confidence, and the versions of the calculations used.

> It later adds how the day turned out, including the recorded Strain, energy intake and target where available, and any athlete status for the day.

> The log shows what the app recommended at the time and is available for access and export (Section 9).

> **Notifications.** If you allow them, the morning notification can show your recovery and say your brief is ready.

> RYFT can also send a guardrail notification when it changes the plan in response to low estimated energy availability.

> It sends this at most once in a guardrail period and outside quiet hours.

> The notification says the plan changed and links to the day.

> With a guardrail notification, Apple receives its kind and date together with your RYFT account identifier and your device's push token.

> From the kind and date, Apple can tell that RYFT flagged low estimated energy availability for that day.

> The payload omits the underlying health values and the severity of the estimate.

> You can turn it off in notification settings.

> **Guardrail period.** To avoid repeat alerts, RYFT records the alert date when it reserves a send and the most recent local date on which it observed the period, linked to your account.

> The period has no time limit.

> See Section 8 for when RYFT deletes it.

**Revised**

> **Notifications.** If you allow them, the morning notification can show your recovery.

### 4e. AI coach note (RYFT Plus, only with your separate consent)

Entire section removed.

**Removed**

> **When RYFT writes a note.** Where the note is available in your app version, if you meet the adult age rule in Section 11, have RYFT Plus and give separate, explicit consent for the coach note, RYFT can ask a model to write a short note explaining the brief, either when you ask or at most once in the morning when the planned approach changes from yesterday.

> The consent is off by default and independent of the meal-photo consent.

> You can still read the brief without a note.

> The app labels the note as AI-generated.

> RYFT checks the answer and fills in the numbers itself.

> **Exactly what RYFT sends.** The request contains codes, numbers and dates, and the language (English or German).

> It contains today’s brief and up to 28 eligible past daily decisions with their outcomes (Strain, energy eaten and energy target).

> For each brief RYFT sends the day, recommended approach, setup progress and missing inputs, Strain target and training adjustment, the four nutrition targets, calorie-deficit state and contributing signals, workout class and its source, change in food targets, recovery plan, confidence and calibration, guardrail code, dates and clearing condition, yesterday’s comparison and suggested actions.

> The only reasons sent are high, medium or low recovery, load above or below usual, low fuel, yellow or red energy availability and underfuelling yesterday.

> For these reasons RYFT can send the reason’s category, value, usual value, unit, days of evidence, quality and source.

> A nightly summary contains your coded goal, usual recovery, longer-term training load, results for selected built-in behaviours and N2R patterns.

> RYFT sends no account, device or note identifier, raw health records, photos, free text, custom behaviours, or journal entries about health status or whereabouts.

> **Days left out.** RYFT never sends an athlete status, a status period, the reason for the calorie-deficit state, or a recommendation shaped by a status or a protective plan.

> If today or any of the previous three days was covered by a status or protective plan, RYFT sends nothing for today.

> It leaves out past daily decisions on those days and on the following three days.

> The nightly summary leaves out plans, targets, balances and N2R results from days with a status or protective plan.

> **Who receives it.** RYFT sends the request to Google Cloud Vertex AI in its EU multi-region (`eu`), which runs Anthropic’s Claude models for this feature.

> Google processes it on RYFT’s behalf under its Cloud Data Processing Addendum (Section 6).

> Request and response logging is disabled.

> RYFT does not authorise the use of these requests to train the models.

> **What RYFT keeps.** RYFT keeps the checked note, the model and language, its date and kind, the recommendation it relates to, which attempt supplied it, token counts, the authorising consent record and a technical check that ties it to the brief.

> RYFT stores no copy of the input document or raw model output.

> It keeps a short technical request record to run pending work and count attempts.

> Completed or expired request records are kept for up to 7 days.

> RYFT keeps notes for 90 days and shows one only while it matches the current brief.

> It keeps your consent choice and history until account deletion.

> **Your choice and rights.** You can withdraw this separate consent in the app at any time.

> Withdrawing it or withdrawing health-data consent stops further requests and deletes notes, pending work and the account’s request records.

> An answer to a request already sent is not saved.

> Withdrawal does not affect the lawfulness of processing before it.

> You can request the notes still stored and access to your consent history and any remaining request records (Section 9).

### 5. Why, and on which legal basis

**Original**

> **Health data** (and the health-related parts of what you enter, such as the journal, the morning check-in, the food diary, your drink logs, your sex and weight, and the data of a direct connection, and what RYFT computes from them, including RYFT Age and the heart-zone minutes per day): to compute your scores and RYFT Age and show them to you, on your **explicit consent** (Art. 6(1)(a) with Art. 9(2)(a) GDPR), which the app asks for before the first upload and again before you connect a provider.

**Revised**

> **Health data** (and the health-related parts of what you enter, such as the journal, the morning check-in, your sex and weight, and what RYFT computes from them, including RYFT Age and the heart-zone minutes per day): to compute your scores and RYFT Age and show them to you, on your **explicit consent** (Art. 6(1)(a) with Art. 9(2)(a) GDPR), which the app asks for before the first upload.

**Original**

> **Beta health features.** The same explicit health-data consent covers the morning check-in and RPE, the nutrition, glucose and coaching pilot, athlete status, the daily brief and decision log, health processing for activity recordings and live heart rate, and the use of sex for Strain and coaching (Sections 3, 4c and 4d).

> GPS recording also needs your location permission.

> You choose whether to save a route.

**Revised**

> **Beta health features.** The same explicit health-data consent covers the morning check-in and RPE, athlete status, and the use of sex for Strain (Sections 3 and 4d).

**Removed**

> **AI coach note.** Where the note is available in your app version, RYFT asks for separate, explicit consent before sending data to write it (Art. 6(1)(a) with Art. 9(2)(a) GDPR).

> See Section 4e.

> **Meal-photo correction memory.** RYFT uses it to personalise catalog matching under your explicit meal-photo and health-data consents and your correction setting (Art. 6(1)(a) with Art. 9(2)(a) GDPR).

> See Section 4a.

**Removed**

> **Logging a meal from a photo:** to suggest the foods and amounts a photo shows, only on your **separate, explicit consent** to this purpose (Art. 6(1)(a) with Art. 9(2)(a) GDPR), which you can withdraw at any time (Section 4a).

> The monthly count and cost of its requests per account: to keep track of the feature's cost (legitimate interests, Art. 6(1)(f) GDPR).

### 6. Who else processes data, and where

**Removed**

> Once activity recording is available in your app, RYFT can write the workout and optional route to Apple Health if you allow it (Section 3).

> The morning and guardrail notifications use Apple Push Notification service as described in Section 4d.

**Removed**

> **Garmin**, once you connect in an app version that offers the direct connection, delivers sleep and overnight heart-rate variability on your instruction under its own terms; it does not process data for RYFT (Section 4).

> The hosted coaching pilot does not use either partner’s relay (Section 4c).

> **Google Cloud Vertex AI**, for the coach note where it is available in your app version and you have given separate consent.

> The request is routed to the `eu` multi-region to run Anthropic’s Claude models under the Google Cloud terms above (Section 4e).

> This is separate from the meal-photo route.

> **Anthropic** (USA), only if logging a meal from a photo is available to you and you agree to it: it receives the photo, without its metadata, and the language and country, and processes them on RYFT's behalf, outside the EU, under the EU Standard Contractual Clauses (Art. 46(2)(c) GDPR) in its data processing addendum (Section 4a).

**Removed**

> The food catalog comes from public datasets (FoodData Central of the U.S.

> Department of Agriculture and Open Food Facts, and the Bundeslebensmittelschlüssel (BLS) 4.0 of the Max Rubner-Institut) that RYFT imports in advance; searching it sends nothing to them.

### 7. Usage analytics (only if you say yes)

**Original**

> Which screen you opened, including the hydration, sticker, meal-photo, daily-brief and muscle-group screens.

**Revised**

> Which screen you opened, including the muscle-group screen.

**Original**

> for food logging: whether a search found anything, a range for how many characters it had, how many results it had and how long the results took; how high up the list the food you opened was, whether it's a generic or a branded food, and whether it had a default or last-used portion; when you save a meal, how you added its foods (quick add, the food's page, a barcode, a suggestion or a private food), whether in portions (catalogue or last-used), grams or millilitres, and whether a portion count was fractional.

> The event that records how you added foods does not include how many foods you added.

> We also record that you reopened a saved meal.

> which step you reached when logging a meal from a photo (opening the photo picker, taking or choosing a photo, the end of the analysis, saving or discarding).

> Whether the photo came from the camera or the photo library.

> When the analysis finishes, its outcome (something recognised, nothing recognised, failed, photo limit reached or offline).

> The limit can be your daily photo limit, your daily limit for images RYFT could not accept for analysis, or RYFT's shared monthly spending limit across all accounts.

> When you save, how many items the meal had and how many you edited, both given as ranges.

> for hydration, which action you took and where.

> The action is one of these, and nothing else: you set up a sticker; you logged a drink by scanning a sticker; you scanned a sticker RYFT doesn't know; you added a drink by hand; you undid a log; you answered the sticker's question whether you drank half a portion; you switched writing drinks to Apple Health on; or you switched it off.

> The place is one of these four: a sticker scan, Quick log, the hydration card or Settings.

> whether you viewed the daily brief, opened its explanation of why, set your athlete status or opened a recommendation.

> that you opened a notification and which of five groups it belongs to: scores, sleep, coach, sync or journal.

**Revised**

> whether you set your athlete status.

> that you opened a notification and which group it belongs to: scores, sleep, sync or journal.

**Original**

> for each sync, started with Today's sync button, a pull to refresh, Profile → Devices and sync → Sync now, or when you open the app: which of these started it, whether the app showed up to date, out of date or an error just before, whether it worked, a range for how long the app showed the sync as running, and how many services you connected directly (none, one, or two or more; never which);

**Revised**

> for each sync, started with Today's sync button, a pull to refresh, Profile → Devices and sync → Sync now, or when you open the app: which of these started it, whether the app showed up to date, out of date or an error just before, whether it worked, a range for how long the app showed the sync as running;

**Original**

> What you type or search for, food names, amounts, calories or nutrients.

**Revised**

> What you type or search for.

**Removed**

> No drink kinds or caffeine.

> No times recorded in meal or drink logs, and no identifiers of meal logs, drink logs or stickers.

> No photos or details of what you ate.

**Original**

> No content from the brief, a recommendation or a notification, and no notification values.

**Revised**

> No content from a notification, and no notification values.

### 7a. Crash and error reports (Sentry)

**Original**

> The servers send traces only for requests they have verified: from a signed-in account or the operator, or a message from a connected provider or from RYFT's own event service whose signature they have checked.

**Revised**

> The servers send traces only for requests they have verified: from a signed-in account or the operator, or a message from RYFT's own event service whose signature they have checked.

### 8. How long we keep it

**Original**

> Deleting erases it from the database at once (including the food diary, connections, the App Attest keys and your feedback), removes your sign-in at Supabase, revokes the Sign in with Apple authorization and ends the connections at the providers (Section 4); the encrypted Apple token is kept until Apple confirms the revocation, and the providers' encrypted tokens until they confirm, for at most 30 days.

**Revised**

> Deleting erases it from the database at once (including the App Attest keys and your feedback), removes your sign-in at Supabase and revokes the Sign in with Apple authorization; the encrypted Apple token is kept until Apple confirms the revocation.

**Removed**

> Garmin direct connection: as in Section 4.

> A connection you disconnect in the app is deleted at once.

> A connection ended at Garmin or replaced by a new one stays listed without its data for 90 days.

**Removed**

> Nutrition pilot: glucose readings stay until you erase them or delete your account.

> Deleting your N2R profile also deletes its nightly records.

> Deleting your coaching goal profile removes its feedback, saved plans and evaluation history.

> Any records you keep stay with your account until you delete it.

> Withdrawing health-data consent stops new health processing.

> The coaching relays are off (Section 4c), so they hold no data.

**Original**

> Withdrawing health-data consent stops RYFT from using the periods in the brief, recommendations and Trends.

> It deletes the decision log and outstanding work for it.

> Decision-log entries expire after 400 days and are also deleted with the account.

> Guardrail period (Section 4d): RYFT deletes the record when it observes that energy availability has returned to the green range on or after the alert date, including when a later brief detects that day in its history.

> A missing day or an unknown estimate does not close the period.

> RYFT also deletes the record when it releases the alert reservation without delivery, when you withdraw health-data consent or delete your account, or when the operator merges this account into another.

> AI coach note, where available in your app version: notes for 90 days, with earlier deletion on account deletion or withdrawal of either consent.

> Request records for up to 7 days, with earlier deletion on either withdrawal or account deletion.

> Consent choice and history until account deletion (Section 4e).

> GPS routes and live heart-rate samples, once activity recording is available in your app: with the activity, on the iPhone and on the RYFT servers, until you delete the activity or the account (Section 3).

> You can delete a copy left in Apple Health there.

> Meal-photo memory: 12 months after last use, with earlier deletion as described in Section 4a.

> Weekly totals without an account identifier: 400 days.

> RYFT deletes the list of accounts behind a week's counts when the scheduled cleanup finalizes that week after it ends.

> Until then, your stored contributions are included in your account export on request.

> Drink logs and sticker settings: until you delete them or the account.

> Erasing a log or sticker leaves a sync marker with its identifier and deletion information for 90 days.

> The marker does not keep the drink or sticker preset.

> Your account’s sync state stays until you delete the account.

**Revised**

> Withdrawing health-data consent stops RYFT from using the periods in recommendations and Trends.

**Removed**

> Logging a meal from a photo: the photo is never stored.

> Drafts of the suggestions: 24 hours, then a marker without their content until 7 days after the photo was sent.

> The record of each request: its meal details about 24 hours, the record 7 days.

> A withdrawal of either consent deletes the drafts, markers and request records at once.

> The daily photo counts: 2 days.

> The monthly request counts and costs, and your choice on this consent with its history: until you delete the account.

> Confirmed meals are kept like the rest of the food diary.

> Anthropic's own retention: Section 4a.

**Original**

> Values that RYFT works out when you open a day (such as training load and net energy) are worked out only from data already stored.

**Revised**

> Values that RYFT works out when you open a day (such as training load) are worked out only from data already stored.

### 9. Your rights

**Original**

> You have the right of access (Art. 15 GDPR), rectification (Art. 16), erasure (Art. 17; in the app: delete account), restriction (Art. 18), data portability (Art. 20; in the app: export data, a JSON file of your account, days, workouts and training sessions and what you added by hand; anything else, such as the journal, morning check-ins, the food diary or a connection's data, on request; the heart-zone minutes and heart-rate minutes outside sleep of each day, and RYFT Age's weekly values with everything stored for each week, are in the export where the app includes them, and otherwise on request; each week of RYFT Age also keeps a technical check value, a one-way fingerprint of its inputs that only tells RYFT whether the week must be worked out again, which cannot practically be turned back into values, and which is not exported), and to object to processing based on legitimate interests (Art. 21).

> You can withdraw your consent at any time in the app (Art. 7(3)), and disconnect a provider at any time (Section 4); this does not affect processing before.

**Revised**

> You have the right of access (Art. 15 GDPR), rectification (Art. 16), erasure (Art. 17; in the app: delete account), restriction (Art. 18), data portability (Art. 20; in the app: export data, a JSON file of your account, days, workouts and training sessions and what you added by hand; anything else, such as the journal or morning check-ins, on request; the heart-zone minutes and heart-rate minutes outside sleep of each day, and RYFT Age's weekly values with everything stored for each week, are in the export where the app includes them, and otherwise on request; each week of RYFT Age also keeps a technical check value, a one-way fingerprint of its inputs that only tells RYFT whether the week must be worked out again, which cannot practically be turned back into values, and which is not exported), and to object to processing based on legitimate interests (Art. 21).

> You can withdraw your consent at any time in the app (Art. 7(3)); this does not affect processing before.

**Original**

> You can access the coach decision history and any stored coach notes, and export your drink logs, through RYFT’s account data services.

> If your app’s export does not yet include these, contact us for a copy.

> You can also request access to the data used in the nutrition pilot, saved coaching feedback, athlete-status periods, check-ins and ratings, your Plus purchase history and grants, and any meal-photo correction memory still stored.

> RYFT deletes the list of accounts behind a week's counts when the scheduled cleanup finalizes that week after it ends.

> Until then, your stored contributions are included in your account export on request.

> You can request the meal-photo drafts and request records described in Section 10.

> Once activity recording is available in your app, routes and live heart-rate samples are part of the activity they belong to: in the app's export where it includes them, and otherwise on request.

> Copies saved in Apple Health can be managed there.

**Revised**

> You can also request access to athlete-status periods, check-ins and ratings, and your Plus purchase history and grants.

### 10. Security

**Original**

> The Sign in with Apple token and the providers' tokens are encrypted with a key that only the service that needs them can read.

**Revised**

> The Sign in with Apple token is encrypted with a key that only the service that needs it can read.

**Removed**

> To respond to a request for access to stored meal-photo data, the operator can use the restricted `GET /v1/admin/users/{id}/nutrition-recognition` endpoint.

> Its export includes live drafts and request records, with meal times and types where retained, and the foods the model recognised and their estimated amounts in live drafts, including suggestions you have yet to confirm.

### 11. Age

**Removed**

> Logging a meal from a photo (Section 4a) is only for adults too, by the same rule: it is available from the year you turn 19, and not without a birth year.

### 12. No automated decisions

**Original**

> The scores, RYFT Age, and what RYFT shows about food and nutrients, are information for you.

**Revised**

> The scores and RYFT Age are information for you.

**Removed**

> The suggestions from a meal photo are an AI's proposal that you check and confirm yourself.

**Removed**

> The coach brief, guardrail, AI note and hydration guide are for information.

### 13. Changes

**Original**

> Changed in the version of 2026-12-17 against the version of 2026-12-08: the public beta (Section 2), morning check-ins and RPE, use of sex for Strain, GPS and Bluetooth heart rate, tracker setup, imported exercises and hydration (Section 3), Garmin direct connections (Section 4), meal-photo correction memory (Section 4a), Plus purchase history (Section 4b), the nutrition pilot and use of sex for coaching (Section 4c), the daily brief, athlete status, decision log and notifications (Section 4d), the AI coach note (Section 4e), and the beta's usage-analytics events and PostHog's retention (Sections 6, 7 and 8).

**Revised**

> Changed in the version of 2026-12-17 against the version of 2026-12-08: the public beta (Section 2), morning check-ins and RPE, use of sex for Strain, tracker setup and imported exercises (Section 3), Plus purchase history (Section 4b), athlete status and notifications (Section 4d), and the beta's usage-analytics events and PostHog's retention (Sections 6, 7 and 8).

**Original**

> Changed on 2026-12-08 against the version of 2026-12-01: logging a meal from a photo, an alpha for a small group of adult testers (Section 4a): what is sent to Anthropic and what is not, that RYFT never stores the photo, how long drafts, markers and request records are kept, what a confirmed meal stores, the separate consent as its legal basis and what withdrawing it does, the AI labelling and the request to photograph only the food; and the pointers to it in Sections 2, 5, 6, 8, 11 and 12.

> RYFT Plus (Section 4b): Apple as the seller, what RYFT receives and keeps about a purchase or a grant by the operator, the checks with Apple, the legal basis and how long it is kept; and the pointers to it in Sections 2, 3, 5, 6, 8 and 10.

**Revised**

> Changed on 2026-12-08 against the version of 2026-12-01: RYFT Plus (Section 4b): Apple as the seller, what RYFT receives and keeps about a purchase or a grant by the operator, the checks with Apple, the legal basis and how long it is kept; and the pointers to it in Sections 2, 3, 5, 6, 8 and 10.

**Removed**

> Logging drinks by hand or with an NFC sticker (Section 3): what a sticker holds, what RYFT stores, writing water and caffeine to Apple Health and reading water from it, the page at ryftlab.de/h/… and the daily goal as a guide value; and the pointers to it in Sections 2 and 5.

**Original**

> Changed on 2026-11-28 against the version of 2026-11-26: resting energy, heart rate recovery and body weight from Apple Health (Section 3); your goal, sex and weight in the profile, what RYFT computes from them and from your training (training load, muscle recovery, net energy, VO₂ max with its change, heart rate recovery, active time), their legal basis and how long they are kept (Sections 2, 3, 5 and 8); where a sync stopped, and what the logs record of a sync (Section 3); Art. 6(1)(a) next to Art. 9(2)(a) for health data (Section 5); erasing health data on request after a withdrawal (Section 8); and, in Section 7, the sync events in full and the action you chose in Quick log.

**Revised**

> Changed on 2026-11-28 against the version of 2026-11-26: resting energy, heart rate recovery and body weight from Apple Health (Section 3); your goal, sex and weight in the profile, what RYFT computes from them and from your training (training load, muscle recovery, VO₂ max with its change, heart rate recovery, active time), their legal basis and how long they are kept (Sections 2, 3, 5 and 8); where a sync stopped, and what the logs record of a sync (Section 3); Art. 6(1)(a) next to Art. 9(2)(a) for health data (Section 5); erasing health data on request after a withdrawal (Section 8); and, in Section 7, the sync events in full and the action you chose in Quick log.

## Head architect's Codex review, round 1 (fix round 1)

Rule for the round: the 2026-12-17 text describes exactly what the beta's code does under a 2026-12-17 grant. Out
features are gated on a naming list; core behaviour gets its text back. Decided before the round: F3 restores the text;
F12 keeps §4d and makes it true; direct connections stay out, Plus stays, the Google sentence stays out.

| # | Finding (Codex r1) | Route | Outcome |
| --- | --- | --- | --- |
| 1 | [high] The CSV importer still accepts beta writes | gate + text | Fixed. `NamesTrainImport` (2026-10-26 … 2026-12-08, each text checked); serving policy and grant checked, grant rechecked in every import transaction. §3 keeps only what earlier imports stored. `TestUnnamedImportPolicyRefusesBeforeBodyOrFlags`, `TestTrainImportPolicyCutover`, `TestTrainImportRejectsGrantChangeDuringDecode`. |
| 2 | [high] Day reads use sex, weight and retained meals for energy | text (resting energy) + gate (meals) | Fixed. §3 restores the resting-energy estimate; meal totals are read only under a diary-naming grant, so `net_kcal` is `null` under 2026-12-17. `TestDayEnergySkipsMealReadWithoutDiaryCoverage`. |
| 3 | [high] §7 drops `connected_providers_count` | text | Fixed. The bucket sentence restored verbatim, EN and DE; `legal.test.ts`. |
| 4 | [high] Direct-ingest transactions accept the draft grant during rollout or rollback | gate in both transactions | Fixed. `StoreInbox` and `lockInbox` check the naming list and the cutoff on the latest grant under the account lock. `TestOlderReplicaRefusesDraftInboxGrant`, `TestHookAndConsumerOnPostgres`. |
| 5 | [high] Diary writes can commit after the user accepts the narrower policy | grant recheck in the write transaction | Fixed. All six diary mutations and the photo confirm take the admitting grant and recheck it (`RequireDiaryGrant`). `TestDiaryWriteRechecksGrantAfterAdmission` (grant change and withdrawal), `TestDiaryMutationsRequireTheAdmittingAccountsGrant`. |
| 6 | [high] Reading historical meals scores them under the beta grant | gate | Fixed. Scoring needs `NamesFoodDiary(policy)`. `TestDraftDiaryReadsAndErasure`, `TestPublishedPolicyKeepsMealOnlyNutritionScore`. |
| 7 | [high] Hydration reads turn weight into a new target | gate | Fixed. No weight or sweat read without hydration coverage; the 2,500 ml fallback. `TestDraftDiaryReadsAndErasure`, `TestHydrationCurrentWeightAndSweat`. |
| 8 | [high] §8 promises immediate erasure of credentials the server keeps | text | Fixed. The deregistration-queue exception restored (provider account ID, encrypted tokens, 30 days); `legal.test.ts`. |
| 9 | [high] Withdrawal text omits immediate erasure and shorter lifetimes | text | Fixed. A §8 paragraph for earlier coach and photo-log users: automatic expiry, erased at once on withdrawal, confirmed meals kept. DE no longer narrows the exceptions. |
| 10 | [medium] §9 understates the shared JSON export | text | Fixed. A §9 paragraph: what the shared file can hold, the drink-log export, what support provides. |
| 11 | [medium] The cutover rejects provider erasure but keeps refreshing tokens | gate | Fixed. Refresh stops before claiming; verified deregistrations pass and reach `ApplyDeregistration`; health deliveries refused. `TestUnnamedServingPolicySkipsRefreshClaim`, `TestUnnamedPolicyAcceptsOnlyVerifiedDeregistration`, `TestUnnamedServingPolicyRefusesDirectPushAndQueuedItem`, `TestRefreshSkipsUnnamedServingPolicyOrGrant`. |
| 12 | [medium] §4d promises a switch the beta disables | text + test | Fixed. §4d: no status can be set; a stored one keeps hiding the target on its days until it ends or is removed; no Trends marks (true with and without #374's `today.strain_target`). `TestCoreBetaKeepsProfileStatusAndAge` now runs with the coach flag off. |
| 13 | [medium] §3 misses the Sleep Planner's wake time | text | Fixed. One sentence, EN and DE (`days.go:411-423`; not stored on the server). |
| 14 | [medium] The diary list starts at two October versions | list + test | Fixed. Starts at 2026-11-26; both October versions refuse diary writes in `TestBetaScopeNamingListsMatchPublishedVersions`. |

### Lead's verification of round 1

A read-only code review of the round-1 diff found no blocker and these, sent back to Codex (round 1b):
- should-fix: a grant change in the middle of an import stranded the already stored sessions unscored (the resend
  found them `unchanged`, and `FinishImport` had been refused);
- should-fix: `ImportRecords` held `lockApply` and the account row for the whole records recompute;
- nit: an exhausted 40001 on the recheck answered 500 instead of 503.

Round 1b (Codex), all fixed:
- the stranded import: a resend repairs an unchanged session's in-window day under the revalidated grant, only when it
  was closed for missing consent, scored before the session was stored, or pruned unscored
  (`TestTrainImportResumesAfterWithdrawal`; `TestImportResendLeavesScoredDayPruned` is a guard, not the counterfactual);
- the records recompute runs without the locks; each exercise's write rechecks the exact grant
  (`TestTrainImportWithdrawalBeforeRecordWrite`);
- an exhausted 40001 on a diary write answers `503` with `Retry-After` (`TestNutritionWriteSerializationFailure`).
The narrow re-review of 1b found no blocker. Its test gap (a resend of an already-scored day must not requeue it) went to
Codex as round 1c. Left open, as before this PR: an exhausted 40001 on a diary *read* with scoring still answers 500.

The lead's own text edits: §4d no longer says the target isn't calculated in the beta (#374 serves it on its own flag),
and the legacy paragraphs in §8 and §9 name the features ("these features" had no antecedent) without naming the food
diary in the body, which the core-scope test forbids.
