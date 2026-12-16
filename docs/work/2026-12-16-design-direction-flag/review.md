# Review of #410 (D439): app.design_direction for the cutover

Codex could not run in this session (the permission gate refused the companion call), so the scoped
review was code-reviewer's, read-only, on head 68af36cf, classes 7 and 9.

| # | Severity | Finding | Outcome |
| --- | --- | --- | --- |
| 1 | should fix | `argparse` matched prefixes, so an old `--apply --design` (once `--design-ryft`) expanded to `--design-direction` and turned Direction on for everyone. | Fixed: `allow_abbrev=False`; `beta_flags_test.sh` refuses `--design`, `--design-d`, `--de` and `--policy` with exit 2 and no request. The case failed before the fix (exit 0, the plan ran). |
| 2 | nit | The flip on applies the whole scope and plans again at apply time, so a row changed after the preview is written unseen. | OPERATIONS → The Direction cutover names this and gives the one-key PUT as the alternative. The script flip stays the brief's command. |
| 3 | nit | No test that a kill-switched row (`enabled:false`) stays as it is on a run without the option. | Not added: same code branch as the held allow-list case, which is tested. |
| 4 | nit | `docs/API.md` conflicted with #409. | Fixed by merging main (both changelog rows kept). |

Class 7 (flags, rollouts, config): tested. Class 9 (numbers): tested; only 0115 and D439 are new.
