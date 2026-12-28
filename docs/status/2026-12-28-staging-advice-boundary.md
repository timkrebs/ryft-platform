## Protect optional CI advice (2026-12-28)

- **PR.** Branch `ci/staging-advice-boundary`.
- **Done.** Restrict advice to its own GitHub environment and main pushes. Pin staging fixture mounts and require fake providers. Created the empty main-only environment with administrator bypass disabled.
- **Open.** The owner supplies the environment secret and may opt in after merge. No live model call, scanner or automatic remediation. Decision number pending architect assignment.
- **Deploy.** No manual production action. Check `gh run list --workflow ci.yml --branch main --limit 3` after merge. Activation and revocation are in [Local staging](../LOCAL_STAGING.md).
