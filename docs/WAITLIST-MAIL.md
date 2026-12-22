# Waitlist mail · owner review draft

Keep collection and launch off. This is an owner-only provisioning plan for the
existing Microsoft 365 tenant through GoDaddy (D214). No tenant access, live
send or delivery verification is part of the local tests. The older Supabase
SMTP plan (D239) does not establish that a sender exists today.

## Privacy review before activation

- Microsoft receives the recipient address and localized message, including both
  one-time links for confirmation mail. The launch message contains the public
  TestFlight link. No account, health data, personalization, remote images,
  tracking or list export. Each submission addresses one mailbox.
- The API links use `/waitlist/confirm?lang=de#…` and `/waitlist/remove?lang=de#…`
  on `https://api.ryftlab.de` (or `lang=en`). Only the language goes in the query.
  The fragment stays out of the initial HTTP request. The full link is visible
  to mail systems. Check tenant link rewriting and scanning rules. Do not
  disable security controls to make a link work.
- Graph JSON requests set `saveToSentItems: false`. Exchange [temporarily stores a
  draft during submission](https://learn.microsoft.com/en-us/graph/outlook-things-to-know-about-send-mail).
  [Message trace data](https://learn.microsoft.com/en-us/exchange/monitoring/trace-an-email-message/message-trace-faq)
  persists for **90 days**, including delivery metadata. The waitlist row's
  expiry or deletion cannot erase provider records or recipients' copies.
  Review bounce reports, replies, quarantine, forwarding, journaling, retention
  policies and holds with the tenant administrator. Restrict mailbox access and
  agree on deletion of incoming mail and failures before enabling collection.
  Confirm processor terms, data location, transfers and retention in the
  approved notice. Do not promise immediate deletion from all mail systems.
- [Graph sendMail](https://learn.microsoft.com/en-us/graph/api/user-sendmail?view=graph-rest-1.0)
  documents the Sent Items switch for JSON. Its [single body](https://learn.microsoft.com/en-us/graph/api/resources/itembody?view=graph-rest-1.0)
  carries accessible HTML or, on a local render error, equivalent text. We
  cannot require multipart delivery with this switch. Never send a second
  message to supply the other format.

## Provision a dedicated identity

1. Have the tenant owner verify Exchange Online PowerShell access and authority
   to grant application roles. Microsoft lists Exchange Administrator and
   Organization Management or delegated role assignments in its
   [application RBAC instructions](https://learn.microsoft.com/en-us/exchange/permissions-exo/application-rbac).
   If the reseller restricts these operations, stop and resolve access. Leave
   SMTP AUTH, MFA, security defaults and the support mailbox alone.
2. Verify a dedicated Exchange Online shared mailbox with primary SMTP
   address `no-reply@ryftlab.de` and display name RYFT. The user principal name
   (UPN) can differ. Check licensing and domain authentication (SPF, DKIM, DMARC).
   An alias on support is insufficient. Verify the mailbox has no automatic
   forwarding or auto-replies. The application needs no mailbox password.
3. In the correct directory, [register a single-tenant app](https://learn.microsoft.com/en-us/entra/identity-platform/quickstart-register-app)
   for waitlist mail only, without redirect URI or interactive flow. Record
   the directory (tenant) ID and application (client) ID. Under **Enterprise
   applications**, find this client ID and record the service principal's
   object ID. The app registration has a different object ID.
4. Keep Entra API permissions empty, including default delegated permissions.
   Check actual consent on the enterprise application separately. Do **not**
   grant tenant-wide Graph `Mail.Send`, Exchange full access, directory roles
   or read permissions. Entra grants and Exchange grants add together.
   A scoped Exchange assignment cannot limit an independent broad grant.

## Scope Exchange to one mailbox

Owner only, after approval, in an authenticated Exchange Online PowerShell
session for the intended tenant. Inspect existing objects first. If the role
is already provisioned, skip the three `New-*` commands and verify the
existing scope and authorization. The [recipient filter](https://learn.microsoft.com/en-us/powershell/exchange/recipientfilter-properties?view=exchange-ps#externaldirectoryobjectid)
binds the [management scope](https://learn.microsoft.com/en-us/powershell/module/exchangepowershell/new-managementscope?view=exchange-ps)
to the sender's directory object. Recreating the mailbox requires a new review.

```powershell
$ErrorActionPreference = 'Stop'
$appId = [guid](Read-Host 'Application (client) ID')
$spId = [guid](Read-Host 'Enterprise application object ID')
$sender = 'no-reply@ryftlab.de'
$scope = 'RYFT waitlist sender'
$mailbox = Get-Mailbox -Identity $sender
if ($mailbox.RecipientTypeDetails -ne 'SharedMailbox' -or $mailbox.PrimarySmtpAddress -ne $sender) {
    throw 'Check sender identity'
}
$id = [guid]$mailbox.ExternalDirectoryObjectId
if ($id -eq [guid]::Empty -or $id -eq $spId -or $id -eq $appId) {
    throw 'Check mailbox object ID'
}
$filter = "ExternalDirectoryObjectId -eq '$id'"
$matchesForSender = @(Get-Recipient -Filter $filter -ResultSize Unlimited)
if ($matchesForSender.Count -ne 1 -or $matchesForSender[0].PrimarySmtpAddress -ne $sender) {
    throw 'Unexpected scope membership'
}
New-ServicePrincipal -AppId $appId -ObjectId $spId -DisplayName 'RYFT waitlist'
New-ManagementScope -Name $scope -RecipientRestrictionFilter $filter
New-ManagementRoleAssignment -Name 'RYFT waitlist send only' -Role 'Application Mail.Send' -App $spId -CustomResourceScope $scope
Test-ServicePrincipalAuthorization -Identity $spId -Resource $sender
Test-ServicePrincipalAuthorization -Identity $spId -Resource 'support@ryftlab.de'
```

Use the same sender mailbox `ExternalDirectoryObjectId` (`$id`) for the scope
and `WAITLIST_SENDER_OBJECT_ID`. The enterprise application object ID (`$spId`)
identifies the service principal receiving the role. Both confirmation and
launch post to `https://graph.microsoft.com/v1.0/users/{id}/sendMail` with
the mailbox GUID. There is no directory lookup or fallback to SMTP or UPN.

Require **only** `Application Mail.Send` in scope for the sender and **no**
in-scope permission for support. Both tests must resolve a mailbox. The tests
send nothing and do not check Entra grants. Inspect both authorities again
before enabling mail. [Exchange RBAC caching](https://learn.microsoft.com/en-us/exchange/permissions-exo/application-rbac)
can delay effective changes by up to two hours. Authorization tests bypass
the cache. Allow for propagation on revocation too.

## Credentials, checks and shutdown

- The current contract uses [app-only client credentials](https://learn.microsoft.com/en-us/entra/identity-platform/v2-oauth2-client-creds-grant-flow)
  and the Graph `.default` scope. [Microsoft recommends a certificate or
  federated identity for production](https://learn.microsoft.com/en-us/entra/identity-platform/how-to-add-credentials).
  This implementation supports a client secret only. Review this risk before
  activation. If stronger credentials are required, leave mail off pending
  implementation.
- Owner only, if approved, create a short-lived client secret under the app's
  **Certificates & secrets**. Transfer its value directly into managed secret
  storage. Pin `WAITLIST_TENANT_ID`, `WAITLIST_CLIENT_ID`, `WAITLIST_CLIENT_SECRET`
  and `WAITLIST_SENDER_OBJECT_ID` for the API only during collection and launch.
  Follow the [deployment preflight](WAITLIST-DEPLOY.md). Never put values into a file, command line,
  ticket, browser build, transcript or log. Rotate by provisioning a new
  version, switching the pin through the reviewed rollout and retiring the
  old credential once old instances have drained.
- Local check from `backend/` with the Go toolchain available locally follows.
  The tests substitute a fake HTTP transport before any submission.
  ```sh
  GOPROXY=off go test -race ./internal/waitlistmail
  ```
- The sender posts only to `login.microsoftonline.com` and `graph.microsoft.com`
  over HTTPS without redirects. Keep request URLs, bodies and authorization headers out of
  traces. Keep throughput within [Exchange limits](https://learn.microsoft.com/en-us/office365/servicedescriptions/exchange-online-service-description/exchange-online-limits)
  and tenant policy. Monitor aggregate counts only. Graph 202 means accepted
  for processing. Delivery can still fail. The client never retries. Only a direct
  `waitlistmail.Retryable(err)` result of true proves submission never
  started. The caller may then schedule a bounded retry while consent and
  eligibility still hold. A cancelled context before submission is safe.
  Any error during the Graph request, including a timeout, or any non-202
  response is terminal for that launch attempt. Pause on throttling and
  investigate without replaying submissions.
- After launch or on suspected misuse, stop dispatch while preserving cleanup.
  Revoke the dedicated credential and scoped role assignment, review active
  grants and allow for existing tokens and caches. Retire the app, scope and
  secret versions once unused. Check mailbox retention separately. Never
  change unrelated tenant settings as part of shutdown.
