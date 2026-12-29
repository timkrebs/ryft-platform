"""Regression tests for the rendered, local-only staging stack."""
import copy
import os
import sys
import unittest
from pathlib import Path
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
import staging


class StagingTest(unittest.TestCase):
    def setUp(self):
        with patch.dict(os.environ, dict(COMPOSE_FILE="bad", API_KEY="sentinel",
                                         DATABASE_URL="sentinel", SENTRY_DSN="sentinel",
                                         OPENAI_API_KEY="sentinel", STAGING_OPENAI_API_KEY="sentinel",
                                         STRIX_API_KEY="sentinel", DOCKER_HOST="tcp://invalid")):
            self.stack = staging.render()
        staging.validate(self.stack)

    def test_isolation(self):
        self.assertNotIn("sentinel", str(self.stack))
        self.assertTrue(self.stack["networks"]["default"]["internal"])
        self.assertTrue(all(not s.get("ports") for s in self.stack["services"].values()))
        self.assertEqual(self.stack["services"]["postgres"]["volumes"][0]["type"], "tmpfs")
        self.assertNotEqual(self.stack["services"]["api"]["environment"]["API_KEY"],
                            staging.render()["services"]["api"]["environment"]["API_KEY"])

    def test_missing_isolation_or_sensitive_logs(self):
        for log in (b'{"samples":[{}]}', b'{"value":100,"unit":"bpm"}',
                    b'Authorization: Bearer synthetic', b'synth.ryft.local'):
            with self.assertRaises(ValueError):
                staging.check_logs(log)
        staging.check_logs(b'{"message":"ready"}')
        with self.assertRaises(ValueError):
            staging.check_smoke(b"API contract checks")

    def test_input_files_are_pinned(self):
        for field, value in (("source", str(staging.ROOT / "scripts/staging_report.py")),
                             ("target", "/suite/scripts/replacement.py"), ("read_only", False)):
            with self.subTest(field=field):
                config = copy.deepcopy(self.stack)
                config["services"]["checks"]["volumes"][0][field] = value
                with self.assertRaises(ValueError):
                    staging.validate(config)

    def test_runtime_drift(self):
        for networks, ports in [(["default", "other"], {}), (["default"], {"8080/tcp": [{}]})]:
            with self.assertRaises(ValueError):
                staging.check_network(networks, ports, "default")

    def test_reject_drift(self):
        for service, field, value in [
            ("api", "ports", [{"target": 8080}]), ("api", "privileged", True),
            ("ingest", "networks", {"outside": {}}), ("notify", "network_mode", "host"),
            ("checks", "configs", [{"source": "external-fixture"}]),
            ("postgres", "volumes", []), ("api", "volumes", [{"source": "/var/run/docker.sock"}]),
        ]:
            with self.subTest(service=service, field=field):
                config = copy.deepcopy(self.stack)
                config["services"][service][field] = value
                with self.assertRaises(ValueError):
                    staging.validate(config)
        for service, key in [("api", "DATABASE_URL"), ("notify", "SENTRY_DSN"),
                             ("ingest", "CONSENT_ENFORCE"), ("checks", "API_URL"),
                             ("checks", "STRIX_API_KEY"), ("api", "STAGING_OPENAI_API_KEY"),
                             ("api", "CONNECT_PROVIDERS"), ("ingest", "CONNECT_FAKE"),
                             ("checks", "CONNECT_SMOKE"), ("api", "OPENAI_API_KEY"), ("api", "MEAL_PHOTO_MODEL_CALLS")]:
            with self.subTest(service=service, key=key):
                config = copy.deepcopy(self.stack)
                config["services"][service]["environment"][key] = "unexpected"
                with self.assertRaises(ValueError):
                    staging.validate(config)


if __name__ == "__main__":
    unittest.main()
