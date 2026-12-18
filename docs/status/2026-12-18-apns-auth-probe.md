## Notify's APNs auth probe per environment, and its own APNs key (2026-12-18)

- **PR.** #438 (`notify/apns-auth-probe`).
- **Cause.** On 18 December APNs sandbox refused both devices with 403 `InvalidProviderToken`. The token code was
  right. The key `3GY48KHYHL` lists only Sign in with Apple, so APNs was never enabled on it, and APNs refuses
  every provider token signed with it, in both environments. The owner made a new key, `SJSACK4436` (APNs, Sandbox
  & Production, team scoped), and added its .p8 as `apns-key-p8` version 2.
- **Done.**
  - `apns.AuthOf` classifies the answer to a request for a token that no device has:
    - `400 BadDeviceToken` is `ok`, because APNs checks the provider token first;
    - any `403`, `400 TopicDisallowed` and `400 BadTopic` are `refused`;
    - everything else is `unknown`.
  - `Service.StartAPNsAuthProbe` runs in the background at start. The `apns auth` tick step runs again, at most
    once an hour per instance. Each run sends one silent push per `sandbox` and `production` to 64 hex zeros.
  - Each environment logs one `apns auth` line with `env`, `status`, `reason` and `result`, at level info, error or
    warning. A `refused` adds one `apns refused` line with `category` `auth_probe`, for `ryft_apns_refusals`.
  - The probe makes no store call and touches no per-device metric. The log-key tests pin both shapes.
  - notify moves to the new key: `APNS_KEY_ID=SJSACK4436` in `config.env`, and the `apns-key-p8` pin in
    `notify.yaml` goes from 1 to 2. `APPLE_KEY_ID` stays `3GY48KHYHL`.
  - OPERATIONS: the key table now lists two keys. The APNs setup checks that the key's page lists APNs, then reads
    the probe after the deploy. It also has "Reading the auth probe".
- **Open.**
  - The gate is per process, and notify scales to zero, so each start probes again. A refused probe counts once
    per environment per start and per hour, so a broken key can page policy 7 after a few starts. That is
    intended, because no push can go out.
  - A probe whose environments are all `unknown` reopens the hour.
  - Once the probe says `ok` in both environments, disable `apns-key-p8` version 1. The rotation runbook's step 5
    names it "after a day".
- **Deploy.** The merge's `deploy.yml` rolls notify onto `apns-key-p8` version 2 and `SJSACK4436`. There is no
  migration and no Terraform. Expected: `sandbox 400 BadDeviceToken ok` and `production 400 BadDeviceToken ok`.

  ```bash
  gcloud logging read 'resource.type="cloud_run_revision" AND resource.labels.service_name="notify" AND jsonPayload.message="apns auth"' \
    --project=ryftlab-prod --bucket=ryft-logs --location=europe-west1 --view=_AllLogs --freshness=1d --limit=10 \
    --format='value(timestamp,jsonPayload.env,jsonPayload.status,jsonPayload.reason,jsonPayload.result)'
  ```
