#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/../.."
work=$(mktemp -d)
pid=
cleanup() {
  if [[ -n $pid ]]; then kill "$pid" 2>/dev/null || true; wait "$pid" 2>/dev/null || true; fi
  rm -rf "$work"
}
trap cleanup EXIT
export TMPDIR="$work"
export ADMIN_API_KEY=synthetic-admin-fixture
cat > "$work/server.py" <<'PY'
import json
import os
from http.server import BaseHTTPRequestHandler, HTTPServer
from pathlib import Path

work = Path(__file__).parent


def next_version():
    # updated_at moves strictly forward on every write (D483), as RFC 3339 with a fraction.
    clock = work / "clock"
    n = int(clock.read_text()) + 1 if clock.exists() else 1
    clock.write_text(str(n))
    return f"2026-12-31T10:00:00.{n:06d}Z"


def load_rows():
    rows = json.loads((work / "rows").read_text())
    for row in rows.values():
        row.setdefault("updated_at", next_version())
    (work / "rows").write_text(json.dumps(rows))
    return rows


class Flags(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def serve(self):
        admin = self.path.startswith("/v1/admin/")
        expected = "Bearer " + os.environ["ADMIN_API_KEY"] if admin else None
        assert self.headers.get("Authorization") == expected
        body = json.loads(self.rfile.read(int(self.headers["Content-Length"]))) if self.command == "PUT" else None
        with (work / "requests").open("a") as log:
            print(json.dumps([self.command, self.path, body]), file=log)
        rows = load_rows()
        status = 200
        if self.path.startswith("/v1/admin/users/"):
            users = json.loads((work / "users").read_text()) if (work / "users").exists() else {}
            uid = self.path.rsplit("/", 1)[1]
            if uid in users:
                result = {"account": dict(users[uid], id=uid, short_id=uid[:8]), "devices": [], "data": {},
                          "possible_duplicates": []}
            else:
                status, result = 404, {"error": "id not found"}
        elif self.path == "/v1/config":
            if (work / "policy").exists():
                result = {"privacy_policy_version": (work / "policy").read_text()}
            else:
                status = int((work / "config-status").read_text()) if (work / "config-status").exists() else 401
                result = {"error": "user required"}
        elif self.path == "/v1/admin/flags":
            if (work / "drift").exists() and (work / "requests").read_text().count('"/v1/admin/flags"') == 2:
                key, fields = json.loads((work / "drift").read_text())
                rows.setdefault(key, {"key": key}).update(fields, updated_at=next_version())
                (work / "rows").write_text(json.dumps(rows))
            result = list(rows.values())
            if (work / "bad-readback").exists() and (work / "requests").read_text().count('"/v1/admin/flags"') == 2:
                status, result = 503, {}
        else:
            key = self.path.split("/")[-1]
            record, = work.glob("beta_flags-restore-*.txt")
            lines = record.read_text().splitlines()
            assert lines[-1].startswith("pending " + key + ": PUT If-"), lines[-1]
            assert "applied " + key not in lines
            if (work / "stale").exists() and (work / "stale").read_text() == key:
                # Someone else writes the row between the script's GET and its PUT.
                rows[key]["updated_at"] = next_version()
                (work / "rows").write_text(json.dumps(rows))
            match, none_match = self.headers.get("If-Match"), self.headers.get("If-None-Match")
            with (work / "conditions").open("a") as log:
                print(json.dumps([key, match, none_match]), file=log)
            current = rows.get(key)
            if match is not None:
                fresh = current is not None and match.strip('"') == current["updated_at"]
            elif none_match == "*":
                fresh = current is None
            else:
                fresh = True  # the header is optional on the server; run() asserts the script always sends one
            if not fresh:
                status, result = 412, {"error": "flag changed since it was read", "code": "flag_changed"}
            elif (work / "drop").exists() and key == "sleep.planner":
                self.close_connection = True
                return
            elif (work / "fail").exists() and key == "sleep.planner":
                status = int((work / "fail").read_text())
                result = {"error": "synthetic refusal " + os.environ["ADMIN_API_KEY"] + " 00000000-0000-4000-8000-000000000001"}
            else:
                status = 200 if key in rows else 201
                rows[key] = result = dict(body, key=key, updated_at=next_version())
                (work / "rows").write_text(json.dumps(rows))
                with (work / "written").open("a") as log:
                    print(json.dumps([key, result["updated_at"]]), file=log)
                if key == "sleep.planner" and (work / "gateway-timeout").exists():
                    status, result = 504, {"error": "gateway timeout"}
        self.send_response(status)
        if status == 504:
            # The gateway can also lose the body after sending the HTTP status.
            self.send_header("Content-Length", str(len(json.dumps(result).encode()) + 1))
        self.end_headers()
        self.wfile.write(json.dumps(result).encode())

    do_GET = do_PUT = serve

if __name__ == "__main__":
    try:
        server = HTTPServer(("127.0.0.1", 0), Flags)
    except PermissionError:
        (work / "port").write_text("socketpair")
    else:
        with server:
            (work / "port").write_text(str(server.server_port))
            server.serve_forever()
PY
python3 -I "$work/server.py" &
pid=$!
for ((i=0;i<100;i++)); do
  [[ -s "$work/port" ]] && break
  kill -0 "$pid" 2>/dev/null || [[ -s "$work/port" ]] || exit 1
  sleep .05
done
port=$(cat "$work/port")
if [[ $port == socketpair ]]; then
  wait "$pid"
  pid=
  # The sandbox denies bind(). Keep the same HTTP handler and CLI assertions
  # over connected local sockets. Only connection establishment is replaced.
  port=8082
  cat > "$work/client.py" <<'PYCLIENT'
import http.client
from pathlib import Path
import runpy
import socket
import threading

handler = runpy.run_path(str(Path(__file__).with_name("server.py")))["Flags"]

def connect(connection):
    assert connection.host == "127.0.0.1"
    connection.sock, peer = socket.socketpair()
    def serve():
        with peer:
            handler(peer, ("127.0.0.1", 0), None)
    threading.Thread(target=serve).start()

http.client.HTTPConnection.connect = connect
PYCLIENT
  echo "beta_flags_test: TCP bind unavailable, testing HTTP over local socket pairs"
fi
export API="http://127.0.0.1:$port"
cat > "$work/runner.py" <<'PY'
import datetime
from pathlib import Path
import runpy
import sys

class TestDate(datetime.date):
    @classmethod
    def today(cls):
        return today

today = TestDate.fromisoformat(sys.argv.pop(1))
datetime.date = TestDate
work = Path(__file__).parent
client = work / "client.py"
if client.exists():
    runpy.run_path(str(client))
runpy.run_path(str(work / "tree/scripts/beta_flags.py"), run_name="__main__")
PY
python3 -I - "$work" <<'PY'
import json
import os
from pathlib import Path
import re
import runpy
import shlex
import shutil
import subprocess
import sys

work = Path(sys.argv[1])
tree = work / "tree"
privacy = tree / "web/content/legal/en/privacy"
privacy.mkdir(parents=True)
(tree / "scripts").mkdir()
shutil.copyfile("scripts/beta_flags.py", tree / "scripts/beta_flags.py")

def write_privacy(version, effective, status="published"):
    (privacy / f"{version}.mdx").write_text(
        f'---\ntitle: "Privacy policy"\nversion: "{version}"\n'
        f"effective: {effective}\nstatus: {status}\n---\n"
    )

write_privacy("2026-12-16", "2026-12-16")
write_privacy("2026-12-17", "'2026-12-16'")
write_privacy("2026-12-18", '"2026-12-18"', '"published"')

uid = "00000000-0000-4000-8000-000000000001"
def row(key, pct=0, users=None):
    return dict(key=key, enabled=True, rollout_pct=pct, allow_user_ids=users or [])
base = {r["key"]: r for r in [row("outside.beta", 73, [uid]), row("nutrition.enabled", 50, [uid]),
                               row("today.recommendation", 90, [uid]), row("sync.gzip", 100), row("sleep.planner", 2, [uid])]}
for n, body in enumerate(base.values(), 1):
    body["updated_at"] = f"2026-12-30T08:00:00.{n:06d}+01:00"  # the version GET returns; rows without one get it from the fake
on = "today.strain_target recovery.checkin sleep.planner today.my_day train.enabled train.focused_session analytics.enabled devices.setup age.enabled app.structure_v2 sync.fitness_types notifications.reminders push.enabled app.design_direction".split()

def reset():
    (work / "rows").write_text(json.dumps(base))

def lines_of(name):
    file = work / name
    return [json.loads(line) for line in file.read_text().splitlines()] if file.exists() else []

def run(code, *args, today="2026-12-17", pilot=None):
    for old in work.glob("beta_flags-restore-*.txt"):
        old.unlink()
    for log in ("requests", "conditions", "written"):
        (work / log).write_text("")
    env = {k: v for k, v in os.environ.items() if k != "BETA_PILOT_ACCOUNT_FILE"}
    if pilot is not None:
        env["BETA_PILOT_ACCOUNT_FILE"] = str(pilot)
    proc = subprocess.run([sys.executable, "-I", work / "runner.py", today, *args], stdout=subprocess.PIPE,
                          stderr=subprocess.STDOUT, text=True, env=env)
    assert os.environ["ADMIN_API_KEY"] not in proc.stdout
    no_ids(proc.stdout)
    assert proc.returncode == code, (proc.returncode, proc.stdout)
    reqs = lines_of("requests")
    # D483: every write is conditional (If-Match on a row the script read, If-None-Match: * on a create).
    conditions = lines_of("conditions")
    assert len(conditions) == sum(r[0] == "PUT" for r in reqs)
    assert all((match is None) != (none_match is None) for _, match, none_match in conditions), conditions
    return proc.stdout, reqs

UUID_PATTERN = re.compile(r"[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}", re.I)
def no_ids(out):
    # D483: no account ID anywhere in stdout or stderr (both are captured together); counts only.
    assert not UUID_PATTERN.search(out), out

reset()
out, reqs = run(0)
assert [r[:2] for r in reqs] == [["GET", "/v1/admin/flags"], ["GET", "/v1/config"]]
for phrase in ["privacy 2026-12-17 not in force", "absent, off, unchanged", "not in the beta scope, unchanged"]:
    assert phrase in out
lines = out.splitlines()
i = lines.index("nutrition.enabled: enabled=true rollout=50% allow=1 -> enabled=true rollout=0% allow=0  # off for every account")
assert lines[i + 1] == "  removes from the allow-list: 1 account"
assert sum("removes from the allow-list" in line for line in lines) == 2  # nutrition.enabled, today.recommendation
assert "pilot account: not configured" in lines
out, reqs = run(0, "--apply", "--policy-in-force", "2026-12-16")  # held rows are expected, not a failure
writes = [(p.split("/")[-1], body) for method, p, body in reqs if method == "PUT"]
assert [key for key, _ in writes] == [k for k in on if k not in {"recovery.checkin","push.enabled","app.design_direction"}] + ["today.recommendation","nutrition.enabled"]
assert reqs[-1][:2] == ["GET","/v1/admin/flags"]
assert out.rstrip().endswith("3 held")
reset()
args = ["--apply", "--policy-in-force", "2026-12-17", "--push", "--design-direction"]
out, reqs = run(0, *args)
writes = [(p.split("/")[-1], body) for method, p, body in reqs if method == "PUT"]
expected = [(k, dict(enabled=True, rollout_pct=100, allow_user_ids=[uid] if k == "sleep.planner" else [])) for k in on]
expected += [("today.recommendation", dict(enabled=False, rollout_pct=0, allow_user_ids=[])),
             ("nutrition.enabled", dict(enabled=True, rollout_pct=0, allow_user_ids=[]))]
assert writes == expected, writes
assert "nutrition.enabled: removed from the allow-list: 1 account" in out.splitlines()

def journal(out):
    record, = work.glob("beta_flags-restore-*.txt")
    assert str(record) in out and "adm -X" not in out
    assert record.stat().st_mode & 0o777 == 0o600
    return record.read_text().splitlines()

def restore_entries(lines):
    return {line.split(": ", 1)[0][len("restore "):]: shlex.split(line.split(": ", 1)[1])
            for line in lines if line.startswith("restore ") and not line.startswith("restore: ")}

def check_restore(key, command, version, before):
    # D483: a restore undoes only the script's own write: If-Match is the version that write left.
    url = "$API/v1/admin/flags/" + key
    if before is None:
        assert command == ["adm", "-X", "DELETE", url, "-H", f'If-Match: "{version}"'], command
    else:
        assert command[:7] == ["adm", "-X", "PUT", url, "-H", f'If-Match: "{version}"', "-d"], command
        assert json.loads(command[7]) == {k: v for k, v in before.items() if k not in ("key", "updated_at")}

PENDING_VERSION = "<updated_at of the row, if it shows this write>"
PENDING_RESTORE = "; restore if the row shows this write: "

def pending_entries(lines):
    entries = {}
    for line in lines:
        if line.startswith("pending "):
            head, command = line.split(PENDING_RESTORE, 1)
            key, shown = head[len("pending "):].split(": ", 1)
            entries[key] = (shown, shlex.split(command))
    return entries

def test_restore_commands(out, writes):
    lines = journal(out)
    keys = [key for key, _ in writes]
    guidance = "restore: run the restore entries for: " + ", ".join(keys)
    assert lines[-2:] == ["readback matched", guidance]
    assert guidance in out.splitlines()
    assert [l for l in lines if l.startswith("applied ")] == ["applied " + key for key in keys]
    # The precondition of each write is the row's updated_at from the script's own GET, and the pending entry
    # already carries the conditional restore with the old row (a crash after the commit keeps it).
    pending = pending_entries(lines)
    assert list(pending) == keys
    for key in keys:
        shown, command = pending[key]
        assert shown == (f'PUT If-Match "{base[key]["updated_at"]}"' if key in base else "PUT If-None-Match *"), shown
        check_restore(key, command, PENDING_VERSION, base.get(key))
    written = dict(lines_of("written"))
    entries = restore_entries(lines)
    assert list(entries) == keys
    for key in keys:
        check_restore(key, entries[key], written[key], base.get(key))

test_restore_commands(out, writes)
assert out.rstrip().endswith("beta_flags: 16 changed, 14 unchanged, 0 held")
out, reqs = run(0, *args)
assert all(method == "GET" for method, _, _ in reqs)
assert "restore: run" not in out and journal(out) == ["readback matched"]

def test_partial_apply_record():
    reset()
    (work / "fail").write_text("422")
    out, reqs = run(1, *args)
    assert [p.split("/")[-1] for method,p,_ in reqs if method == "PUT"] == on[:3]
    assert all(word in out for word in ["422","sleep.planner","already applied: today.strain_target, recovery.checkin"])
    # The server's reason reaches the owner with the key and the account ID redacted (run() checks the key).
    assert "synthetic refusal [redacted] [redacted]" in out
    no_ids(out)
    assert reqs[-1][:2] == ["GET", "/v1/admin/flags"]
    assert "refused sleep.planner: 422" in journal(out)
    guidance = "restore: run the restore entries for: today.strain_target, recovery.checkin"
    assert journal(out)[-2:] == ["readback mismatched", guidance]
    assert guidance in out.splitlines()
    assert "sleep.planner: expected " in out and "nutrition.enabled: expected " in out
    assert out.splitlines()[-1] == "beta_flags: 2 changed, 14 unchanged, 0 held, 14 not applied"
    # D483: the failure at the third write leaves restore entries for the two writes before it, and only for them,
    # each conditional on the version our write left (both rows were absent: a conditional DELETE).
    written = dict(lines_of("written"))
    entries = restore_entries(journal(out))
    assert list(entries) == ["today.strain_target", "recovery.checkin"] == list(written)
    for key, command in entries.items():
        check_restore(key, command, written[key], None)

    (work / "fail").unlink()
    for status in ("408", "409", "429", "connection error"):
        reset()
        fault = work / ("drop" if status == "connection error" else "fail")
        fault.write_text(status)
        out, reqs = run(1, *args)
        assert journal(out)[-3:] == [f"uncertain sleep.planner: {status}", "readback mismatched", guidance]
        assert guidance in out.splitlines()
        assert "sleep.planner: uncertain, readback shows the old value" in out.splitlines()
        assert out.splitlines()[-1] == "beta_flags: 2 changed, 14 unchanged, 0 held, 14 not applied"
        assert reqs[-1][:2] == ["GET", "/v1/admin/flags"]
        assert "sleep.planner" not in restore_entries(journal(out))
        fault.unlink()
    reset()
    (work / "bad-readback").touch()
    out, _ = run(1, *args)
    assert journal(out)[-1] == "readback failed"
    (work / "bad-readback").unlink()

test_partial_apply_record()

def test_gateway_timeout_after_commit():
    reset()
    fault = work / "gateway-timeout"
    fault.touch()
    out, reqs = run(1, *args)
    fault.unlink()
    assert [p.split("/")[-1] for method, p, _ in reqs if method == "PUT"] == on[:3]
    guidance = "restore: run the restore entries for: today.strain_target, recovery.checkin, sleep.planner"
    lines = journal(out)
    # D483: no answer, so the readback decides: it shows the planned row, so the write is ours, with its version.
    assert lines[-5:-2] == ["uncertain sleep.planner: 504", "applied sleep.planner: by readback",
                            lines[-3]] and lines[-2:] == ["readback mismatched", guidance]
    assert "refused sleep.planner: 504" not in lines
    assert "sleep.planner: uncertain, readback shows the planned value: applied" in out.splitlines()
    check_restore("sleep.planner", restore_entries(lines)["sleep.planner"], dict(lines_of("written"))["sleep.planner"],
                  base["sleep.planner"])
    after = out.split("\nAfter\n", 1)[1].splitlines()
    assert "sleep.planner: enabled=true rollout=100% allow=1" in after and guidance in after
    assert after[-1] == "beta_flags: 3 changed, 14 unchanged, 0 held, 13 not applied"

    # The readback shows neither our row nor the old one: someone else's change. Stop, no restore entry for it.
    reset()
    fault.touch()
    other = "00000000-0000-4000-8000-000000000099"
    (work / "drift").write_text(json.dumps(["sleep.planner", {"allow_user_ids": [other]}]))
    out, reqs = run(1, *args)
    fault.unlink()
    (work / "drift").unlink()
    assert [p.split("/")[-1] for method, p, _ in reqs if method == "PUT"] == on[:3]
    assert "sleep.planner: changed by someone else" in out.splitlines()
    lines = journal(out)
    assert "someone else's change sleep.planner: no restore entry" in lines
    assert list(restore_entries(lines)) == ["today.strain_target", "recovery.checkin"]
    assert out.splitlines()[-1] == "beta_flags: 2 changed, 14 unchanged, 0 held, 13 not applied, 1 uncertain"

test_gateway_timeout_after_commit()
out, reqs = run(2, "--policy-in-force", "2026-02-30")
assert not reqs

def test_readback_drift():
    # Every non-held target is checked, including unchanged and absent rows.
    other = "00000000-0000-4000-8000-000000000099"
    for key, fields, detail in [
        ("nutrition.enabled", {"allow_user_ids": [other]}, "allow=1"),
        ("sync.gzip", {"rollout_pct": 12}, "rollout=12%"),
        ("sync.gzip", {"enabled": False}, "got enabled=false"),
        ("sleep.planner", {"allow_user_ids": [other]}, "allow-list differs"),
        ("coach.enabled", row("coach.enabled"), "expected absent"),
    ]:
        reset()
        (work / "drift").write_text(json.dumps([key, fields]))
        out, _ = run(1, *args)
        assert any(line.startswith(key + ": expected ") and "got " in line and detail in line for line in out.splitlines())
        assert other not in out
    reset()
    rows = json.loads((work / "rows").read_text())
    rows["sleep.planner"]["allow_user_ids"] = [uid, other]
    (work / "rows").write_text(json.dumps(rows))
    (work / "drift").write_text(json.dumps(["sleep.planner", {"allow_user_ids": [other, uid]}]))
    run(0, *args)
    (work / "drift").unlink()

test_readback_drift()

def test_checkin_calendar_veto():
    checkin = ["PUT", "/v1/admin/flags/recovery.checkin"]
    veto = "recovery.checkin: calendar vetoed release"
    reset()
    out, reqs = run(0, *args, today="2026-12-16")
    assert any(r[:2] == checkin for r in reqs), out
    assert "calendar vetoed" not in out

    write_privacy("2026-12-17", "'2026-12-17'", "'published'")
    try:
        reset()
        out, reqs = run(0, *args, today="2026-12-16")
        assert all(r[:2] != checkin for r in reqs)
        assert out.splitlines().count(veto) == 1
        out, reqs = run(0, *args, today="2026-12-17")
        assert [r[:2] for r in reqs if r[0] == "PUT"] == [checkin]
        assert "calendar vetoed" not in out
    finally:
        write_privacy("2026-12-17", "'2026-12-16'")

test_checkin_calendar_veto()

def test_checkin_privacy_front_matter_invalid():
    file = privacy / "2026-12-17.mdx"
    valid = file.read_text()
    invalid_files = {
        "missing file": None,
        "mismatched version": valid.replace('version: "2026-12-17"', 'version: "2026-12-18"'),
        "effective date outside front matter": valid.replace("effective: '2026-12-16'\n", "") + "effective: '2026-12-16'\n",
        "invalid calendar date": valid.replace("2026-12-16", "2026-02-30"),
        "draft policy": valid.replace("status: published", "status: draft"),
        "missing status": valid.replace("status: published\n", ""),
        "duplicate status": valid.replace("status: published\n", "status: published\nstatus: published\n"),
    }
    reset()
    _, without_checkin = run(0, "--apply", "--push", "--design-direction")
    writes = [r for r in without_checkin if r[0] == "PUT"]
    assert any(r[1].endswith("/today.strain_target") for r in writes)
    try:
        file.unlink()
        for case, content in invalid_files.items():
            if content is not None:
                file.write_text(content)
            reset()
            out, reqs = run(0, *args)
            assert "recovery.checkin: effective date of privacy 2026-12-17 unreadable, held" in out.splitlines(), (case, out)
            assert "calendar vetoed" not in out
            assert [r for r in reqs if r[0] == "PUT"] == writes
    finally:
        write_privacy("2026-12-17", "'2026-12-16'")

test_checkin_privacy_front_matter_invalid()

def test_checkin_confirmation():
    skipped = "recovery.checkin: deployed-policy check skipped"
    for status in (401, 403, 503):
        reset()
        (work / "config-status").write_text(str(status))
        out, reqs = run(int(status == 503), *args)
        if status == 503:
            assert all(method == "GET" for method, _, _ in reqs)
            assert skipped not in out
        else:
            assert any(p.endswith("/recovery.checkin") for method, p, _ in reqs if method == "PUT")
            line = (f"{skipped} (GET /v1/config answered {status}; "
                    "the owner's --policy-in-force is the only confirmation)")
            assert out.splitlines().count(line) == 1, out
            assert "user required" not in out
    (work / "config-status").unlink()
    reset()
    (work / "policy").write_text("invalid")
    _, reqs = run(1, *args)
    assert all(method == "GET" for method, _, _ in reqs)
    # The deployed policy may veto the explicit owner confirmation.
    (work / "policy").write_text("2026-12-16")
    out, reqs = run(0, *args)
    assert all(not p.endswith("/recovery.checkin") for _, p, _ in reqs)
    assert "held: privacy 2026-12-17 not in force" in out and "deployed policy vetoed" in out
    assert skipped not in out
    (work / "policy").write_text("2026-12-18")
    out, reqs = run(0, "--apply", "--push", "--design-direction", today="2026-12-18")
    assert not any(p.endswith("/recovery.checkin") for _, p, _ in reqs)
    later = ["--apply", "--policy-in-force", "2026-12-18"]
    out, reqs = run(0, *later, today="2026-12-17")
    assert not any(p.endswith("/recovery.checkin") for _, p, _ in reqs)
    (work / "policy").write_text("2026-12-17")
    out, reqs = run(0, *later, today="2026-12-18")
    assert "recovery.checkin: deployed policy vetoed release" in out.splitlines()
    assert not any(p.endswith("/recovery.checkin") for _, p, _ in reqs)
    (work / "policy").write_text("2026-12-18")
    out, reqs = run(0, *args, today="2026-12-18")
    assert "recovery.checkin: deployed policy vetoed release" in out.splitlines()
    assert not any(p.endswith("/recovery.checkin") for _, p, _ in reqs)
    out, reqs = run(0, *later, today="2026-12-18")
    assert [p for method, p, _ in reqs if method == "PUT"] == ["/v1/admin/flags/recovery.checkin"]
    assert skipped not in out

test_checkin_confirmation()

effective_date = runpy.run_path("scripts/beta_flags.py")["effective_date"]
assert effective_date("2026-12-17") == "2026-12-16"

# Existing off-scope feature rows in D433 have their lists cleared, including at 0%.
# The four pilot keys are no longer among them (D483): see the pilot tests below.
off = """today.recommendation coach.enabled nutrition.recognition nutrition.recognition_memory plus.enabled
activity.live_hr train.import app.glass""".split()
rows = json.loads((work / "rows").read_text())
rows.update({key: row(key, 0, [uid]) for key in off})
(work / "rows").write_text(json.dumps(rows))
out, reqs = run(0, *args)
assert [(p.split("/")[-1], body) for method, p, body in reqs if method == "PUT"] == [
    (key, dict(enabled=False, rollout_pct=0, allow_user_ids=[])) for key in off
]

# nutrition.enabled, owner 2026-12-10: off for every account, the owner's own allow-listed accounts included.
owners = [uid, "00000000-0000-4000-8000-000000000002", "00000000-0000-4000-8000-000000000003"]
def nutrition_only(body):
    (work / "rows").write_text(json.dumps({} if body is None else {"nutrition.enabled": dict(body, key="nutrition.enabled")}))
nutrition_only(dict(enabled=True, rollout_pct=0, allow_user_ids=owners))
out, reqs = run(0)  # the dry run is the default: GETs only, and it counts the three IDs (D483: never names them)
assert all(method == "GET" for method, _, _ in reqs)
assert "  removes from the allow-list: 3 accounts" in out.splitlines()
out, reqs = run(0, "--apply", "--policy-in-force", "2026-12-18")
nutrition = [body for method, p, body in reqs if method == "PUT" and p.endswith("/nutrition.enabled")]
assert nutrition == [dict(enabled=True, rollout_pct=0, allow_user_ids=[])], nutrition
assert "nutrition.enabled: removed from the allow-list: 3 accounts" in out.splitlines()
out, reqs = run(0, "--apply", "--policy-in-force", "2026-12-18")  # applied: nothing left to remove
assert not any(p.endswith("/nutrition.enabled") for method, p, _ in reqs if method == "PUT")
assert "removes from the allow-list" not in out
for body in [None, dict(enabled=False, rollout_pct=40, allow_user_ids=[uid])]:
    nutrition_only(body)
    out, reqs = run(0, "--apply", "--policy-in-force", "2026-12-18")
    nutrition = [b for method, p, b in reqs if method == "PUT" and p.endswith("/nutrition.enabled")]
    # Absent is off and stays absent; a disabled row stays disabled and loses its rollout and its list.
    assert nutrition == ([] if body is None else [dict(enabled=False, rollout_pct=0, allow_user_ids=[])]), nutrition

# app.design_direction (D439): the owner's flip at the cutover (G2). Without --design-direction it is held and unchanged.
def only(key, body):
    (work / "rows").write_text(json.dumps({} if body is None else {key: dict(body, key=key)}))

def puts(reqs, key):
    return [b for method, p, b in reqs if method == "PUT" and p.endswith("/" + key)]

# D457: beta runs preserve the owner's list and enabled state, but never a rollout.
listed = dict(enabled=True, rollout_pct=0, allow_user_ids=[uid])
for before, expected, reason in [
    (None, [], "absent, off, unchanged"),
    (listed, [], "unchanged"),
    (dict(listed, rollout_pct=40), [listed], "allow-list only (D457)"),
    (dict(listed, enabled=False, rollout_pct=40), [dict(listed, enabled=False)], "allow-list only (D457)"),
]:
    only("connect.garmin", before)
    out, reqs = run(0, "--apply")
    assert puts(reqs, "connect.garmin") == expected
    assert next(line for line in out.splitlines() if line.startswith("connect.garmin: ")).endswith("  # " + reason)

hold = "held: on at the cutover, the owner's flip, plan G2"
for body, shown in [(None, "absent -> absent"),
                    (dict(enabled=True, rollout_pct=0, allow_user_ids=[uid]),
                     "enabled=true rollout=0% allow=1 -> enabled=true rollout=0% allow=1")]:
    only("app.design_direction", body)
    out, reqs = run(0)
    assert f"app.design_direction: {shown}  # {hold}" in out.splitlines(), out
    assert all(method == "GET" for method, _, _ in reqs)
    out, reqs = run(0, "--apply", "--policy-in-force", "2026-12-18")
    assert puts(reqs, "app.design_direction") == [], reqs
    assert f"app.design_direction: {shown}  # {hold}" in out.splitlines(), out
    assert "removes from the allow-list" not in out
    assert "app.design_direction: expected" not in out
    rows = json.loads((work / "rows").read_text())
    stored = rows.get("app.design_direction")
    stored = None if stored is None else {k: v for k, v in stored.items() if k != "updated_at"}
    assert stored == (None if body is None else dict(body, key="app.design_direction"))

# With the flag: on for everyone, the allow-list kept, the readback verifies it.
for body, users in [(None, []), (dict(enabled=False, rollout_pct=0, allow_user_ids=[uid]), [uid])]:
    only("app.design_direction", body)
    out, reqs = run(0, "--design-direction")
    assert all(method == "GET" for method, _, _ in reqs)
    assert "  # on for beta" in next(l for l in out.splitlines() if l.startswith("app.design_direction: "))
    out, reqs = run(0, "--apply", "--design-direction")
    assert puts(reqs, "app.design_direction") == [dict(enabled=True, rollout_pct=100, allow_user_ids=users)]
    assert reqs[-1][:2] == ["GET", "/v1/admin/flags"]
    assert "expected" not in out and f"app.design_direction: enabled=true rollout=100% allow={len(users)}" in out
    assert "readback matched" in journal(out)
    out, reqs = run(0, "--apply", "--design-direction")  # applied: nothing left to write
    assert puts(reqs, "app.design_direction") == []

# app.design_ryft is retired (D439): off for every account, its allow-list cleared; absent stays absent.
only("app.design_ryft", dict(enabled=True, rollout_pct=100, allow_user_ids=[uid]))
out, reqs = run(0, "--apply", "--design-direction")
assert puts(reqs, "app.design_ryft") == [dict(enabled=False, rollout_pct=0, allow_user_ids=[])]
assert "app.design_ryft: removed from the allow-list: 1 account" in out.splitlines()
assert "expected" not in out
out, reqs = run(0, "--apply", "--design-direction")
assert puts(reqs, "app.design_ryft") == []
only("app.design_ryft", None)
out, reqs = run(0, "--apply", "--design-direction")
assert puts(reqs, "app.design_ryft") == []
assert "app.design_ryft: absent -> absent  # absent, off, unchanged" in out.splitlines()

# The retired switch fails loudly (argparse exit 2), before any request.
out, reqs = run(2, "--design-ryft")
assert not reqs and "--design-ryft" in out
out, reqs = run(2, "--apply", "--design-ryft")
assert not reqs
# No prefix matching: an old "--design" (once --design-ryft) must not expand to --design-direction (review of #410).
for prefix in ("--design", "--design-d", "--de"):
    out, reqs = run(2, "--apply", prefix)
    assert not reqs, prefix
out, reqs = run(2, "--apply", "--policy", "2026-12-17")
assert not reqs

# ---- D483: the four pilot keys ----
import argparse
pilot_keys = ["nutrition.diary_enabled", "hydration.enabled", "activities.recording", "activities.manual"]
target = "00000000-0000-4000-8000-0000000000aa"
other = "00000000-0000-4000-8000-0000000000bb"
account_file = work / "pilot-account"  # outside tree/, the repository the script runs from
locked = dict(enabled=True, rollout_pct=0, allow_user_ids=[])
assigned = dict(enabled=True, rollout_pct=0, allow_user_ids=[target])

def write_account(path, text=target + "\n", mode=0o600):
    if path.is_symlink() or path.exists():
        path.unlink()
    path.write_text(text)
    path.chmod(mode)

def users(*ids, **fields):
    # The api's account answer carries "blocked" (D483); blocked=None leaves it out (an older api).
    fields.setdefault("blocked", False)
    (work / "users").write_text(json.dumps({i: {k: v for k, v in fields.items() if v is not None} for i in ids}))

PLACEHOLDER = "<pilot account from BETA_PILOT_ACCOUNT_FILE>"

def restore_file_text(out):
    journal(out)  # the file exists, mode 0600, and its commands are not on the console
    record, = work.glob("beta_flags-restore-*.txt")
    text = record.read_text()
    assert f"Once the run is checked, delete the private restore file: rm {record}" in out.splitlines()
    return text

def pilot_rows(states):
    rows = {k: dict(b, key=k, updated_at=f"2026-12-29T12:00:00.{n:06d}Z") for n, (k, b) in enumerate(states.items(), 1)}
    (work / "rows").write_text(json.dumps(rows))
    return {k: r["updated_at"] for k, r in rows.items()}

def all_puts(reqs):
    return [r for r in reqs if r[0] == "PUT"]

def pilot_puts(reqs):
    return [(p.split("/")[-1], b) for m, p, b in reqs if m == "PUT" and p.split("/")[-1] in pilot_keys]

def line(out, key):
    return next(l for l in out.splitlines() if l.startswith(key + ": "))

def test_handoff_reproduction():
    # The handoff's reproduction: plan() over missing/off/pilot x policy False/True. The old plan put the pilot rows off.
    mod = runpy.run_path("scripts/beta_flags.py")
    assert set(mod["PILOT"]) == set(pilot_keys)
    verified = mod["Pilot"](target, True, "verified")
    options = argparse.Namespace(push=False, design_direction=False)
    states = {"missing": None, "off": dict(enabled=False, rollout_pct=0, allow_user_ids=[]), "pilot": assigned}
    for name, body in states.items():
        for policy in (False, True):
            rows = [] if body is None else [dict(body, key=k) for k in pilot_keys]
            changes = [c for c in mod["plan"](rows, policy, options, verified) if c.key in pilot_keys]
            unexpected = sum(c.before != c.after or c.blocked for c in changes)
            print(f"beta_flags_test: handoff reproduction {name} policy={policy}: {unexpected} unexpected pilot changes")
            assert len(changes) == 4 and unexpected == 0, changes
            # Without a verified account a listed row is not reopened or rewritten: it blocks.
            unknown = [c for c in mod["plan"](rows, policy, options) if c.key in pilot_keys]
            assert all(c.before == c.after for c in unknown)
            assert all(c.blocked for c in unknown) == (name == "pilot")
    # Other flags unchanged: the pilot options and account plan nothing else differently.
    rows = [dict(b, key=k) for k, b in base.items()] + [dict(assigned, key=k) for k in pilot_keys]
    busy = argparse.Namespace(push=False, design_direction=False, pilot_assign=True, pilot_stop=["all"])
    for policy in (False, True):
        plain = [c for c in mod["plan"](rows, policy, options) if c.key not in pilot_keys]
        assert [c for c in mod["plan"](rows, policy, busy, verified) if c.key not in pilot_keys] == plain

test_handoff_reproduction()

def test_pilot_assign_then_unchanged():
    write_account(account_file)
    users(target)
    present = ["nutrition.diary_enabled", "hydration.enabled", "activities.manual"]
    versions = pilot_rows({"nutrition.diary_enabled": locked,
                           "hydration.enabled": dict(enabled=False, rollout_pct=30, allow_user_ids=[other]),
                           "activities.manual": locked})
    out, reqs = run(0, "--pilot-assign", pilot=account_file)  # the preview: GETs only
    assert not all_puts(reqs) and ["GET", "/v1/admin/users/" + target] in [r[:2] for r in reqs]
    assert "pilot account: verified" in out.splitlines()
    out, reqs = run(0, *args, "--pilot-assign", pilot=account_file)
    assert pilot_puts(reqs) == [(k, assigned) for k in present]
    conditions = {k: (m, nm) for k, m, nm in lines_of("conditions")}
    assert all(conditions[k] == (f'"{versions[k]}"', None) for k in present)  # If-Match: the GET's updated_at
    assert conditions["today.strain_target"] == (None, "*")  # a create: If-None-Match: *
    # Assign creates no row: the absent key stays absent.
    assert line(out, "activities.recording") == "activities.recording: absent -> absent  # pilot: absent, unchanged"
    assert "activities.recording" not in json.loads((work / "rows").read_text())
    assert "hydration.enabled: removed from the allow-list: 1 account" in out.splitlines()
    # The private restore file names no pilot-row account in clear: the placeholder stands for it (D483).
    text = restore_file_text(out)
    assert target not in text and other not in text
    shown, command = pending_entries(text.splitlines())["hydration.enabled"]
    assert shown == f'PUT If-Match "{versions["hydration.enabled"]}"'
    # A legacy disabled row can have an invalid percentage and stale account.
    # Both the pending and confirmed paths must be legal conditional PUTs that turn it off.
    off = dict(enabled=False, rollout_pct=0, allow_user_ids=[])
    check_restore("hydration.enabled", command, PENDING_VERSION, off)
    check_restore("hydration.enabled", restore_entries(text.splitlines())["hydration.enabled"],
                  dict(lines_of("written"))["hydration.enabled"], off)
    # The second unchanged --apply writes nothing, with or without --pilot-assign.
    for flags in ([], ["--pilot-assign"]):
        out, reqs = run(0, *args, *flags, pilot=account_file)
        assert not all_puts(reqs), reqs
        for k in present:
            assert line(out, k).endswith("  # pilot: the pilot account only, unchanged"), line(out, k)
    # Without the account file the listed id can't be matched: blocked, nothing written.
    out, reqs = run(1, *args)
    assert not all_puts(reqs)
    assert "pilot: blocked (3 keys outside the pilot rules): correct the row, or empty its list with --pilot-stop KEY" in out
    assert line(out, "hydration.enabled").endswith("# blocked: lists an account while the pilot account is not configured")

test_pilot_assign_then_unchanged()

def test_pilot_blocked_rows():
    write_account(account_file)
    users(target, other)
    for states, key, why in [
        ({"hydration.enabled": dict(locked, allow_user_ids=[other])}, "hydration.enabled",
         "lists an account that is not the pilot account"),  # the wrong single id
        ({"nutrition.diary_enabled": assigned, "activities.manual": dict(locked, allow_user_ids=[target, other])},
         "activities.manual", "lists 2 accounts (at most the pilot account)"),  # a second account in the list
        ({"activities.recording": dict(locked, rollout_pct=5)}, "activities.recording",
         "rollout 5% (the pilot is allow-list only)"),
    ]:
        for flags in ([], ["--pilot-assign"]):
            pilot_rows(states)
            out, reqs = run(1, *args, *flags, pilot=account_file)
            assert not all_puts(reqs), reqs  # the whole apply, the keys before the pilot ones included
            assert not list(work.glob("beta_flags-restore-*.txt"))
            assert line(out, key).endswith("  # blocked: " + why), line(out, key)
            assert "beta_flags: apply refused before the first write" in out.splitlines()

test_pilot_blocked_rows()

def test_pilot_account_gone():
    write_account(account_file)
    users()  # deleted: the users route answers 404
    pilot_rows({"hydration.enabled": locked, "activities.manual": dict(enabled=False, rollout_pct=0, allow_user_ids=[])})
    out, reqs = run(1, *args, "--pilot-assign", pilot=account_file)
    assert not all_puts(reqs)
    note = "not verified (GET /v1/admin/users/{id} answered 404)"
    assert f"pilot account: {note}" in out.splitlines()
    assert f"pilot: --pilot-assign refused: the pilot account is {note}" in out.splitlines()
    out, reqs = run(0, *args, pilot=account_file)  # reconcile: the emptied list stays empty
    assert not pilot_puts(reqs)
    assert json.loads((work / "rows").read_text())["hydration.enabled"]["allow_user_ids"] == []
    # SEC3: a blocked account, and an answer without the block state, verify nothing: assign refused, no write.
    for fields, why in [({"blocked": True}, "the account is blocked"), ({"blocked": None}, "the answer has no block state")]:
        users(target, **fields)
        out, reqs = run(1, *args, "--pilot-assign", pilot=account_file)
        assert not all_puts(reqs), reqs
        assert f"pilot account: not verified ({why})" in out.splitlines(), out
        assert f"pilot: --pilot-assign refused: the pilot account is not verified ({why})" in out.splitlines()
    users()
    pilot_rows({"hydration.enabled": assigned})  # a list still holding the id it can no longer verify
    out, reqs = run(1, *args, pilot=account_file)
    assert not all_puts(reqs)
    assert line(out, "hydration.enabled").endswith(f"# blocked: lists an account while the pilot account is {note}")

test_pilot_account_gone()

def test_pilot_stop():
    states = {"nutrition.diary_enabled": dict(locked, rollout_pct=7, allow_user_ids=[other, target]),
              "hydration.enabled": assigned,
              "activities.manual": dict(enabled=False, rollout_pct=20, allow_user_ids=[target])}
    stopped = "pilot account: not read (stop-only run: only the named pilot keys are planned)"
    # CR1/SEC2: a stop-only run. Another key is blocked (nutrition.diary_enabled at 7 %) and lists the account, the
    # account file is unset: only the named key is written, with If-Match; no other key, no account or config read.
    versions = pilot_rows(states)
    out, reqs = run(0, *args, "--pilot-stop", "hydration.enabled")
    assert [r[:2] for r in reqs] == [["GET", "/v1/admin/flags"], ["PUT", "/v1/admin/flags/hydration.enabled"],
                                     ["GET", "/v1/admin/flags"]], reqs
    assert all_puts(reqs)[0][2] == locked
    assert lines_of("conditions") == [["hydration.enabled", f'"{versions["hydration.enabled"]}"', None]]
    assert stopped in out.splitlines() and "blocked" not in out
    assert "hydration.enabled: removed from the allow-list: 1 account" in out.splitlines()
    # The restore entry names the pilot account by placeholder only.
    text = restore_file_text(out)
    assert target not in text
    check_restore("hydration.enabled", pending_entries(text.splitlines())["hydration.enabled"][1], PENDING_VERSION,
                  dict(assigned, allow_user_ids=[PLACEHOLDER]))
    # "all": the stop works with the file absent, gone, or present but refused (mode 0644): it is never read.
    write_account(account_file, mode=0o644)
    for missing in (None, work / "no-such-file", account_file):
        pilot_rows(states)
        out, reqs = run(0, *args, "--pilot-stop", "all", pilot=missing)
        assert stopped in out.splitlines() and "refused" not in out
        assert pilot_puts(reqs) == [("nutrition.diary_enabled", locked), ("hydration.enabled", locked),
                                    ("activities.manual", dict(enabled=False, rollout_pct=0, allow_user_ids=[]))]
        assert len(all_puts(reqs)) == 3  # nothing but the stopped keys
        assert line(out, "activities.recording").endswith("# pilot: absent, unchanged")
        text = restore_file_text(out)
        assert target not in text and other not in text
        # A legacy multi-account list grants nobody. Restoring it as one id would open access.
        for key in ("nutrition.diary_enabled", "activities.manual"):
            off = dict(enabled=False, rollout_pct=0, allow_user_ids=[])
            check_restore(key, pending_entries(text.splitlines())[key][1], PENDING_VERSION, off)
            check_restore(key, restore_entries(text.splitlines())[key], dict(lines_of("written"))[key], off)
    write_account(account_file)
    out, reqs = run(2, "--pilot-assign", "--pilot-stop", "all")  # a stop never adds: the two exclude each other
    assert not reqs
    # The default run never re-adds the account to an emptied list, also with the account verified.
    write_account(account_file)
    users(target)
    out, reqs = run(0, *args, pilot=account_file)
    assert not pilot_puts(reqs)
    assert line(out, "hydration.enabled").endswith("  # pilot: on for nobody, unchanged")
    out, reqs = run(2, "--pilot-stop", "hydration")  # a key outside the four: usage error, no request
    assert not reqs

test_pilot_stop()

def test_pilot_stale_row():
    write_account(account_file)
    users(target)
    pilot_rows({"nutrition.diary_enabled": locked, "hydration.enabled": locked, "activities.manual": locked})
    (work / "stale").write_text("hydration.enabled")  # someone else writes it between the GET and the PUT
    out, reqs = run(1, *args, "--pilot-assign", pilot=account_file)
    (work / "stale").unlink()
    keys = [p.split("/")[-1] for m, p, _ in reqs if m == "PUT"]
    assert keys[-2:] == ["nutrition.diary_enabled", "hydration.enabled"], keys  # nothing after the 412
    assert "hydration.enabled: changed by someone else" in out.splitlines()
    assert reqs[-1][:2] == ["GET", "/v1/admin/flags"]
    lines = journal(out)
    assert "refused hydration.enabled: 412 changed by someone else" in lines
    entries = restore_entries(lines)
    assert "hydration.enabled" not in entries and "activities.manual" not in entries
    check_restore("nutrition.diary_enabled", entries["nutrition.diary_enabled"],
                  dict(lines_of("written"))["nutrition.diary_enabled"], locked)

test_pilot_stale_row()

def test_pilot_account_file_refused():
    users(target)
    pilot_rows({})
    inside = tree / "pilot-account"
    for path, text, mode, why in [
        (account_file, target, 0o644, "group or others have access (chmod 600)"),
        (account_file, target, 0o620, "group or others have access (chmod 600)"),
        (inside, target, 0o600, "inside a repository"),
        (account_file, target + "x", 0o600, "must hold exactly one account UUID"),
        (account_file, "pilot", 0o600, "must hold exactly one account UUID"),
        (account_file, target + "\n" + other, 0o600, "larger than 64 bytes"),  # SEC5: oversized
    ]:
        write_account(path, text, mode)
        for flags in ([], ["--pilot-assign"]):
            out, reqs = run(1, *args, *flags, pilot=path)
            assert not reqs, (why, reqs)  # refused before any request
            assert f"beta_flags: BETA_PILOT_ACCOUNT_FILE refused: {why}" in out.splitlines(), out
        path.unlink()
    # SEC5: a second hard link to the file (another name, maybe elsewhere) is refused, by either name.
    write_account(account_file)
    hard = work / "pilot-hardlink"
    os.link(account_file, hard)
    for name in (account_file, hard):
        out, reqs = run(1, pilot=name)
        assert not reqs and "beta_flags: BETA_PILOT_ACCOUNT_FILE refused: has more than one hard link" in out
    hard.unlink()
    out, reqs = run(0, pilot=account_file)  # one link again: accepted
    assert "pilot account: verified" in out.splitlines()
    link = work / "pilot-link"
    link.symlink_to(account_file)
    out, reqs = run(1, pilot=link)
    assert not reqs and "beta_flags: BETA_PILOT_ACCOUNT_FILE refused: cannot open it (a symlink is refused)" in out
    link.unlink()
    out, reqs = run(1, pilot=work)
    assert not reqs and "beta_flags: BETA_PILOT_ACCOUNT_FILE refused: not a regular file" in out

test_pilot_account_file_refused()
PY
echo "beta_flags_test: passed"
