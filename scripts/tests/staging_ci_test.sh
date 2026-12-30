#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/../.."
python3 -I scripts/tests/staging_report_test.py
yq -o=json '.' .github/workflows/ci.yml | python3 -I -c '
import json, sys
workflow = json.load(sys.stdin)
jobs = workflow["jobs"]
inputs = workflow["on"]["workflow_dispatch"]["inputs"]
assert inputs["advice_selftest"]["default"] is False
assert inputs["advice_selftest"]["type"] == "boolean"
stage = jobs["staging"]
gate = jobs["ci-ok"]
advice = jobs["staging-advice"]
assert advice["environment"] == {"name": "staging-advice", "deployment": False}
assert advice["permissions"] == {"contents":"read"}
assert advice["steps"][0]["with"]["persist-credentials"] is False
assert advice["steps"][0]["with"]["sparse-checkout"] == "scripts/staging_report.py"
assert "staging" in gate["needs"] and "staging-advice" not in gate["needs"]
assert "needs.staging.result" in str(gate["steps"])
assert "if" not in stage and stage["runs-on"] == "ubuntu-latest"
assert "secrets." not in str(stage) and "environment" not in stage
assert "python3 -I scripts/staging.py test" in str(stage["steps"])
assert "continue-on-error" not in str(stage)
q = chr(39)
expected = (f"${{{{ !cancelled() && github.ref == {q}refs/heads/main{q} && vars.STAGING_OPENAI == {q}on{q} "
            f"&& ((github.event_name == {q}push{q} && failure() && contains(needs.*.result, {q}failure{q})) "
            f"|| (github.event_name == {q}workflow_dispatch{q} && inputs.advice_selftest)) }}}}")
assert " ".join(advice["if"].split()) == expected
assert advice["steps"][-1]["env"]["SELF_TEST"] == "${{ github.event_name == "+q+"workflow_dispatch"+q+" }}"
assert set(advice["needs"]) == {"staging", "test", "smoke", "vulns"}
assert str(jobs).count("secrets.STAGING_OPENAI_API_KEY") == 1
assert "secrets.STAGING_OPENAI_API_KEY" in str(advice["steps"][-1])
assert "download-artifact" not in str(advice) and "outputs." not in str(advice)
'
