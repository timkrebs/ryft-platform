## D421 — Privacy 2026-12-17 is the beta draft (2026-12-08)

The owner decided this on 2026-12-08. The head architect assigned D421–D423 (2026-12-09): #344 holds D397–D411,
#346 D412–D420, #347 D425–D427 and #349 D428. This PR wrote it as D418 before the merge of main.

- **Scope.** The public TestFlight beta planned for 2027-01-01 includes the flagged features, the Nutrition
  pilot (N2R, CGM and coaching), GPS activity recording, live Bluetooth heart rate, the C2 coach note and the
  Garmin direct connection. The English draft and its German port describe these and the meal-photo correction
  memory. The hosted Nutrition coaching relays are disabled (D272, D274, D275), separate from the Garmin sleep
  and overnight HRV connection (D257–D260).
- **Draft workflow.** This replaces D248's rule that a privacy draft lives in `docs/work` until review. The
  draft can have a newer EN and DE permalink on the site with a banner and `noindex` (web D29). Links and
  the sitemap omit those permalinks. The newest published English version is the alias and must match the
  last entry in `privacy-versions.json` and the configured version. German still serves its newest file at
  the alias only when published. `PRIVACY_POLICY_VERSION` and the consented-version list stay at 2026-12-08.
- **Naming lists.** Add 2026-12-17 to `profileBodyPolicyVersions` (profile and fitness inputs),
  `athleteStatusPolicyVersions` (status periods), `coachDecisionPolicyVersions` (decision log),
  `ryftAgePolicyVersions` (RYFT Age), `sexInStrainPolicyVersions` (heart-rate weighting and rated-workout load),
  `sexInCoachingPolicyVersions` (resting energy, workout physiology and energy availability),
  `mealPhotoAIPolicies` (direct Anthropic), and `hydrationPolicyVersions` and the matching
  `HYDRATION_POLICIES` smoke list (stickers, drink logs and guide). The draft names each use. It is the
  first entry for athlete status, the decision log and both sex uses. Earlier naming entries stay in place.
- **Consent.** `POST /v1/me/consent` compares the submitted version with the running API's
  `PrivacyPolicyVersion` before recording a grant (`backend/cmd/api/beta.go`). A mismatch returns `422`.
  Adding the draft to the lists is inert until the version is put in force and an account consents to it.
  The publish change also moves the connection consent cutoff and keeps the existing version pages.
- **Sources.** The text follows the C2 contract (`docs/COACH.md`, D366–D372), the Garmin contract (D257–D260, open
  #234/#235), M12 as merged (#344, D397–D411: on by default, 12 months, rates 400 days, weekly correction counts
  under D405), and for GPS and the chest strap the app's design (ADR 0005, API_REQUESTS R19: the route, trimmed by
  privacy zones on the iPhone, goes up with the activity, `route` and `hr_samples`). The platform has no route or
  strap endpoint yet, so the text says routes and samples are stored on the servers once the activity is saved to
  the account. If the beta ships them on the phone only, the text says more than happens and the publish PR
  narrows it.
- **Correction counts (§4a).** The text follows D405 and D409: weekly UTC counts, one per account and cell,
  the contributor list kept only while the week is open, the operator sees a closed week only with at least 20
  contributing accounts, and a cell under 5 (or with under 5 of the week's accounts outside it) is hidden.
- **Garmin's role** stays as 2026-12-08 worded it (on the user's instruction, not RYFT's processor). D257 leaves
  the role to phase 2, so the checklist's U8 stays open.
- **Owner-reversible:** sex as a Strain input (D310) gets its first naming version, so Strain uses the profile sex
  for accounts that consent to 2026-12-17. Dropping the version from `sexInStrainPolicyVersions` before the publish
  PR keeps Strain sex-neutral.
- **Analytics (owner 2026-12-08, final values from app #218, 2026-12-09).** §7 names the beta's opt-in events:
  `meal_photo`, `hydration_action`, `coach_action`, `notification_opened`, `recovery_checkin`, `plus`,
  `onboarding_step_result` and the new `screen_viewed` values, in plain words with what never leaves the phone.
  The app gates each on exactly 2026-12-17. `hydration_action` sends `action` (`tag_set_up`, `tag_scan_logged`,
  `tag_scan_unknown`, `manual_added`, `undone`, `half_answered`, `health_write_on`, `health_write_off`) and
  `source` (`nfc`, `quick_log`, `card`, `settings`); the text lists all of them and no other.
  `notification_opened` sends only a coarse group (`score`, `sleep`, `coach`, `sync`, `journal`); the text names
  the groups and says the finer kind is not sent. PostHog is set as the owner set it: client IP discarded, GeoIP
  off, retention 30 days, DPA signed. The period reads "after at most 12 months (currently after 30 days)", so
  the text stays true if the plan changes. Legal basis, withdrawal and PostHog EU are unchanged.
