#!/usr/bin/env python3
"""Summarise a `go test -json` stream: per-package time, the slowest tests, and the
output of every failed test or package (the JSON stream hides it from the log).

    go test -json ./... > test.json; python3 scripts/test_times.py test.json [top]

Writes Markdown to $GITHUB_STEP_SUMMARY when set, and plain text to stdout. Exit 0 always:
the go test step's own status decides the job.
"""
import json
import os
import sys
from collections import defaultdict


def main() -> int:
    path = sys.argv[1]
    top = int(sys.argv[2]) if len(sys.argv) > 2 else 15
    packages = {}  # package -> (action, elapsed)
    tests = []  # (elapsed, package, test, action)
    output = defaultdict(list)  # (package, test or "") -> lines
    failed = []
    with open(path, encoding="utf-8", errors="replace") as f:
        for line in f:
            line = line.strip()
            if not line.startswith("{"):
                continue
            try:
                ev = json.loads(line)
            except ValueError:
                continue
            pkg, test, action = ev.get("Package", ""), ev.get("Test", ""), ev.get("Action")
            if action == "output":
                output[(pkg, test)].append(ev.get("Output", ""))
            elif action in ("pass", "fail", "skip"):
                if test:
                    tests.append((ev.get("Elapsed", 0.0), pkg, test, action))
                    if action == "fail":
                        failed.append((pkg, test))
                else:
                    packages[pkg] = (action, ev.get("Elapsed", 0.0))
                    if action == "fail":
                        failed.append((pkg, ""))
    short = lambda p: p.split("/ryft/", 1)[-1]
    pk = sorted(((e, p, a) for p, (a, e) in packages.items()), reverse=True)
    tests.sort(reverse=True)
    # Top-level tests per package (subtests run inside their parent's time).
    count, mean = defaultdict(int), defaultdict(float)
    for e, p, t, _ in tests:
        if "/" not in t:
            count[p] += 1
            mean[p] += e
    lines = ["### go test: packages over 10 s", "",
             "| package | s | result | tests | mean s per test |", "|---|---:|---|---:|---:|"]
    lines += [f"| {short(p)} | {e:.1f} | {a} | {count[p]} | {mean[p] / max(count[p], 1):.2f} |"
              for e, p, a in pk if e >= 10]
    lines += ["", f"### go test: the {top} slowest tests", "", "| test | package | s | result |", "|---|---|---:|---|"]
    lines += [f"| {t} | {short(p)} | {e:.2f} | {a} |" for e, p, t, a in tests[:top]]
    text = "\n".join(lines) + "\n"
    print(text)
    for pkg, test in failed:
        print(f"===== FAIL {short(pkg)} {test}".rstrip())
        print("".join(output[(pkg, test)])[-20000:])
    summary = os.environ.get("GITHUB_STEP_SUMMARY")
    if summary:
        with open(summary, "a", encoding="utf-8") as f:
            f.write(text)
    return 0


if __name__ == "__main__":
    sys.exit(main())
