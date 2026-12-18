## Notify's APNs auth probe per environment (2026-12-18)

- **PR.** `notify/apns-auth-probe` (the number follows when the PR is open).
- **Done.** After the 403 `InvalidProviderToken` from APNs sandbox on 18 December, notify proves its key
  without a device. `apns.AuthOf` classifies an answer to a request for a token no device has: `400
  BadDeviceToken` is `ok` (APNs checks the provider token first), any `403`, `400 TopicDisallowed` and `400
  BadTopic` are `refused`, everything else is `unknown`. `Service.StartAPNsAuthProbe` runs in the background at
  start (after the key parsed) and the `apns auth` tick step runs again at most once an hour per instance: one
  silent push per `sandbox` and `production` to 64 hex zeros. Each environment logs one `apns auth` line (`env`,
  `status`, `reason`, `result`; info, error, warning); `refused` adds one `apns refused` line with `category`
  `auth_probe` for `ryft_apns_refusals`. No store call, no per-device metric. The log-key tests pin both shapes.
  OPERATIONS → Push (APNs) has "Reading the auth probe" and the query; OBSERVABILITY names the lines.
- **Open.** The probe shows whether production auth works; it does not fix the key. After the deploy, read the
  query below: `refused` in `sandbox` means the key, its id or the team in the deployed configuration is wrong. The
  gate is per process and notify scales to zero, so each start probes again; a refused probe counts once per
  environment per start and per hour, and a broken key can page policy 7 after a few starts (intended: no push
  can go out). A probe whose environments are all `unknown` reopens the hour. Notify has CPU
  throttling: the start-up probe can be slowed once the request that woke the instance ends, so the first tick
  waits for it and the hourly one runs inside the tick's request.
- **Deploy.** The merge's `deploy.yml` rolls notify only. No migration, no Terraform, no config change. After it:

  ```bash
  gcloud logging read 'resource.type="cloud_run_revision" AND resource.labels.service_name="notify" AND jsonPayload.message="apns auth"' \
    --project=ryftlab-prod --bucket=ryft-logs --location=europe-west1 --view=_AllLogs --freshness=1d --limit=10 \
    --format='value(timestamp,jsonPayload.env,jsonPayload.status,jsonPayload.reason,jsonPayload.result)'
  ```
