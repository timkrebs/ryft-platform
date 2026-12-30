## D479 — Releasing model 2026.12.5: date, owner decisions, and the check after the recompute (2026-12-30, proposed)

**What.** How #497 (model 2026.12.5, D257, D468 step 4) is released. It explains why Garmin HRV shows as processed
under "Devices & Sync" while "Health" shows no value. Under 2026.12.4, `connect/garmin/push.go` stores the night as
RMSSD, but `scoring/compute_steps.go` reads only SDNN for the night. A Garmin-only night therefore never gets
`hrv_ms`. No migration; the model number comes from the head architect.

1. **Release date 2026-12-30.** `changelog.json`'s date, the science page's `checked` and its intro line, and the API
   changelog row all say 2026-12-30: the head that is ready for release. It does not move again if the owner merges a
   day or two later. The date names the version; `model_version` on every row is what a score is compared by.
2. **Three owner decisions, in order, each on its own:**
   1. the freeze: from the D428 check until the recompute's check, no other merge touching `internal/scoring`,
      `internal/store`, `internal/connect` or `deploy/run`, and no change to `CONNECT_GARMIN_*`;
   2. the model change (the merge);
   3. the 455-day recompute for every account with current consent (the one-off job, D337).
   The rollback (back to 2026.12.4) is a separate step in the runbook and needs no decision in advance.
3. **The check after the recompute is read-only, and it never triggers a delivery.** For the pilot account, it runs
   #500's inventory with the stored-score table (`SCORES_DATABASE_URL` as `ryft_api`, no new grant). For every account
   it runs one aggregate query (counts by model version, label and presence of `hrv_ms`). Both print status and
   counts only. A night that is missing is reported as missing. No Garmin re-delivery (D475) is requested because a
   screen is empty.
4. **Merge order with #500.** #500's test pins `scoring.InventoryHRVType == nightHRVType`, and #497 deletes
   `nightHRVType`. If #500 merges first, #497 merges main again, adapts that pin to the method rule, and goes green
   before its merge (a `confirm` step in the PR body). #497 carries nothing over from #498.

**Why.** Approving the model is not the same as approving a write over 455 days of every account's history. The
freeze keeps the recompute on one image. The date was 2026-12-28, and the merge is later.

**Rollback.** OPERATIONS.md → Rescoring → Rolling 2026.12.5 back to 2026.12.4: revert, wait for no traffic on the
2026.12.5 revisions, clear the `rmssd` labels, run the 455-day recompute. After that, every row equals a 2026.12.4
run from scratch (#499), and Garmin-only nights lose `hrv_ms` again.
