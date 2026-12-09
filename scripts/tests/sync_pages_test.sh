#!/usr/bin/env bash
# shellcheck disable=SC1091,SC2154
set -euo pipefail
. "$(dirname "$0")/lib.sh"
python3 -I - "$HERE/scripts" "$tmp" <<'PY'
import json
from pathlib import Path
import subprocess
import sys
import unittest

scripts, tmp = map(Path, sys.argv[1:])
kinds = ("samples", "sleep", "workouts")


class SyncPages(unittest.TestCase):
    def cli(self, payload, *flags, path=False):
        self.out = tmp / self._testMethodName
        args = [sys.executable, "-I", scripts / "lib/sync_pages.py", "--output-dir", self.out, *flags]
        if path:
            src = tmp / "synth.json"
            src.write_text(payload)
            args.append(src)
            payload = None
        return subprocess.run(args, input=payload, text=True, capture_output=True)

    def pages(self, run):
        self.assertEqual(run.returncode, 0, run.stderr)
        paths = sorted(self.out.glob("page-*.json"))
        self.assertEqual([p.name for p in paths],
                         [f"page-{n:03}.json" for n in range(1, int(run.stdout) + 1)])
        return [json.loads(p.read_text()) for p in paths]

    def test_packs_whole_days_to_both_limits(self):
        metadata = {"device_id": "test", "device_name": "synth", "app_version": "test"}
        payload = dict(metadata)
        # Days 1 and 2 exactly fill the sample budget. Day 4 exceeds the
        # remaining sleep budget on page 2. Day 5 has only a workout.
        for kind, counts in zip(kinds, [(2, 1, 1, 0, 0), (1, 0, 2, 1, 0), (0, 1, 0, 0, 1)]):
            payload[kind] = [{"id": f"{kind}-{day}-{i}", "start": f"2026-01-{day:02}T23:59:00Z"}
                             for day in range(5, 0, -1) for i in range(counts[day - 1])]
        pages = self.pages(self.cli(json.dumps(payload), "--max-samples", "3", "--max-sleep", "2"))
        days = []
        for page in pages:
            self.assertEqual({k: v for k, v in page.items() if k not in kinds}, metadata)
            self.assertLessEqual(len(page["samples"]), 3)
            self.assertLessEqual(len(page["sleep"]), 2)
            days.append({int(r["start"][8:10]) for k in kinds for r in page[k]})
        self.assertEqual(days, [{1, 2}, {3}, {4, 5}])
        for kind in kinds:
            self.assertCountEqual([r for page in pages for r in page[kind]], payload[kind])

    def test_single_oversized_day_fails(self):
        for kind in ("samples", "sleep"):
            record = {"start": "2026-02-01T04:30:00Z"}
            run = self.cli(json.dumps({kind: [record, record]}), f"--max-{kind}", "1")
            self.assertNotEqual(run.returncode, 0)
            self.assertIn("2026-02-01", run.stderr)
            self.assertIn(kind, run.stderr)
            self.assertFalse(list(self.out.glob("page-*.json")))

    def test_empty(self):
        self.assertEqual(self.pages(self.cli('{"device_id":"test"}')),
                         [{"device_id": "test", "samples": [], "sleep": [], "workouts": []}])

    def test_smoke_generator(self):
        synth = subprocess.check_output([sys.executable, scripts / "synth.py", "21", "--nap", "40"], text=True)
        pages = self.pages(self.cli(synth, path=True))
        self.assertGreater(len(pages), 1)
        for page in pages:
            for kind in ("samples", "sleep"):
                self.assertLessEqual(len(page[kind]), 10_000)  # below the API's 25,000
        payload = json.loads(synth)
        for kind in kinds:
            self.assertEqual(sum(len(p[kind]) for p in pages), len(payload[kind]))


unittest.main(argv=["sync_pages"])
PY
