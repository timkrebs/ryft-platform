## Pipes in test names stay in one timing report column (2026-12-30)

- **PR.** `fix/rft-239-ci-keep-test-names-with-pipes-in-one-tim` (RFT-239)
- **Done.** `scripts/test_times.py` escapes `|` in the test column of the slowest-tests table. Failure lookup, diagnostics and timings keep the raw names.
- **Open.** Nothing.
- **Deploy.** Nothing to deploy: a CI reporting script.
