## D458 — One next privacy version, 2026-12-23, for the import, drinks and Garmin (2026-12-22)

The owner decided on 22 December 2026 ("Wir nehmen Weg 2", "wir nehmen: 2026-12-23"): the next privacy version is
**`2026-12-23`**, and it holds the training import, drinks by NFC tag **and** the Garmin connection. Testers see one
consent prompt instead of two. It comes into force on the chain's date, by 2 January 2027, after the lawyer's answer
and after the app build that names it.

**`2026-12-22` is withdrawn before publication.** It never comes into force, no text file of it remains in any
branch, and nothing ships under that name. No account ever consented to it, because it was never served.

**The text.** `2026-12-23` in English and German is #430's 2026-12-22 text word for word, renamed, plus #462's Garmin
sentences word for word as the owner approved them at `8b0ec0f5`. Where both changed the same passage (§5's health
data bullet, §13's change entries, the draft banner), the PR body of #430 lists both originals and the merged passage
for the owner's approval one by one. The text stays `status: draft`.

**The identifier.** Every `2026-12-22` that names the policy version in the chain's code, tests, scripts, config and
living docs becomes `2026-12-23`: the naming lists, the erasure gate (`model.ErasesHealthDataOnWithdrawal`, D442),
the consent gates, the smoke consent step, and the site and support copy. Migrations 0116 and 0117 keep their
numbers. Dated records (`docs/status`, `docs/work`) stay as written.

**What each PR becomes.**
- **#430** is the one text PR: the draft `2026-12-23` with the import, drinks and Garmin, this decision, and the
  contract's changelog entry.
- **#462** keeps Garmin's code only: `garminConnectionPolicyVersions` (D455), `NamesConnection`, the gates, and the
  receiver's switch to that list with the sleep and HRV floors (#464). It sits on #430's branch and has no text file of
  its own. The other naming lists gain `2026-12-23` in #431, as they did for 2026-12-22.
- **#432, #435, #437** change the identifier only: the erasure after a withdrawal starts from `2026-12-23`.
- **#431** puts `2026-12-23` in force: `PRIVACY_POLICY_VERSION`, `privacy-versions.json` and the naming lists of the
  import, hydration, profile body, athlete status, RYFT Age and sex in Strain. It sits on #462's branch.

Merge order: #430, #462, #432, #435, #437, then #431 with the owner's publication.

**Amends** D443 (its version and title now read 2026-12-23; its scope is otherwise unchanged) and D455 (2026-12-23 is
the combined text, not 2026-12-17 plus Garmin only; its lists other than Garmin's move to #431).
