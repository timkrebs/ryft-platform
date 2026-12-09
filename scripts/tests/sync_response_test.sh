#!/usr/bin/env bash
# shellcheck disable=SC1091,SC2154
set -euo pipefail
. "$(dirname "$0")/lib.sh"
python3 -I - "$HERE/scripts" "$tmp" <<'PY'
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

scripts, tmp = map(Path, sys.argv[1:])
# The 200 SyncResponse example in docs/API.md.
good = """{ "samples": 1380, "sleep": 14, "workouts": 1, "days_touched": ["2026-10-17", "2026-10-18"],
  "accepted": { "samples": 1380, "sleep": 14, "workouts": 1 },
  "ignored": { "samples":  { "duplicate": 58, "outside_window": 0, "unknown_type": 2, "unknown_id": 1, "invalid": 0 },
               "sleep":    { "duplicate": 0,  "outside_window": 0, "unknown_type": 0, "unknown_id": 0, "invalid": 0 },
               "workouts": { "duplicate": 1,  "outside_window": 0, "unknown_type": 0, "unknown_id": 0, "invalid": 1 } },
  "deleted": { "samples": 3, "sleep": 0, "workouts": 6 },
  "scoring": { "queued_days": ["2026-10-17", "2026-10-18"], "expected_within_sec": 20 } }"""

curl = tmp / "curl"
curl.write_text("""#!/usr/bin/env bash
set -eu
while [ "$1" != -o ]; do shift; done
output=$2
while [ "$1" != --data-binary ]; do shift; done
gzip -dc "${2#@}" >> calls
n=$(( $(wc -l < calls) ))
cat "body-$n" > "$output"
cat "status-$n"
""")
curl.chmod(0o755)


class SyncResponse(unittest.TestCase):
    def upload(self, first, second=("200", good)):
        with tempfile.TemporaryDirectory(dir=tmp) as directory:
            pages = Path(directory)
            for i, (status, body) in enumerate((first, second), 1):
                page = {"samples": [], "sleep": [], "workouts": [], "device_name": f"page-{i}"}
                (pages / f"page-{i:03}.json").write_text(json.dumps(page) + "\n")
                (pages / f"body-{i}").write_text(body)
                (pages / f"status-{i}").write_text(status)
            run = subprocess.run(
                ["bash", "-c", '''set -euo pipefail
                    API_KEY=secret-key:uuid-x
                    source "$HERE/lib/smoke_sync.sh"
                    smoke_upload_pages "$PWD" 2'''],
                cwd=pages, text=True, capture_output=True,
                env={"PATH": f"{tmp}:{os.environ['PATH']}", "HERE": str(scripts),
                     "INGEST_URL": "http://ingest.invalid"},
            )
            calls = pages / "calls"
            self.sent = [json.loads(p)["device_name"] for p in calls.read_text().splitlines()] if calls.exists() else []
            return run

    def assert_first_failed(self, run, reason):
        self.assertNotEqual(run.returncode, 0)
        self.assertIn(f"✗ POST /v1/sync page 1/2: {reason}", run.stderr)
        self.assertEqual(self.sent, ["page-1"])

    def test_good_pages_pass(self):
        run = self.upload(("200", good))
        self.assertEqual(run.returncode, 0, run.stderr)
        self.assertEqual(self.sent, ["page-1", "page-2"])

    def test_empty_200_fails(self):
        self.assert_first_failed(self.upload(("200", "")), "empty body")

    def test_truncated_200_fails(self):
        self.assert_first_failed(self.upload(("200", good[:len(good) // 2])), "not JSON")

    def test_other_2xx_fails(self):
        for status in ("201", "204"):
            with self.subTest(status=status):
                self.assert_first_failed(self.upload((status, good)), f"HTTP {status}, want 200")

    def test_missing_field_fails(self):
        body = json.loads(good)
        del body["ignored"]["sleep"]["invalid"]
        run = self.upload(("200", good), ("200", json.dumps(body)))
        self.assertNotEqual(run.returncode, 0)
        self.assertIn("✗ POST /v1/sync page 2/2: missing ignored.sleep.invalid", run.stderr)
        self.assertEqual(self.sent, ["page-1", "page-2"])

    def test_failure_body_is_redacted(self):
        run = self.upload(("500", "secret-key:uuid-x secret-key"))
        self.assert_first_failed(run, "HTTP 500, want 200")
        self.assertIn("[redacted] [redacted]", run.stderr)
        self.assertNotIn("secret-key", run.stdout + run.stderr)


unittest.main(argv=["sync_response"])
PY
