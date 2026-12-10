#!/usr/bin/env python3
"""Preview or apply the owner's beta feature flags."""
import argparse
from datetime import date
from http.client import HTTPException
import json
import os
import re
import sys
from typing import NamedTuple, Optional
from urllib.error import HTTPError, URLError
from urllib.request import HTTPRedirectHandler, Request, build_opener

# D433, beta scope of 2026-12-10. This order is also the PUT order.
SCOPE = {
    "today.strain_target": "on",
    "recovery.checkin": "policy",
    "sleep.planner": "on",
    "today.my_day": "on",
    "train.enabled": "on",
    "train.focused_session": "on",
    "analytics.enabled": "on",
    "devices.setup": "on",
    "age.enabled": "on",
    "app.structure_v2": "on",
    "sync.fitness_types": "on",
    "sync.gzip": "on",
    "notifications.reminders": "on",
    "push.enabled": "push",
    "app.design_ryft": "design",
    "today.recommendation": "off",
    "coach.enabled": "off",
    # Owner, 2026-12-10: off for every account, the owner's own three included (D433 amendment).
    "nutrition.enabled": "nobody",
    "nutrition.recognition": "off",
    "nutrition.recognition_memory": "off",
    "plus.enabled": "off",
    "nutrition.diary_enabled": "off",
    "hydration.enabled": "off",
    "activities.recording": "off",
    "activity.live_hr": "off",
    "activities.manual": "off",
    "train.import": "off",
    "connect.garmin": "off",
    "app.glass": "off",
}

FLAGS = "/v1/admin/flags"
UUID_PATTERN = re.compile(r"[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}", re.I)


def policy_date(value):
    try:
        if date.fromisoformat(value).isoformat() == value:
            return value
    except (TypeError, ValueError):
        pass
    raise ValueError("policy version must be a calendar date in YYYY-MM-DD format")


class Change(NamedTuple):
    key: str
    before: Optional[dict]
    after: Optional[dict]
    reason: str

    @property
    def held(self):
        return self.reason in HOLDS.values()


HOLDS = {
    "policy": "privacy 2026-12-17 not in force",
    "push": "on only after the device test of the five morning cases",
    "design": "on once every screen is done",
}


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


def plan(before: list[dict], policy_in_force: str, options) -> list[Change]:
    rows = flag_bodies(before)
    ready = {"policy": bool(policy_in_force and policy_date(policy_in_force) >= "2026-12-17"),
             "push": options.push, "design": options.design_ryft}
    changes = []
    for key, target in SCOPE.items():
        old = rows.get(key)
        new = old
        if target in ready and not ready[target]:
            reason = HOLDS[target]
        elif target in ("off", "nobody") and old is None:
            reason = "absent, off, unchanged"
        elif target == "nobody":
            # 0 % and an empty allow-list: off for every account. enabled stays as it is.
            new = dict(old, rollout_pct=0, allow_user_ids=[])
            reason = "off for every account"
        else:
            users = old["allow_user_ids"] if old and target != "off" else []
            new = dict(enabled=target != "off", rollout_pct=0 if target == "off" else 100, allow_user_ids=users)
            reason = "outside beta" if target == "off" else "on for beta"
            if new == old:
                reason = "unchanged"
        changes.append(Change(key, old, new, reason))
    changes.extend(Change(key, body, body, "not in the beta scope, unchanged")
                   for key, body in sorted(rows.items()) if key not in SCOPE)
    return changes


class RefuseRedirect(HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


class RequestFailed(Exception):
    def __init__(self, path, status, message):
        super().__init__(f"{path}: {status} {message}")
        self.status = status


def state(body):
    if body is None:
        return "absent"
    return f"enabled={str(body['enabled']).lower()} rollout={body['rollout_pct']}% allow={len(body['allow_user_ids'])}"


def removed(c):
    """The user IDs the change takes off the key's allow-list (IDs only: nothing else about the accounts)."""
    keep = set(c.after["allow_user_ids"]) if c.after else set()
    return [u for u in (c.before or {}).get("allow_user_ids", []) if u not in keep]


def run(options):
    api = os.getenv("API", "https://api.ryftlab.de").rstrip("/")
    # The admin key travels in a header: plain http only to this machine.
    if not re.match(r"https://|http://(127\.0\.0\.1|localhost)(:[0-9]+)?(/|$)", api):
        raise ValueError("API must be https:// (or http:// on localhost)")
    secret = os.getenv("ADMIN_API_KEY")
    if not secret:
        raise ValueError("set ADMIN_API_KEY")
    opener = build_opener(RefuseRedirect())

    def request(path, body=None):
        headers = {"Authorization": "Bearer " + secret} if path.startswith(FLAGS) else {}
        data = None
        if body is not None:
            data = json.dumps(body).encode()
            headers["Content-Type"] = "application/json"
        req = Request(api + path, data, headers, method="PUT" if data else "GET")
        try:
            with opener.open(req, timeout=30) as response:
                if body is None:
                    return json.load(response)
                response.read()
        except HTTPError as err:
            with err:
                raw = err.read().decode("utf-8", "replace")
            try:
                message = json.loads(raw)["error"]
            except (TypeError, ValueError, KeyError):
                message = raw
            message = UUID_PATTERN.sub("[redacted]", str(message).replace(secret, "[redacted]"))
            raise RequestFailed(path, err.code, " ".join(message.splitlines())) from None
        except (URLError, HTTPException, OSError):
            raise RequestFailed(path, "request failed", "(connection error)") from None

    before = request(FLAGS)
    try:
        policy = policy_date(request("/v1/config")["privacy_policy_version"])
    except RequestFailed as err:
        if err.status not in (401, 403):
            raise
        policy = options.policy_in_force
        if not policy:
            print("User config requires authentication. Supply --policy-in-force to confirm the deployed policy.")
    changes = plan(before, policy or "", options)
    print("Plan (before -> target)")
    for c in changes:
        reason = "held: " + c.reason if c.held else c.reason
        print(f"{c.key}: {state(c.before)} -> {state(c.after)}  # {reason}")
        if removed(c):
            print(f"  removes from the allow-list: {', '.join(removed(c))}")
    writes = [c for c in changes if c.before != c.after]
    held = sum(c.held for c in changes)
    changed = len(writes)
    failed = False
    if options.apply:
        print("Private restore commands (use only for applied keys)")
        for c in writes:
            url = f'"$API{FLAGS}/{c.key}"'
            if c.before is None:
                print(f"adm -X DELETE {url}")
            else:
                print(f"adm -X PUT {url} -d '{json.dumps(c.before)}'")
        sys.stdout.flush()
        applied = []
        try:
            for c in writes:
                request(f"{FLAGS}/{c.key}", c.after)
                applied.append(c.key)
        except RequestFailed as err:
            print(f"beta_flags: {err}", file=sys.stderr)
            print("already applied:", ", ".join(applied) or "none", flush=True)
            failed = True
        changed = len(applied)
        after = flag_bodies(request(FLAGS))
        print("After")
        for key in dict.fromkeys([*SCOPE, *sorted(after)]):
            print(f"{key}: {state(after.get(key))}")
        for c in writes:
            if c.key in applied and removed(c):
                listed = set((after.get(c.key) or {}).get("allow_user_ids", []))
                gone = [u for u in removed(c) if u not in listed]
                still = [u for u in removed(c) if u in listed]
                failed = failed or bool(still)
                print(f"{c.key}: removed from the allow-list: {', '.join(gone) or 'none'}"
                      + (f"; still listed: {', '.join(still)}" if still else ""))
    unchanged = len(SCOPE) - changed - held
    print(f"beta_flags: {changed} changed, {unchanged} unchanged, {held} held")
    # A held row is the expected state until its condition holds (push waits for the device test): not a failure.
    return int(failed)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--apply", action="store_true", help="write the planned changes")
    parser.add_argument("--push", action="store_true", help=HOLDS["push"])
    parser.add_argument("--design-ryft", action="store_true", help=HOLDS["design"])
    parser.add_argument("--policy-in-force", type=policy_date, metavar="YYYY-MM-DD")
    options = parser.parse_args()
    try:
        return run(options)
    except RequestFailed as err:
        print(f"beta_flags: {err}", file=sys.stderr)
    except (ValueError, KeyError, TypeError, OSError):
        print("beta_flags: invalid configuration or API response (check API, ADMIN_API_KEY and the policy version)", file=sys.stderr)
    return 1


if __name__ == "__main__":
    sys.exit(main())
