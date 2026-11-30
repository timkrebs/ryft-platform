# RYFT Age: what the January privacy version needs (RFT-141, 2026-11-30)

For the January privacy PR (`web/content/legal/en/privacy/<version>.mdx`). **It must name RYFT Age and the per-day
heart-zone values.** Until a version that names RYFT Age is in force and the account has consented to it, the server
computes and stores nothing for RYFT Age (`GET /v1/age` answers `403 consent_required`) and stores no per-day
heart-zone values (D334, D336).

In the same PR as the text:
- `PRIVACY_POLICY_VERSION` (as every privacy change);
- the version added to **`model.NamesRyftAge`** and to **`model.NamesProfileBody`** (a test pins that every RYFT Age
  version is also a profile-body version, so the fitness component can read sex, weight and VO₂max);
- the consent screen's list in the app (RFT-142's brief).

Before it: PR B (the erasure at a withdrawal and migration 0085) is in production, so every promise of §8 holds from
the first consent.

The lines (platform-architect, D336; wording reviewed against `science-and-data.md` §8 and the review of 2026-11-30):
- **§2, "not yet available":** RYFT Age, until it ships. RYFT Age only: the per-day values of §3 are a day measure of
  their own and are kept from the consent on, whether or not RYFT Age is available to the account.
- **§3, "What RYFT computes":**
  - "RYFT Age, for adults (§11): an age in years that your habits and fitness are worth by a published formula. It
    always starts from your age by your birth year and uses your resting heart rate, your steps, how long you sleep
    (from your watch or, on a day without a measured night, the time in bed from your morning check-in), how regular
    your sleep is, your heart-zone minutes and, where you have them, your VO₂ max with your sex and weight. It shows
    the years each of these adds or takes away, a range, how sure it is, what changing one habit would do, and one
    value per week. It compares your habits with what is typical; it is not a measurement of your body and not a
    medical statement."
  - "Heart-zone minutes per day, for adults with this consent: the minutes your heart rate spent at a moderate or
    higher level (higher counted twice), and next to them how many minutes of heart rate your watch recorded outside
    your main sleep, so that a watch worn little during the day can be told apart from a quiet day. They are kept
    with each day."
- **§3, "What you enter":** the birth year's purpose gains "and, for adults, as the starting point of RYFT Age"; sex
  and weight gain "and, for RYFT Age, to compare your VO₂ max with what is typical for your age, sex and weight"; the
  morning check-in gains "and, on a day without a measured night, as the sleep RYFT Age counts".
- **§5:** the health-related parts gain RYFT Age and the per-day heart-zone values, on the explicit consent
  (Art. 9(2)(a)); no new legal basis.
- **§8:** "RYFT Age keeps one value per week, at most 52, until you delete your account. Each holds the age, its
  range, how sure it is, and for each input the value it used and the years that input added or took away. They are
  deleted at once when you withdraw your consent or change your birth year, sex or weight, and are worked out again
  from your stored data when you next open RYFT Age. The current value is worked out from data already stored when
  you open it and is not kept. The per-day heart-zone minutes and heart-rate minutes outside sleep are kept like the
  day scores, until you delete your account; they are deleted at once when you withdraw your consent, and for the
  days before the year you turn 19 when you change your birth year."
- **§9:** "The in-app export lists RYFT Age's weekly values with everything stored for each week, and with each day
  its heart-zone minutes and heart-rate minutes outside sleep. While RYFT Age is not available to your account, its
  weekly values are available on request. Each week also keeps a technical check value, a one-way fingerprint of
  its inputs that only tells RYFT whether the week must be worked out again; nothing can be read back from it, and
  it is not exported."
- **§11:** "RYFT Age and the per-day heart-zone minutes are only for adults. RYFT knows your birth year, not your
  birthday, so in the year you turn 18 it cannot tell whether you are 17 or 18 yet. They start in the year you
  turn 19, and nothing is worked out or kept for any day before."
- **§12:** RYFT Age joins the scores as information, not a decision; RYFT is not a medical device.
- **§13:** a dated line naming RYFT Age, the per-day heart-zone minutes and heart-rate minutes outside sleep, the
  morning check-in's new use and the new uses of birth year, sex and weight.
- **No change:** §6 (no new processor or location), §7, §10.

For the legal review (RFT-155): whether RYFT Age needs its own switch apart from the health-data consent (today a user
stops it only by not opening it, by withdrawing the consent, or by asking support).
