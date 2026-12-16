## CI secret scan from GitHub Container Registry (2026-12-16)

- **PR.** Branch `ci/secret-scan-ghcr`.
- **Done.** CI pulls Gitleaks from `ghcr.io` at the reviewed digest. The workflow check rejects the old Docker Hub image, a missing digest, and a second image in the scan step.
- **Open.** CI still needs to verify the registry pull, the secret scan, and the container-backed tests and smoke run. The local stack could not start because the Mac has no container runtime.
- **Deploy.** The PR's CI runs the updated scan. Check it with `gh pr checks` after the PR is open.
