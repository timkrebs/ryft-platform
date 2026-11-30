# RYFT Age: what the January privacy version needs (RFT-141, 2026-11-30)

For the January privacy PR (`web/content/legal/en/privacy/<version>.mdx`). **It must name RYFT Age.** Until a version
that names it is in force and the account has consented to it, the server computes and stores nothing for RYFT Age
(`GET /v1/age` answers `403 consent_required`) and stores no per-day heart-zone minutes (D334, D336).

In the same PR as the text:
- `PRIVACY_POLICY_VERSION` (as every privacy change);
- the version added to **`model.NamesRyftAge`** and to **`model.NamesProfileBody`** (a test pins that every RYFT Age
  version is also a profile-body version, so the fitness component can read sex, weight and VO₂max);
- the consent screen's list in the app (RFT-142's brief).

The lines (platform-architect, `design.md` §9; wording reviewed against `science-and-data.md` §8):
- **§2, "not yet available":** RYFT Age, until it ships.
- **§3, "What RYFT computes":** "RYFT Age, from 18: an age in years that your habits and fitness are worth by a
  published formula, computed from your resting heart rate, steps, sleep duration, how regular your sleep is, the
  minutes you spend each day at a moderate or higher heart rate (higher counted twice) and, where you have them, your
  VO₂ max with your sex, weight and birth year; with the years each of these adds or takes away, a range, how sure it
  is, what changing one habit would do, and one value per week. It compares your habits with what is typical; it is
  not a measurement of your body and not a medical statement." The per-day heart-zone minutes are named there as a
  computed value of their own.
- **§3, "What you enter":** the birth year's purpose gains "and, from 18, for RYFT Age"; sex and weight gain "and, for
  RYFT Age, to compare your VO₂ max with what is typical for your age, sex and weight".
- **§5:** the health-related parts gain RYFT Age, on the explicit consent (Art. 9(2)(a)); no new legal basis.
- **§8:** "RYFT Age keeps one value per week, at most 52, until you delete your account. They are deleted at once when
  you withdraw your consent, and the weeks before you turned 18 when you change your birth year. The current value is
  worked out from data already stored when you open it."
- **§9:** the in-app export lists RYFT Age's weekly values (the app reads them from `GET /v1/age`); while the feature is
  not available to the account, on request.
- **§11:** "RYFT Age is not computed for anyone under 18."
- **§12:** RYFT Age joins the scores as information, not a decision; RYFT is not a medical device.
- **§13:** a dated line naming RYFT Age, the per-day heart-zone minutes and the new uses of birth year, sex and weight.
- **No change:** §6 (no new processor or location), §7, §10.

For the legal review (RFT-155): whether RYFT Age needs its own switch apart from the health-data consent (today a user
stops it only by not opening it, by withdrawing the consent, or by asking support).
