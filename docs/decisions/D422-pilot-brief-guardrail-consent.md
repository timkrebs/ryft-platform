## D422 — Bind the Nutrition pilot, brief and guardrail delivery to consent (2026-12-08)

Written as D419 before the merge of main; the head architect assigned D422 (2026-12-09).

- The Nutrition pilot requires the rollout flag and a current grant to the policy in force that names N2R,
  glucose imports and training-to-nutrition coaching. `nutritionPilotPolicyVersions` starts with
  `2026-12-17`, which stays a draft. The gate covers pilot API routes, optional HealthKit pilot weight,
  recovery's N2R inputs, hydration's sweat estimate, calibration, evaluation and coaching relay jobs.
  Glucose writes recheck the admitting grant under the consent lock in the insert transaction.
- Computing a daily brief requires a current health-data grant before the builder reads its inputs.
  Pilot evidence within the brief requires a naming grant. The brief and pilot-only routes use the
  existing `consent_required` refusal. Account-data access and erasure retain their existing paths.
- Each guardrail send and resend checks the same immutable grant used to claim the alert, after checking the
  push-token binding. A withdrawal or replacement stops the attempt. A later grant of the same version
  cannot authorize the old alert. Withdrawal clears the period and its claims in the same transaction.
