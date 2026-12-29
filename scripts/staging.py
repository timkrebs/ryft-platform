#!/usr/bin/env python3
"""Disposable local RYFT staging. No remote targets or credentials."""
import argparse
import base64
import hashlib
import json
import os
from pathlib import Path
import uuid
import secrets
import subprocess
from urllib.parse import urlsplit

ROOT = Path(__file__).resolve().parents[1]
PROJECT = "ryft-stage-" + hashlib.sha256(os.fsencode(ROOT)).hexdigest()[:10]
SERVICES = {"api", "ingest", "notify", "scoring", "postgres", "pubsub",
            "migrate", "pubsub-init", "ticker", "checks"}
TARGETS = {"API_URL": "http://api:8080", "INGEST_URL": "http://ingest:8080",
           "NOTIFY_METRICS_URL": "http://notify:9090/metrics"}


# Exact source and destination pairs. No directory, data export or alternate generator.
INPUTS = {"/suite/" + path: ROOT / path for path in (
    "Makefile", "scripts/smoke.sh", "scripts/synth.py", "scripts/print_days.py",
    "scripts/check_api.py", "scripts/lib/sync_pages.py", "scripts/lib/sync_response.py",
    "scripts/lib/smoke_days.py", "scripts/lib/smoke_sync.sh",
    "backend/internal/model/account.go", "backend/internal/model/hydration.go",
)}
INIT = {"/init.sh": ROOT / "deploy/pubsub-emulator/init.sh"}


def environment():
    env = {k: os.environ[k] for k in ("PATH", "HOME", "TMPDIR") if k in os.environ}
    for key in ("API_KEY", "ADMIN_API_KEY", "CONNECT_FAKE_PUSH_SECRET"):
        env[key] = secrets.token_hex(32)
    env["DATA_ENCRYPTION_KEY"] = base64.b64encode(secrets.token_bytes(32)).decode()
    env["COMPOSE_DISABLE_ENV_FILE"] = "1"
    return env


def compose(project, env, *args, **kwargs):
    return subprocess.run(["docker", "compose", "--env-file", os.devnull, "-p", project,
                           "-f", "docker-compose.yml", "-f", "docker-compose.staging.yml", *args],
                          cwd=ROOT, env=env, check=True, **kwargs)


def render(project=PROJECT, env=None):
    return json.loads(compose(project, env or environment(), "config", "--format", "json",
                              stdout=subprocess.PIPE).stdout)


def require(ok, label):
    if not ok:
        raise ValueError("Unsafe staging configuration: " + label)


def validate(stack):
    services = stack["services"]
    require(set(services) == SERVICES, "service list")
    net = stack["networks"]
    require(set(net) == {"default"} and net["default"].get("internal") is True
            and not net["default"].get("external")
            and net["default"]["name"] == stack["name"] + "_default", "network")
    for name, service in services.items():
        require(set(service.get("networks", {})) == {"default"} and
                not any(service.get(k) for k in ("ports", "network_mode", "privileged",
                        "devices", "configs", "secrets", "volumes_from", "extra_hosts", "cap_add")), name)
        mounts = service.get("volumes", [])
        if name == "postgres":
            require(len(mounts) == 1 and mounts[0]["type"] == "tmpfs" and
                    mounts[0]["target"] == "/var/lib/postgresql/data", "database storage")
        elif name in ("checks", "pubsub-init"):
            expected = INPUTS if name == "checks" else INIT
            require(len(mounts) == len(expected) and
                    {m["target"] for m in mounts} == set(expected), name + " inputs")
            for mount in mounts:
                src = expected[mount["target"]]
                require(mount["type"] == "bind" and mount.get("read_only") and src.is_file()
                        and Path(mount["source"]) == src == src.resolve(), name + " source")
        else:
            require(not mounts, name + " mount")
        env = service.get("environment", {})
        require(not env.get("SENTRY_DSN") and not any(k.startswith(("OPENAI_", "STAGING_OPENAI_", "SUPABASE_",
                "APNS_", "GOOGLE_", "STRIX_")) for k in env), name + " external integration")
        if name in ("api", "ingest", "scoring", "notify", "migrate"):
            url = urlsplit(env["DATABASE_URL"])
            require((url.scheme, url.hostname, url.port, url.path, url.query) ==
                    ("postgres", "postgres", 5432, "/ryft", "sslmode=disable"), name + " database")
        if name in ("api", "ingest"):
            require(env.get("CONNECT_FAKE") == "on" and env.get("CONNECT_PROVIDERS") == "fake",
                    name + " providers")
        if name in ("api", "ingest", "scoring"):
            require(env["CONSENT_ENFORCE"] == "on" and env["AUTH_MODE"] == "apikey", name)
        if name in ("api", "ingest", "notify", "scoring", "pubsub-init", "ticker"):
            require(env["PUBSUB_EMULATOR_HOST"] == "pubsub:8085" and
                    env["GCP_PROJECT"] == "ryft-local", name + " events")
    require(services["api"]["environment"]["MEAL_PHOTO_MODEL_CALLS"] == "off", "model calls")
    checks = services["checks"]["environment"]
    require(checks["AUTH_MODE"] == "apikey" and checks.get("CONNECT_SMOKE") == "off" and
            all(checks[k] == v for k, v in TARGETS.items()), "test targets")


def check_network(networks, ports, network):
    require(set(networks) == {network} and not any((ports or {}).values()), "runtime ports or network")


def check_runtime(project, env, run):
    network = project + "_default"
    internal = subprocess.check_output(["docker", "network", "inspect", network,
                                        "--format", "{{.Internal}}"], env=env, text=True)
    require(internal.strip() == "true", "runtime network")
    ids = run("ps", "-q", stdout=subprocess.PIPE, text=True).stdout.split()
    require(bool(ids), "start the stack with up first")
    # Limit inspect to network/port and storage metadata. Never read credentials.
    template = ('{{index .Config.Labels "com.docker.compose.service"}} '
                '{{json .NetworkSettings.Networks}} {{json .NetworkSettings.Ports}} {{json .Mounts}}')
    rows = subprocess.check_output(["docker", "inspect", "--format", template, *ids], env=env, text=True)
    active = set()
    for row in rows.splitlines():
        service, networks, ports, mounts = row.split(" ", 3)
        active.add(service)
        check_network(json.loads(networks), json.loads(ports), network)
        if service == "postgres":
            require([(m["Type"], m["Destination"]) for m in json.loads(mounts)] ==
                    [("tmpfs", "/var/lib/postgresql/data")], "runtime database")
    require(active == SERVICES - {"pubsub-init", "migrate"}, "running services")
    run("exec", "-T", "checks", "python3", "-c",
        "import sys; sys.exit(any(r.split()[1]=='00000000' for r in open('/proc/net/route').readlines()[1:]))")
    print("PASS: internal network, no published ports or default IPv4 route, temporary database")


def check_smoke(output):
    for marker in (b"API contract checks", b"isolation: user ", b"Train isolation:",
                   b"morning push path:"):
        require(marker in output, "missing smoke coverage")


def check_logs(output):
    # Synthetic canaries only. Never print the log line, even on failure.
    device = str(uuid.uuid5(uuid.NAMESPACE_DNS, "synth.ryft.local")).encode()
    compact = b"".join(output.lower().replace(b'\\', b'').split())
    for marker in (device, b"synth.ryft.local", b"authorization:bearer", b'"samples":[',
                   b'"unit":"bpm"', b'"source":"synth"', b'"stage":"inbed"'):
        require(marker not in compact, "sensitive marker in service logs")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", choices=("up", "check", "down", "test", "status"))
    action = parser.parse_args().action
    scratch = action == "test"
    project = PROJECT + ("-" + secrets.token_hex(6) if scratch else "")
    env = environment()
    host = subprocess.check_output(["docker", "context", "inspect", "--format",
                                    "{{.Endpoints.docker.Host}}"], env=env, text=True).strip()
    require(host.startswith("unix://"), "local Docker socket required")
    validate(render(project, env))

    def run(*args, **kwargs):
        return compose(project, env, *args, **kwargs)

    if action == "status":
        run("ps")
        return
    if action == "down":
        run("down")
        return
    if action == "up":
        require(not run("ps", "-aq", stdout=subprocess.PIPE).stdout.strip(),
                "already created, use check or down")
    try:
        if action in ("up", "test"):
            run("up", "--build", "-d")
        check_runtime(project, env, run)
        # Never print generated values, bearer headers or response bodies.
        result = run("exec", "-T", "checks", "make", "smoke",
                     stdout=subprocess.PIPE, stderr=subprocess.STDOUT, timeout=300)
        check_smoke(result.stdout)
        check_logs(run("logs", "--no-color", "api", "ingest", "notify", "scoring",
                       stdout=subprocess.PIPE, stderr=subprocess.STDOUT, timeout=30).stdout)
        print("PASS: user isolation, notification path and log canaries")
        print("PASS: synthetic sync, scoring and API contract")
    finally:
        if scratch:
            run("down")


if __name__ == "__main__":
    main()
