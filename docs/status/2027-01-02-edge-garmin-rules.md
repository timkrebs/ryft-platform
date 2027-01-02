## Edge: up to four Garmin networks share one rule (2027-01-02, D453 amended)

- **PR.** `infra/edge-garmin-rules`
- **Done.** Seven networks take two Cloud Armor rules instead of seven, about $5 a month less. The same
  addresses stay allowed and every other address on the prefix still gets the 404.
- **Open.** The owner's apply. The WAF sets stay in preview (runbook step 16, Enforcing a WAF rule).
- **Deploy.** The merge changes nothing in production. The owner then plans and applies only
  `google_compute_security_policy.edge[0]`: expect 0 to add, 1 to change, 0 to destroy.
