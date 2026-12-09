"""Decode the response to one smoke sync page before uploading the next."""
import argparse
from datetime import date
import json
import os
from pathlib import Path
import sys

KINDS = ("samples", "sleep", "workouts")
IGNORED_REASONS = ("duplicate", "outside_window", "unknown_type", "unknown_id", "invalid")


def field(response, path):
    value = response
    parent = ""
    for key in path.split("."):
        if not isinstance(value, dict):
            raise ValueError(f"{parent or 'response'} is not an object")
        parent = f"{parent}.{key}" if parent else key
        if key not in value:
            raise ValueError(f"missing {parent}")
        value = value[key]
    return value


def check_count(response, path):
    value = field(response, path)
    if type(value) is not int or value < 0:  # JSON booleans are not counts.
        raise ValueError(f"{path} is not a nonnegative integer")


def check_days(response, path):
    values = field(response, path)
    if not isinstance(values, list):
        raise ValueError(f"{path} is not a list")
    for i, value in enumerate(values):
        try:
            if date.fromisoformat(value).isoformat() == value:
                continue
        except (ValueError, TypeError):
            pass
        raise ValueError(f"{path}[{i}] is not a YYYY-MM-DD date")


def reject_constant(token):
    # json.loads otherwise accepts NaN and infinities, even in an extra field.
    raise ValueError(f"invalid constant {token}")


def validate(status, body):
    if status != "200":
        raise ValueError(f"HTTP {status}, want 200")
    if not body.strip():
        raise ValueError("empty body")
    try:
        response = json.loads(body.decode("utf-8"), parse_constant=reject_constant)
    except (ValueError, RecursionError) as err:
        raise ValueError(f"not JSON: {err}") from err

    for kind in KINDS:
        check_count(response, kind)
        check_count(response, f"accepted.{kind}")
        check_count(response, f"deleted.{kind}")
        for reason in IGNORED_REASONS:
            check_count(response, f"ignored.{kind}.{reason}")
    check_days(response, "days_touched")
    check_days(response, "scoring.queued_days")
    check_count(response, "scoring.expected_within_sec")


def redact(text):
    # A proxy can echo a credential, including just the key of a key:uuid bearer.
    credentials = {os.environ.get(k, "") for k in ("API_KEY", "SUPABASE_ANON_KEY", "ADMIN_API_KEY", "SMOKE_PASSWORD")}
    credentials.add(os.environ.get("API_KEY", "").split(":", 1)[0])
    for value in sorted(filter(None, credentials), key=len, reverse=True):
        text = text.replace(value, "[redacted]")
    return text


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--page", required=True)
    parser.add_argument("--status", required=True)
    parser.add_argument("response_file", type=Path)
    args = parser.parse_args()
    body = b""
    try:
        body = args.response_file.read_bytes()
        validate(args.status, body)
    except (ValueError, OSError) as err:
        print(redact(f"✗ POST /v1/sync page {args.page}: {err}"), file=sys.stderr)
        print(redact(body.decode("utf-8", errors="replace"))[:4096], file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
