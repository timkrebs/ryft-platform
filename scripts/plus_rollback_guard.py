#!/usr/bin/env python3
"""Check an API rollback target using the Cloud Run revision JSON on stdin (D414)."""

import json
import sys


def check_revision(revision):
    env = revision["spec"]["containers"][0].get("env", [])
    entries = [item for item in env if item.get("name") == "PLUS_SANDBOX"]
    if len(entries) == 1 and "valueFrom" not in entries[0]:
        mode = entries[0].get("value")
        if isinstance(mode, str):
            if mode.strip() == "allowlist":
                return
            if mode.strip() == "beta":
                raise ValueError("the revision runs PLUS_SANDBOX=beta")
    raise ValueError("cannot verify a literal PLUS_SANDBOX=allowlist")


def main(cutover):
    if not cutover:
        return 0
    try:
        revision = json.load(sys.stdin)
    except ValueError:
        print("cannot verify the API revision JSON", file=sys.stderr)
        return 1
    try:
        check_revision(revision)
    except (AttributeError, IndexError, KeyError, TypeError):
        print("cannot verify the API revision's sandbox mode", file=sys.stderr)
        return 1
    except ValueError as err:
        print(err, file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1]))
