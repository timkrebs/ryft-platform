## Optional beta launch notification (2026-12-21, D450, web D45)

- **PR.** `feat/launch-waitlist` into `main`, pending review.
- **Done.** Separate website and API switches, both off by default. The beta pages can offer
  a single launch email with double opt-in and withdrawal. Migration 0118 keeps requests separate
  from accounts. The existing app privacy version, published documents and beta scope stay in force.
- **Open.** Owner approval of both draft notices, [mail provisioning](../WAITLIST-MAIL.md) and
  [API operations](../WAITLIST.md), including expiry and cleanup. No live mail or production test.
- **Deploy.** No deployment requested. Only after approval and provisioning, follow the runbook.
  For a website variable change without a code change, the owner runs
  `gh workflow run deploy.yml --ref main` with default inputs. This can roll services too.
  Verify both beta pages. TestFlight replaces the form. Launch mailing needs separate authorization.
