# Waitlist deployment preflight (D450)

**Owner review only.** Leave all waitlist rows absent until the owner approves
the notices and [API operating plan](WAITLIST.md). The preflight checks manifest
shape offline. It cannot verify permissions, secret contents or an invitation.
No provisioning, site switch or API activation accompanies this change.

## 1. Provision first, with collection off

1. Follow [mail provisioning](WAITLIST-MAIL.md) through the mailbox and scope
   checks. Reserve credential creation until the secret containers are ready.
2. In a separate infrastructure PR add these entries to `local.secret_accessors`
   in `infra/gcp/secrets.tf`. The existing resources create protected containers
   and per-secret accessor bindings. Keep all values and versions outside Terraform.

   ```hcl
   "waitlist-tenant-id"        = ["ryft-api"]
   "waitlist-client-id"        = ["ryft-api"]
   "waitlist-client-secret"    = ["ryft-api"]
   "waitlist-sender-object-id" = ["ryft-api"]
   ```

3. In `infra/gcp/tests/iam.tftest.hcl`, extend both the exact container list
   and the API-only member assertion in `secret_accessors_exactly` with these
   IDs. Update their messages. Preserve the guards on secret values, deletion
   protection, replication and deployer access. Run the existing Terraform CI
   checks. For the owner plan in `ryft-lab/ryft-gcp`, follow the
   [full-plan safeguard](OPERATIONS.md#before-any-full-apply-the-nutrition-etl-stays)
   with `terraform -chdir=infra/gcp plan -out=full.tfplan`. Expect only four
   containers and four bindings added. Stop on any other change. Only the
   owner provisions from the reviewed plan.
4. Verify that only the API runtime has accessor grants for these secrets.
   The owner adds each version through the protected input procedure in
   [Operations, GCP step 5](OPERATIONS.md). Use the directory GUID for
   `waitlist-tenant-id`, the application GUID for `waitlist-client-id` and the
   short-lived credential **value** for `waitlist-client-secret`. For
   `waitlist-sender-object-id`, use the scoped shared mailbox's
   `ExternalDirectoryObjectId`. The enterprise application object ID belongs
   only in the Exchange role setup. Avoid trailing
   newlines. Keep all four out of files, logs, command arguments, CI and web
   settings. Record only the enabled numeric version for each. Missing or
   inaccessible versions can prevent the entire API revision starting.

## 2. Separate API activation PR

Verify migration 0118, the cleanup tick and the owner approvals in the API
runbook. Add only these rows to the existing container `env` in
`deploy/run/api.yaml` for collection. The versions below are synthetic.
Replace each with its own verified positive decimal version in quotes.

```yaml
- { name: WAITLIST_MODE, value: "collect" }
- { name: WAITLIST_TENANT_ID, valueFrom: { secretKeyRef: { name: waitlist-tenant-id, key: "7" } } }
- { name: WAITLIST_CLIENT_ID, valueFrom: { secretKeyRef: { name: waitlist-client-id, key: "9" } } }
- { name: WAITLIST_CLIENT_SECRET, valueFrom: { secretKeyRef: { name: waitlist-client-secret, key: "13" } } }
- { name: WAITLIST_SENDER_OBJECT_ID, valueFrom: { secretKeyRef: { name: waitlist-sender-object-id, key: "17" } } }
```

Use literal rows. The renderer already preserves them. Leave `config.env`, the
placeholder list and all other services unchanged. Run `make cloudrun-check`
and `bash scripts/tests/check_cloudrun_test.sh` before review. Ship through
the reviewed main deployment workflow only. Verify the serving revision
before enabling the independent site switch.

## 3. Launch or stop

Close the site form and follow the [transition and drain steps](WAITLIST.md).
Only after separate owner authorization and verification of the public beta,
keep all four pins, replace the mode row and add the URL in one launch PR.
Replace this synthetic example with the site's verified invitation. The code
must be 1–64 ASCII letters or digits without any other URL components.

```yaml
- { name: WAITLIST_MODE, value: "launch" }
- { name: WAITLIST_TESTFLIGHT_URL, value: "https://testflight.apple.com/join/Demo42" }
```

To stop, remove the URL and all four pins together and set the mode to
`"cleanup"` or `"off"`, or omit every waitlist row. Repeat preflight for each
change. Verify old revisions have drained and follow the mail retirement
steps. Keep withdrawal and purge running until the API runbook's final
zero-row check. Never roll back into a sending revision to recover a failure.
