"""The two "todays" of the smoke run.

synth.py lays its days on UTC midnights, so smoke.sh's TODAY (the last synthetic day,
what it recomputes to and reads back) is UTC's date. The product dates "today" (the
insight cards, GET /v1/me/sync's today) by the user's day in their time zone. The two
differ for an hour or more around midnight: from 23:00 UTC (22:00 in summer) Berlin is
already on the next day. A check about the product's today compares with user_today.

D317. Tests: scripts/tests/smoke_days_test.sh.
"""
from datetime import datetime, timezone
from zoneinfo import ZoneInfo


def utc_today(now=None):
    """UTC's date as YYYY-MM-DD: the last day synth.py generates."""
    return (now or datetime.now(timezone.utc)).astimezone(timezone.utc).date().isoformat()


def user_today(tz, now=None):
    """The user's date in tz (an IANA name) as YYYY-MM-DD: the day the product calls today."""
    return (now or datetime.now(timezone.utc)).astimezone(ZoneInfo(tz)).date().isoformat()


if __name__ == "__main__":  # smoke.sh: python3 smoke_days.py [days back] → UTC's date that many days ago
    import sys
    from datetime import date, timedelta
    back = int(sys.argv[1]) if len(sys.argv) > 1 else 0
    print((date.fromisoformat(utc_today()) - timedelta(days=back)).isoformat())
