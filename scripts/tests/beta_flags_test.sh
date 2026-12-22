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


class Flags(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def serve(self):
        admin = self.path.startswith("/v1/admin/flags")
        expected = "Bearer " + os.environ["ADMIN_API_KEY"] if admin else None
        assert self.headers.get("Authorization") == expected
        body = json.loads(self.rfile.read(int(self.headers["Content-Length"]))) if self.command == "PUT" else None
        with (work / "requests").open("a") as log:
            print(json.dumps([self.command, self.path, body]), file=log)
        rows = json.loads((work / "rows").read_text())
        status = 200
        if self.path == "/v1/config":
            if (work / "policy").exists():
                result = {"privacy_policy_version": (work / "policy").read_text()}
            else:
                status = int((work / "config-status").read_text()) if (work / "config-status").exists() else 401
                result = {"error": "user required"}
        elif self.path == "/v1/admin/flags":
            if (work / "drift").exists() and (work / "requests").read_text().count('"/v1/admin/flags"') == 2:
                key, fields = json.loads((work / "drift").read_text())
                rows.setdefault(key, {"key": key}).update(fields)
            result = list(rows.values())
            if (work / "bad-readback").exists() and (work / "requests").read_text().count('"/v1/admin/flags"') == 2:
                status, result = 503, {}
        else:
            key = self.path.split("/")[-1]
            record, = work.glob("beta_flags-restore-*.txt")
            lines = record.read_text().splitlines()
            assert lines[-1].startswith("pending " + key + ": adm -X ")
            assert "applied " + key not in lines
            if (work / "drop").exists() and key == "sleep.planner":
                self.close_connection = True
                return
            if (work / "fail").exists() and key == "sleep.planner":
                status = int((work / "fail").read_text())
                result = {"error": "synthetic refusal " + os.environ["ADMIN_API_KEY"] + " 00000000-0000-4000-8000-000000000001"}
            else:
                status = 200 if key in rows else 201
                rows[key] = result = dict(body, key=key)
                (work / "rows").write_text(json.dumps(rows))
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
GATED = "recovery.checkin/hydration.enabled/train.import"
def row(key, pct=0, users=None):
    return dict(key=key, enabled=True, rollout_pct=pct, allow_user_ids=users or [])
base = {r["key"]: r for r in [row("outside.beta", 73, [uid]), row("nutrition.enabled", 50, [uid]),
                               row("today.recommendation", 90, [uid]), row("sync.gzip", 100), row("sleep.planner", 2, [uid])]}
on = "today.strain_target recovery.checkin sleep.planner today.my_day train.enabled train.focused_session analytics.enabled devices.setup age.enabled app.structure_v2 sync.fitness_types notifications.reminders push.enabled app.design_direction".split()

def reset():
    (work / "rows").write_text(json.dumps(base))

def run(code, *args, today="2026-12-17"):
    for old in work.glob("beta_flags-restore-*.txt"):
        old.unlink()
    (work / "requests").write_text("")
    proc = subprocess.run([sys.executable, "-I", work / "runner.py", today, *args], stdout=subprocess.PIPE,
                          stderr=subprocess.STDOUT, text=True)
    assert os.environ["ADMIN_API_KEY"] not in proc.stdout
    ids_only_where_named(proc.stdout)
    assert proc.returncode == code, (proc.returncode, proc.stdout)
    return proc.stdout, [json.loads(line) for line in (work / "requests").read_text().splitlines()]

UUID_PATTERN = re.compile(r"[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}", re.I)
ID_LINES = ("  removes from the allow-list: ", ": removed from the allow-list: ")
def ids_only_where_named(out):
    # A user ID appears only in an allow-list removal line, never next to anything else.
    assert all(any(m in line for m in ID_LINES) for line in out.splitlines() if UUID_PATTERN.search(line)), out

reset()
out, reqs = run(0)
assert [r[:2] for r in reqs] == [["GET", "/v1/admin/flags"], ["GET", "/v1/config"]]
for phrase in ["privacy 2026-12-17 not in force", "absent, off, unchanged", "not in the beta scope, unchanged"]:
    assert phrase in out
lines = out.splitlines()
i = lines.index("nutrition.enabled: enabled=true rollout=50% allow=1 -> enabled=true rollout=0% allow=0  # off for every account")
assert lines[i + 1] == "  removes from the allow-list: " + uid
assert sum("removes from the allow-list" in line for line in lines) == 2  # nutrition.enabled, today.recommendation
out, reqs = run(0, "--apply", "--policy-in-force", "2026-12-16")  # held rows are expected, not a failure
writes = [(p.split("/")[-1], body) for method, p, body in reqs if method == "PUT"]
assert [key for key, _ in writes] == [k for k in on if k not in {"recovery.checkin","push.enabled","app.design_direction"}] + ["today.recommendation","nutrition.enabled"]
assert reqs[-1][:2] == ["GET","/v1/admin/flags"]
assert out.rstrip().endswith("5 held")
reset()
args = ["--apply", "--policy-in-force", "2026-12-17", "--push", "--design-direction"]
out, reqs = run(0, *args)
writes = [(p.split("/")[-1], body) for method, p, body in reqs if method == "PUT"]
expected = [(k, dict(enabled=True, rollout_pct=100, allow_user_ids=[uid] if k == "sleep.planner" else [])) for k in on]
expected += [("today.recommendation", dict(enabled=False, rollout_pct=0, allow_user_ids=[])),
             ("nutrition.enabled", dict(enabled=True, rollout_pct=0, allow_user_ids=[]))]
assert writes == expected, writes
assert "nutrition.enabled: removed from the allow-list: " + uid in out.splitlines()

def journal(out):
    record, = work.glob("beta_flags-restore-*.txt")
    assert str(record) in out and "adm -X" not in out
    assert record.stat().st_mode & 0o777 == 0o600
    return record.read_text().splitlines()

def test_restore_commands(out, writes):
    lines = journal(out)
    guidance = "restore: run the pending entries for: " + ", ".join(key for key, _ in writes)
    assert lines[-2:] == ["readback matched", guidance]
    assert guidance in out.splitlines()
    assert lines[1:-2:2] == ["applied " + key for key, _ in writes]
    restores = [shlex.split(line.split(": ", 1)[1]) for line in lines if line.startswith("pending ")]
    assert len(restores) == len(writes)
    for command, (key, _) in zip(restores, writes):
        url = "$API/v1/admin/flags/" + key
        if key in base:
            assert command[:5] == ["adm", "-X", "PUT", url, "-d"]
            assert json.loads(command[5]) == {k: v for k, v in base[key].items() if k != "key"}
        else:
            assert command == ["adm", "-X", "DELETE", url]

test_restore_commands(out, writes)
assert out.rstrip().endswith("beta_flags: 16 changed, 12 unchanged, 2 held")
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
    ids_only_where_named(out)
    assert reqs[-1][:2] == ["GET", "/v1/admin/flags"]
    assert "refused sleep.planner: 422" in journal(out)
    guidance = "restore: run the pending entries for: today.strain_target, recovery.checkin"
    assert journal(out)[-2:] == ["readback mismatched", guidance]
    assert guidance in out.splitlines()
    assert "sleep.planner: expected " in out and "nutrition.enabled: expected " in out
    assert out.splitlines()[-1] == "beta_flags: 2 changed, 12 unchanged, 2 held, 14 not applied"

    (work / "fail").unlink()
    for status in ("408", "409", "429", "connection error"):
        reset()
        fault = work / ("drop" if status == "connection error" else "fail")
        fault.write_text(status)
        out, reqs = run(1, *args)
        assert journal(out)[-3:] == [f"uncertain sleep.planner: {status}", "readback mismatched", guidance]
        assert guidance in out.splitlines()
        assert "sleep.planner: uncertain, readback shows the old value" in out.splitlines()
        assert out.splitlines()[-1] == "beta_flags: 2 changed, 12 unchanged, 2 held, 14 not applied"
        assert reqs[-1][:2] == ["GET", "/v1/admin/flags"]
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
    guidance = "restore: run the pending entries for: today.strain_target, recovery.checkin, sleep.planner"
    lines = journal(out)
    assert lines[-3:] == ["uncertain sleep.planner: 504", "readback mismatched", guidance]
    assert "refused sleep.planner: 504" not in lines
    after = out.split("\nAfter\n", 1)[1].splitlines()
    assert "sleep.planner: enabled=true rollout=100% allow=1" in after and guidance in after
    assert after[-1] == "beta_flags: 2 changed, 12 unchanged, 2 held, 13 not applied, 1 uncertain"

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
    veto = GATED + ": calendar vetoed release"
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
            assert GATED + ": effective date of privacy 2026-12-17 unreadable, held" in out, (case, out)
            assert "calendar vetoed" not in out
            assert [r for r in reqs if r[0] == "PUT"] == writes
    finally:
        write_privacy("2026-12-17", "'2026-12-16'")

test_checkin_privacy_front_matter_invalid()

def test_checkin_confirmation():
    skipped = GATED + ": deployed-policy check skipped"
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
    assert GATED + ": deployed policy vetoed release" in out.splitlines()
    assert not any(p.endswith("/recovery.checkin") for _, p, _ in reqs)
    (work / "policy").write_text("2026-12-18")
    out, reqs = run(0, *args, today="2026-12-18")
    assert GATED + ": deployed policy vetoed release" in out.splitlines()
    assert not any(p.endswith("/recovery.checkin") for _, p, _ in reqs)
    out, reqs = run(0, *later, today="2026-12-18")
    assert [p for method, p, _ in reqs if method == "PUT"] == ["/v1/admin/flags/recovery.checkin"]
    assert skipped not in out

test_checkin_confirmation()

effective_date = runpy.run_path("scripts/beta_flags.py")["effective_date"]
assert effective_date("2026-12-17") == "2026-12-16"

# Existing off-scope feature rows in D433 have their lists cleared, including at 0%.
off = """today.recommendation coach.enabled nutrition.recognition nutrition.recognition_memory plus.enabled
nutrition.diary_enabled activities.recording activity.live_hr activities.manual
app.glass""".split()
rows = json.loads((work / "rows").read_text())
rows.update({key: row(key, 0, [uid]) for key in off})
(work / "rows").write_text(json.dumps(rows))
out, reqs = run(0, *args)
assert [(p.split("/")[-1], body) for method, p, body in reqs if method == "PUT"] == [
    (key, dict(enabled=False, rollout_pct=0, allow_user_ids=[])) for key in off
]

def test_import_and_hydration_wait_for_2026_12_22():
    keys = ["hydration.enabled", "train.import"]
    hold = "held: privacy 2026-12-23 not in force"
    # A tester's allow-list stays while the key is held, and stays when it goes on for everyone.
    start = {key: row(key, 0, [uid]) for key in keys}
    on_for_all = dict(enabled=True, rollout_pct=100, allow_user_ids=[uid])

    def apply(policy, today, deployed=None):
        (work / "rows").write_text(json.dumps(start))
        (work / "policy").unlink(missing_ok=True)
        if deployed:
            (work / "policy").write_text(deployed)
        out, reqs = run(0, "--apply", "--policy-in-force", policy, today=today)
        return out, {p.split("/")[-1]: body for method, p, body in reqs if method == "PUT"}

    for policy, status, effective, today, deployed in [
        ("2026-12-17", "published", "2026-12-23", "2026-12-23", None),          # the earlier text leaves both out
        ("2026-12-23", "draft", "null", "2026-12-23", None),                    # still a draft
        ("2026-12-23", "published", "2026-12-23", "2026-12-21", None),          # not yet effective
        ("2026-12-23", "published", "2026-12-23", "2026-12-23", "2026-12-17"),  # not deployed
    ]:
        write_privacy("2026-12-23", effective, status)
        out, writes = apply(policy, today, deployed)
        assert not set(keys) & set(writes), (policy, status, today, out)
        assert ("recovery.checkin" in writes) == (policy == "2026-12-17"), out
        assert sum(hold in line for line in out.splitlines()) == 2, out
        assert "removes from the allow-list" not in out

    out, writes = apply("2026-12-23", "2026-12-23", "2026-12-23")
    assert "recovery.checkin" in writes and [writes[key] for key in keys] == [on_for_all, on_for_all], out
    assert hold not in out
    (work / "policy").unlink()
    (privacy / "2026-12-23.mdx").unlink()

test_import_and_hydration_wait_for_2026_12_22()

def test_piped_from_stdin():
    # python3 -I - < scripts/beta_flags.py: __file__ is "<stdin>", so the privacy page is read from the current directory.
    if (work / "client.py").exists():
        return  # no TCP here, and a piped script cannot take the socket-pair client
    source = (tree / "scripts/beta_flags.py").read_text()
    for cwd, readable in [(tree, True), (work, False)]:
        reset()
        proc = subprocess.run([sys.executable, "-I", "-", "--policy-in-force", "2026-12-17"], input=source, cwd=cwd,
                              stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
        assert proc.returncode == 0 and "Traceback" not in proc.stdout, proc.stdout
        assert ("unreadable, held" in proc.stdout) != readable, proc.stdout
        assert ("recovery.checkin: absent -> enabled=true rollout=100% allow=0  # on for beta" in proc.stdout) == readable, proc.stdout

test_piped_from_stdin()

# nutrition.enabled, owner 2026-12-10: off for every account, the owner's own allow-listed accounts included.
owners = [uid, "00000000-0000-4000-8000-000000000002", "00000000-0000-4000-8000-000000000003"]
def nutrition_only(body):
    (work / "rows").write_text(json.dumps({} if body is None else {"nutrition.enabled": dict(body, key="nutrition.enabled")}))
nutrition_only(dict(enabled=True, rollout_pct=0, allow_user_ids=owners))
out, reqs = run(0)  # the dry run is the default: GETs only, and it names the three IDs
assert all(method == "GET" for method, _, _ in reqs)
assert "  removes from the allow-list: " + ", ".join(owners) in out.splitlines()
out, reqs = run(0, "--apply", "--policy-in-force", "2026-12-18")
nutrition = [body for method, p, body in reqs if method == "PUT" and p.endswith("/nutrition.enabled")]
assert nutrition == [dict(enabled=True, rollout_pct=0, allow_user_ids=[])], nutrition
assert "nutrition.enabled: removed from the allow-list: " + ", ".join(owners) in out.splitlines()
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
    assert rows.get("app.design_direction") == (None if body is None else dict(body, key="app.design_direction"))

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
assert "app.design_ryft: removed from the allow-list: " + uid in out.splitlines()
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
PY
echo "beta_flags_test: passed"
