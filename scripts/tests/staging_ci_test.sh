#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/../.."
python3 -I scripts/tests/staging_report_test.py
yq -o=json '.jobs' .github/workflows/ci.yml | python3 -I -c '
import json, sys
jobs = json.load(sys.stdin)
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
assert "github.event_name == "+chr(39)+"push"+chr(39) in advice["if"]
assert "github.ref == "+chr(39)+"refs/heads/main"+chr(39) in advice["if"]
assert "vars.STAGING_OPENAI" in advice["if"] and "||" not in advice["if"]
assert set(advice["needs"]) == {"staging", "test", "smoke", "vulns"}
assert str(jobs).count("secrets.STAGING_OPENAI_API_KEY") == 1
assert "secrets.STAGING_OPENAI_API_KEY" in str(advice["steps"][-1])
assert "download-artifact" not in str(advice) and "outputs." not in str(advice)
'
