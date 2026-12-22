# RFT-111 preview (D459): review of 2b5bfa42

security-privacy-reviewer (read-only), 2026-12-22. No blockers.

1. **Should-fix:** `store.ConnectVersions` discarded the flag lookup's error and returned nil (fail closed),
   but two callers act destructively on that nil: api `served()` inside confirm (`!ok` drops the pending grant
   and queues a deregistration) and ingest `consented()` (the acknowledged delivery is finished as
   `dropped/no_consent`, lost). **Fix:** return the error and take the retry path (as `GetUser` errors do),
   with tests. Done in the follow-up commit.
2. **Nit, left:** 0121 does not enable RLS itself; 0014 enables it only on Supabase. On plain Postgres
   ingest would see every flag's allow-list. Not changed: enabling RLS locally would also close the table to
   roles whose policies exist only on Supabase. Production (Supabase) is restricted to the one key.
3. **Nit, noted in D459:** the preview SQL reads `feature_flags` even when inert, so the cleanup must remove
   that SQL before it revokes 0121's grant.
4. **Nit, left:** `check_cloudrun.py` passes a missing `PRIVACY_POLICY_VERSION` in the preview check (other
   checks require it).
5. **Ops note:** with cap 1, moving the preview from account A to B needs A to disconnect first; A's
   deliveries and refreshes are refused as soon as the list changes, and its stored rows stay until then.

Holds: every bound (second account, switch, cap, naming policy, flag shape, failed read fail-closed),
dailies/activities, consent at write time and withdrawal, an older named grant (2026-12-08) refused under
the preview, static SQL inputs, the grant's least privilege, no new log attribute or metric label, inert on
publication day.

## CI round 1 (run 51123875182): class `code`, fixed

- `test` and `pooler`: permission and deregistration notices came back `no_consent`. `ApplyPermissions` and
  `ApplyDeregistration` passed a zero `ConnectGate`, so the named list was empty. Both now take the consumer's
  gate. Under the preview a Garmin permissions notice must also pass the allow-list. New test: `TestConnectPreviewPermissions`.
- `test`: `TestMigrateFitnessTypesFlag` assumed ingest has no grant on `feature_flags`. After 0121 it asserts
  that RLS hides `sync.fitness_types` and that columns outside the grant fail. It runs on the Supabase fixture,
  because 0014 enables RLS on `feature_flags` only there.
- Finding: RLS on `feature_flags` exists only in Supabase mode (0014). Production and the pooler job are Supabase.
  In local compose (non-Supabase), ryft_ingest can read the four granted columns of every flag. That is
  local-only synthetic data. Recorded, no migration.
