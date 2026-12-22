#!/usr/bin/env python3
"""Preview or apply the owner's beta feature flags."""
import argparse
from datetime import date
from http.client import HTTPException
import json
import os
from pathlib import Path
import re
import sys
import tempfile
from typing import NamedTuple, Optional
from urllib.error import HTTPError, URLError
from urllib.request import HTTPRedirectHandler, Request, build_opener

# D433, beta scope of 2026-12-10; training import and hydration joined it with privacy 2026-12-23.
# This order is also the PUT order.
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
    "app.design_direction": "direction",
    # Retired by scope row 9's amendment of 2026-12-15 (D439): off for every account.
    "app.design_ryft": "off",
    "today.recommendation": "off",
    "coach.enabled": "off",
    # Owner, 2026-12-10: off for every account, the owner's own three included (D433 amendment).
    "nutrition.enabled": "nobody",
    "nutrition.recognition": "off",
    "nutrition.recognition_memory": "off",
    "plus.enabled": "off",
    "nutrition.diary_enabled": "off",
    "hydration.enabled": "policy",
    "activities.recording": "off",
    "activity.live_hr": "off",
    "activities.manual": "off",
    "train.import": "policy",
    # D457: the owner's account only, by scripts/garmin_flag.py; never a rollout.
    "connect.garmin": "listed",
    "app.glass": "off",
}

FLAGS = "/v1/admin/flags"
# The first beta privacy text that names the data behind each "policy" flag.
POLICY_FOR = {
    "recovery.checkin": "2026-12-17",
    "hydration.enabled": "2026-12-23",
    "train.import": "2026-12-23",
}
UUID_PATTERN = re.compile(r"[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}", re.I)


def policy_date(value):
    try:
        if date.fromisoformat(value).isoformat() == value:
            return value
    except (TypeError, ValueError):
        pass
    raise ValueError("policy version must be a calendar date in YYYY-MM-DD format")


def repo_root():
    # Piped (python3 -I - < scripts/beta_flags.py), __file__ is "<stdin>" or missing: run it from the repository root.
    source = Path(globals().get("__file__", "<stdin>"))
    return source.resolve().parents[1] if source.is_file() else Path.cwd()


def effective_date(version):
    version = policy_date(version)
    privacy_dir = repo_root() / "web/content/legal/en/privacy"
    fields = {}
    try:
        with (privacy_dir / f"{version}.mdx").open(encoding="utf-8") as source:
            if source.readline().rstrip("\n") != "---":
                raise ValueError("missing privacy front matter")
            for line in source:
                line = line.rstrip("\n")
                if line == "---":
                    break
                key, sep, value = line.partition(":")
                key = key.rstrip()
                if not sep or key not in ("version", "effective", "status"):
                    continue
                pattern = "published" if key == "status" else r"[0-9]{4}-[0-9]{2}-[0-9]{2}"
                scalar = re.fullmatch(rf"""[ \t]*(['"]?)({pattern})\1(?:[ \t]+#.*)?[ \t]*""", value)
                if scalar is None or key in fields:
                    raise ValueError(f"invalid privacy {key}")
                fields[key] = scalar[2]
            else:
                raise ValueError("unclosed privacy front matter")
    except OSError as err:
        raise ValueError("cannot read privacy page") from err
    if fields.get("version") != version or "effective" not in fields:
        raise ValueError("privacy front matter needs a matching version and an effective date")
    if "status" not in fields:
        raise ValueError("privacy front matter needs a published status")
    return policy_date(fields["effective"])


class Change(NamedTuple):
    key: str
    before: Optional[dict]
    after: Optional[dict]
    reason: str
    held: bool = False


HOLDS = {
    "policy": "privacy {} not in force",
    "push": "on only after the device test of the five morning cases",
    "direction": "on at the cutover, the owner's flip, plan G2",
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


def plan(before: list[dict], policy_in_force: Optional[str], options) -> list[Change]:
    """policy_in_force: the confirmed policy version, None while it is not confirmed."""
    rows = flag_bodies(before)
    changes = []
    for key, target in SCOPE.items():
        ready = {"policy": policy_in_force is not None and policy_in_force >= POLICY_FOR.get(key, ""),
                 "push": options.push, "direction": options.design_direction}
        old = rows.get(key)
        new = old
        held = target in ready and not ready[target]
        if held:
            reason = HOLDS[target].format(POLICY_FOR.get(key))
        elif target in ("off", "nobody", "listed") and old is None:
            reason = "absent, off, unchanged"
        elif target == "listed":
            new = dict(old, rollout_pct=0)
            reason = "unchanged" if new == old else "allow-list only (D457)"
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
        changes.append(Change(key, old, new, reason, held))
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


def record(file, line):
    print(line, file=file)
    file.flush()
    os.fsync(file.fileno())


def restore_command(c):
    url = f'"$API{FLAGS}/{c.key}"'
    if c.before is None:
        return f"adm -X DELETE {url}"
    return f"adm -X PUT {url} -d '{json.dumps(c.before)}'"


def same_flag(left, right):
    if left is None or right is None:
        return left is right
    return (left["enabled"] == right["enabled"] and left["rollout_pct"] == right["rollout_pct"]
            and set(left["allow_user_ids"]) == set(right["allow_user_ids"]))


def verify(changes, after, applied):
    verified = True
    print("After")
    for key in dict.fromkeys([*SCOPE, *sorted(after)]):
        print(f"{key}: {state(after.get(key))}")
    for c in changes:
        if c.held or c.key not in SCOPE:
            continue
        expected, got = c.after, after.get(c.key)
        if not same_flag(expected, got):
            detail = ""
            if (expected is not None and got is not None
                    and len(expected["allow_user_ids"]) == len(got["allow_user_ids"])
                    and set(expected["allow_user_ids"]) != set(got["allow_user_ids"])):
                detail = " (allow-list differs)"
            print(f"{c.key}: expected {state(expected)}, got {state(got)}{detail}")
            verified = False
        if c.key in applied and removed(c):
            listed = set((got or {}).get("allow_user_ids", []))
            gone = [u for u in removed(c) if u not in listed]
            still = [u for u in removed(c) if u in listed]
            print(f"{c.key}: removed from the allow-list: {', '.join(gone) or 'none'}"
                  + (f"; still listed: {', '.join(still)}" if still else ""))
    return verified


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
            # The reason helps the owner; the key and any account ID are redacted from it.
            message = UUID_PATTERN.sub("[redacted]", str(message).replace(secret, "[redacted]"))
            raise RequestFailed(path, err.code, " ".join(message.splitlines())) from None
        except (URLError, HTTPException, OSError):
            raise RequestFailed(path, "request failed", "(connection error)") from None

    before = request(FLAGS)
    today = date.today().isoformat()
    policy = options.policy_in_force
    version = policy if policy is not None else min(POLICY_FOR.values())
    gated = "/".join(POLICY_FOR)
    confirmed = None
    try:
        effective = effective_date(version)
    except ValueError:
        print(f"{gated}: effective date of privacy {version} unreadable, held (a piped script runs from the repository root)")
    else:
        if effective <= today:
            confirmed = policy
        else:
            print(f"{gated}: calendar vetoed release")
    try:
        deployed = policy_date(request("/v1/config")["privacy_policy_version"])
        if policy is not None and deployed != policy:
            print(f"{gated}: deployed policy vetoed release")
            confirmed = None
    except RequestFailed as err:
        if err.status not in (401, 403):
            raise
        print(f"{gated}: deployed-policy check skipped (GET /v1/config answered {err.status}; "
              "the owner's --policy-in-force is the only confirmation)")
    changes = plan(before, confirmed, options)
    print("Plan (before -> target)")
    for c in changes:
        reason = "held: " + c.reason if c.held else c.reason
        print(f"{c.key}: {state(c.before)} -> {state(c.after)}  # {reason}")
        if removed(c):
            print(f"  removes from the allow-list: {', '.join(removed(c))}")
    writes = [c for c in changes if c.before != c.after]
    held = sum(c.held for c in changes)
    changed = len(writes)
    uncertain = 0
    failed = False
    if options.apply:
        fd, path = tempfile.mkstemp(prefix="beta_flags-restore-", suffix=".txt")
        with os.fdopen(fd, "w") as file:
            print(f"Private restore file: {path}", flush=True)
            applied = []
            uncertain_write = None
            for c in writes:
                record(file, f"pending {c.key}: {restore_command(c)}")
                try:
                    request(f"{FLAGS}/{c.key}", c.after)
                except RequestFailed as err:
                    if isinstance(err.status, int) and 400 <= err.status < 500 and err.status not in (408, 409, 429):
                        outcome = f"refused {c.key}: {err.status}"
                    else:
                        reason = err.status if isinstance(err.status, int) else "connection error"
                        outcome = f"uncertain {c.key}: {reason}"
                        uncertain_write = c
                    record(file, outcome)
                    print(f"beta_flags: {err}", file=sys.stderr)
                    print("already applied:", ", ".join(applied) or "none", flush=True)
                    failed = True
                    break
                record(file, f"applied {c.key}")
                applied.append(c.key)
            try:
                after = flag_bodies(request(FLAGS))
            except (RequestFailed, ValueError, KeyError, TypeError, OSError):
                record(file, "readback failed")
                raise
            verified = verify(changes, after, applied)
            record(file, "readback matched" if verified else "readback mismatched")
            restore = applied.copy()
            if uncertain_write is not None:
                if same_flag(uncertain_write.before, after.get(uncertain_write.key)):
                    print(f"{uncertain_write.key}: uncertain, readback shows the old value")
                else:
                    uncertain = 1
                    restore.append(uncertain_write.key)
            if restore:
                guidance = "restore: run the pending entries for: " + ", ".join(restore)
                record(file, guidance)
                print(guidance)
            failed = failed or not verified
            changed = len(applied)
    unchanged = len(SCOPE) - len(writes) - held
    summary = f"beta_flags: {changed} changed, {unchanged} unchanged, {held} held"
    not_applied = len(writes) - changed - uncertain
    if not_applied:
        summary += f", {not_applied} not applied"
    if uncertain:
        summary += f", {uncertain} uncertain"
    print(summary)
    # A held row is the expected state until its condition holds (push waits for the device test): not a failure.
    return int(failed)


def main():
    # No prefix matching (D439): an old "--design" must fail, not turn Direction on for everyone.
    parser = argparse.ArgumentParser(description=__doc__, allow_abbrev=False)
    parser.add_argument("--apply", action="store_true", help="write the planned changes")
    parser.add_argument("--push", action="store_true", help=HOLDS["push"])
    parser.add_argument("--design-direction", action="store_true", help=HOLDS["direction"])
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
