#!/usr/bin/env python3
"""Check an API rollback target using the Cloud Run revision JSON on stdin (D415, D419)."""

import json
import sys


def literal(env, name):
    entries = [item for item in env if item.get("name") == name]
    if len(entries) == 1 and "valueFrom" not in entries[0]:
        return entries[0].get("value")
    return None


def check_revision(revision):
    env = revision["spec"]["containers"][0].get("env", [])
    mode = literal(env, "PLUS_SANDBOX")
    if isinstance(mode, str) and mode.strip() == "beta":
        raise ValueError("the revision runs PLUS_SANDBOX=beta")
    if mode != "allowlist":
        raise ValueError("cannot verify a literal PLUS_SANDBOX=allowlist")
    if literal(env, "PLUS_SANDBOX_SCHEMA") != "testers":
        raise ValueError("cannot verify a literal PLUS_SANDBOX_SCHEMA=testers")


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
