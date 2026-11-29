#!/usr/bin/env bash
# shellcheck disable=SC1091,SC2154
# The smoke's two "todays" (scripts/lib/smoke_days.py) with the clock pinned in the hour where the user's day and
# UTC's differ: main's CI went red at 23:08 UTC on 2026-11-28, already 2026-11-29 in Berlin. Both sides of UTC and
# the DST weeks (Berlin: 2026-03-29 and 2026-10-25 at 01:00 UTC; Los Angeles: 2026-03-08 10:00, 2026-11-01 09:00 UTC).
set -euo pipefail
. "$(dirname "$0")/lib.sh"
python3 -I - "$HERE/scripts/lib/smoke_days.py" <<'PY'
import runpy
import subprocess
import sys
import unittest
from datetime import date, datetime, timedelta, timezone

helper = sys.argv[1]
days = runpy.run_path(helper)
utc_today, user_today = days["utc_today"], days["user_today"]


def at(s):
    return datetime.fromisoformat(s.replace("Z", "+00:00"))


CLOCKS = (  # (UTC instant, zone, the user's day, UTC's day)
    ("2026-11-28T22:59:00Z", "Europe/Berlin", "2026-11-28", "2026-11-28"),
    ("2026-11-28T23:00:00Z", "Europe/Berlin", "2026-11-29", "2026-11-28"),
    ("2026-11-28T23:10:00Z", "Europe/Berlin", "2026-11-29", "2026-11-28"),  # the red CI run
    ("2026-07-15T21:59:00Z", "Europe/Berlin", "2026-07-15", "2026-07-15"),
    ("2026-07-15T22:10:00Z", "Europe/Berlin", "2026-07-16", "2026-07-15"),  # CEST: an hour earlier
    ("2026-03-28T23:10:00Z", "Europe/Berlin", "2026-03-29", "2026-03-28"),  # spring forward, the night before (CET)
    ("2026-03-29T22:10:00Z", "Europe/Berlin", "2026-03-30", "2026-03-29"),  # and that evening (CEST)
    ("2026-10-24T22:10:00Z", "Europe/Berlin", "2026-10-25", "2026-10-24"),  # fall back, the night before (CEST)
    ("2026-10-25T22:30:00Z", "Europe/Berlin", "2026-10-25", "2026-10-25"),  # and that evening, 23:30 CET
    ("2026-10-25T23:10:00Z", "Europe/Berlin", "2026-10-26", "2026-10-25"),
    ("2026-11-29T00:10:00Z", "America/Los_Angeles", "2026-11-28", "2026-11-29"),  # west: UTC is ahead
    ("2026-11-29T07:59:00Z", "America/Los_Angeles", "2026-11-28", "2026-11-29"),
    ("2026-11-29T08:00:00Z", "America/Los_Angeles", "2026-11-29", "2026-11-29"),
    ("2026-03-08T07:30:00Z", "America/Los_Angeles", "2026-03-07", "2026-03-08"),  # spring forward, 23:30 PST
    ("2026-03-09T06:59:00Z", "America/Los_Angeles", "2026-03-08", "2026-03-09"),  # 23:59 PDT
    ("2026-11-01T06:59:00Z", "America/Los_Angeles", "2026-10-31", "2026-11-01"),  # fall back, 23:59 PDT
    ("2026-11-02T07:59:00Z", "America/Los_Angeles", "2026-11-01", "2026-11-02"),  # 23:59 PST
    ("2026-11-28T23:59:00Z", "UTC", "2026-11-28", "2026-11-28"),
)


class SmokeDays(unittest.TestCase):
    def test_user_and_utc_today_at_the_boundary(self):
        for now, tz, user, utc in CLOCKS:
            with self.subTest(now=now, tz=tz):
                self.assertEqual(user_today(tz, at(now)), user)
                self.assertEqual(utc_today(at(now)), utc)

    def test_utc_today_ignores_the_zone_of_the_instant(self):
        berlin = at("2026-11-28T23:10:00Z").astimezone(timezone(timedelta(hours=1)))  # 00:10 on the 29th, +01:00
        self.assertEqual(utc_today(berlin), "2026-11-28")

    def test_without_a_clock_it_is_now(self):
        self.assertEqual(utc_today(), datetime.now(timezone.utc).date().isoformat())
        self.assertIn(user_today("Europe/Berlin"), {(date.today() + timedelta(days=k)).isoformat() for k in (-1, 0, 1)})

    def test_command_line_prints_utc_days_back(self):
        out = lambda *a: subprocess.run([sys.executable, "-I", helper, *a], check=True, capture_output=True, text=True).stdout.strip()
        today = date.fromisoformat(out())
        self.assertEqual(today.isoformat(), utc_today())
        self.assertEqual(out("21"), (today - timedelta(days=21)).isoformat())


unittest.main(argv=["smoke_days"], verbosity=1)
PY
