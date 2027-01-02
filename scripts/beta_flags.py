#!/usr/bin/env python3
"""Preview or apply the owner's beta feature flags."""
import argparse
from datetime import date
import errno
from http.client import HTTPException
import json
import os
from pathlib import Path
import re
import stat
import sys
import tempfile
from typing import NamedTuple, Optional
from urllib.error import HTTPError, URLError
from urllib.request import HTTPRedirectHandler, Request, build_opener

# D483: the pilot keys. Each is off (absent, or disabled), on for nobody (enabled, 0 %, empty list), or on for
# the one pilot account named by BETA_PILOT_ACCOUNT_FILE. They are planned by pilot_change(), checked before
# SCOPE's targets, and SCOPE marks them "pilot" (checked below), so a change of their SCOPE line conflicts.
PILOT = ("nutrition.diary_enabled", "hydration.enabled", "activities.recording", "activities.manual")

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
    # D483: the pilot keys (PILOT above). Never "off" or a rollout here: pilot_change() plans them.
    "nutrition.diary_enabled": "pilot",
    "hydration.enabled": "pilot",
    "activities.recording": "pilot",
    "activity.live_hr": "off",
    "activities.manual": "pilot",
    "train.import": "off",
    # D457: the owner's account only, by scripts/garmin_flag.py; never a rollout.
    "connect.garmin": "listed",
    "app.glass": "off",
}

if {key for key, target in SCOPE.items() if target == "pilot"} != set(PILOT):
    raise SystemExit("beta_flags: SCOPE's \"pilot\" keys and PILOT disagree (D483)")

FLAGS = "/v1/admin/flags"
ADMIN = "/v1/admin/"
CHECKIN_POLICY = "2026-12-17"
UUID_PATTERN = re.compile(r"[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}", re.I)
# A row's updated_at as GET returns it (RFC 3339): its version for If-Match (D483).
VERSION_PATTERN = re.compile(r"[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\.[0-9]{1,9})?(?:Z|[+-][0-9]{2}:[0-9]{2})")
REPO = Path(__file__).resolve().parents[1]
PILOT_FILE_MAX = 64  # bytes: one UUID (36) and some whitespace
# The pilot account in a restore entry (D483): the private file never holds its id in clear.
PILOT_PLACEHOLDER = "<pilot account from BETA_PILOT_ACCOUNT_FILE>"
# A pending entry's If-Match: the write's own version is not known before it answers.
PENDING_VERSION = "<updated_at of the row, if it shows this write>"


def policy_date(value):
    try:
        if date.fromisoformat(value).isoformat() == value:
            return value
    except (TypeError, ValueError):
        pass
    raise ValueError("policy version must be a calendar date in YYYY-MM-DD format")


def effective_date(version):
    version = policy_date(version)
    privacy_dir = Path(__file__).resolve().parents[1] / "web/content/legal/en/privacy"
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

    @property
    def held(self):
        return self.reason in HOLDS.values()

    @property
    def blocked(self):
        return self.reason.startswith(BLOCKED)


BLOCKED = "blocked: "

HOLDS = {
    "policy": f"privacy {CHECKIN_POLICY} not in force",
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


def flag_versions(rows):
    """Every row's updated_at, the value If-Match sends back (D483)."""
    versions = {}
    for row in rows:
        version = row.get("updated_at")
        if not isinstance(version, str) or not VERSION_PATTERN.fullmatch(version):
            raise ValueError("flag row without a valid updated_at")
        versions[row["key"]] = version
    return versions


class Pilot(NamedTuple):
    """The pilot account: its id (from the operator's file, never printed) and whether the api confirmed it."""
    id: Optional[str] = None
    verified: bool = False
    note: str = "not configured"


class PilotFileRefused(Exception):
    pass


def pilot_account_file():
    """The id in the file named by BETA_PILOT_ACCOUNT_FILE, or None when unset or absent. A file that exists must be a
    regular file of this uid, without group or other permission bits, outside the repository, holding one UUID."""
    name = os.getenv("BETA_PILOT_ACCOUNT_FILE")
    if not name:
        return None
    path = Path(name).expanduser()
    try:
        fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
    except FileNotFoundError:
        return None
    except OSError as err:
        why = "a symlink is refused" if err.errno == errno.ELOOP else "not readable"
        raise PilotFileRefused(f"cannot open it ({why})") from None
    try:
        # The checks are on the opened file, so it cannot be swapped between the check and the read.
        info = os.fstat(fd)
        if not stat.S_ISREG(info.st_mode):
            raise PilotFileRefused("not a regular file")
        if info.st_uid != os.getuid():
            raise PilotFileRefused("not owned by the current user")
        if info.st_mode & 0o077:
            raise PilotFileRefused("group or others have access (chmod 600)")
        if info.st_nlink != 1:
            raise PilotFileRefused("has more than one hard link")
        if info.st_size > PILOT_FILE_MAX:
            raise PilotFileRefused(f"larger than {PILOT_FILE_MAX} bytes")
        # The repository check is about the opened file itself: the resolved path must name the same inode.
        resolved = path.resolve()
        try:
            named = os.stat(resolved)
        except OSError:
            named = None
        if named is None or (named.st_dev, named.st_ino) != (info.st_dev, info.st_ino):
            raise PilotFileRefused("changed while it was read")
        if resolved.is_relative_to(REPO) or any((parent / ".git").exists() for parent in resolved.parents):
            raise PilotFileRefused("inside a repository")
        text = os.read(fd, PILOT_FILE_MAX + 1).decode("ascii", "replace").strip()
    finally:
        os.close(fd)
    if not UUID_PATTERN.fullmatch(text):
        raise PilotFileRefused("must hold exactly one account UUID")
    return text.lower()


def check_pilot(request, target):
    """GET /v1/admin/users/{id}: the account must exist (a deleted account is 404: the row is erased, D328) and its
    "blocked" must be false (D469). An answer without "blocked" (an older api) verifies nothing."""
    if target is None:
        return Pilot()
    try:
        detail = request(f"{ADMIN}users/{target}")
    except RequestFailed as err:
        return Pilot(target, False, f"not verified (GET /v1/admin/users/{{id}} answered {err.status})")
    account = detail.get("account") if isinstance(detail, dict) else None
    if not isinstance(account, dict) or str(account.get("id", "")).lower() != target:
        return Pilot(target, False, "not verified (the answer is about another account)")
    if "blocked" not in account or type(account["blocked"]) is not bool:
        return Pilot(target, False, "not verified (the answer has no block state)")
    if account["blocked"]:
        return Pilot(target, False, "not verified (the account is blocked)")
    return Pilot(target, True, "verified")


def pilot_problem(old, pilot):
    """Why an existing pilot row is outside the pilot rules (D483), or None. A disabled row is off whatever it holds."""
    if not old["enabled"]:
        return None
    users = old["allow_user_ids"]
    if old["rollout_pct"]:
        return f"rollout {old['rollout_pct']}% (the pilot is allow-list only)"
    if len(users) > 1:
        return f"lists {len(users)} accounts (at most the pilot account)"
    if users and not pilot.verified:
        return f"lists an account while the pilot account is {pilot.note}"
    if users and users[0].lower() != pilot.id:
        return "lists an account that is not the pilot account"
    return None


def pilot_change(key, old, pilot, options):
    stop = getattr(options, "pilot_stop", None) or []
    if key in stop or "all" in stop:
        # The targeted switch-off: always allowed, also without a verified pilot account.
        if old is None:
            return Change(key, None, None, "pilot: absent, unchanged")
        new = dict(old, rollout_pct=0, allow_user_ids=[])
        return Change(key, old, new, "pilot: stopped, unchanged" if new == old else "pilot: stop, allow-list emptied")
    if old is None:
        # Absent is off, and --pilot-assign creates no row.
        return Change(key, None, None, "pilot: absent, unchanged")
    problem = pilot_problem(old, pilot)
    if problem:
        return Change(key, old, old, BLOCKED + problem)
    if getattr(options, "pilot_assign", False) and pilot.verified:
        new = dict(enabled=True, rollout_pct=0, allow_user_ids=[pilot.id])
        if same_flag(new, old):
            return Change(key, old, old, "pilot: the pilot account only, unchanged")
        return Change(key, old, new, "pilot: assign the pilot account")
    # The default run never re-adds the account to an emptied list: a lock or an account deletion stays.
    if not old["enabled"]:
        reason = "off, unchanged"
    elif old["allow_user_ids"]:
        reason = "the pilot account only, unchanged"
    else:
        reason = "on for nobody, unchanged"
    return Change(key, old, old, "pilot: " + reason)


def plan(before: list[dict], policy_in_force: bool, options, pilot: Pilot = Pilot()) -> list[Change]:
    rows = flag_bodies(before)
    ready = {"policy": policy_in_force,
             "push": options.push, "direction": options.design_direction}
    changes = []
    for key, target in SCOPE.items():
        old = rows.get(key)
        new = old
        if key in PILOT:
            changes.append(pilot_change(key, old, pilot, options))
            continue
        if target in ready and not ready[target]:
            reason = HOLDS[target]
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
        changes.append(Change(key, old, new, reason))
    changes.extend(Change(key, body, body, "not in the beta scope, unchanged")
                   for key, body in sorted(rows.items()) if key not in SCOPE)
    return changes


class RefuseRedirect(HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


class RequestFailed(Exception):
    def __init__(self, path, status, message):
        # The path can hold the pilot account's id (GET /v1/admin/users/{id}): never shown.
        super().__init__(UUID_PATTERN.sub("{id}", f"{path}: {status} {message}"))
        self.status = status


def state(body):
    if body is None:
        return "absent"
    return f"enabled={str(body['enabled']).lower()} rollout={body['rollout_pct']}% allow={len(body['allow_user_ids'])}"


def removed(c):
    """The user IDs the change takes off the key's allow-list. Only their count is printed (D483)."""
    keep = set(c.after["allow_user_ids"]) if c.after else set()
    return [u for u in (c.before or {}).get("allow_user_ids", []) if u not in keep]


def accounts(n):
    return "none" if n == 0 else "1 account" if n == 1 else f"{n} accounts"


def accounts_keys(n):
    return "1 key" if n == 1 else f"{n} keys"


def record(file, line):
    print(line, file=file)
    file.flush()
    os.fsync(file.fileno())


def restore_command(c, version):
    """Undoes the script's own write, and only while the row still has the version that write left (D483)."""
    url = f'"$API{FLAGS}/{c.key}"'
    match = f"-H 'If-Match: \"{version}\"'"
    if c.before is None:
        return f"adm -X DELETE {url} {match}"
    before = c.before
    if c.key in PILOT:
        # D483 ignores a legacy percentage and grants nobody on a multi-id row.
        # Restore effective access using a valid PUT. Never turn a malformed list
        # into a grant for one account or retain a stale id on a disabled row.
        users = before["allow_user_ids"]
        enabled = before["enabled"] and len(users) <= 1
        before = dict(enabled=enabled, rollout_pct=0,
                      allow_user_ids=[PILOT_PLACEHOLDER] if enabled and users else [])
    return f"adm -X PUT {url} {match} -d '{json.dumps(before)}'"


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
            still = sum(u in listed for u in removed(c))
            print(f"{c.key}: removed from the allow-list: {accounts(len(removed(c)) - still)}"
                  + (f"; still listed: {accounts(still)}" if still else ""))
    return verified


def checkin_confirmed(request, options):
    """Whether recovery.checkin may be released: the owner's version, its effective date, the deployed version."""
    today = date.today().isoformat()
    policy = options.policy_in_force
    version = policy if policy is not None else CHECKIN_POLICY
    try:
        effective = effective_date(version)
    except ValueError:
        print(f"recovery.checkin: effective date of privacy {version} unreadable, held")
        confirmed = False
    else:
        confirmed = policy is not None and CHECKIN_POLICY <= policy and effective <= today
        if today < effective:
            print("recovery.checkin: calendar vetoed release")
    try:
        deployed = policy_date(request("/v1/config")["privacy_policy_version"])
        if policy is not None and deployed != policy:
            print("recovery.checkin: deployed policy vetoed release")
            confirmed = False
    except RequestFailed as err:
        if err.status not in (401, 403):
            raise
        print(f"recovery.checkin: deployed-policy check skipped (GET /v1/config answered {err.status}; "
              "the owner's --policy-in-force is the only confirmation)")
    return confirmed


def run(options):
    api = os.getenv("API", "https://api.ryftlab.de").rstrip("/")
    # The admin key travels in a header: plain http only to this machine.
    if not re.match(r"https://|http://(127\.0\.0\.1|localhost)(:[0-9]+)?(/|$)", api):
        raise ValueError("API must be https:// (or http:// on localhost)")
    secret = os.getenv("ADMIN_API_KEY")
    if not secret:
        raise ValueError("set ADMIN_API_KEY")
    # A stop-only run (--pilot-stop) only narrows: it never reads the account file. Otherwise, before any request,
    # a configured file that is not private refuses the run.
    stop_only = bool(options.pilot_stop)
    target = None if stop_only else pilot_account_file()
    opener = build_opener(RefuseRedirect())

    def request(path, body=None, condition=None):
        headers = {"Authorization": "Bearer " + secret} if path.startswith(ADMIN) else {}
        headers.update(condition or {})
        data = None
        if body is not None:
            data = json.dumps(body).encode()
            headers["Content-Type"] = "application/json"
        req = Request(api + path, data, headers, method="PUT" if data else "GET")
        try:
            with opener.open(req, timeout=30) as response:
                if body is None:
                    return json.load(response)
                # A write's answer is the row with its new updated_at (the restore entry's If-Match).
                try:
                    version = json.load(response)["updated_at"]
                except (TypeError, ValueError, KeyError):
                    version = None
                if not isinstance(version, str) or not VERSION_PATTERN.fullmatch(version):
                    raise RequestFailed(path, "request failed", "(no row version in the answer)")
                return version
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
    if stop_only:
        # Only the named pilot keys are planned and written: their lists emptied. No other key, no account check.
        print("pilot account: not read (stop-only run: only the named pilot keys are planned)")
        rows = flag_bodies(before)
        stop = options.pilot_stop
        changes = [pilot_change(key, rows.get(key), Pilot(), options) for key in PILOT if key in stop or "all" in stop]
        pilot = Pilot(note="not read")
    else:
        confirmed = checkin_confirmed(request, options)
        pilot = check_pilot(request, target)
        print(f"pilot account: {pilot.note}")
        changes = plan(before, confirmed, options, pilot)
    versions = flag_versions(before)
    print("Plan (before -> target)")
    for c in changes:
        reason = "held: " + c.reason if c.held else c.reason
        print(f"{c.key}: {state(c.before)} -> {state(c.after)}  # {reason}")
        if removed(c):
            print(f"  removes from the allow-list: {accounts(len(removed(c)))}")
    writes = [c for c in changes if c.before != c.after]
    held = sum(c.held for c in changes)
    blocked = [c.key for c in changes if c.blocked]
    changed = len(writes)
    uncertain = 0
    failed = False
    if options.pilot_assign and not pilot.verified:
        print(f"pilot: --pilot-assign refused: the pilot account is {pilot.note}")
        failed = True
    if blocked:
        print(f"pilot: blocked ({accounts_keys(len(blocked))} outside the pilot rules): "
              "correct the row, or empty its list with --pilot-stop KEY")
        failed = True
    if options.apply and failed:
        # Nothing is written, not even the keys before the blocked one (D483).
        print("beta_flags: apply refused before the first write", flush=True)
        changed = 0
    elif options.apply:
        fd, path = tempfile.mkstemp(prefix="beta_flags-restore-", suffix=".txt")
        with os.fdopen(fd, "w") as file:
            print(f"Private restore file: {path}", flush=True)
            applied = {}  # key -> the row's updated_at after the script's own write
            uncertain_write = None
            for c in writes:
                # Every write is conditional on the row the plan was made from (D483).
                if c.before is None:
                    condition, shown = {"If-None-Match": "*"}, "If-None-Match *"
                else:
                    condition, shown = {"If-Match": f'"{versions[c.key]}"'}, f'If-Match "{versions[c.key]}"'
                # Flushed before the request: after a crash the old row is still here (conditional, never blind).
                record(file, f"pending {c.key}: PUT {shown}; restore if the row shows this write: "
                             f"{restore_command(c, PENDING_VERSION)}")
                try:
                    written = request(f"{FLAGS}/{c.key}", c.after, condition)
                except RequestFailed as err:
                    if err.status == 412:
                        outcome = f"refused {c.key}: 412 changed by someone else"
                        print(f"{c.key}: changed by someone else", flush=True)
                    elif isinstance(err.status, int) and 400 <= err.status < 500 and err.status not in (408, 409, 429):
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
                record(file, f"restore {c.key}: {restore_command(c, written)}")
                applied[c.key] = written
            try:
                raw = request(FLAGS)
                after, now = flag_bodies(raw), flag_versions(raw)
            except (RequestFailed, ValueError, KeyError, TypeError, OSError):
                record(file, "readback failed")
                raise
            if uncertain_write is not None:
                # No answer: the readback decides. Ours (the planned row), not applied (the old row), or someone else's.
                c, got = uncertain_write, after.get(uncertain_write.key)
                if same_flag(c.after, got):
                    print(f"{c.key}: uncertain, readback shows the planned value: applied")
                    record(file, f"applied {c.key}: by readback")
                    record(file, f"restore {c.key}: {restore_command(c, now[c.key])}")
                    applied[c.key] = now[c.key]
                elif same_flag(c.before, got):
                    print(f"{c.key}: uncertain, readback shows the old value")
                else:
                    print(f"{c.key}: changed by someone else")
                    record(file, f"someone else's change {c.key}: no restore entry")
                    uncertain = 1
            verified = verify(changes, after, applied)
            record(file, "readback matched" if verified else "readback mismatched")
            if applied:
                guidance = "restore: run the restore entries for: " + ", ".join(applied)
                record(file, guidance)
                print(guidance)
            failed = failed or not verified
            changed = len(applied)
        print(f"Once the run is checked, delete the private restore file: rm {path}")
    unchanged = sum(c.key in SCOPE for c in changes) - len(writes) - held - len(blocked)
    summary = f"beta_flags: {changed} changed, {unchanged} unchanged, {held} held"
    if blocked:
        summary += f", {len(blocked)} blocked"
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
    pilot = parser.add_mutually_exclusive_group()
    pilot.add_argument("--pilot-assign", action="store_true",
                       help="put the pilot account (BETA_PILOT_ACCOUNT_FILE, checked with GET /v1/admin/users/{id}) on the "
                            "existing pilot rows: enabled, 0%%, that one account. It creates no row: an absent key stays absent")
    pilot.add_argument("--pilot-stop", action="append", choices=[*PILOT, "all"], metavar="KEY|all",
                       help="a stop-only run: empty the named pilot keys' allow-lists and rollouts, nothing else "
                            "(repeatable; no account file read, no other key planned or written)")
    options = parser.parse_args()
    try:
        return run(options)
    except PilotFileRefused as err:
        print(f"beta_flags: BETA_PILOT_ACCOUNT_FILE refused: {err}", file=sys.stderr)
    except RequestFailed as err:
        print(f"beta_flags: {err}", file=sys.stderr)
    except (ValueError, KeyError, TypeError, OSError):
        print("beta_flags: invalid configuration or API response (check API, ADMIN_API_KEY and the policy version)", file=sys.stderr)
    return 1


if __name__ == "__main__":
    sys.exit(main())
