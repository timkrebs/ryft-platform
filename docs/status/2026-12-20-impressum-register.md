## The Impressum names the commercial register (2026-12-20)

- **PR.** `legal/impressum-register`
- **Done.**
  - RYFT Lab is in the commercial register (owner, 20 December 2026: HRB 36005, Amtsgericht Traunstein). The
    Impressum, English and German, names the company as `RYFT Lab UG (haftungsbeschränkt)` without "i. G." and adds
    the owner's approved line after the representative: `Register court: Amtsgericht Traunstein, register number: HRB 36005` /
    `Registergericht: Amtsgericht Traunstein, Registernummer: HRB 36005`.
  - The version follows the Impressum's pattern (one file per language, edited in place, as on 2026-11-27 and
    2026-12-11): `version` 2026-12-20, English `effective` 2026-12-20, German stays a draft (`effective: null`, its
    TODO). The German permalink moves from `/de/impressum/2026-12-11` to `/de/impressum/2026-12-20`.
  - Tests: the Impressum asserts the company without "i. G." and the register line in the provider section; the "no
    HRB" assertion is gone. Privacy 2026-12-17, the text in force, keeps "i. G." and its tests read it.
- **Open.** Privacy 2026-12-17 (in force) still names the company "i. G."; any correction is the lawyer's call. The
  draft 2026-12-22 (#430) drops it.
- **Deploy.** Nothing to deploy by hand: the merge's `deploy.yml` `site` job publishes the page. No Go, no migration,
  no Terraform.
