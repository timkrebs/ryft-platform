## D456 — Keep Garmin-issued values out of the repository (2026-12-22)

Amended 2026-12-22 (owner's facts)

The owner treats everything Garmin issues to RYFT as confidential, including the OAuth client id.
Never put the values in the repository, logs, metric labels or PRs. Reviewers can verify the source
and the version without seeing the value.

This amends D257 and its design §9. In the activation PR, `deploy/run/api.yaml` must pin
`CONNECT_GARMIN_CLIENT_ID` to a numbered Secret Manager version of `connect-garmin-client-id`
and `CONNECT_GARMIN_CLIENT_SECRET` to one of `connect-garmin-client-secret`. The five endpoint
URLs are confidential too. Pin them by number from `connect-garmin-authorize-url`,
`connect-garmin-token-url`, `connect-garmin-user-id-url`, `connect-garmin-permissions-url` and
`connect-garmin-registration-url` in Secret Manager. Only `ryft-api` reads these seven secrets.
Omit all seven while Garmin is off. Terraform manages only the containers and access bindings.
The owner supplies the values privately. The api validates the URLs at startup.

At activation, pin the delivery path segment to a numbered Secret Manager version. Supply Garmin's
network ranges through a Terraform variable without a default.
