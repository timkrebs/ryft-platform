#!/usr/bin/env python3
"""Account flows against a real Supabase project and the deployed platform.

Two throwaway users are created and confirmed through the Supabase admin API (the
email-confirmation step itself is a manual test from the app), signed in with the
password grant, checked for isolation, and deleted through DELETE /v1/me, which must
remove their Supabase sign-in too. The first account also checks data export and
submits a feedback report. Cleanup runs for both accounts even if a check fails.
It preserves the Supabase sign-in when platform erasure needs to be retried.
Set CHECK_ACCOUNTS_PAUSE=on to wait for Enter after feedback and before account deletion.

  SUPABASE_URL=https://<ref>.supabase.co SUPABASE_ANON_KEY=<publishable> SUPABASE_SECRET_KEY=sb_secret_… \\
  API_URL=https://api.ryftlab.de INGEST_URL=https://ingest.ryftlab.de scripts/check_accounts.py
"""
import json, os, secrets, signal, string, sys, time, urllib.error, urllib.request, uuid
from datetime import datetime, timedelta, timezone

SB = os.environ["SUPABASE_URL"].rstrip("/")
ANON = os.environ["SUPABASE_ANON_KEY"]
SECRET = os.environ["SUPABASE_SECRET_KEY"]
API = os.environ.get("API_URL", "http://localhost:8082").rstrip("/")
INGEST = os.environ.get("INGEST_URL", "http://localhost:8081").rstrip("/")
DOMAIN = os.environ.get("SMOKE_EMAIL_DOMAIN", "ryftlab.de")
WORKOUT_EXPORT = "/v1/workouts?include_hidden=true"
EXPORT_PATHS = ("/v1/me", "/v1/days", WORKOUT_EXPORT, "/v1/sessions", "/v1/me/status",
                "/v1/me/nutrition-export", "/v1/me/hydration-export", "/v1/coach/decisions",
                "/v1/recovery/checkins", "/v1/me/connections/garmin/export")
AGE_EXPORT = "/v1/age"


class RequestError(Exception):
    pass


def call(method, base, path, body=None, headers=None, *, resource_id=None):
    try:
        data = json.dumps(body).encode() if body is not None else None
        url = base + path.format(id=resource_id)
        req = urllib.request.Request(url, data=data, method=method,
                                     headers={"Content-Type": "application/json", **(headers or {})})
        try:
            with urllib.request.urlopen(req, timeout=30) as r:
                status, raw = r.status, r.read()
        except urllib.error.HTTPError as e:
            with e:
                status, raw = e.code, e.read()
        return status, json.loads(raw) if raw.strip() else None
    except (OSError, ValueError):  # Includes URLError and JSONDecodeError.
        raise RequestError(f"{method} {path}: request failed") from None


def admin_headers():
    h = {"apikey": SECRET}
    if SECRET.count(".") == 2:  # legacy service_role JWT
        h["Authorization"] = f"Bearer {SECRET}"
    return h


def fail(msg):
    print(f"✗ {msg}")
    raise SystemExit(1)


def check(cond, msg):
    if not cond:
        fail(msg)


def ok(msg):
    print(f"✓ {msg}")


class User:
    def __init__(self, label):
        self.label = label
        self.email = f"ryft-smoke-{uuid.uuid4().hex[:12]}@{DOMAIN}"
        alphabet = string.ascii_letters + string.digits
        self.password = "".join(secrets.choice(alphabet) for _ in range(20)) + "7a"
        self.id = None
        self.token = None
        self.platform_row_possible = False

    def create(self):
        status, body = call("POST", SB, "/auth/v1/admin/users", {"email": self.email, "password": self.password,
                                                               "email_confirm": True}, admin_headers())
        self.id = body.get("id") if isinstance(body, dict) else None
        check(status in (200, 201) and self.id, f"admin create {self.label}: {status}")

    def sign_in(self):
        status, body = call("POST", SB, "/auth/v1/token?grant_type=password",
                            {"email": self.email, "password": self.password}, {"apikey": ANON})
        return status, body.get("access_token") if isinstance(body, dict) else None

    def api(self, method, path, body=None, base=API, *, resource_id=None):
        return call(method, base, path, body, {"Authorization": f"Bearer {self.token}"}, resource_id=resource_id)

    def get_me(self):
        # A request can create the row even if we lose its response.
        self.platform_row_possible = True
        return self.api("GET", "/v1/me")

    def erase_platform(self):
        if self.token:
            status, body = self.api("DELETE", "/v1/me")
            if status != 401 or not self.platform_row_possible:
                return status, body
        status, self.token = self.sign_in()
        if status != 200 or not self.token:
            raise RequestError("password sign-in failed")
        return self.api("DELETE", "/v1/me")


def cleanup_failed(user, step):
    print(f"✗ cleanup {user.label}: {step} failed", file=sys.stderr)
    return False


def verify_erasure(user, body, paths):
    if body.get("auth_user_deleted") is not True or body.get("apple_token_revoked") is not None:
        return False
    for path in paths:
        status, _ = user.api("GET", path)
        if status != 401:
            return False
    status, _ = user.sign_in()
    return status != 200


def cleanup(user, verify_paths):
    try:
        status, body = user.erase_platform()
    except Exception:
        return cleanup_failed(user, "platform erasure")
    erased = status == 200 and isinstance(body, dict) and body.get("status") == "deleted"
    if not erased and (status != 401 or user.platform_row_possible):
        return cleanup_failed(user, "platform erasure")

    verified = True
    if verify_paths:
        # Check what DELETE /v1/me did before the admin fallback can remove the sign-in.
        try:
            verified = erased and verify_erasure(user, body, verify_paths)
        except Exception:
            verified = False
        if not verified:
            cleanup_failed(user, "verify erasure")

    try:
        status, _ = call("DELETE", SB, "/auth/v1/admin/users/{id}", headers=admin_headers(), resource_id=user.id)
    except Exception:
        return cleanup_failed(user, "Supabase deletion")
    if status not in (200, 204, 404):
        return cleanup_failed(user, "Supabase deletion")
    return verified


iso = lambda t: t.strftime("%Y-%m-%dT%H:%M:%SZ")


def sync_one_day(u):
    """A night of sleep and a morning workout with heart rate, two days back."""
    end = datetime.now(timezone.utc).replace(hour=6, minute=0, second=0, microsecond=0) - timedelta(days=2)
    start = end - timedelta(hours=7)
    run = end + timedelta(hours=2)
    hr = [{"type": "heart_rate", "start": iso(run + timedelta(minutes=m)), "end": iso(run + timedelta(minutes=m)),
           "value": 150, "unit": "bpm", "source": "smoke"} for m in range(31)]
    hrv = [{"type": "hrv_sdnn", "start": iso(end - timedelta(hours=1)), "end": iso(end - timedelta(hours=1)),
            "value": 55, "unit": "ms", "source": "smoke"}]
    wid = str(uuid.uuid4())
    body = {"device_id": str(uuid.uuid4()), "samples": hr + hrv,
            "sleep": [{"start": iso(start), "end": iso(end), "stage": "core", "source": "smoke"}],
            "workouts": [{"id": wid, "activity": "running", "start": iso(run), "end": iso(run + timedelta(minutes=30)),
                          "source": "smoke"}]}
    status, _ = u.api("POST", "/v1/sync", body, base=INGEST)
    check(status == 200, f"sync {u.label}: {status}")
    return wid


def check_export(u, wid):
    for path in EXPORT_PATHS:
        status, body = u.api("GET", path)
        check(status == 200 and isinstance(body, (dict, list)), f"data export {path}: {status}, expected 200 JSON")
        if path == WORKOUT_EXPORT:
            check(isinstance(body, list) and any(isinstance(row, dict) and row.get("id") == wid for row in body),
                  "data export is missing A's synced workout")
    # The app records the Age history as unavailable when the account's flag is off.
    status, body = u.api("GET", AGE_EXPORT)
    check(isinstance(body, dict) and (status == 200 or (status == 404 and not body.get("code"))),
          f"data export {AGE_EXPORT}: {status}, expected 200 JSON or the flag's 404")
    ok("data export includes A's synced workout")


def main():
    users = []
    verify = False
    cleaning_up = False
    terminated = False

    def terminate(_signal, _frame):
        nonlocal terminated
        terminated = True
        # A termination request during cleanup still lets both accounts finish.
        if not cleaning_up:
            raise SystemExit(143)

    previous_sigterm = signal.signal(signal.SIGTERM, terminate)
    try:
        for label in ("A", "B"):
            user = User(label)
            users.append(user)
            user.create()
        a, b = users
        for u in (a, b):
            status, u.token = u.sign_in()
            check(status == 200 and u.token, f"password sign-in {u.label}: {status}")
        ok("two confirmed users created and signed in")

        status, me = a.get_me()
        check(status == 200 and me["id"] == a.id and me["email"] == a.email and me["provider"] == "email",
              f"/v1/me must create A's row from the token: {status}")
        ok("/v1/me created the user row (email, provider email)")

        # Beta: a new account needs a code while the gate is on (ADMIN_API_KEY makes
        # one per user), and a consent to the current policy before it may sync.
        status, cfg = a.api("GET", "/v1/config")
        check(status == 200 and isinstance(cfg, dict) and cfg.get("privacy_policy_version"),
              f"/v1/config: {status}, expected a privacy policy version")
        for u in (a, b):
            status, me_u = u.get_me()
            if not me_u.get("beta_access"):
                admin = os.environ.get("ADMIN_API_KEY", "")
                check(admin, "the beta gate is on: set ADMIN_API_KEY so the check can make invite codes")
                status, inv = call("POST", API, "/v1/admin/invites", {"note": f"check_accounts {u.label}", "max_uses": 1},
                                   {"Authorization": f"Bearer {admin}"})
                check(status == 201, f"create an invite: {status}")
                status, _ = u.api("POST", "/v1/me/invite", {"code": inv["code"]})
                check(status == 204, f"redeem {u.label}: {status}")
            status, _ = u.api("POST", "/v1/me/consent", {"policy_version": cfg["privacy_policy_version"], "app_version": "check_accounts"})
            check(status == 204, f"consent {u.label}: {status}")
        ok("beta: access (redeemed codes where the gate asked) and consent for both users")

        wid = sync_one_day(a)
        days = []
        for _ in range(60):
            status, days = a.api("GET", "/v1/days")
            if status == 200 and days:
                break
            time.sleep(1)
        check(days, "A's sync was not scored within 60 s")
        status, b_days = b.api("GET", "/v1/days")
        check(status == 200 and b_days == [], f"B must see none of A's days: {status}")
        status, _ = b.api("GET", "/v1/workouts/{id}", resource_id=wid)
        check(status == 404, f"B must not see A's workout: {status}")
        status, _ = a.api("GET", "/v1/workouts/{id}", resource_id=wid)
        check(status == 200, f"A sees its workout: {status}")
        ok(f"isolation: A has {len(days)} scored day(s) and its workout; B sees neither")

        status, _ = a.api("POST", "/v1/me/apple-authorization", {"code": "not-a-real-code"})
        check(status in (422, 501), f"apple-authorization with a bogus code: {status}")
        ok(f"apple-authorization: {status} ({'configured, Apple refused the code' if status == 422 else 'not configured'})")

        check_export(a, wid)
        status, _ = a.api("POST", "/v1/feedback", {"message": "check_accounts: throwaway feedback, resolve me"})
        check(status == 204, f"POST /v1/feedback A: {status}")
        ok("A submitted one feedback report")

        if os.environ.get("CHECK_ACCOUNTS_PAUSE") == "on":
            try:
                print("paused: check ryftlab.de/admin (Users, Flags, Feedback) and the notices email, "
                      "then press Enter to delete both accounts", file=sys.stderr)
                input()
            except (EOFError, KeyboardInterrupt):
                pass  # The accounts still need to be deleted if the operator stops waiting.

        verify = True
    except RequestError as error:
        fail(str(error))
    finally:
        cleaning_up = True
        cleaned = True
        try:
            for u in users:
                if u.id:
                    paths = ()
                    if verify:
                        paths = (*EXPORT_PATHS, AGE_EXPORT) if u.label == "A" else ("/v1/me",)
                    if not cleanup(u, paths):
                        cleaned = False
        finally:
            signal.signal(signal.SIGTERM, previous_sigterm)
        if terminated:
            raise SystemExit(143)
        if not cleaned:
            raise SystemExit(1)
    ok("DELETE /v1/me erased both accounts: 401 afterwards and no Supabase sign-in left")
    print("account flows passed")


if __name__ == "__main__":
    sys.exit(main())
