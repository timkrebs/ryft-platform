#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/../.."

# Isolated mode omits the repo root, which the test needs to import scripts.check_accounts.
python3 -I - scripts/tests/check_accounts_test.py <<'PY'
import os
import sys
import unittest

sys.path.insert(0, os.getcwd())
unittest.main(module=None)
PY
