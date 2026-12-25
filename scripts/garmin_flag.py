#!/usr/bin/env python3
"""Preview or apply connect.garmin for one account (D457)."""
import argparse
from http.client import HTTPException
import json
import os
from pathlib import Path
import re
import subprocess
import sys
from urllib.error import HTTPError, URLError
from urllib.request import HTTPRedirectHandler, Request, build_opener

FLAGS = "/v1/admin/flags"
KEY = "connect.garmin"
FLAG = f"{FLAGS}/{KEY}"
UUID_PATTERN = re.compile(r"[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}", re.I)


def admin_key():
    if "ADMIN_API_KEY" in os.environ:
        return os.environ["ADMIN_API_KEY"]
    manifest = Path(__file__).resolve().parents[1] / "deploy/run/api.yaml"
    try:
        version, = re.findall(r'name: admin-api-key, key: "([0-9]+)"', manifest.read_text(encoding="utf-8"))
        result = subprocess.run(
            ["gcloud", "secrets", "versions", "access", version,
             "--secret=admin-api-key", "--project=ryftlab-prod"],
            capture_output=True, timeout=30,
        )
        if result.returncode == 0:
            secret = result.stdout.decode().removesuffix("\n")
            if secret and "\n" not in secret and "\r" not in secret:
                return secret
    except (OSError, ValueError, subprocess.TimeoutExpired):
        pass
    raise RequestFailed("could not read admin-api-key from Secret Manager")


class RefuseRedirect(HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


class RequestFailed(Exception):
    pass


def flag_bodies(rows):
    if not isinstance(rows, list):
        raise ValueError("expected an array of flags")
    result = {}
    for row in rows:
        key, enabled, pct = row["key"], row["enabled"], row["rollout_pct"]
        users = row.get("allow_user_ids")
        if users is None:
            users = []
        if (not re.fullmatch(r"[a-z][a-z0-9_]*(?:\.[a-z][a-z0-9_]*)+", key) or key in result
                or type(enabled) is not bool or type(pct) is not int or not 0 <= pct <= 100
                or not isinstance(users, list) or not all(isinstance(u, str) and UUID_PATTERN.fullmatch(u) for u in users)):
            raise ValueError("invalid flag row")
        result[key] = dict(enabled=enabled, rollout_pct=pct, allow_user_ids=users)
    return result


def state(body):
    if body is None:
        return "absent"
    return f"enabled={str(body['enabled']).lower()} rollout={body['rollout_pct']}% allow={len(body['allow_user_ids'])}"


def restore_command(before):
    url = f'"$API{FLAG}"'
    if before is None:
        return f"adm -X DELETE {url}"
    return f"adm -X PUT {url} -d '{json.dumps(before)}'"


def run(options):
    api = os.getenv("API", "https://api.ryftlab.de").rstrip("/")
    if not re.match(r"https://|http://(127\.0\.0\.1|localhost)(:[0-9]+)?(/|$)", api):
        raise ValueError("API must be https:// (or http:// on localhost)")
    secret = admin_key()
    if not secret or "\n" in secret or "\r" in secret:
        raise ValueError("invalid ADMIN_API_KEY")
    opener = build_opener(RefuseRedirect())

    def request(path, body=None):
        headers = {"Authorization": "Bearer " + secret}
        data = None
        if body is not None:
            data = json.dumps(body).encode()
            headers["Content-Type"] = "application/json"
        req = Request(api + path, data, headers, method="PUT" if data else "GET")
        try:
            with opener.open(req, timeout=30) as response:
                if body is None:
                    return flag_bodies(json.load(response)).get(KEY)
        except HTTPError as err:
            with err:
                try:
                    raw = err.read().decode("utf-8", "replace")
                except (HTTPException, OSError):
                    raw = "response body unavailable"
            try:
                message = json.loads(raw)["error"]
            except (TypeError, ValueError, KeyError):
                message = raw
            message = UUID_PATTERN.sub("[redacted]", str(message).replace(secret, "[redacted]"))
            raise RequestFailed(f"{path}: {err.code} {' '.join(message.splitlines())}") from None
        except (URLError, HTTPException, OSError):
            raise RequestFailed(f"{path}: request failed (connection error)") from None

    before = request(FLAGS)
    enabled = options.action == "on"
    if enabled and before and before["rollout_pct"] > 0:
        raise RequestFailed("connect.garmin has a rollout above 0 %: not an owner-only flag; read it first")
    users = [options.account] if enabled else []
    target = dict(enabled=enabled, rollout_pct=0, allow_user_ids=users)
    print(f"{KEY}: {state(before)} -> {state(target)}")
    if enabled:
        print(f"  allow-list: {options.account}")
    removed = [u for u in (before or {}).get("allow_user_ids", []) if u.lower() not in users]
    if removed:
        print(f"  removes from the allow-list: {', '.join(removed)}")
    print(f"previous: {restore_command(before)}", flush=True)
    if before == target:
        print("unchanged")
        return 0
    if not options.apply:
        return 0

    request(FLAG, target)
    got = request(FLAGS)
    if (got is None or got["enabled"] != enabled or got["rollout_pct"] != 0
            or set(got["allow_user_ids"]) != set(users)):
        print(f"readback mismatched: expected {state(target)}, got {state(got)}")
        return 1
    print("readback matched")
    return 0


class Parser(argparse.ArgumentParser):
    def error(self, message):
        super().error(UUID_PATTERN.sub("[redacted]", message))


def main():
    parser = Parser(description=__doc__, allow_abbrev=False)
    parser.add_argument("--apply", action="store_true", help="write the planned change")
    parser.add_argument("action", choices=("on", "off"))
    parser.add_argument("account", nargs="?", type=str.lower, metavar="account-uuid")
    options = parser.parse_args()
    if options.action == "on" and not UUID_PATTERN.fullmatch(options.account or ""):
        parser.error("on requires an account UUID")
    if options.action == "off" and options.account is not None:
        parser.error("off takes no account UUID")
    try:
        return run(options)
    except RequestFailed as err:
        print(f"garmin_flag: {err}", file=sys.stderr)
    except (ValueError, KeyError, TypeError, OSError):
        print("garmin_flag: invalid configuration or API response", file=sys.stderr)
    return 1


if __name__ == "__main__":
    sys.exit(main())
