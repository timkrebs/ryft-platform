## CI secret scan from GitHub Container Registry (2026-12-16)

- **PR.** #423, branch `ci/secret-scan-ghcr`.
- **Done.** CI pulls Gitleaks from `ghcr.io` at the reviewed digest. Rule 9 checks the image operand of each Docker command and rejects job containers, services, Docker action steps, and Docker Hub references. The mutation tests cover a pinned reference passed as a trailing argument, a Docker action, and a service container.
- **Open.** CI needs to verify the registry pull, the secret scan, and the container-backed test and smoke jobs. The Mac has no container runtime.
- **Deploy.** The PR's CI runs the updated scan. Check it with `gh pr checks 423`.
