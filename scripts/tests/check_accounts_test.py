import contextlib
import importlib
import io
import json
import os
import signal
import unittest
import urllib.error
from unittest.mock import patch
from urllib.parse import urlsplit


PRIVATE = "private-fixture"
ENV = {
    "SUPABASE_URL": "https://supabase.example.invalid",
    "SUPABASE_ANON_KEY": "fake-anon",
    "SUPABASE_SECRET_KEY": "fake-admin",
    "API_URL": "https://api.example.invalid",
    "INGEST_URL": "https://ingest.example.invalid",
    "SMOKE_EMAIL_DOMAIN": "example.invalid",
    "CHECK_ACCOUNTS_PAUSE": "on",
}


def response(status, data):
    body = io.BytesIO(json.dumps(data).encode() if data is not None else b"")
    if status >= 400:
        raise urllib.error.HTTPError(ENV["API_URL"], status, PRIVATE, {}, body)
    body.status = status
    return body


class Fixture:
    def __init__(self):
        self.fail_signup = False
        self.platform_error = None
        self.expire_a_token = False
        self.auth_deleted_by_platform = True
        self.creates = []
        self.delete_calls = []
        self.platform_rows = set()
        self.deleted = set()
        self.sign_ins = set()
        self.token_requests = []

    def __call__(self, request, *, timeout):
        method, path = request.method, urlsplit(request.full_url).path
        data = json.loads(request.data) if request.data else {}
        token = request.get_header("Authorization", "").removeprefix("Bearer ")
        label = token.split("-", 1)[0]
        if (method, path) == ("POST", "/auth/v1/admin/users"):
            label = "AB"[len(self.creates)]
            self.creates.append(data["email"])
            if label == "B" and self.fail_signup:
                return response(503, {})
            self.sign_ins.add(label)
            return response(201, {"id": f"{label}-{PRIVATE}"})
        if (method, path) == ("POST", "/auth/v1/token"):
            label = "AB"[self.creates.index(data["email"])]
            self.token_requests.append(label)
            if label not in self.sign_ins:
                return response(400, {})
            return response(200, {"access_token": f"{label}-token-{self.token_requests.count(label)}"})
        if (method, path) == ("DELETE", "/v1/me"):
            self.delete_calls.append(("platform", label))
            if label == "A" and self.platform_error:
                if isinstance(self.platform_error, Exception):
                    raise self.platform_error
                return response(self.platform_error, {})
            if label == "A" and self.expire_a_token and token == "A-token-1":
                return response(401, {})
            if label not in self.platform_rows:
                return response(401, {})
            self.platform_rows.remove(label)
            self.deleted.add(label)
            if self.auth_deleted_by_platform:
                self.sign_ins.remove(label)
            return response(200, {"status": "deleted", "auth_user_deleted": self.auth_deleted_by_platform})
        if method == "DELETE" and path.startswith("/auth/v1/admin/users/"):
            label = path.rsplit("/", 1)[-1].removesuffix(f"-{PRIVATE}")
            self.delete_calls.append(("admin", label))
            exists = label in self.sign_ins
            self.sign_ins.discard(label)
            return response(200 if exists else 404, {})
        if label in self.deleted:
            return response(401, {})
        if path == "/v1/me":
            self.platform_rows.add(label)
            return response(200, {"id": f"{label}-{PRIVATE}", "email": self.creates["AB".index(label)],
                                  "provider": "email", "beta_access": True})
        if path == "/v1/config":
            return response(200, {"privacy_policy_version": "fixture"})
        if path == "/v1/days":
            return response(200, [{}] if label == "A" else [])
        if path.startswith("/v1/workouts/"):
            return response(200 if label == "A" else 404, {})
        if path == "/v1/me/apple-authorization":
            return response(501, {})
        if path in ("/v1/me/consent", "/v1/feedback"):
            return response(204, None)
        raise AssertionError(f"unmocked request: {method}")


class CheckAccountsTest(unittest.TestCase):
    def setUp(self):
        env = patch.dict(os.environ, ENV, clear=True)
        env.start()
        self.addCleanup(env.stop)
        self.script = importlib.import_module("scripts.check_accounts")
        self.fixture = Fixture()
        request = patch.object(self.script.urllib.request, "urlopen")
        self.urlopen = request.start()
        self.addCleanup(request.stop)

    def run_check(self, pause=lambda: None):
        self.urlopen.side_effect = self.fixture
        output = io.StringIO()
        with (contextlib.redirect_stdout(output), contextlib.redirect_stderr(output),
              patch("builtins.input", side_effect=pause),
              patch.object(self.script, "sync_one_day", return_value="workout"),
              patch.object(self.script, "check_export")):
            try:
                self.script.main()
            except SystemExit as error:
                code = error.code
            else:
                code = 0
        self.assertNotIn(PRIVATE, output.getvalue())
        self.assertNotIn("example.invalid", output.getvalue())
        return code, output.getvalue()

    def test_b_signup_failure_cleans_a(self):
        self.fixture.fail_signup = True
        code, _ = self.run_check()
        self.assertEqual(code, 1)
        self.assertEqual(self.fixture.delete_calls, [("platform", "A"), ("admin", "A")])
        self.assertEqual(self.fixture.sign_ins, set())

    def test_a_platform_failure_keeps_a_sign_in_and_cleans_b(self):
        for error in (TimeoutError(PRIVATE), 503, 401):
            with self.subTest(error=type(error).__name__ if isinstance(error, Exception) else error):
                self.fixture = Fixture()
                self.fixture.platform_error = error
                code, output = self.run_check()
                self.assertEqual(code, 1)
                self.assertIn("cleanup A: platform erasure", output)
                a_attempts = [("platform", "A")] * (2 if error == 401 else 1)
                self.assertEqual(self.fixture.delete_calls, [*a_attempts, ("platform", "B"), ("admin", "B")])
                self.assertEqual(self.fixture.sign_ins, {"A"})
                self.assertEqual(self.fixture.platform_rows, {"A"})

    def test_expired_platform_token_is_refreshed(self):
        self.fixture.expire_a_token = True
        code, _ = self.run_check()
        self.assertEqual(code, 0)
        self.assertEqual(self.fixture.delete_calls, [("platform", "A"), ("platform", "A"), ("admin", "A"),
                                                     ("platform", "B"), ("admin", "B")])
        self.assertEqual(self.fixture.platform_rows, set())
        self.assertEqual(self.fixture.sign_ins, set())

    def test_sigterm_while_paused_cleans_both_accounts(self):
        code, output = self.run_check(lambda: signal.raise_signal(signal.SIGTERM))
        self.assertEqual(code, 143)
        self.assertIn("paused:", output)
        self.assertEqual(self.fixture.delete_calls, [("platform", "A"), ("admin", "A"),
                                                     ("platform", "B"), ("admin", "B")])
        self.assertEqual(self.fixture.platform_rows, set())
        self.assertEqual(self.fixture.sign_ins, set())

    def test_complete_run_checks_erasure_and_cleans_both_accounts(self):
        code, output = self.run_check()
        self.assertEqual(code, 0)
        self.assertIn("account flows passed", output)
        self.assertEqual(self.fixture.platform_rows, set())
        self.assertEqual(self.fixture.sign_ins, set())

    def test_supabase_fallback_runs_after_confirmed_erasure(self):
        self.fixture.auth_deleted_by_platform = False
        code, output = self.run_check()
        self.assertEqual(code, 1)
        self.assertIn("cleanup A: verify erasure", output)
        self.assertEqual(self.fixture.delete_calls, [("platform", "A"), ("admin", "A"),
                                                     ("platform", "B"), ("admin", "B")])
        self.assertEqual(self.fixture.sign_ins, set())

    def test_call_failures_only_name_method_and_path_template(self):
        for base, result in (
            (PRIVATE, None),
            (ENV["API_URL"], urllib.error.URLError(PRIVATE)),
            (ENV["API_URL"], OSError(PRIVATE)),
            (ENV["API_URL"], io.BytesIO(PRIVATE.encode())),
        ):
            with self.subTest(base=base, error=type(result)):
                if isinstance(result, io.BytesIO):
                    result.status = 200
                kwargs = {"side_effect": result} if isinstance(result, Exception) else {"return_value": result}
                with patch.object(self.script.urllib.request, "urlopen", **kwargs):
                    with self.assertRaisesRegex(self.script.RequestError, r"^GET /v1/workouts/\{id\}: request failed$") as exc:
                        self.script.call("GET", base, "/v1/workouts/{id}", resource_id=PRIVATE)
                    self.assertIsNone(exc.exception.__cause__)


if __name__ == "__main__":
    unittest.main()
