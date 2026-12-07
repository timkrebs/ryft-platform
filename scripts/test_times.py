#!/usr/bin/env python3
"""Summarise a `go test -json` stream (D382): per-package time and test count, the slowest
tests, and the output of every failed package and failed build (-json keeps it out of the log).

    go test -json ./... > test.json; python3 scripts/test_times.py test.json [top]

A failed package's output is all of it, in order, so a timeout's "panic: test timed out ...
running tests:" shows (the stuck test gets no fail event). Build failures come as
build-output/build-fail events keyed by ImportPath (Go 1.24+). Writes the tables as Markdown
to $GITHUB_STEP_SUMMARY when set. Exit 0 always: the go test step's status decides the job.
"""
import json
import os
import sys
from collections import defaultdict

TAIL = 30000  # characters of a failed package's output


def main() -> int:
    path = sys.argv[1]
    top = int(sys.argv[2]) if len(sys.argv) > 2 else 15
    packages = {}  # package -> (action, elapsed)
    tests = []  # (elapsed, package, test, action)
    output = defaultdict(list)  # package -> every output line, in order
    build_output = defaultdict(list)  # import path -> build output lines
    build_failed = []
    try:
        f = open(path, encoding="utf-8", errors="replace")
    except OSError as e:
        print(f"test_times: {e}")
        return 0
    with f:
        for line in f:
            line = line.strip()
            if not line.startswith("{"):
                if line:
                    print(line)  # not JSON: go's own message (e.g. a setup error)
                continue
            try:
                ev = json.loads(line)
            except ValueError:
                continue
            action = ev.get("Action")
            if action == "build-output":
                build_output[ev.get("ImportPath", "")].append(ev.get("Output", ""))
                continue
            if action == "build-fail":
                build_failed.append(ev.get("ImportPath", ""))
                continue
            pkg, test = ev.get("Package", ""), ev.get("Test", "")
            if action == "output":
                output[pkg].append(ev.get("Output", ""))
            elif action in ("pass", "fail", "skip"):
                if test:
                    tests.append((ev.get("Elapsed", 0.0), pkg, test, action))
                else:
                    packages[pkg] = (action, ev.get("Elapsed", 0.0))

    def short(p):
        return p.split("/ryft/", 1)[-1]

    # Top-level tests per package (subtests run inside their parent's time).
    count, total = defaultdict(int), defaultdict(float)
    for e, p, t, _ in tests:
        if "/" not in t:
            count[p] += 1
            total[p] += e
    pk = sorted(((e, p, a) for p, (a, e) in packages.items()), reverse=True)
    tests.sort(reverse=True)
    lines = ["### go test: packages over 10 s", "",
             "| package | s | result | tests | mean s per test |", "|---|---:|---|---:|---:|"]
    lines += [f"| {short(p)} | {e:.1f} | {a} | {count[p]} | {total[p] / max(count[p], 1):.2f} |"
              for e, p, a in pk if e >= 10]
    lines += ["", f"### go test: the {top} slowest tests", "",
              "| test | package | s | result |", "|---|---|---:|---|"]
    lines += [f"| {t} | {short(p)} | {e:.2f} | {a} |" for e, p, t, a in tests[:top]]
    failed = [p for _, p, a in pk if a == "fail"]
    if failed or build_failed:
        lines += ["", "### go test: failed", ""]
        lines += [f"- {short(p)}" for p in failed]
        lines += [f"- {short(p)} (build)" for p in build_failed]
    text = "\n".join(lines) + "\n"
    print(text)
    for p in build_failed:
        print(f"===== BUILD FAILED {short(p)}")
        print("".join(build_output[p])[-TAIL:])
    for p in failed:
        print(f"===== FAIL {short(p)} (the last {TAIL} characters of its output)")
        print("".join(output[p])[-TAIL:])
    summary = os.environ.get("GITHUB_STEP_SUMMARY")
    if summary:
        with open(summary, "a", encoding="utf-8") as s:
            s.write(text)
    return 0


if __name__ == "__main__":
    sys.exit(main())
