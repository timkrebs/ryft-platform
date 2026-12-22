## D456 — Keep Garmin-issued values out of the repository (2026-12-22)

The owner treats everything Garmin issues to RYFT as confidential, including the OAuth client id.
Never put the values in the repository, logs, metric labels or PRs. Reviewers can verify the source
and the version without seeing the value.

This amends D257 and its design §9. In the activation PR, `deploy/run/api.yaml` must pin
`CONNECT_GARMIN_CLIENT_ID` to a numbered Secret Manager version of `connect-garmin-client-id`
and `CONNECT_GARMIN_CLIENT_SECRET` to one of `connect-garmin-client-secret`. Only `ryft-api` may
read them. Omit both while Garmin is off. Public endpoint URLs may remain plain environment values.

In PR B, pin the delivery path segment to a numbered Secret Manager version. Supply Garmin's
network ranges through a Terraform variable without a default.
