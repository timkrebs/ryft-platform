#!/usr/bin/env python3
"""Read the preserved Plus cutover or resolve it against the deploy config."""

import datetime
import json
import re
import subprocess
import sys
import tempfile
from pathlib import Path

SECRET = "plus-sandbox-cutover"
PROJECT = "ryftlab-prod"


def validate_date(value):
    if not re.fullmatch(r"[0-9]{4}-[0-9]{2}-[0-9]{2}", value):
        raise ValueError
    datetime.date.fromisoformat(value)
    return value


def gcloud(*args):
    return subprocess.run(
        ["gcloud", "secrets", "versions", *args, "--quiet"],
        capture_output=True, check=True, timeout=30,
    ).stdout


def read_persisted():
    try:
        versions = json.loads(gcloud(
            "list", SECRET, f"--project={PROJECT}", "--filter=state=ENABLED", "--format=json",
        ))
        if not isinstance(versions, list) or not all(
            isinstance(version, dict) and version.get("state") == "ENABLED" for version in versions
        ):
            raise ValueError
        if not versions:
            return ""
        with tempfile.TemporaryDirectory() as work:
            payload = Path(work) / "cutover"
            gcloud("access", "latest", f"--secret={SECRET}", f"--project={PROJECT}", f"--out-file={payload}")
            return validate_date(payload.read_bytes().decode("ascii"))
    except subprocess.TimeoutExpired:
        raise ValueError("timed out listing enabled versions or accessing latest") from None
    except (OSError, subprocess.SubprocessError):
        raise ValueError("could not list enabled versions or access latest") from None
    except ValueError:
        raise ValueError("expected an enabled version list and a valid YYYY-MM-DD date from latest") from None


def effective_cutover(persisted, mode, committed):
    if persisted:
        try:
            validate_date(persisted)
        except ValueError:
            raise ValueError("the persisted value must be a valid YYYY-MM-DD date") from None
        if mode != "allowlist" or not committed:
            raise ValueError("the persisted cutover requires committed PLUS_SANDBOX=allowlist and a nonempty PLUS_SANDBOX_CUTOVER")
    if committed:
        try:
            validate_date(committed)
        except ValueError:
            raise ValueError("the committed PLUS_SANDBOX_CUTOVER must be a valid YYYY-MM-DD date") from None
    return persisted or committed


def main(args):
    try:
        if args == ["--read-persisted"]:
            value = read_persisted()
        elif len(args) == 3:
            value = effective_cutover(*args)
        else:
            print("usage: plus_cutover_state.py --read-persisted | PERSISTED MODE COMMITTED", file=sys.stderr)
            return 2
    except ValueError as err:
        print(f"::error title=Plus cutover::{SECRET} in {PROJECT}: {err}. See OPERATIONS.md → RYFT Plus → App Store release cutover.",
              file=sys.stderr)
        return 1
    print(value)
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
