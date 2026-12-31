# Review of 57676e64 (D483)

## code-reviewer (round 1)
No blockers. Sound: precondition atomic in the statement (incl. consent.grants), µs round-trip, header-less unchanged,
no SQL evaluates the pilot keys outside flags.On, changed tests still prove isolation, API.md matches.
- CR1 should: `--pilot-stop` refused without the account file when another key lists the account; a stop also applies
  every other planned change. → stop-only run.
- CR2 should: the `pending` line lost the old body; a crash after commit loses the old row. → write c.before there.
- CR3 should: DB tests skipped locally (env prefix refused headless) → CI is their first run.
- CR4 nit: DeleteUser's allow-list update sets `updated_at = clock_timestamp()`, not strictly forward.
- CR5 nit: the handler test builds If-Match from UTC format, not the GET string.
- CR6 nit: `If-Match: *` → 400, not named in API.md.
- CR7 nit: D483 "never an id" must name the private restore file as the exception.

## security-privacy-reviewer (round 1)
- SEC1 **blocker**: the api access log writes `r.URL.Path`; `GET /v1/admin/users/<id>` (the script's check) puts the
  pilot id into Cloud Logging. → LogPath = route pattern for admin routes with ids, test that the line has no UUID.
- SEC2 should: = CR1 (also refused on a bad file mode, and when another key is blocked).
- SEC3 should: the user detail has no block state; "active" proves only existence. → additive `blocked` field; the script
  refuses when it is missing or true.
- SEC4 should: restore file holds the pilot id in clear text, never deleted. → placeholder for the pilot id, deletion step.
- SEC5 nit: file read capped at 200 bytes, no st_nlink check. SEC6 nit: repo check re-resolves instead of comparing inode.
- SEC7 nit: a pilot-key PUT without If-Match is still accepted. → not taken: the header is optional by the plan
  (check_api.py and smoke PUT without it). The at-most-one-id rule still holds. Owner call if wanted.
- SEC8 nit: = CR4.

## Round 2 (650d649e), re-verified read-only
- code-reviewer: CR1, CR2 (usable after a crash: both placeholders make an unedited command 400), CR4, CR5, CR6 fixed;
  adminLogPath and `blocked` without regressions.
- security-privacy-reviewer: SEC1–SEC6 fixed; no new leak. New nit SEC9: a non-clean path (`/v1/admin//users/<id>`)
  is redirected by the outer mux (cmd/api/main.go:438) before adminLogPath, so that 301 line logs the raw path. The
  script sends clean paths only. Left open (pre-existing for every route), named in the PR.

## Dispositions
Round 2 to the authors: SEC1, SEC3 (server), CR4, CR5, CR6 → T1; CR1/SEC2, CR2+SEC4, SEC3 (script), SEC5, SEC6, CR7 → T2.
