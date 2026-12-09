#!/usr/bin/env bash
# D428: run the copy on origin/main from a checkout. PR trees and bodies are data.
set +x
set -euo pipefail

if ! command -v python3 >/dev/null 2>&1; then
  printf '%s\n' 'premerge: python3 is required' >&2
  exit 2
fi
if ! tmp=$(mktemp -d 2>/dev/null); then
  printf '%s\n' 'premerge: could not create a temporary directory' >&2
  exit 2
fi
trap 'rm -rf "$tmp" 2>/dev/null' EXIT

# Bash 3.2 also supports reading the quoted program without command substitution.
IFS= read -r -d '' program <<'PY' || true
from collections import Counter
import datetime
from functools import lru_cache
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import unicodedata


tmp = Path(sys.argv[1])
# Only PREMERGE_* names are read: a shell left with API_URL, INGEST_URL, SMOKE_TOKEN or GCP_PROJECT from a smoke
# against another stack must never point the production checks somewhere else (review, RFT-215).
repo = os.environ.get("PREMERGE_REPO") or "timkrebs/ryft-platform"
project = os.environ.get("PREMERGE_GCP_PROJECT") or "ryftlab-prod"
api_url = os.environ.get("PREMERGE_API_URL") or "https://api.ryftlab.de"
ingest_url = os.environ.get("PREMERGE_INGEST_URL") or "https://ingest.ryftlab.de"
smoke_token = os.environ.get("PREMERGE_SMOKE_TOKEN") or ""
env = {k: v for k, v in os.environ.items()
       if k not in ("API_URL", "INGEST_URL", "SMOKE_TOKEN", "SMOKE_AUTH_FILE", "GCP_PROJECT")
       and not k.startswith("SMOKE_")
       and (not k.startswith("CLOUDSDK_") or k in ("CLOUDSDK_CONFIG", "CLOUDSDK_ACTIVE_CONFIG_NAME"))}
env.update(GIT_TERMINAL_PROMPT="0", GIT_NO_LAZY_FETCH="1", LC_ALL="C",
           GH_PROMPT_DISABLED="1", CLOUDSDK_CORE_DISABLE_PROMPTS="1",
           CLOUDSDK_CORE_DISABLE_FILE_LOGGING="1", CLOUDSDK_CORE_PROJECT=project,
           CLOUDSDK_CORE_UNIVERSE_DOMAIN="googleapis.com",
           CLOUDSDK_API_ENDPOINT_OVERRIDES_SECRETMANAGER="https://secretmanager.googleapis.com/")
# Every tool is resolved once, before the chdir into the checkout, as an absolute path: a relative PATH entry
# never finds a program in the working tree.
tools = {}
for name in ("git", "gh", "gcloud", "tar", "python3", "timeout"):
    found = shutil.which(name)
    if found:
        tools[name] = os.path.abspath(found)
timeout = tools.get("timeout")
sha = re.compile(r"[0-9a-f]{40}")
number = r"[1-9][0-9]*"
secret_id = r"[a-z][a-z0-9_-]{0,254}"
version = r"[0-9]{4}-[0-9]{2}-[0-9]{2}"
config_path = "deploy/run/config.env"
BODY = "\0body\0"  # marks a hint that is the PR body's text (output() strips control characters anyway)
declared_hint = ("add a premerge block to the PR body (none when there is nothing to do; "
                 ".github/pull_request_template.md lists the kinds)")


class Unreadable(Exception):
    pass


def output(line):
    line = "".join(c for c in line if unicodedata.category(c) not in {"Cc", "Cf", "Cs", "Zl", "Zp"})
    token = smoke_token
    if token:
        line = line.replace(token, "<token>") if len(token) >= 8 else re.sub(
            r"(?<!\S)" + re.escape(token) + r"(?!\S)", "<token>", line)
    line = re.sub(r"[0-9a-fA-F]{8}(?:-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}", "<account-id>", line)
    # gcloud's ERROR lines can name the signed-in account.
    line = re.sub(r"[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)+", "<email>", line)
    # A long decimal ID, not a run of digits inside a hex commit SHA.
    line = re.sub(r"(?<![0-9a-fA-F])[0-9]{9,}(?![0-9a-fA-F])", "<number>", line)
    print(line)


def stop(code, reason):
    output(reason)
    sys.exit(code)


def first_error(stderr):
    """The line worth showing: gcloud's ERROR line when there is one, else the first that is not a WARNING
    (a WARNING line can name the signed-in account)."""
    lines = [line.strip() for line in stderr.splitlines() if line.strip()]
    for line in lines:
        if line.startswith("ERROR:"):
            return line
    return next((line for line in lines if not line.startswith("WARNING")), "")


def call(*args, deadline=30, settings=None, data=None, cwd=None):
    if args[0] not in tools:
        raise Unreadable(f"{args[0]} is not installed")
    program = [tools[args[0]], *args[1:]]
    command = [timeout, "-k", "5", str(deadline), *program] if timeout else program
    try:
        result = subprocess.run(command, input=data, stdin=subprocess.DEVNULL if data is None else None,
                                capture_output=True, timeout=deadline + 6 if timeout else deadline,
                                env=env if settings is None else settings, cwd=cwd)
    except subprocess.TimeoutExpired:
        raise Unreadable(f"{args[0]} timed out") from None
    except OSError:
        raise Unreadable(f"could not run {args[0]}") from None
    if result.returncode:
        reason = first_error(result.stderr.decode(errors="replace"))
        if result.returncode in (124, 137):
            reason = reason or "timed out"
        raise Unreadable(f"{args[0]}: {reason or f'exit {result.returncode}'}")
    return result.stdout


def git(*args, **kwargs):
    return call("git", "--no-replace-objects", "-c", "core.hooksPath=/dev/null", *args, **kwargs)


def fetch(*refs, refmap=()):
    git("-c", "fetch.writeCommitGraph=false", "fetch", "--no-tags", "--quiet", "--no-auto-gc",
        "--no-recurse-submodules", "--no-prune", *refmap, "origin", *refs, deadline=60)


def git_text(*args):
    try:
        return git(*args).decode()
    except UnicodeError:
        raise Unreadable("Git returned data that is not UTF-8") from None


def fetched_heads():
    # FETCH_HEAD records which OID the remote advertised for each requested ref,
    # even when an older OID from GitHub is still in the local object database.
    fetch_head = Path(git_text("rev-parse", "--git-path", "FETCH_HEAD").rstrip("\n"))
    try:
        return {parts[2].partition(" of ")[0]: parts[0]
                for line in fetch_head.read_text().splitlines()
                if len(parts := line.split("\t", 2)) == 3}
    except (OSError, UnicodeError):
        raise Unreadable("could not read FETCH_HEAD") from None


def fetch_main():
    fetch("main")
    main = git_text("rev-parse", "--verify", "origin/main^{commit}").strip()
    if not sha.fullmatch(main) or fetched_heads().get("branch 'main'") != main:
        raise Unreadable("origin/main does not match the fetched main ref")
    return main


def gh_json(*args):
    try:
        return json.loads(call("gh", *args))
    except (ValueError, RecursionError):
        raise Unreadable("gh returned invalid JSON") from None


def pr_info(value):
    return (isinstance(value, dict) and type(value.get("number")) is int and value["number"] > 0
            and isinstance(value.get("baseRefName"), str) and isinstance(value.get("headRefOid"), str)
            and sha.fullmatch(value["headRefOid"]))


def verify_open_head(ref, head, fetched):
    if fetched.get(f"'{ref}'") != head:
        raise Unreadable("the fetched ref is unavailable or has a different head")
    git("cat-file", "-e", f"{head}^{{commit}}")


def open_heads(entries, pr):
    own = str(pr["number"])
    listed = {str(entry["number"]): entry for entry in entries}
    subject = listed.pop(own, {})
    if any(subject.get(key) != pr[key] for key in ("headRefOid", "baseRefName")):
        stop(1, f"premerge #{own}: open PR #{own} is missing from the list or changed head or base; rerun the check")
    own_ref = f"refs/pull/{own}/head"
    try:
        fetch(own_ref, refmap=("--refmap=",))
        verify_open_head(own_ref, pr["headRefOid"], fetched_heads())
    except Unreadable as error:
        stop(1, f"premerge #{own}: could not verify open PR #{own}: {error}; rerun the check")

    issues = []
    others = {}
    if len(entries) == 200:
        issues.append("the open PR list reached the 200 PR limit")
    fetched = {}
    refs = {n: f"refs/pull/{n}/head" for n in listed}
    # Fetch the other PRs together. If a ref is gone, fetch separately so one PR cannot hide the rest.
    if refs:
        try:
            fetch(*refs.values(), refmap=("--refmap=",))
            fetched = fetched_heads()
        except Unreadable as error:
            if len(refs) == 1:
                issues.append(f"could not fetch open PR #{next(iter(refs))}: {error}")
            else:
                for n, ref in refs.items():
                    try:
                        fetch(ref, refmap=("--refmap=",))
                        fetched.update(fetched_heads())
                    except Unreadable as single:
                        issues.append(f"could not fetch open PR #{n}: {single}")
    for n, entry in listed.items():
        head = entry["headRefOid"]
        try:
            verify_open_head(refs[n], head, fetched)
            others[n] = head
        except Unreadable as error:
            issues.append(f"open PR #{n}: {error}")
    return others, "; ".join(issues)


@lru_cache(maxsize=None)
def tree(ref, directory):
    entries = {}
    for entry in git_text("ls-tree", "-r", "-z", ref, "--", directory).split("\0"):
        if entry:
            info, path = entry.split("\t", 1)
            mode, kind, oid = info.split()
            entries[path] = (mode, kind, oid)
    return entries


def read_blob(entry, path):
    if entry is None or entry[:2] not in (("100644", "blob"), ("100755", "blob")):
        raise Unreadable(f"{path} is missing or is not a regular file")
    return git_text("cat-file", "blob", entry[2])


@lru_cache(maxsize=None)
def config(ref):
    values = {}
    for n, line in enumerate(read_blob(tree(ref, config_path).get(config_path), config_path).splitlines(), 1):
        if not line or line.startswith("#"):
            continue
        match = re.fullmatch(r"""([A-Z][A-Z0-9_]*)=([^\s"']*)""", line)
        if not match or match[1] in values:
            raise Unreadable(f"{config_path} has a malformed or duplicate setting on line {n}")
        values[match[1]] = match[2]
    return values


def setting(ref, name, pattern):
    value = config(ref).get(name, "")
    if not re.fullmatch(pattern, value):
        raise Unreadable(f"{name} is missing or invalid in {config_path}")
    return value


def policy(ref):
    value = setting(ref, "PRIVACY_POLICY_VERSION", version)
    try:
        datetime.date.fromisoformat(value)
    except ValueError:
        raise Unreadable(f"PRIVACY_POLICY_VERSION is not a calendar date in {config_path}") from None
    return value


consent_results = {}  # version -> None (done) or the reason: one read per version per evaluation


@lru_cache(maxsize=None)
def trusted_smoke(main):
    trusted = tmp / "main" / main
    helper = "scripts/lib/smoke_auth.py"
    try:
        trusted.mkdir(parents=True)
        archive = git("archive", main, helper, config_path)
        call("tar", "-x", "-C", str(trusted), data=archive)
        if any((trusted / path).is_symlink() or not (trusted / path).is_file()
               for path in (helper, config_path)):
            raise Unreadable("expected regular files")
    except (Unreadable, OSError) as error:
        return trusted, f"could not extract the smoke helper and config from origin/main: {error}"
    return trusted, ""


def consent(value, main):
    if value not in consent_results:
        consent_results[value] = read_consent(value, main)
    if consent_results[value]:
        raise Unreadable(consent_results[value])


def read_consent(value, main):
    trusted, setup_error = trusted_smoke(main)
    if setup_error:
        return setup_error
    session = tmp / "session.json"
    # env carries no SMOKE_* and no API_URL/INGEST_URL (see above): the helper's identity comes from main's
    # config.env, and only an explicit PREMERGE_SMOKE_TOKEN (tests, a loopback stack) replaces the mint.
    settings = dict(env, PRIVACY_POLICY_VERSION=value)
    if smoke_token:
        settings["SMOKE_TOKEN"] = smoke_token
    try:
        call("python3", "-I", str(trusted / "scripts/lib/smoke_auth.py"), "prepare", api_url, ingest_url,
             str(session), deadline=150, settings=settings, cwd=trusted)
        return None
    except Unreadable as error:
        return str(error)
    finally:
        try:
            session.unlink(missing_ok=True)
        except OSError:
            raise Unreadable("could not remove the protected smoke session file") from None


def consent_hint(value):
    return ("Supabase SQL editor of production, as postgres: scripts/sql/consent_smoke_account.sql"
            f" with {value} (docs/OPERATIONS.md → Deploy, roll back, rotate → Before a merge)")


def project_number(main):
    pattern = r"[1-9][0-9]{5,19}"
    value = os.environ.get("PREMERGE_GCP_PROJECT_NUMBER")
    if value is None:
        return setting(main, "GCP_PROJECT_NUMBER", pattern)
    if not re.fullmatch(pattern, value):
        raise Unreadable("PREMERGE_GCP_PROJECT_NUMBER is invalid")
    return value


def check_version(main, name, n):
    expected = f"projects/{project_number(main)}/secrets/{name}/versions/{n}".encode()
    reply = call("gcloud", "secrets", "versions", "describe", n, f"--secret={name}",
                 f"--project={project}", "--format=value(name,state)")
    resource, _, state = reply.removesuffix(b"\n").partition(b"\t")
    if resource != expected:
        raise Unreadable("Secret Manager version name has the wrong identity (not the production project or requested resource)")
    if state != b"ENABLED":
        detail = state.decode() if state in (b"DISABLED", b"DESTROYED") else "state unavailable"
        raise Unreadable(f"{detail}, expected ENABLED")


def check_secret(main, name):
    if not re.fullmatch(secret_id, name):
        raise Unreadable("its secret_id is not a literal string; declare a `secret <id>` step for it")
    expected = f"projects/{project_number(main)}/secrets/{name}".encode()
    reply = call("gcloud", "secrets", "describe", name, f"--project={project}", "--format=value(name)")
    if reply.removesuffix(b"\n") != expected:
        raise Unreadable("Secret Manager container name has the wrong identity (not the production project or requested resource)")


def declared_steps(body):
    lines = body.split("\n")
    starts = [i for i, line in enumerate(lines) if line.rstrip() == "```premerge"]
    if len(starts) != 1:
        raise Unreadable("expected exactly one premerge block")
    block = []
    for line in lines[starts[0] + 1:]:
        if line.rstrip() == "```":
            break
        block.append(line.rstrip())
    else:
        raise Unreadable("the premerge block has no closing fence")
    nonblank = [line.strip() for line in block if line.strip()]
    if nonblank == ["none"]:
        return []
    if not nonblank:
        raise Unreadable("the premerge block is empty")

    patterns = {"smoke-consent": f"({version})", "secret-version": f"({secret_id}) ({number})",
                "secret": f"({secret_id})", "repo-variable": r"([A-Z][A-Z0-9_]*) ([A-Za-z0-9._:-]+)",
                "merged": rf"([A-Za-z0-9_-]+/[A-Za-z0-9_.-]+)#({number})", "confirm": r"(.+)"}
    steps = []
    lines = iter(block)
    for line in lines:
        if not line:
            continue
        step = re.fullmatch(r"- (?:(\[[ x]\]) )?([a-z-]+) (.+)", line)
        if not step:
            raise Unreadable("expected a step starting with '- ' and its arguments")
        box, kind, args = step.groups()
        if kind not in patterns:
            raise Unreadable(f"unknown kind {kind}")
        match = re.fullmatch(patterns[kind], args)
        if not match or (box and kind != "confirm"):
            raise Unreadable(f"invalid arguments for {kind}")
        run = re.fullmatch(r"[ \t]+run: +([^\s].*)", next(lines, ""))
        if not run:
            raise Unreadable(f"expected one indented run: line after {kind}")
        steps.append((kind, args, match.groups(), box, run[1]))
    # Bounded: every probe can take minutes (a mint, a gcloud call), and the merge run waits on them.
    if len(steps) > 20:
        raise Unreadable(f"{len(steps)} steps, at most 20")
    if len({(kind, args) for kind, args, *_ in steps}) != len(steps):
        raise Unreadable("a step is declared twice")
    return steps


def probe(kind, args, box, main):
    if kind == "smoke-consent":
        consent(args[0], main)
    elif kind == "secret-version":
        check_version(main, *args)
    elif kind == "secret":
        check_secret(main, *args)
    elif kind == "repo-variable":
        name, expected = args
        if call("gh", "variable", "get", name, "-R", repo).removesuffix(b"\n") != expected.encode():
            raise Unreadable("the repository variable differs from the declared value")
    elif kind == "merged":
        name, pr = args
        result = gh_json("pr", "view", pr, "-R", name, "--json", "state")
        if not isinstance(result, dict) or result.get("state") != "MERGED":
            raise Unreadable("the prerequisite PR has not merged")
    elif box != "[x]":
        raise Unreadable("the owner has not checked the box")


def pins(ref):
    rx = re.compile(rf'secretKeyRef:\s*\{{\s*name:\s*({secret_id}),\s*key:\s*"([0-9]+)"\s*\}}')
    result = set()
    templates = {path: entry for path, entry in tree(ref, "deploy/run").items()
                 if re.fullmatch(r"deploy/run/[^/]+\.yaml", path)}
    if not templates:
        raise Unreadable("no Cloud Run templates in deploy/run")
    for path, entry in templates.items():
        for n, line in enumerate(read_blob(entry, path).splitlines(), 1):
            code = line.partition("#")[0]
            found = rx.findall(code)
            # A pin in any other layout (block style, keys swapped, single quotes) is refused, never skipped:
            # skipping it would report "none new" for a pin nobody checked.
            if code.count("secretKeyRef") != len(found):
                raise Unreadable(f"{path} line {n}: a secretKeyRef not written as "
                                 '{ name: <secret>, key: "<n>" } on one line')
            result.update(found)
    # A tree from before Sentry (#339) has neither setting: no Sentry pin there.
    enabled = config(ref).get("SENTRY_ENABLED", "off")
    if enabled not in ("on", "off"):
        raise Unreadable(f"SENTRY_ENABLED is invalid in {config_path} at {ref[:12]}")
    if enabled == "on":
        result.add(("sentry-dsn-server", setting(ref, "SENTRY_DSN_VERSION", number)))
    return result


def strip_hcl_comments(source):
    # Preserve quoted strings while removing HCL comments, including block comments.
    return re.sub(r'"(?:\\.|[^"\\])*"|/\*[\s\S]*?\*/|(?://|#)[^\n]*',
                  lambda m: m[0] if m[0].startswith('"') else "\n" * m[0].count("\n"), source)


def containers(ref):
    """The secret IDs infra/gcp creates: the keys of secrets.tf's secret_accessors map (the resource "this"), plus
    the literal secret_id of every other google_secret_manager_secret resource in infra/gcp/*.tf (nutrition.tf has
    one). "retired" is the map of retired secrets, never a new container. A resource whose secret_id is not a
    literal string is returned as "<resource NAME>", which no probe can confirm, so a new one fails closed."""
    path = "infra/gcp/secrets.tf"
    source = strip_hcl_comments(read_blob(tree(ref, path).get(path), path))
    blocks = re.findall(r"(?m)^[ \t]*secret_accessors\s*=\s*\{([^}]*)\}", source)
    if len(blocks) != 1:
        raise Unreadable(f"expected one readable secret_accessors map in {path}")
    rows = re.compile(rf'"({secret_id})"\s*=\s*\[[^\]]*\]\s*,?')
    if rows.sub("", blocks[0]).strip():
        raise Unreadable(f"could not read the entries of secret_accessors in {path}")
    result = set(rows.findall(blocks[0]))
    for tf, entry in tree(ref, "infra/gcp").items():
        if not re.fullmatch(r"infra/gcp/[^/]+\.tf", tf):
            continue
        text = strip_hcl_comments(read_blob(entry, tf))
        for start in re.finditer(r'resource\s+"google_secret_manager_secret"\s+"([A-Za-z0-9_-]+)"\s*\{', text):
            name = start[1]
            depth, i = 1, start.end()
            while depth and i < len(text):
                depth += {"{": 1, "}": -1}.get(text[i], 0)
                i += 1
            if name in ("this", "retired") and tf == path:
                continue
            literal = re.search(rf'(?m)^[ \t]*secret_id[ \t]*=[ \t]*"({secret_id})"[ \t]*$', text[start.end():i])
            result.add(literal[1] if literal else f"<resource {name}>")
    return result


def migrations(ref):
    pattern = re.compile(r"backend/internal/db/migrations/([0-9]{4})_[^/]*\.sql")
    return Counter(match[1] for path in tree(ref, "backend/internal/db/migrations")
                   if (match := pattern.fullmatch(path)))


def decisions(ref):
    # Numbers as integers: D0428 and D428 are the same decision.
    heading = re.compile(r"^## D([0-9]+) ", re.MULTILINE)
    index = "docs/DECISIONS.md"
    files = tree(ref, "docs/decisions")
    entry = tree(ref, index).get(index)
    # #348 keeps the legacy log next to the decision files; a tree with neither is unreadable, not empty.
    result = Counter(int(n) for n in heading.findall(read_blob(entry, index))) if entry or not files else Counter()
    for path, blob in files.items():
        match = re.fullmatch(r"docs/decisions/D([0-9]+)-[^/]*\.md", path)
        if match:
            numbers = Counter(int(n) for n in heading.findall(read_blob(blob, path)))
            # The filename and its matching heading identify one entry.
            numbers[int(match[1])] = max(1, numbers[int(match[1])])
            result.update(numbers)
    return result


@lru_cache(maxsize=None)
def merge_base(main, head):
    base = git_text("merge-base", main, head).strip()
    if not sha.fullmatch(base):
        raise Unreadable("git returned an invalid merge base")
    return base


def numbers_added(read, main, head, base, others, issues, prefix=""):
    before, proposed, current = read(base), read(head), read(main)
    added = set(proposed) - set(before)
    duplicates = {n for n in proposed if proposed[n] > 1 and before[n] < 2}
    # The other open PRs matter only when this PR adds a number: then an unreadable one fails closed.
    if issues and (added or duplicates):
        raise Unreadable(issues)
    errors = []
    for n in sorted(added | duplicates):
        if n in current:
            errors.append(f"{prefix}{n} is already on origin/main")
        if n in duplicates:
            errors.append(f"{prefix}{n} appears more than once in the PR")
    if added or duplicates:
        for pr, other_head in others.items():
            try:
                # What the other PR adds on top of main, minus what it shares with this PR: a PR stacked on this
                # one does not "hold" this PR's own numbers.
                held = (set(read(other_head)) - set(read(merge_base(main, other_head)))
                        - set(read(merge_base(head, other_head))))
            except Unreadable as error:
                errors.append(f"could not check open PR #{pr}: {error}")
                continue
            for n in sorted((added | duplicates) & held):
                errors.append(f"{prefix}{n} is held by open PR #{pr}")
    if errors:
        raise Unreadable("; ".join(errors))


def check_secrets(read, probe_secret, item, hint, label, base, head):
    added = read(head) - read(base)
    if not added:
        return label + ": none new", "", []
    errors, hints = [], []
    for value in sorted(added):
        try:
            probe_secret(value)
        except Unreadable as error:
            errors.append(f"{item(value)}: {error}")
            hints.append(hint(value))
    return label, "; ".join(errors), hints


def pin_hint(pin):
    name, n = pin
    return (f"""printf '%s' "$VALUE" | gcloud secrets versions add {name} --data-file=- --project={project}"""
            f" (only if version {n} is next), or enable version {n}")


def step(label, action, hint=""):
    try:
        action()
    except Unreadable as error:
        return label, str(error), [hint] if hint else []
    return label, "", []


def derived(main, head, others, issues):
    try:
        base = merge_base(main, head)
    except Unreadable as error:
        return [(label, str(error), []) for label in
                ("smoke consent", "secret pins", "secret containers", "migrations", "decisions")]
    try:
        on_head = policy(head)
        deployed = on_head if on_head != policy(base) else policy(main)
        smoke = step(f"smoke consent {deployed} (the deploy preflight after the merge)",
                     lambda: consent(deployed, main), consent_hint(deployed))
    except Unreadable as error:
        smoke = ("smoke consent", str(error), [])

    reports = [smoke]
    for read, probe_secret, item, hint, label in (
        (pins, lambda p: check_version(main, *p), lambda p: f"{p[0]} version {p[1]}", pin_hint, "secret pins"),
        (containers, lambda name: check_secret(main, name), str,
         lambda _: "terraform -chdir=infra/gcp plan (then the owner applies; the container must exist before the merge)",
         "secret containers"),
    ):
        try:
            reports.append(check_secrets(read, probe_secret, item, hint, label, base, head))
        except Unreadable as error:
            reports.append((label, str(error), []))
    reports.append(step("migrations", lambda: numbers_added(migrations, main, head, base, others, issues),
                        "take the number from the head architect's table and rename the file"))
    reports.append(step("decisions", lambda: numbers_added(decisions, main, head, base, others, issues, "D"),
                        "take the number from the head architect's table and update the decision"))
    return reports


def open_prs(pr):
    try:
        entries = gh_json("pr", "list", "-R", repo, "--state", "open", "--limit", "200",
                          "--json", "number,headRefOid,baseRefName")
        if not isinstance(entries, list) or not all(pr_info(entry) for entry in entries):
            raise Unreadable("gh did not return valid open PR metadata")
        if len(entries) != len({entry["number"] for entry in entries}):
            raise Unreadable("gh returned duplicate PR numbers")
    except Unreadable as error:
        stop(2, f"premerge #{pr['number']}: {error}")
    return open_heads(entries, pr)


def run(argv):
    if not 1 <= len(argv) <= 2 or not re.fullmatch(r"[0-9]+", argv[0]) or (
        len(argv) == 2 and not sha.fullmatch(argv[1])
    ):
        stop(2, "usage: scripts/premerge-check.sh <pr> [<pinned head sha>]")
    pr_number = argv[0]
    try:
        os.chdir(git_text("rev-parse", "--show-toplevel").rstrip("\n"))
        main = fetch_main()
        pr = gh_json("pr", "view", pr_number, "-R", repo, "--json", "number,state,baseRefName,headRefOid,body")
        if not pr_info(pr) or str(pr["number"]) != pr_number.lstrip("0") or not all(
            isinstance(pr.get(key), str) for key in ("state", "body")
        ):
            raise Unreadable("gh did not return the requested PR metadata")
        pr_number, head = pr["number"], pr["headRefOid"]
    except (Unreadable, OSError) as error:
        stop(2, f"premerge: {error}")

    if pr["state"] != "OPEN":
        stop(1, f"premerge #{pr_number}: PR is {pr['state']}; expected OPEN")
    if pr["baseRefName"] != "main":
        stop(1, f"premerge #{pr_number}: base is {pr['baseRefName']}; expected main")
    if len(argv) == 2 and head != argv[1]:
        stop(1, f"premerge #{pr_number}: current head {head} does not match the pinned head")

    declared_error = None
    try:
        declared = declared_steps(pr["body"])
    except Unreadable as error:
        declared = []
        declared_error = str(error)

    def evaluate(main):
        consent_results.clear()
        others, issues = open_prs(pr)
        # The PR body's own command is text from the PR: printed under its own label, never as "run:", so
        # nothing reading the log mistakes it for one of this script's instructions.
        declared_reports = [step(f"{kind} {label}", lambda: probe(kind, args, box, main), BODY + hint)
                            for kind, label, args, box, hint in declared]
        if declared_error is not None:
            declared_reports.append(("declared steps", declared_error, [declared_hint]))
        return declared_reports + derived(main, head, others, issues)

    reports = evaluate(main)
    if not any(reason for _, reason, _ in reports):
        try:
            latest = fetch_main()
            if latest != main:
                output(f"premerge #{pr_number}: main moved during the check; rerunning every check against origin/main")
                reports = evaluate(latest)
                if fetch_main() != latest:
                    stop(1, f"premerge #{pr_number}: main moved again during the check; rerun the check")
        except Unreadable as error:
            stop(2, f"premerge #{pr_number}: could not recheck origin/main: {error}")

    host = re.sub(r"^[a-z]+://", "", api_url).split("/")[0]
    output(f"premerge #{pr_number} {head} (api {host}, project {project})")
    failed = 0
    for label, reason, hints in reports:
        if reason:
            failed += 1
            output(f"  ✗ {label}: not done — {reason}")
            for hint in dict.fromkeys(hints):
                if hint.startswith(BODY):
                    output(f"      the PR body's command (not checked by this script): {hint[len(BODY):]}")
                else:
                    output(f"      run: {hint}")
        else:
            output(f"  ✓ {label}: done")
    if failed:
        stop(1, f"premerge #{pr_number}: {failed} of {len(reports)} steps not done")
    output(f"premerge #{pr_number}: all {len(reports)} steps done")


run(sys.argv[2:])
PY
python3 -I -c "$program" "$tmp" "$@"
