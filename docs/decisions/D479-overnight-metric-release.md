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
3. **The check after the recompute is read-only, and it never triggers a delivery.** Each run, a later re-check
   included, needs its own approval.
   - For the pilot account it runs #524's bounded check (`scripts/garmin_inventory_check/check.sh`, reviewed head
     `5643a8b92da1aa39c98a965b2ebcbfd9fa167626`, scripts as at `15018a90`, or main after its merge). The account ID goes in on a hidden prompt,
     never as an argument. The check reads local wake days 2026-12-24 to 2026-12-30 and their night windows only, not
     #500's whole-history `-inventory`. Storage (`ryft_ingest`) and the stored score (`ryft_api`: `model`, `hrv_ms`
     yes/no, `hrv_metric_db`) are separate tables, and the API's `coverage.hrv_metric` is a separate proof. Expected
     for a valid Garmin summary inside the night window with no competing method: `model 2026.12.5`, `hrv_ms yes`,
     `hrv_metric_db rmssd`. No measurement leaves HRV empty. With both methods, the 30 calendar days before decide,
     and the pilot check is not widened for that.
   - For every account it runs `scripts/model_2026_12_5_check/check.sh <EXECUTION>`, counts only. Each account is
     judged by the decision the run made when it reached it: rescored with its logged first day (window: first day to
     first day + 454), skipped, or failed. An account with no line, or with two different lines, is `unclear`. The
     consent in force now is a separate column. The run's start time and the account's current zone are not used:
     the owner's counter-cases (reached after midnight, zone changed, consent withdrawn) showed they misplace days.
   - **Where the decision lives:** only in the job's log lines (Cloud Logging, `ryft-logs`, 14 days). The database
     has no run reference (`users.sleep_base_reconciled_model` keeps no first day, no run, no success), so the check
     must run within 14 days of the execution. After that, every account is `unclear`. An unclear account or an
     edge day never triggers a rerun by itself.
5. **Proposal, the owner's decision (not built):** a durable run ledger, so the check does not depend on log
   retention. It is migration **0136** (number from the brief): table `rescore_ledger` with `execution text`,
   `model_version text`, `user_id uuid REFERENCES users ON DELETE CASCADE`, `outcome text CHECK (outcome IN
   ('rescored','skipped','failed'))`, `first_day date`, `last_day date` and `decided_at timestamptz DEFAULT now()`,
   with `PRIMARY KEY (execution, user_id)`. `ryft_scoring` gets INSERT and `ryft_api` SELECT; RLS works as on the other
   service tables, and account deletion covers it through the cascade. The job writes one row per account where it
   logs today, before it moves on. The check then joins it instead of the logs. It is additive, and the rollback is
   dropping the table. If the owner wants it, it goes in its own PR before the recompute; otherwise the recompute runs
   with the log-based check inside the 14 days.
   - Both print status and counts only. A night that is missing is reported as missing. No Garmin re-delivery
     (D475) is requested because a screen is empty.
4. **Merge order with #500.** #500 merged first (main 6b47f4f4). #497 merged main again, and its inventory now
   follows 2026.12.5's pick: `scoring.InventoryHRV`, `HRVReading`, and the reason `method_undecided`. #497 carries
   nothing over from #498, and no freeze exception.

**Why.** Approving the model is not the same as approving a write over 455 days of every account's history. The
freeze keeps the recompute on one image. The date was 2026-12-28, and the merge is later.

**Rollback.** OPERATIONS.md → Rescoring → Rolling 2026.12.5 back to 2026.12.4: revert, wait for no traffic on the
2026.12.5 revisions, clear the `rmssd` labels, run the 455-day recompute. After that, every row equals a 2026.12.4
run from scratch (#499), and Garmin-only nights lose `hrv_ms` again.
