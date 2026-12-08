## Push payloads name their account (2026-12-08, D429)

- **PR.** Branch `notify/push-account`.
- **Done.** Every APNs alert and silent refresh carries the recipient's `ryft.account`.
- **Open.** The app reads `ryft.account` in app #218.
- **Deploy.** Nothing to deploy: the merge ships it (deploy.yml rolls notify).
