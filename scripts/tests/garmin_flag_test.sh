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
export CLOUD_FIXTURE=synthetic-cloud-fixture
export PATH="$work:$PATH"
cat > "$work/gcloud" <<'CLOUD'
#!/bin/sh
printf '%s\n' "$@" >> "$TMPDIR/argv"
printf '%s\n' "$CLOUD_FIXTURE"
if [ -f "$TMPDIR/fail-cloud" ]; then
  echo "synthetic failure $CLOUD_FIXTURE" >&2
  exit 1
fi
CLOUD
chmod +x "$work/gcloud"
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
        secret = os.environ["CLOUD_FIXTURE" if (work / "cloud").exists() else "ADMIN_API_KEY"]
        assert self.headers.get("Authorization") == "Bearer " + secret
        body = None
        if self.command == "PUT":
            assert self.headers["Content-Type"] == "application/json"
            body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
            assert "previous: adm -X " in (work / "output").read_text()
        with (work / "requests").open("a") as log:
            print(json.dumps([self.command, self.path, body]), file=log)
        status = 200
        if (work / "redirect").exists():
            self.send_response(302)
            self.send_header("Location", "/elsewhere")
            self.end_headers()
            return
        if self.command == "GET":
            result = json.loads((work / "rows").read_text())
        elif (work / "fail").exists():
            status = 422
            result = {"error": "synthetic refusal " + secret + " 00000000-0000-4000-8000-000000000099"}
        else:
            result = dict(body, key="connect.garmin")
            # The PUT echoes the requested state. Only the next GET reveals drift.
            stored = result.copy()
            if (work / "drift").exists():
                stored.update(json.loads((work / "drift").read_text()))
            (work / "rows").write_text(json.dumps([stored]))
        self.send_response(status)
        self.end_headers()
        self.wfile.write(json.dumps(result).encode())

    do_GET = do_PUT = do_DELETE = serve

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
  # Keep the HTTP handler and CLI assertions when the sandbox denies bind().
  port=8082
  cat > "$work/client.py" <<'PYCLIENT'
import http.client
from pathlib import Path
import runpy
import socket
import sys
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
sys.argv.pop(0)
runpy.run_path(sys.argv[0], run_name="__main__")
PYCLIENT
  echo "garmin_flag_test: TCP bind unavailable, testing HTTP over local socket pairs"
fi
export API="http://127.0.0.1:$port"
python3 -I - "$work" <<'PY'
import json
import os
from pathlib import Path
import re
import shlex
import shutil
import subprocess
import sys

work = Path(sys.argv[1])
tree = work / "tree"
for path in ("scripts/garmin_flag.py", "deploy/run/api.yaml"):
    (tree / path).parent.mkdir(parents=True)
    shutil.copyfile(path, tree / path)
command = [sys.executable, "-I"]
if (work / "client.py").exists():
    command.append(work / "client.py")
command.append(tree / "scripts/garmin_flag.py")
uid = "00000000-0000-4000-8000-0000000000ab"
other = "00000000-0000-4000-8000-000000000002"
on = dict(enabled=True, rollout_pct=0, allow_user_ids=[uid])
off = dict(enabled=False, rollout_pct=0, allow_user_ids=[])
get = ["GET", "/v1/admin/flags", None]
path = "/v1/admin/flags/connect.garmin"
put_on = ["PUT", path, on]
put_off = ["PUT", path, off]
uuid = re.compile(r"[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}", re.I)

def rows(*bodies):
    (work / "rows").write_text(json.dumps([dict(body, key="connect.garmin") for body in bodies]))

def run(code, *args, api=None):
    env = os.environ.copy()
    if (work / "cloud").exists():
        del env["ADMIN_API_KEY"]
    if api is not None:
        env["API"] = api
    (work / "requests").write_text("")
    with (work / "output").open("w") as output:
        proc = subprocess.run([*command, *args], env=env, stdout=output, stderr=subprocess.STDOUT, cwd=work)
    out = (work / "output").read_text()
    assert os.environ["ADMIN_API_KEY"] not in out and os.environ["CLOUD_FIXTURE"] not in out
    assert all(line.startswith(("  removes from the allow-list: ", "  allow-list: ", "previous: "))
               for line in out.splitlines() if uuid.search(line))
    assert proc.returncode == code, (proc.returncode, out)
    return out, [json.loads(line) for line in (work / "requests").read_text().splitlines()]

def check_previous(out, expected):
    previous, = [line for line in out.splitlines() if line.startswith("previous: ")]
    restore = shlex.split(previous.removeprefix("previous: "))
    assert restore[:5] == ["adm", "-X", "PUT", "$API" + path, "-d"]
    assert len(restore) == 6 and json.loads(restore[5]) == expected
    assert uuid.findall(previous) == expected["allow_user_ids"]

rows()
for args in [(), ("on",), ("on", "bad"), ("--ap", "on", uid), ("off", uid), ("on", uid, other)]:
    assert run(2, *args)[1] == []
assert run(1, "off", api="http://example.invalid")[1] == []
(work / "redirect").touch()
assert run(1, "off")[1] == [get]
(work / "redirect").unlink()

out, reqs = run(0, "on", uid.upper())
assert reqs == [get]
assert "connect.garmin: absent -> enabled=true rollout=0% allow=1" in out.splitlines()
assert "  allow-list: " + uid in out.splitlines()
assert 'previous: adm -X DELETE "$API' + path + '"' in out.splitlines()
out, reqs = run(0, "--apply", "on", uid.upper())
assert reqs == [get, put_on, get]
assert 'previous: adm -X DELETE "$API' + path + '"' in out.splitlines()
assert "readback matched" in out.splitlines()
out, reqs = run(0, "--apply", "on", uid)
assert reqs == [get] and "unchanged" in out
check_previous(out, on)
out, reqs = run(0, "off")
assert reqs == [get] and "  removes from the allow-list: " + uid in out.splitlines()
check_previous(out, on)
out, reqs = run(0, "--apply", "off")
assert reqs == [get, put_off, get] and "readback matched" in out.splitlines()
assert "  removes from the allow-list: " + uid in out.splitlines()
check_previous(out, on)
out, reqs = run(0, "--apply", "off")
assert reqs == [get] and "unchanged" in out

rows(dict(on, rollout_pct=40))
for args in [("on", uid), ("--apply", "on", uid)]:
    out, reqs = run(1, *args)
    assert reqs == [get]
    assert "garmin_flag: connect.garmin has a rollout above 0 %: not an owner-only flag; read it first" in out.splitlines()
out, reqs = run(0, "--apply", "off")
assert reqs == [get, put_off, get]
check_previous(out, dict(on, rollout_pct=40))
rows(dict(on, allow_user_ids=[other, uid]))
out, reqs = run(0, "--apply", "on", uid)
assert reqs == [get, put_on, get]
assert "  removes from the allow-list: " + other in out.splitlines()
check_previous(out, dict(on, allow_user_ids=[other, uid]))
for invalid in [(on, off), (dict(on, enabled=1),), (dict(on, allow_user_ids=["bad"]),), (dict(on, rollout_pct=-1),)]:
    rows(*invalid)
    assert run(1, "--apply", "off")[1] == [get]

for drift in [dict(allow_user_ids=[other]), dict(rollout_pct=12), dict(enabled=False)]:
    rows(off)
    (work / "drift").write_text(json.dumps(drift))
    out, reqs = run(1, "--apply", "on", uid)
    assert reqs == [get, put_on, get]
    assert "readback mismatched: expected enabled=true rollout=0% allow=1, got " in out
    check_previous(out, off)
(work / "drift").unlink()
rows(off)
(work / "fail").touch()
out, reqs = run(1, "--apply", "on", uid)
assert reqs == [get, put_on] and "422 synthetic refusal [redacted] [redacted]" in out
(work / "fail").unlink()

assert not (work / "argv").exists()
(work / "cloud").touch()
manifest = tree / "deploy/run/api.yaml"
# Vary the copied pin so a hard-coded production version cannot pass.
content = manifest.read_text()
pin = re.search(r'name: admin-api-key, key: "([0-9]+)"', content)
assert pin
version = str(int(pin[1]) + 1)
manifest.write_text(content[:pin.start(1)] + version + content[pin.end(1):])
out, reqs = run(0, "off")
assert reqs == [get]
assert (work / "argv").read_text().splitlines() == [
    "secrets", "versions", "access", version, "--secret=admin-api-key", "--project=ryftlab-prod"]
(work / "fail-cloud").touch()
out, reqs = run(1, "--apply", "on", uid)
assert not reqs and out == "garmin_flag: could not read admin-api-key from Secret Manager\n"
PY
echo "garmin_flag_test: passed"
