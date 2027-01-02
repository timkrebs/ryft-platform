## Beta 19 January proof, part A: access, writes, sync, training (2026-12-25)

- **PR.** `test/beta19-access`
- **Done.** The matrix `docs/work/2026-12-25-beta19-proof/access.md`: 67 rows (36 `test`, 24 `test-ci`, 6 `code`,
  1 without a server part), a repeat table for every write route, 15 contradictions between API.md and the code, and
  four defects with reproductions, not fixed. Seven new tests in existing files, tests only.
- **Defects.** A1 (P0): `SYNC_STALE` is sent after a withdrawal. A2: a session merge can store duplicate
  `set_index` values. A3: a sample or sleep deletion that arrives before its upload is lost. A4: an Apple
  authorization that crosses a deletion leaves an unrevoked Apple grant.
- **Open.** Fixes for A1–A4 (platform), the stale "not served yet" lines in API.md (api-contract-owner), the owner's
  decisions in the matrix's "Needs the owner".
- **Deploy.** Tests and docs only: no service code, migration, config or site change. `deploy.yml` runs as on any
  merge to main; nothing to run by hand.
