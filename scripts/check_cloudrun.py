#!/usr/bin/env python3
"""What deploy/run must hold before deploy.yml may apply it (CI's manifests job, make cloudrun-check).

  python3 -I scripts/check_cloudrun.py [--dir deploy/run] [--gates infra/gcp/gates.auto.tfvars]
      [--base-config <the PR base's config.env>]     (make cloudrun-check CLOUDRUN_BASE=<path>; CI on a PR)

It lints the committed config.env (FILL_ME_IN may be left; a wrong shape fails), then renders every
template with fake values of the right shape and fake digests (scripts/cloudrun_render.py, the
renderer deploy.yml uses), parses the result with yq (mikefarah v4) and asserts, per file:
  - design §3's limits: request timeout, concurrency, memory, max instances, 1 vCPU, min instances 0,
    request-based billing (cpu-throttling true) and startup CPU boost; the migrate job's 600 s, 512 MiB,
    one task and no retry (maxRetries 0: a retry is a second failed owner login, and failed logins
    feed Supavisor's circuit breaker);
  - ingress internal on scoring and notify; the service account
    ryft-<svc>@ryftlab-prod.iam.gserviceaccount.com; one port, h2c 8080; the startup and the liveness
    probe both on /health/live, the startup probe within 30 s (an instance must start while the
    database is down, so its tick logs result error; /health/ready is the uptime checks' target);
    all traffic to the latest revision;
  - api's revision template labels are exactly ryft-meal-patch: d285 (D285: deploy.yml's record step reads the
    label from the serving api revision, and refuses a commit that writes the meal portion labels while an api
    without it serves); no other service has template labels;
  - api's and ingest's ingress against the gate edge in infra/gcp/gates.auto.tfvars (D242): all, or
    internal-and-cloud-load-balancing only while edge is live or locked (before that api. and ingest.
    reach Cloud Run through the domain mappings, which that ingress refuses), and locked only with
    it (the mappings are gone, and run.app must not take what Cloud Armor never saw);
  - XFF_TRUSTED_HOPS other than 1 only with ingress internal-and-cloud-load-balancing on api and ingest
    (D240: behind the load balancer; with ingress all a client reaches run.app and writes that entry),
    and that ingress only with a count other than 1 (D242: at 1 the edge limit would key every request
    on the load balancer's own address, one bucket for every client);
  - App Attest (D245, D247): APP_ATTEST other than off only while api and ingest both pin
    APP_ATTEST_TOKEN_KEYS (the ring, app-attest-token-key) by version, since both refuse to start in warn
    or on without it; and, given --base-config, never on while the base is off (or has no APP_ATTEST
    line, the services' default off): off -> warn -> on (D238's order, checked since D245). Without
    --base-config the order rule is skipped with a note (a push to main, a local run);
  - direct connections (D257, design §9): CONNECT_PROVIDERS (from config.env) in api and ingest, equal in
    both, never fake; CONNECT_GARMIN_USER_CAP (config.env) and CONNECT_CALLBACK_BASE (https://api.ryftlab.de)
    in api; garmin in CONNECT_PROVIDERS only with api pinning the client id, secret and five endpoints
    by version (D456), optional basic or form token authentication and a cap of 1 to 1000; the
    fake provider's CONNECT_FAKE* never in a template or config.env (compose only); the consent cutoff
    CONNECT_MIN_POLICY_VERSION (D259, config.env) in ingest only, empty or a calendar date not after
    PRIVACY_POLICY_VERSION, never in api (api's start and confirm require the policy in force);
    CONNECT_GARMIN_PUSH_TYPES in ingest only, with both link notices for data and privacy 2026-12-23
    or later for daily summaries and activities (D452–D453); CONNECT_GARMIN_APPLY (D468 step 3) in ingest
    only, on or off, read from config.env; CONNECT_GARMIN_SLEEP_RESPIRATION (D471) and CONNECT_GARMIN_SLEEP_OXYGEN
    (D472) likewise in ingest only, on or off, read from config.env, and either on only with CONNECT_GARMIN_APPLY=on;
  - the re-delivery of older nights (docs/work/2026-12-28-garmin-backfill), api only: each of its five pins (two
    URL templates, three limits) present exactly while config.env names its version, at that number; the three
    limit pins all or none; a URL template pin only with all three limits and with its type in ingest's
    CONNECT_GARMIN_PUSH_TYPES (sleep: sleeps, hrv: hrv); any pin only while garmin is served with a user cap of 1
    (pilot only); none of it in ingest, scoring, notify or migrate. The values are secrets: the api checks them;
  - the minimum app build (D469): APP_MIN_BUILD_SOFT and APP_MIN_BUILD_HARD from config.env in api and ingest
    only, each empty or a build (digits and up to three dots, at most 24 characters), and with both set the
    hard not above the soft (the soft hint covers every build the hard refuses);
  - optional waitlist rows (D450) in api only: all four pins only while collecting or launching,
    the public TestFlight link only while launching (docs/WAITLIST-DEPLOY.md);
  - the env exactly as ticket-b.md's tables (names and the values the renderer builds; api may add the
    pin of posthog-project-key, D231; api and ingest may add the ring's pin and carry BETA_GATE, D238,
    XFF_TRUSTED_HOPS, D240, APP_ATTEST and APP_ATTEST_EXEMPT_USERS, D245, from config.env), every
    secret pinned by a version number (never latest), each secret only in the services of the accessor
    table, and migrate's DB_PASSWORD_<SVC> pin equal to PGPASSWORD's in <svc>.yaml (design §4);
  - P5 (design §5.1): none of AUTH_MODE=apikey, ALLOW_INSECURE_APIKEY_AUTH, API_KEY, USER_ID,
    ALLOW_INSECURE_PUSH or PORT anywhere;
  - keys only from an allowlist (no envFrom, command, args, volumes, extra annotations such as
    default-url-disabled or invoker-iam-disabled), no anchors or aliases (as yq parses them: an `&`
    or `*` inside a value or a comment is text), merge keys or duplicate keys.
Exit 0 clean, 1 a finding, 2 it cannot run (no yq, no python3 renderer). The fake values are built
here at run time; none of them is a credential.
"""
import argparse
import datetime
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
RENDER = ROOT / "scripts/cloudrun_render.py"
SERVICES = ("api", "ingest", "scoring", "notify")
FILES = SERVICES + ("migrate",)
PROJECT = "ryftlab-prod"
REGISTRY = f"europe-west1-docker.pkg.dev/{PROJECT}/ryft"
EXPECT = {  # design §3; api's and ingest's ingress follows the gate edge (check_edge_ingress, D242)
    "api": dict(timeout=60, concurrency=40, memory="512Mi", max_scale="3"),
    "ingest": dict(timeout=120, concurrency=4, memory="1Gi", max_scale="2"),
    "scoring": dict(timeout=300, concurrency=4, memory="512Mi", max_scale="1", ingress="internal"),
    "notify": dict(timeout=60, concurrency=10, memory="512Mi", max_scale="1", ingress="internal"),
}
MIGRATE = dict(timeout=600, memory="512Mi")
# Plain env per file: the fixed values; None means "the renderer's value" (compared below).
SHARED = {"GCP_PROJECT": PROJECT, "PUBSUB_ENDPOINT": "https://europe-west1-pubsub.googleapis.com",
          "PUSH_AUDIENCE": None, "PUSH_SA_EMAIL": f"ryft-push@{PROJECT}.iam.gserviceaccount.com",
          "PUSH_SA_ID": None, "LOG_LEVEL": None, "DATABASE_URL": None,
          "SENTRY_ENVIRONMENT": None, "SENTRY_TEST_EVENT": None, "SENTRY_TRACES_SAMPLE_RATE": None}
# BETA_GATE (D238), XFF_TRUSTED_HOPS (D240) and App Attest's pair (D245, D247) are the rows ticket-b.md's
# tables lack, all from config.env, all in the two public services only: the beta gate's mode, the proxies the edge limit trusts (scoring and notify are internal and run
# no edge limit), and App Attest's mode and exempt accounts (only the app's requests carry a token).
# The minimum app build (D469) likewise: both rows from config.env in api and ingest only (the two services that
# read X-RYFT-App-Build), each empty or a build, hard never above soft (check_min_build).
MIN_SOFT, MIN_HARD = "APP_MIN_BUILD_SOFT", "APP_MIN_BUILD_HARD"
PUBLIC = {"AUTH_MODE": "supabase", "SUPABASE_PROJECT_REF": None, "PRIVACY_POLICY_VERSION": None,
          "PRIVACY_POLICY_URL": "https://ryftlab.de/privacy", "BETA_GATE": None, "XFF_TRUSTED_HOPS": None,
          "APP_ATTEST": None, "APP_ATTEST_EXEMPT_USERS": None, MIN_SOFT: None, MIN_HARD: None}
# X-RYFT-App-Build's form (D247; internal/config/appbuild.go ValidBuild): digits and up to three dots, 24 at most.
BUILD = re.compile(r"[0-9]+(?:\.[0-9]+){0,3}")
BUILD_MAX = 24
# The only ingress under which a hop count other than 1 may run: then Cloud Run takes requests from the
# load balancer alone, which appends the entry a second hop trusts.
LB_INGRESS = "internal-and-cloud-load-balancing"
# The gate edge (D242, infra/gcp/variables.tf): its values, its default when the line is absent, and the
# phases in which api. and ingest. resolve to the load balancer, the only ones that allow LB_INGRESS.
GATES = ROOT / "infra/gcp/gates.auto.tfvars"
EDGE_PHASES = ("off", "built", "live", "locked")
EDGE_LIVE = ("live", "locked")
EDGE_LINE = re.compile(r'\s*edge\s*=\s*"([^"]*)"\s*(?:(?:#|//).*)?')
# The production smoke's identity (D286), api and ingest only, all four or none: a Google ID token of ryft-smoke
# is mapped to SMOKE_USER_ID. The email and the audience are fixed here and in the templates; the two ids come
# from config.env (SMOKE_USER_ID, and SMOKE_SA_ID as SMOKE_OIDC_SA_ID). check_smoke compares the pair and keeps
# the rows out of every other template.
SMOKE_ENV = {"SMOKE_OIDC_SA_EMAIL": f"ryft-smoke@{PROJECT}.iam.gserviceaccount.com", "SMOKE_OIDC_SA_ID": None,
             "SMOKE_OIDC_AUDIENCE": "ryft-smoke", "SMOKE_USER_ID": None}
SMOKE_SERVICES = ("api", "ingest")
# Direct connections (D257, design §9): the providers served, one config.env line for both public services
# (check_connect compares the rendered pair as well), and in api the Garmin cap and the redirect URI's base.
PREVIEW = "CONNECT_GARMIN_PREVIEW"
CONNECT_PUBLIC = {"CONNECT_PROVIDERS": None, PREVIEW: None}
# The consent cutoff (D259): ingest only (the hook and the consumer); api's start and confirm keep requiring
# consent to the policy in force, so api never reads it (check_cutoff names it there).
CUTOFF_ENV = "CONNECT_MIN_POLICY_VERSION"
PUSH_TYPES = "CONNECT_GARMIN_PUSH_TYPES"
# D468 step 3: ingest only, on or off, read from config.env (check_connect, and the template row below).
APPLY = "CONNECT_GARMIN_APPLY"
# D471/D472: the overnight breathing and oxygen samples, like APPLY, and either on only with APPLY on.
SLEEP_SAMPLES = ("CONNECT_GARMIN_SLEEP_RESPIRATION", "CONNECT_GARMIN_SLEEP_OXYGEN")
CONNECT_INGEST = {CUTOFF_ENV: None, PUSH_TYPES: None, APPLY: None, **{k: None for k in SLEEP_SAMPLES}}
CALLBACK_BASE = "https://api.ryftlab.de"
# The owner-run re-delivery of older nights, api only (check_backfill): five optional pins, two URL templates and
# three limits, each rendered from its config.env version (empty: no row). The values are the owner's, from his
# agreement, in Secret Manager only, so no value is checked here: the api refuses an out-of-range limit at start.
# env -> (secret, config.env version key).
BACKFILL_NAMES = ("SLEEP_URL", "HRV_URL", "MAX_DAYS", "MAX_AGE_DAYS", "SPACING")
BACKFILL_PINS = {f"CONNECT_GARMIN_BACKFILL_{n}": ("connect-garmin-backfill-" + n.lower().replace("_", "-"),
                                                  f"CONNECT_GARMIN_BACKFILL_{n}_VERSION") for n in BACKFILL_NAMES}
BACKFILL_LIMITS = tuple(f"CONNECT_GARMIN_BACKFILL_{n}" for n in ("MAX_DAYS", "MAX_AGE_DAYS", "SPACING"))
# The URL templates: env -> (type, the push route ingest must take for it).
BACKFILL_URLS = {"CONNECT_GARMIN_BACKFILL_SLEEP_URL": ("sleep", "sleeps"), "CONNECT_GARMIN_BACKFILL_HRV_URL": ("hrv", "hrv")}
BACKFILL_SECRETS = {env: secret for env, (secret, _) in BACKFILL_PINS.items()}
BACKFILL_VERSIONS = tuple(version for _, version in BACKFILL_PINS.values())
# The renderer's slots that expand to a whole list item (or nothing): Sentry's and the re-delivery's five.
SLOTS = ("SENTRY_SECRET_ENV", *(f"CONNECT_GARMIN_BACKFILL_{n}_ENV" for n in BACKFILL_NAMES))
CONNECT_API = {"CONNECT_GARMIN_USER_CAP": None, "CONNECT_CALLBACK_BASE": CALLBACK_BASE}
# Only api serves meal-photo recognition (D384). Its plain settings come from config.env.
MEAL_PHOTO_ENV = {"MEAL_PHOTO_PROVIDER": None, "MEAL_PHOTO_MODEL": None,
                  "MEAL_PHOTO_MODEL_CALLS": None, "MEAL_PHOTO_MONTHLY_CEILING_USD": None,
                  "MEAL_PHOTO_PRICE_INPUT_USD_PER_MTOK": None, "MEAL_PHOTO_PRICE_OUTPUT_USD_PER_MTOK": None}
PLAIN = {
    "api": {**SHARED, **PUBLIC, **SMOKE_ENV, **CONNECT_PUBLIC, **CONNECT_API, **MEAL_PHOTO_ENV, "ADMIN_WEB_ORIGINS": "https://ryftlab.de",
            "APPLE_TEAM_ID": "M77SKHKG63", "APPLE_KEY_ID": None, "APPLE_CLIENT_ID": "dev.timkrebs.ryft",
            "PLUS_SANDBOX": None, "PLUS_SANDBOX_SCHEMA": "testers", "PLUS_PRODUCT_IDS": None, "PLUS_RETIRED_PRODUCT_IDS": None},
    "ingest": {**SHARED, **PUBLIC, **SMOKE_ENV, **CONNECT_PUBLIC, **CONNECT_INGEST},
    "scoring": {**SHARED, "PRIVACY_POLICY_VERSION": None},
    "notify": {**SHARED, "PRIVACY_POLICY_VERSION": None, "APNS_TOPIC": "dev.timkrebs.ryft", "APNS_KEY_ID": None, "APNS_TEAM_ID": "M77SKHKG63"},
    "migrate": {"DATABASE_URL": None, "LOG_LEVEL": None},
}
# Secret env per file: env name -> Secret Manager secret (ticket-b.md → Secrets). OTLP_TOKEN went with
# Grafana Cloud (D236): no file pins otlp-token any more.
ANTHROPIC_SECRET = "anthropic-api-key"
SECRET_ENV = {
    "api": {"PGPASSWORD": "db-password-api", "SUPABASE_SERVICE_ROLE_KEY": "supabase-secret-key",
            "ADMIN_API_KEY": "admin-api-key", "APPLE_KEY_P8": "apple-key-p8", "DATA_ENCRYPTION_KEY": "data-key",
            "ANTHROPIC_API_KEY": ANTHROPIC_SECRET},
    "ingest": {"PGPASSWORD": "db-password-ingest"},
    "scoring": {"PGPASSWORD": "db-password-scoring"},
    "notify": {"PGPASSWORD": "db-password-notify", "APNS_KEY_P8": "apns-key-p8"},
    "migrate": {"PGPASSWORD": "db-password-owner", **{f"DB_PASSWORD_{s.upper()}": f"db-password-{s}" for s in SERVICES}},
}
# Secret env a file may hold or leave out (env name -> secret), checked like the rest when present.
# POSTHOG_PROJECT_KEY (D231): without it api serves analytics null. Its pin comes once the secret has a
# version, because a revision that reads a missing version does not start and the deploy goes red.
# APP_ATTEST_TOKEN_KEYS (D245, D247), the token ring: api signs and verifies, ingest verifies. Optional
# under APP_ATTEST=off (without it the routes answer 501), required under warn and on (check_app_attest).
RING_ENV, RING = "APP_ATTEST_TOKEN_KEYS", "app-attest-token-key"
RING_SERVICES = ("api", "ingest")
# D456: only api may pin these credentials and endpoints, and only while garmin is served (check_connect).
GARMIN_SECRETS = {"CONNECT_GARMIN_CLIENT_ID": "connect-garmin-client-id",
                  "CONNECT_GARMIN_CLIENT_SECRET": "connect-garmin-client-secret",
                  "CONNECT_GARMIN_AUTHORIZE_URL": "connect-garmin-authorize-url",
                  "CONNECT_GARMIN_TOKEN_URL": "connect-garmin-token-url",
                  "CONNECT_GARMIN_USER_ID_URL": "connect-garmin-user-id-url",
                  "CONNECT_GARMIN_PERMISSIONS_URL": "connect-garmin-permissions-url",
                  "CONNECT_GARMIN_REGISTRATION_URL": "connect-garmin-registration-url"}
PUSH_SEGMENT = "CONNECT_GARMIN_PUSH_SEGMENT"
PUSH_PREVIOUS = PUSH_SEGMENT + "_PREVIOUS"
PUSH_CIDRS = "CONNECT_GARMIN_PUSH_CIDRS"
PUSH_SECRETS = {PUSH_SEGMENT: "connect-garmin-push-segment", PUSH_PREVIOUS: "connect-garmin-push-segment",
                PUSH_CIDRS: "connect-garmin-push-cidrs"}
APPSTORE_KEY_ENV, APPSTORE_SECRET = "APPSTORE_KEY_P8", "appstore-key-p8"
APPSTORE_IDS = ("APPSTORE_ISSUER_ID", "APPSTORE_KEY_ID")
WAITLIST_SECRETS = {"WAITLIST_TENANT_ID": "waitlist-tenant-id", "WAITLIST_CLIENT_ID": "waitlist-client-id",
                    "WAITLIST_CLIENT_SECRET": "waitlist-client-secret",
                    "WAITLIST_SENDER_OBJECT_ID": "waitlist-sender-object-id"}
WAITLIST_MODE, WAITLIST_URL = "WAITLIST_MODE", "WAITLIST_TESTFLIGHT_URL"
# Same full match as cmd/api/waitlist.go and internal/waitlistmail/client.go.
TESTFLIGHT = re.compile(r"https://testflight\.apple\.com/join/[A-Za-z0-9]{1,64}")
OPTIONAL_SECRET_ENV = {"api": {**WAITLIST_SECRETS, "POSTHOG_PROJECT_KEY": "posthog-project-key", RING_ENV: RING,
                               **GARMIN_SECRETS, **BACKFILL_SECRETS, APPSTORE_KEY_ENV: APPSTORE_SECRET},
                       "ingest": {RING_ENV: RING, **PUSH_SECRETS}}
# D388: only the serving services can read the dedicated server DSN.
SENTRY_ENV, SENTRY_SECRET = "SENTRY_DSN", "sentry-dsn-server"
for service in SERVICES:
    OPTIONAL_SECRET_ENV.setdefault(service, {})[SENTRY_ENV] = SENTRY_SECRET
# Optional plain values must be non-empty. check_waitlist further restricts D450.
GARMIN_TOKEN_AUTH = "CONNECT_GARMIN_TOKEN_AUTH"
# APPSTORE_BUNDLE_ID is not here on purpose: on Cloud Run the api uses its default, dev.timkrebs.ryft, the
# bundle Apple's signed data must name (D363), so no template can point verification at another app.
OPTIONAL_PLAIN = {"api": (GARMIN_TOKEN_AUTH, *APPSTORE_IDS, "PLUS_SUBSCRIPTION_GROUP_ID", "PLUS_FEATURES",
                          WAITLIST_MODE, WAITLIST_URL)}
# The fake provider's env (CONNECT_FAKE, CONNECT_FAKE_USER_CAP, CONNECT_FAKE_PUSH_SECRET): compose only.
FAKE_RE = re.compile(r"CONNECT_FAKE(?:_[A-Z0-9_]*)?")
# The only service accounts that can access each secret (ticket-b.md, the accessor table; infra/gcp/secrets.tf).
# otlp-token stays until its own removal PR (docs/OPERATIONS.md → GCP, step 11.6): unread, still bound.
ACCESSORS = {**{f"db-password-{s}": {s, "migrate"} for s in SERVICES}, "db-password-owner": {"migrate"},
             "supabase-secret-key": {"api"}, "admin-api-key": {"api"}, "apple-key-p8": {"api"},
             "apns-key-p8": {"notify"}, "data-key": {"api"}, "otlp-token": set(SERVICES),
             "posthog-project-key": {"api"}, RING: set(RING_SERVICES), APPSTORE_SECRET: {"api"},
             ANTHROPIC_SECRET: {"api"}, SENTRY_SECRET: set(SERVICES),
             **{secret: {"ingest"} for secret in PUSH_SECRETS.values()},
             **{secret: {"api"} for secret in (*GARMIN_SECRETS.values(), *BACKFILL_SECRETS.values(),
                                               *WAITLIST_SECRETS.values())}}
P5 = ("ALLOW_INSECURE_APIKEY_AUTH", "API_KEY", "USER_ID", "ALLOW_INSECURE_PUSH", "PORT")
P5_RE = re.compile(r"(?<![A-Za-z0-9_])(" + "|".join(P5) + r")(?![A-Za-z0-9_])")
VERSION = re.compile(r"[1-9][0-9]*")
# D285: api's revisions carry this label; deploy.yml's record step reads it from the serving revision.
MEAL_PATCH_LABELS = {"ryft-meal-patch": "d285"}
SVC_ANN = {"autoscaling.knative.dev/minScale", "autoscaling.knative.dev/maxScale",
           "run.googleapis.com/cpu-throttling", "run.googleapis.com/startup-cpu-boost"}
PROBE_KEYS = {"httpGet", "initialDelaySeconds", "periodSeconds", "timeoutSeconds", "failureThreshold"}
# The startup probe reads /health/live and gives up after this many seconds: a process that does not
# listen by then will not, and every failed start is billed (min instances 0 starts one per request).
STARTUP_BUDGET = 30

errs = []
# The plain env of each rendered file, as check_env read it (check_connect compares api's and ingest's).
plains = {}


def fail(where, msg):
    errs.append(f"{where}: {msg}")


def keys_exactly(where, obj, want, optional=()):
    if not isinstance(obj, dict):
        fail(where, f"is not a mapping ({type(obj).__name__})")
        return False
    extra = sorted(set(obj) - set(want) - set(optional))
    missing = sorted(set(want) - set(obj))
    if extra:
        fail(where, f"keys not allowed here: {', '.join(extra)} (scripts/check_cloudrun.py holds the allowlist)")
    if missing:
        fail(where, f"missing: {', '.join(missing)}")
    return not extra and not missing


def fakes(committed):
    """A config.env with every value replaced by a fake of the right shape (built here, at run time)."""
    digits = "".join(str(i % 10) for i in range(1, 22))
    v = {"GCP_PROJECT_NUMBER": digits[:12], "PUSH_SA_ID": digits, "SUPABASE_PROJECT_REF": "q" * 20,
         "SUPABASE_POOLER_HOST": "aws-0-eu-central-1.pooler.supabase.com", "APPLE_KEY_ID": "A" * 10,
         "APNS_KEY_ID": "N" * 10, "LOG_LEVEL": "info",
         "SENTRY_ENVIRONMENT": "test-eu", "SENTRY_TRACES_SAMPLE_RATE": "0.5",
         # The smoke identity (D286): fakes of the right shape, apart from every other id, so a swapped row differs.
         "SMOKE_USER_ID": "00000000-0000-4000-8000-0000000000a5", "SMOKE_SA_ID": digits[::-1]}
    m = re.search(r"^PRIVACY_POLICY_VERSION=(.*)$", committed, re.M)
    v["PRIVACY_POLICY_VERSION"] = m.group(1) if m else "2026-01-01"
    # Keep the activation, version and optional label to check the settings in use.
    for name in ("SENTRY_ENABLED", "SENTRY_DSN_VERSION", "SENTRY_TEST_EVENT"):
        v[name] = re.search(rf"^{name}=(.*)$", committed, re.M).group(1)
    # The committed gate mode (the lint before this has checked its shape), so the render is what deploys.
    m = re.search(r"^BETA_GATE=(.*)$", committed, re.M)
    v["BETA_GATE"] = m.group(1) if m else "off"
    # The committed hop count likewise: check_service compares it with the ingress.
    m = re.search(r"^XFF_TRUSTED_HOPS=(.*)$", committed, re.M)
    v["XFF_TRUSTED_HOPS"] = m.group(1) if m else "1"
    # App Attest's mode and exempt accounts likewise: check_app_attest reads the mode, and a test
    # account's id is no secret (D245).
    m = re.search(r"^APP_ATTEST=(.*)$", committed, re.M)
    v["APP_ATTEST"] = m.group(1) if m else "off"
    m = re.search(r"^APP_ATTEST_EXEMPT_USERS=(.*)$", committed, re.M)
    v["APP_ATTEST_EXEMPT_USERS"] = m.group(1) if m else ""
    # The minimum build's pair likewise (D469): check_min_build compares hard with soft, and a build is no secret.
    for name in (MIN_SOFT, MIN_HARD):
        m = re.search(rf"^{name}=(.*)$", committed, re.M)
        v[name] = m.group(1) if m else ""
    # The connection switch and the cap likewise: check_connect reads both, and neither is a secret.
    m = re.search(r"^CONNECT_PROVIDERS=(.*)$", committed, re.M)
    v["CONNECT_PROVIDERS"] = m.group(1) if m else ""
    m = re.search(rf"^{PREVIEW}=(.*)$", committed, re.M)
    v[PREVIEW] = m.group(1) if m else ""
    m = re.search(r"^CONNECT_GARMIN_USER_CAP=(.*)$", committed, re.M)
    v["CONNECT_GARMIN_USER_CAP"] = m.group(1) if m else "0"
    m = re.search(rf"^{PUSH_TYPES}=(.*)$", committed, re.M)
    v[PUSH_TYPES] = m.group(1) if m else ""
    m = re.search(rf"^{APPLY}=(.*)$", committed, re.M)
    v[APPLY] = m.group(1) if m else ""
    for name in SLEEP_SAMPLES:
        m = re.search(rf"^{name}=(.*)$", committed, re.M)
        v[name] = m.group(1) if m else ""
    # The consent cutoff likewise (D259): check_cutoff compares it with the policy version, no secret.
    m = re.search(rf"^{CUTOFF_ENV}=(.*)$", committed, re.M)
    v[CUTOFF_ENV] = m.group(1) if m else ""
    # The re-delivery's versions likewise: check_backfill reads them, and a version number is no secret.
    for name in BACKFILL_VERSIONS:
        m = re.search(rf"^{name}=(.*)$", committed, re.M)
        v[name] = m.group(1) if m else ""
    for name in ("PLUS_SANDBOX", "PLUS_SANDBOX_CUTOVER", "PLUS_PRODUCT_IDS", "PLUS_RETIRED_PRODUCT_IDS"):
        matches = re.findall(rf"^{name}=(.*)$", committed, re.M)
        if name == "PLUS_SANDBOX" and matches not in (["allowlist"], ["beta"]):
            fail("config.env", "PLUS_SANDBOX must be allowlist or beta")
        v[name] = matches[0] if matches else ""
    for name in MEAL_PHOTO_ENV:
        v[name] = re.search(rf"^{name}=(.*)$", committed, re.M).group(1)
    return v


def base_mode(path):
    """APP_ATTEST in the PR base's config.env: off when the line is absent (the services' default, and
    every base before D247); None after a finding (the order cannot be judged, so the check fails)."""
    try:
        text = Path(path).read_text(encoding="utf-8")
    except OSError as e:
        fail(f"--base-config {path}", f"cannot read it ({e.strerror}): the APP_ATTEST order (D245) is judged against it")
        return None
    modes = re.findall(r"^APP_ATTEST=(.*?)\r?$", text, re.M)
    if len(modes) > 1:
        fail(f"--base-config {path}", "APP_ATTEST is set more than once there: the order (D245) cannot be judged")
        return None
    return modes[0] if modes else "off"


def check_app_attest(mode, pins, base):
    """D245, D247: warn and on only with the ring pinned in api and ingest (they refuse to start without
    it), and never off -> on against the PR's base (D238's order, a rule since D245)."""
    if mode != "off":
        for s in RING_SERVICES:
            if s in pins and RING_ENV not in pins[s]:
                fail(f"{s}.yaml", f"APP_ATTEST={mode} without {RING_ENV} pinned ({RING}, by version number): {s} "
                     f"refuses to start in warn or on without the ring (D245), so the deploy goes red; pin it in "
                     f"{' and '.join(f'{x}.yaml' for x in RING_SERVICES)} in the same PR")
    # One version in both: api signs with the version's first line, ingest verifies with its own lines, so a
    # pin ahead in api would make every sync's token unknown to ingest (D245's rotation moves both pins).
    ring = {s: pins[s][RING_ENV][1] for s in RING_SERVICES if s in pins and RING_ENV in pins[s]}
    if len(set(ring.values())) > 1:
        fail("api.yaml / ingest.yaml", f"{RING} is pinned at {ring.get('api')} in api.yaml and at {ring.get('ingest')} "
             "in ingest.yaml: pin the same version in both, in one commit (a rotation adds the new key as a line of "
             "a new version, D245)")
    elif len(ring) == 1:
        (only,) = ring
        fail(f"{only}.yaml", f"{RING_ENV} is pinned in {only}.yaml only: pin it in api.yaml and ingest.yaml together "
             "(api signs, ingest verifies, D245)")
    if base is not None and mode == "on" and base not in ("warn", "on"):
        fail("config.env", f"APP_ATTEST=on with the base at {base!r}: off -> warn -> on, never straight to on "
             "(D238/D245); this PR sets warn, and on follows after warn's stop rule (docs/OPERATIONS.md -> GCP -> "
             "App Attest)")


def provider_ids(v):
    """CONNECT_PROVIDERS as config reads it (internal/config/connect.go): split on commas, each item stripped,
    sorted; empty items dropped here (config refuses them, the renderer's shape too). None stays None."""
    return None if v is None else tuple(sorted(p.strip() for p in v.split(",") if p.strip()))


def check_connect(cfg, pins):
    """D257, design §9: api and ingest serve the same providers, never the fake, and garmin only with its
    seven secrets pinned in api and a cap of 1 to 1000 (D451, D456).
    Every comparison is on provider_ids, so "garmin, fake" names fake and " garmin " equals "garmin" (P2-9)."""
    raw = {s: plains[s].get("CONNECT_PROVIDERS") for s in ("api", "ingest") if s in plains}
    served = {s: provider_ids(v) for s, v in raw.items()}
    if len(served) == 2 and served["api"] != served["ingest"]:
        fail("api.yaml / ingest.yaml", f"CONNECT_PROVIDERS is {raw['api']!r} in api.yaml and {raw['ingest']!r} in "
             "ingest.yaml: equal in both (api connects what ingest takes pushes for); both read config.env's one line")
    for s, ids in served.items():
        if ids is not None and "fake" in ids:
            fail(f"{s}.yaml", "CONNECT_PROVIDERS names fake: the fake provider is compose only (CONNECT_FAKE=on, which "
                 "the services refuse on Cloud Run, D257)")
    if cfg.get(PREVIEW) not in ("on", "off"):
        fail("config.env", f"{PREVIEW} must be on or off")
    elif cfg[PREVIEW] == "on":
        if "garmin" not in provider_ids(cfg["CONNECT_PROVIDERS"]):
            fail("config.env", f"{PREVIEW}=on requires garmin in CONNECT_PROVIDERS")
        if cfg.get("CONNECT_GARMIN_USER_CAP") != "1":
            fail("config.env", f"{PREVIEW}=on requires CONNECT_GARMIN_USER_CAP=1")
        model = (ROOT / "backend/internal/model/account.go").read_text(encoding="utf-8")
        lists = re.findall(r'(\w+ConnectionPolicyVersions)\s*=\s*"([^"]*)"', model)
        if not lists:
            fail("account.go", "cannot verify the direct connection naming lists for the preview")
        if any(cfg.get("PRIVACY_POLICY_VERSION") in versions.split() for _, versions in lists):
            fail("config.env", f"policy names direct connections, the publication PR must set {PREVIEW}=off")
    # D468 step 3: on or off only (unknown is off in ingest, but never committed); check_env keeps it in ingest alone.
    if cfg.get(APPLY) not in ("on", "off"):
        fail("config.env", f"{APPLY} must be on or off")
    # D471/D472: ingest reads either switch as off unless APPLY is on; never commit one that cannot take effect.
    for name in SLEEP_SAMPLES:
        if cfg.get(name) not in ("on", "off"):
            fail("config.env", f"{name} must be on or off")
        elif cfg[name] == "on" and cfg.get(APPLY) != "on":
            fail("config.env", f"{name}=on requires {APPLY}=on (D471, D472)")
    # D453: validate even while dark. check_env requires the same plain value in ingest alone.
    raw_types = cfg.get(PUSH_TYPES, "")
    routes = raw_types.split(",") if raw_types else []
    names = set(routes)
    notices = {"deregistrations", "permissions"}
    extended = {"dailies", "activities"}
    if names - notices - extended - {"sleeps", "hrv"}:
        fail("config.env", f"{PUSH_TYPES} names an unknown route")
    if len(names) != len(routes):
        fail("config.env", f"{PUSH_TYPES} names a route twice")
    if names - notices and not notices <= names:
        fail("config.env", f"{PUSH_TYPES} requires both link notices with data")
    if names & extended and cfg.get("PRIVACY_POLICY_VERSION", "") < "2026-12-23":
        fail("config.env", f"{PUSH_TYPES} requires PRIVACY_POLICY_VERSION=2026-12-23 or later for dailies or activities")
    receiver = pins.get("ingest", {})
    if PUSH_SEGMENT not in receiver:
        print("Garmin receiver is dark")
        if PUSH_PREVIOUS in receiver or PUSH_CIDRS in receiver:
            fail("ingest.yaml", "Garmin receiver requires CONNECT_GARMIN_PUSH_SEGMENT")
    else:
        if not names:
            fail("ingest.yaml", f"Garmin receiver requires {PUSH_TYPES}")
        if "garmin" not in (served.get("ingest") or ()):
            fail("ingest.yaml", "Garmin receiver requires garmin in CONNECT_PROVIDERS")
        if PUSH_CIDRS not in receiver:
            fail("ingest.yaml", "Garmin receiver requires CONNECT_GARMIN_PUSH_CIDRS")
        # PREVIOUS is absent in steady state. check_env validates each secret name and pin.
        if PUSH_PREVIOUS in receiver:
            old, current = receiver[PUSH_PREVIOUS][1], receiver[PUSH_SEGMENT][1]
            if all(isinstance(v, str) and VERSION.fullmatch(v) for v in (old, current)):
                if (len(old), old) >= (len(current), current):
                    fail("ingest.yaml", f"{PUSH_PREVIOUS} must be lower than {PUSH_SEGMENT}")
    if "api" not in plains:
        return
    api = plains["api"]
    configured_cap = cfg.get("CONNECT_GARMIN_USER_CAP")
    if configured_cap is None:
        fail("config.env", "CONNECT_GARMIN_USER_CAP is missing")
        return
    cap = api.get("CONNECT_GARMIN_USER_CAP", configured_cap)
    if "garmin" not in provider_ids(cfg["CONNECT_PROVIDERS"]):
        for key in (GARMIN_TOKEN_AUTH, *GARMIN_SECRETS):
            if key in api or key in pins.get("api", {}):
                fail("api.yaml", f"{key} must be absent while garmin is off")
        if cap != "0":
            fail("config.env", "CONNECT_GARMIN_USER_CAP must be 0 while garmin is off")
        return
    for key, secret in GARMIN_SECRETS.items():
        if key not in pins.get("api", {}):
            fail("api.yaml", f"garmin in CONNECT_PROVIDERS without {key} pinned ({secret}, by version number, D456)")
    if GARMIN_TOKEN_AUTH in api and api[GARMIN_TOKEN_AUTH] not in ("basic", "form"):
        fail("api.yaml", f"{GARMIN_TOKEN_AUTH} must be basic or form")
    if not isinstance(cap, str) or not cap.isdigit() or not 1 <= int(cap) <= 1000:
        fail("config.env", f"garmin in CONNECT_PROVIDERS with CONNECT_GARMIN_USER_CAP={cap}: a cap above 0 and at most 1000 (D451)")


def check_backfill(cfg, pins):
    """The owner-run re-delivery of older nights, as rendered: api only; each of its five pins exactly while
    config.env names its version, at that number (a pin to a version that does not exist keeps the revision from
    starting); the three limit pins all or none (the route needs all three); a URL template pin only with all three
    limits (a template without limits only ever answers not configured) and with its type in ingest's push routes
    (else its deliveries are refused at ingest); any pin only for the pilot: garmin served, a user cap of 1. The
    values are secrets and never seen here: the api refuses an out-of-range limit at start."""
    for s in sorted(set(plains) | set(pins)):
        if s == "api":
            continue
        for n in BACKFILL_PINS:
            if n in plains.get(s, {}) or n in pins.get(s, {}):
                fail(f"{s}.yaml", f"{n} is set: the re-delivery runs in the api alone (it holds the tokens)")
    if "api" not in plains:
        return
    mine = pins.get("api", {})
    for n in BACKFILL_PINS:
        if n in plains["api"]:
            fail("api.yaml", f"{n} is a plain value: it is the owner's, a Secret Manager pin only")
    routes = set(filter(None, plains.get("ingest", {}).get(PUSH_TYPES, cfg.get(PUSH_TYPES, "")).split(",")))
    pinned = []
    for env, (secret, version) in BACKFILL_PINS.items():
        want, pin = cfg.get(version, ""), mine.get(env)
        if pin is None:
            if want:
                fail("api.yaml", f"{env} is missing with {version}={want}: the renderer writes its pin ({secret}) from "
                     f"config.env, keep the ${{{env}_ENV}} slot in api.yaml")
            continue
        pinned.append(env)
        if not want:
            fail("api.yaml", f"{env} must be absent while {version} is empty (no version of {secret} yet: a pin to a "
                 "missing version keeps the revision from starting); set the version in config.env")
        elif pin[1] != want:
            fail("api.yaml", f"{env} pins version {pin[1]!r}, want {version}={want!r}")
    limits = [n for n in BACKFILL_LIMITS if n in pinned]
    if limits and len(limits) != len(BACKFILL_LIMITS):
        fail("api.yaml", f"the re-delivery limits are pinned in part ({', '.join(limits)}): all three or none "
             "(the route refuses unless every limit is set)")
    for env, (kind, route) in BACKFILL_URLS.items():
        if env not in pinned:
            continue
        if len(limits) != len(BACKFILL_LIMITS):
            fail("api.yaml", f"{env} is pinned without all three limit pins ({', '.join(BACKFILL_LIMITS)}): a template "
                 "without limits only ever answers not configured")
        if route not in routes:
            fail("api.yaml", f"{env} is pinned without {route} in ingest's {PUSH_TYPES}: the re-delivered {kind} "
                 "would be refused at ingest; add the route in the same PR")
    if pinned:
        if "garmin" not in (provider_ids(cfg.get("CONNECT_PROVIDERS", "")) or ()):
            fail("api.yaml", f"{', '.join(pinned)} pinned while garmin is not in CONNECT_PROVIDERS: the re-delivery "
                 "is for the pilot account only")
        if cfg.get("CONNECT_GARMIN_USER_CAP") != "1":
            fail("api.yaml", f"{', '.join(pinned)} pinned with CONNECT_GARMIN_USER_CAP="
                 f"{cfg.get('CONNECT_GARMIN_USER_CAP')}: the re-delivery is pilot only, CONNECT_GARMIN_USER_CAP=1")


def check_waitlist(pins, yq, template, tmp):
    """D450: optional literal api rows. No credentials in a cleanup-only revision."""
    where = "api.yaml env"
    plain, secrets = plains.get("api", {}), pins.get("api", {})
    mode = plain.get(WAITLIST_MODE, "off")
    if mode not in ("off", "cleanup", "collect", "launch"):
        fail(where, "WAITLIST_MODE must be off, cleanup, collect or launch")
    if mode in ("collect", "launch"):
        for key in WAITLIST_SECRETS:
            if key not in secrets:
                fail(where, f"WAITLIST_MODE={mode} requires {key}")
    elif WAITLIST_SECRETS.keys() & secrets.keys():
        fail(where, "waitlist secret pins must be absent outside collect and launch")
    if mode == "launch":
        url = plain.get(WAITLIST_URL)
        if not isinstance(url, str) or not TESTFLIGHT.fullmatch(url):
            fail(where, "launch requires WAITLIST_TESTFLIGHT_URL with a public TestFlight join code")
    elif WAITLIST_URL in plain:
        fail(where, "WAITLIST_TESTFLIGHT_URL must be absent outside launch")

    # The normal render uses fake numeric IDs that could pass as version numbers.
    # Mask substitutions and check that every waitlist row survives unchanged.
    if WAITLIST_MODE in plain and not errs:
        masked = Path(tmp) / "literal-api.yaml"
        # Only the standalone slots (SLOTS) can expand to an entire list item.
        source = re.sub(r"(?m)^[ \t]*\$\{(?:" + "|".join(SLOTS) + r")\}[ \t]*$", "", template.read_text(encoding="utf-8"))
        masked.write_text(re.sub(r"\$\{[A-Z0-9_]+\}", "PLACEHOLDER", source), encoding="utf-8")
        rows = '[.spec.template.spec.containers[0].env[] | select(.name | test("^WAITLIST_"))]'
        if yq_json(yq, rows, masked) != yq_json(yq, rows, Path(tmp) / "out/api.yaml"):
            fail(where, "waitlist rows must be literal in api.yaml, without placeholders")


def check_smoke():
    """D286: the smoke identity as rendered: all four env rows in api and ingest, equal in both (the fixed email
    and audience, config.env's two ids), and in no other template (check_env holds the values)."""
    for s in SMOKE_SERVICES:
        for n in SMOKE_ENV:
            if s in plains and n not in plains[s]:
                fail(f"{s}.yaml", f"{n} is missing: the smoke identity is all four of {', '.join(SMOKE_ENV)} in api and "
                     "ingest (a service with some of them refuses to start, D286)")
    for n in SMOKE_ENV:
        vals = {s: plains[s].get(n) for s in SMOKE_SERVICES if s in plains}
        if len(set(vals.values())) > 1:
            fail("api.yaml / ingest.yaml", f"{n} is {vals.get('api')!r} in api.yaml and {vals.get('ingest')!r} in "
                 "ingest.yaml: equal in both (one smoke account for the two services)")
    for s, env in sorted(plains.items()):
        if s in SMOKE_SERVICES:
            continue
        for n in SMOKE_ENV:
            if n in env:
                fail(f"{s}.yaml", f"{n} is set: the smoke identity belongs to api and ingest only (D286)")


def check_cutoff():
    """D259: the consent cutoff as rendered, in ingest only: empty (the policy in force) or a calendar date not
    after ingest's PRIVACY_POLICY_VERSION (ISO dates compare as strings); never in api."""
    if CUTOFF_ENV in plains.get("api", {}):
        fail("api.yaml", f"{CUTOFF_ENV} is set: ingest only (D259); api's start and confirm keep requiring consent "
             "to the policy in force (PRIVACY_POLICY_VERSION)")
    ingest = plains.get("ingest", {})
    cut, pol = ingest.get(CUTOFF_ENV), ingest.get("PRIVACY_POLICY_VERSION", "")
    if not cut:
        return
    try:
        ok = re.fullmatch(r"[0-9]{4}-[0-9]{2}-[0-9]{2}", cut) and datetime.date.fromisoformat(cut)
    except ValueError:
        ok = False
    if not ok:
        fail("ingest.yaml", f"{CUTOFF_ENV}={cut!r}: empty, or a YYYY-MM-DD calendar date (D259)")
    elif cut > pol:
        fail("ingest.yaml", f"{CUTOFF_ENV}={cut} is after PRIVACY_POLICY_VERSION={pol}: the cutoff is the oldest "
             "consent version still accepted, never a later one (D259)")


def edge_phase(path):
    """The gate edge as committed (D242): variables.tf's default, off, when no line sets it; None after a finding."""
    try:
        text = path.read_text(encoding="utf-8")
    except OSError as e:
        fail(str(path), f"cannot read it ({e.strerror}): api's and ingest's ingress follows its gate edge (D242)")
        return None
    lines = [(n, line) for n, line in enumerate(text.split("\n"), 1) if re.match(r"\s*edge\s*=", line)]
    if not lines:
        return "off"
    if len(lines) > 1:
        fail(path.name, f"edge is set on lines {', '.join(str(n) for n, _ in lines)}: once (Terraform refuses a second)")
        return None
    n, line = lines[0]
    m = EDGE_LINE.fullmatch(line)
    if not m or m.group(1) not in EDGE_PHASES:
        fail(f"{path.name}:{n}", f"{line.strip()!r}: edge must be one of {', '.join(EDGE_PHASES)}, quoted (D242)")
        return None
    return m.group(1)


def check_edge_ingress(w, ingress, hops, edge):
    """api's and ingest's ingress against the hop count (D240) and the gate edge (D242)."""
    if ingress not in ("all", LB_INGRESS):
        fail(w, f"ingress {ingress!r}, want 'all' or {LB_INGRESS!r} behind the load balancer (design §3, D242)")
        return
    if hops != "1" and ingress != LB_INGRESS:
        fail(w, f"XFF_TRUSTED_HOPS={hops} with ingress {ingress!r}: a count above 1 trusts the load balancer's "
                f"entry, so it needs ingress {LB_INGRESS!r} (D240); with any other a client reaches run.app "
                "directly and writes the entry the edge limit would take")
    if ingress == LB_INGRESS:
        if edge not in EDGE_LIVE:
            fail(w, f"ingress {LB_INGRESS!r} with edge = {edge!r}: only once api. and ingest. resolve to the load "
                    "balancer (edge live or locked, D242); until then they reach Cloud Run through the domain "
                    "mappings, which this ingress refuses")
        if hops == "1":
            fail(w, f"ingress {LB_INGRESS!r} with XFF_TRUSTED_HOPS=1: behind the load balancer the last entry is its "
                    "own address, so the edge limit would put every client into one bucket (D242); set 2 in the same PR")
    elif edge == "locked":
        fail(w, f"ingress {ingress!r} with edge = 'locked': the domain mappings are gone, and run.app would still take "
                f"requests that never passed Cloud Armor; ingress {LB_INGRESS!r} (the deploy PR, runbook GCP 16.6) "
                "comes before locked (D242)")


def jsons(raw, dups):
    """Every JSON value yq printed (one per YAML document); a key twice in one object goes to dups."""
    def pairs(ps):
        d = {}
        for k, val in ps:
            if k in d:
                dups.append(k)
            d[k] = val
        return d
    dec = json.JSONDecoder(object_pairs_hook=pairs)
    i, out = 0, []
    while i < len(raw):
        if raw[i].isspace():
            i += 1
            continue
        obj, i = dec.raw_decode(raw, i)
        out.append(obj)
    return out


def yq_json(yq, expr, path):
    r = subprocess.run([yq, "-o=json", "-I=0", expr, str(path)], capture_output=True, text=True)
    if r.returncode != 0:
        fail(path.name, f"yq cannot parse it: {r.stderr.strip()}")
        return None
    dups = []
    try:
        out = jsons(r.stdout, dups)
    except json.JSONDecodeError as e:
        fail(path.name, f"yq printed no JSON ({e})")
        return None
    for k in dups:
        fail(path.name, f"the key {k!r} appears twice in one mapping (gcloud keeps one of them)")
    return out


def yq_print(yq, expr, path):
    """yq's YAML print of the document after expr, comments included; None when yq fails."""
    r = subprocess.run([yq, "-o=yaml", expr, str(path)], capture_output=True, text=True)
    return r.stdout if r.returncode == 0 else None


def anchor_names(yq, path):
    """The anchors yq parsed (`anchor` is a node's own, "" for none), for the message only."""
    r = subprocess.run([yq, "-o=json", "-I=0", '[... | select(anchor != "") | anchor] | unique', str(path)],
                       capture_output=True, text=True)
    try:
        names = json.loads(r.stdout) if r.returncode == 0 else []
    except json.JSONDecodeError:
        return []
    return [n for n in names if isinstance(n, str)] if isinstance(names, list) else []


def load(yq, path):
    """One YAML document as JSON, refusing anchors, aliases, merge keys, custom tags and duplicates."""
    docs = yq_json(yq, ".", path)
    if docs is None:
        return None
    if len(docs) != 1:
        fail(path.name, f"{len(docs)} YAML documents: exactly one")
        return None
    # `...` visits the keys too: a merge key (`<<`, tag !!merge) is a key, and `..` would miss it.
    tags = yq_json(yq, "[... | tag] | unique", path) or [[]]
    bad = sorted({t for t in tags[0] if t not in ("!!map", "!!seq", "!!str", "!!int", "!!bool", "!!null")})
    if bad:
        fail(path.name, f"YAML tags not allowed: {', '.join(bad)} (merge keys, binary and custom tags)")
    # Anchors and aliases are events of the YAML parser, not characters: the `&` of DATABASE_URL's query
    # string, or `*.run.app` in a quoted value or a comment, is text. explode() replaces every alias with
    # what it names, resolves merge keys and drops every anchor, and touches nothing else, so a document
    # without any prints the same before and after it. (yq's `alias` is no test: on a scalar it returns
    # the scalar's value, so `alias != ""` held for every template. An alias without its anchor does not
    # parse at all: yq_json above has reported it.)
    as_read, exploded = yq_print(yq, ".", path), yq_print(yq, "explode(.)", path)
    if as_read is None or exploded is None or as_read != exploded:
        names = anchor_names(yq, path)
        fail(path.name, "anchors and aliases are not allowed (gcloud and yq may read them differently)"
             + (f": {', '.join('&' + n for n in names)}" if names else ""))
    return docs[0]


def build_cmp(a, b):
    """internal/config/appbuild.go CompareBuild: component by component as whole numbers, a missing one 0."""
    xs, ys = [int(p) for p in a.split(".")], [int(p) for p in b.split(".")]
    n = max(len(xs), len(ys))
    xs, ys = xs + [0] * (n - len(xs)), ys + [0] * (n - len(ys))
    return (xs > ys) - (xs < ys)


def check_min_build():
    """D469: the minimum build as rendered in api and ingest (check_env keeps the rows out of every other file and
    equal to config.env's): each empty or a build in X-RYFT-App-Build's form, and with both set the hard not above
    the soft, so the soft hint covers every build the hard refuses."""
    for s in ("api", "ingest"):
        env = plains.get(s)
        if env is None:
            continue
        ok = {}
        for n in (MIN_SOFT, MIN_HARD):
            v = env.get(n, "")
            if v and not (len(v) <= BUILD_MAX and BUILD.fullmatch(v)):
                fail(f"{s}.yaml", f"{n}={v!r}: empty, or a build of digits and up to three dots, at most {BUILD_MAX} "
                     "characters (X-RYFT-App-Build's form, D469)")
            elif v:
                ok[n] = v
        if len(ok) == 2 and build_cmp(ok[MIN_HARD], ok[MIN_SOFT]) > 0:
            fail(f"{s}.yaml", f"{MIN_HARD}={ok[MIN_HARD]} is above {MIN_SOFT}={ok[MIN_SOFT]}: the hard minimum is never "
                 "above the soft one, so every build the hard refuses was shown the soft hint first (D469)")


def check_env(name, env, want_plain, cfg):
    """The env list: names unique, plain values exact, secrets by number. Returns {env: (secret, version)}."""
    where = f"{name}.yaml env"
    if not isinstance(env, list):
        fail(where, "is not a list")
        return {}
    seen, plain, secrets = set(), {}, {}
    for e in env:
        if not isinstance(e, dict) or not isinstance(e.get("name"), str):
            fail(where, f"an entry without a name: {e!r}")
            continue
        n = e["name"]
        if n in seen:
            fail(where, f"{n} is set twice (Cloud Run keeps one, which one is not ours to guess)")
        seen.add(n)
        if P5_RE.fullmatch(n):
            fail(where, f"{n} is never set on Cloud Run (P5, design §5.1; PORT is Cloud Run's own)")
        if FAKE_RE.fullmatch(n):
            fail(where, f"{n} is never set on Cloud Run: the fake provider is compose only (D257, design §9)")
        if "value" in e and "valueFrom" not in e and set(e) == {"name", "value"}:
            if not isinstance(e["value"], str):
                fail(where, f"{n}: the value must be a string, not {type(e['value']).__name__}")
            plain[n] = e["value"]
        elif set(e) == {"name", "valueFrom"} and isinstance(e["valueFrom"], dict) and set(e["valueFrom"]) == {"secretKeyRef"}:
            ref = e["valueFrom"]["secretKeyRef"]
            if not keys_exactly(f"{where} {n} secretKeyRef", ref, ("name", "key")):
                continue
            ver = ref["key"]
            if not isinstance(ver, str) or not VERSION.fullmatch(ver):
                fail(where, f"{n} pins {ref['name']} at {ver!r}: a version number, never latest (design §4)")
            secrets[n] = (ref["name"], ver)
        else:
            fail(where, f"{n}: only {{name, value}} or {{name, valueFrom: {{secretKeyRef: {{name, key}}}}}}")
    if plain.get("AUTH_MODE", "supabase") != "supabase":
        fail(where, f"AUTH_MODE={plain['AUTH_MODE']}: on Cloud Run only supabase (P5)")
    plains[name] = plain
    may_plain = OPTIONAL_PLAIN.get(name, ())
    for n in sorted(set(plain) - set(want_plain) - set(may_plain)):
        if not FAKE_RE.fullmatch(n):
            fail(where, f"{n} is not in ticket-b.md's env table for {name}")
    for n in may_plain:
        if n in plain and not plain[n]:
            fail(where, f"{n} is empty: set it or leave the row out")
    for n in sorted(set(want_plain) - set(plain)):
        fail(where, f"{n} is missing (ticket-b.md's env table)")
    for n, want in want_plain.items():
        if n in plain:
            exp = want if want is not None else cfg[n]
            # The provider list compares as config reads it (provider_ids, P2-9); every other value exactly.
            same = provider_ids(plain[n]) == provider_ids(exp) if n == "CONNECT_PROVIDERS" else plain[n] == exp
            if not same:
                fail(where, f"{n}={plain[n]!r}, want {exp!r}")
    want_sec, may_sec = SECRET_ENV[name], OPTIONAL_SECRET_ENV.get(name, {})
    known = {**may_sec, **want_sec}
    for n in sorted(set(secrets) - set(known)):
        fail(where, f"{n} from {secrets[n][0]} is not in ticket-b.md's secret table for {name}")
    for n in sorted(set(want_sec) - set(secrets)):
        fail(where, f"{n} (secret {want_sec[n]}) is missing")
    for n, (sec, _) in secrets.items():
        if n in known and sec != known[n]:
            fail(where, f"{n} reads secret {sec}, want {known[n]}")
        if name not in ACCESSORS.get(sec, set()):
            fail(where, f"{name} reads {sec}, which only {', '.join(sorted(ACCESSORS.get(sec, set()))) or 'nobody'} can access")
    if name in SERVICES:
        pin = secrets.get(SENTRY_ENV)
        if cfg["SENTRY_ENABLED"] == "on":
            if pin is None:
                fail(where, f"{SENTRY_ENV} is missing with SENTRY_ENABLED=on")
            elif pin[1] != cfg["SENTRY_DSN_VERSION"]:
                fail(where, f"{SENTRY_ENV} pins version {pin[1]!r}, want SENTRY_DSN_VERSION={cfg['SENTRY_DSN_VERSION']!r}")
        elif pin is not None:
            fail(where, f"{SENTRY_ENV} must be absent with SENTRY_ENABLED=off")
    if name == "api":
        key_set = APPSTORE_KEY_ENV in secrets
        ids = [bool(plain.get(k)) for k in APPSTORE_IDS]
        if any(ids + [key_set]) and not all(ids + [key_set]):
            fail(where, "the App Store key pin and both App Store IDs must be set together")
    return secrets


def check_probe(where, probe, path, startup):
    if not keys_exactly(where, probe, ("httpGet", "periodSeconds", "timeoutSeconds", "failureThreshold"),
                        optional=("initialDelaySeconds",)):
        return
    hg = probe["httpGet"]
    if not isinstance(hg, dict) or hg.get("path") != path or hg.get("port", 8080) != 8080 or set(hg) - {"path", "port"}:
        fail(where, f"httpGet must be {{path: {path}, port: 8080}}, is {hg!r}")
    nums = {k: probe.get(k, 0) for k in PROBE_KEYS - {"httpGet"}}
    if not all(type(x) is int and x >= 0 for x in nums.values()):
        fail(where, "the timings must be whole seconds")
    elif nums["timeoutSeconds"] < 1 or nums["timeoutSeconds"] > nums["periodSeconds"] or nums["failureThreshold"] < 1:
        fail(where, "1 <= timeoutSeconds <= periodSeconds, failureThreshold >= 1")
    elif startup and nums["initialDelaySeconds"] + nums["periodSeconds"] * nums["failureThreshold"] > STARTUP_BUDGET:
        # Cloud Run's own limit is 240 s; ours is the short budget of a probe that waits only for the port.
        fail(where, f"initialDelaySeconds + periodSeconds * failureThreshold must stay <= {STARTUP_BUDGET} "
                    "(the startup probe waits for /health/live only; each failed start is billed)")


def check_service(name, doc, cfg, digest, edge):
    e = EXPECT[name]
    w = f"{name}.yaml"
    if not keys_exactly(w, doc, ("apiVersion", "kind", "metadata", "spec")):
        return {}
    if doc["apiVersion"] != "serving.knative.dev/v1" or doc["kind"] != "Service":
        fail(w, "must be a serving.knative.dev/v1 Service")
    md = doc["metadata"]
    if keys_exactly(f"{w} metadata", md, ("name", "annotations")):
        if md["name"] != name:
            fail(w, f"metadata.name is {md['name']!r}, want {name!r} (the file's name)")
        if keys_exactly(f"{w} metadata.annotations", md["annotations"], ("run.googleapis.com/ingress",)):
            ingress = md["annotations"]["run.googleapis.com/ingress"]
            if "XFF_TRUSTED_HOPS" in PLAIN[name]:
                check_edge_ingress(w, ingress, cfg.get("XFF_TRUSTED_HOPS", "1"), edge)
            elif ingress != e["ingress"]:
                fail(w, f"ingress {ingress!r}, want {e['ingress']!r}")
    spec = doc["spec"]
    if not keys_exactly(f"{w} spec", spec, ("template", "traffic")):
        return {}
    if spec["traffic"] != [{"percent": 100, "latestRevision": True}]:
        fail(w, "traffic must be [{percent: 100, latestRevision: true}] (a deploy ends a rollback's pin)")
    t = spec["template"]
    if not keys_exactly(f"{w} template", t, ("metadata", "spec")):
        return {}
    # D285: api's revision template carries the label deploy.yml reads from the serving revision (the floor of the
    # meal portion labels); no other service has template labels.
    tm_keys = ("annotations", "labels") if name == "api" else ("annotations",)
    if name == "api" and isinstance(t.get("metadata"), dict) and "labels" in t["metadata"] and \
            t["metadata"]["labels"] != MEAL_PATCH_LABELS:
        fail(w, f"template.metadata.labels must be exactly {MEAL_PATCH_LABELS!r} (D285: deploy.yml's floor reads it from the "
                f"serving api revision), is {t['metadata'].get('labels')!r}")
    if keys_exactly(f"{w} template.metadata", t["metadata"], tm_keys) and \
            keys_exactly(f"{w} template annotations", t["metadata"]["annotations"], SVC_ANN):
        ann = t["metadata"]["annotations"]
        want = {"autoscaling.knative.dev/minScale": "0", "autoscaling.knative.dev/maxScale": e["max_scale"],
                "run.googleapis.com/cpu-throttling": "true", "run.googleapis.com/startup-cpu-boost": "true"}
        for k, v in want.items():
            if ann[k] != v:
                fail(w, f"{k}: {ann[k]!r}, want {v!r} (design §3)")
    s = t["spec"]
    if not keys_exactly(f"{w} template.spec", s, ("serviceAccountName", "containerConcurrency", "timeoutSeconds", "containers")):
        return {}
    if s["serviceAccountName"] != f"ryft-{name}@{PROJECT}.iam.gserviceaccount.com":
        fail(w, f"runs as {s['serviceAccountName']!r}, want ryft-{name}@{PROJECT}.iam.gserviceaccount.com")
    if s["containerConcurrency"] != e["concurrency"]:
        fail(w, f"concurrency {s['containerConcurrency']!r}, want {e['concurrency']} (design §3)")
    if s["timeoutSeconds"] != e["timeout"]:
        fail(w, f"request timeout {s['timeoutSeconds']!r}, want {e['timeout']} (design §3)")
    cs = s["containers"]
    if not isinstance(cs, list) or len(cs) != 1:
        fail(w, "exactly one container")
        return {}
    c = cs[0]
    if not keys_exactly(f"{w} container", c, ("name", "image", "ports", "resources", "startupProbe", "livenessProbe", "env")):
        return {}
    if c["name"] != name:
        fail(w, f"the container is named {c['name']!r}, want {name!r}")
    if c["image"] != f"{REGISTRY}/{name}@{digest}":
        fail(w, f"image {c['image']!r}: want {REGISTRY}/{name}@<digest> (deployed by digest)")
    if c["ports"] != [{"name": "h2c", "containerPort": 8080}]:
        fail(w, f"ports must be exactly [{{name: h2c, containerPort: 8080}}], are {c['ports']!r}")
    if c["resources"] != {"limits": {"cpu": "1", "memory": e["memory"]}}:
        fail(w, f"resources {c['resources']!r}, want limits cpu \"1\", memory {e['memory']} (design §3)")
    check_probe(f"{w} startupProbe", c["startupProbe"], "/health/live", True)
    check_probe(f"{w} livenessProbe", c["livenessProbe"], "/health/live", False)
    return check_env(name, c["env"], PLAIN[name], cfg)


def check_migrate(doc, cfg, digest):
    w = "migrate.yaml"
    if not keys_exactly(w, doc, ("apiVersion", "kind", "metadata", "spec")):
        return {}
    if doc["apiVersion"] != "run.googleapis.com/v1" or doc["kind"] != "Job":
        fail(w, "must be a run.googleapis.com/v1 Job")
    if doc["metadata"] != {"name": "migrate"}:
        fail(w, "metadata must be exactly {name: migrate}")
    try:
        ex = doc["spec"]["template"]["spec"]
        task = ex["template"]["spec"]
    except (KeyError, TypeError):
        fail(w, "spec.template.spec.template.spec is missing")
        return {}
    if not keys_exactly(f"{w} spec", doc["spec"], ("template",)) or \
            not keys_exactly(f"{w} spec.template", doc["spec"]["template"], ("spec",)):
        return {}
    if keys_exactly(f"{w} execution", ex, ("parallelism", "taskCount", "template")):
        if ex["parallelism"] != 1 or ex["taskCount"] != 1:
            fail(w, "one task, parallelism 1 (design §3)")
    if not keys_exactly(f"{w} task", task, ("serviceAccountName", "timeoutSeconds", "maxRetries", "containers")):
        return {}
    if task["serviceAccountName"] != f"ryft-migrate@{PROJECT}.iam.gserviceaccount.com":
        fail(w, f"runs as {task['serviceAccountName']!r}, want ryft-migrate@{PROJECT}.iam.gserviceaccount.com")
    if task["timeoutSeconds"] != MIGRATE["timeout"]:
        fail(w, f"task timeout {task['timeoutSeconds']!r}, want {MIGRATE['timeout']} (design §3)")
    if type(task["maxRetries"]) is not int or task["maxRetries"] != 0:
        fail(w, f"maxRetries {task['maxRetries']!r}, want 0: a retry is a second failed owner login, and failed logins "
                "trip Supavisor's circuit breaker for the role")
    cs = task["containers"]
    if not isinstance(cs, list) or len(cs) != 1:
        fail(w, "exactly one container")
        return {}
    c = cs[0]
    if not keys_exactly(f"{w} container", c, ("name", "image", "resources", "env")):
        return {}
    if c["name"] != "migrate" or c["image"] != f"{REGISTRY}/migrate@{digest}":
        fail(w, f"container migrate with image {REGISTRY}/migrate@<digest>, is {c['name']!r} {c['image']!r}")
    if c["resources"] != {"limits": {"cpu": "1", "memory": MIGRATE["memory"]}}:
        fail(w, f"resources {c['resources']!r}, want limits cpu \"1\", memory {MIGRATE['memory']} (design §3)")
    return check_env("migrate", c["env"], PLAIN["migrate"], cfg)


def main(argv):
    p = argparse.ArgumentParser(description=__doc__.split("\n")[0])
    p.add_argument("--dir", default=str(ROOT / "deploy/run"))
    p.add_argument("--gates", default=str(GATES), help="infra/gcp's gates (the gate edge, D242)")
    p.add_argument("--base-config", help="the PR base's deploy/run/config.env (CI: git show origin/<base>:...), "
                   "for the APP_ATTEST order (D245); without it that rule is skipped")
    a = p.parse_args(argv)
    d = Path(a.dir)
    yq = shutil.which("yq")
    ver = subprocess.run([yq, "--version"], capture_output=True, text=True) if yq else None
    if not ver or "mikefarah" not in (ver.stdout + ver.stderr):
        print("check_cloudrun: yq (mikefarah, v4) is not installed, so the rendered YAML cannot be parsed. CI installs "
              "the pinned release (scripts/install_yq.sh); locally: brew install yq", file=sys.stderr)
        return 2
    want = {f"{n}.yaml" for n in FILES} | {"config.env"}
    have = {f.name for f in d.iterdir() if not f.name.startswith(".")} if d.is_dir() else set()
    for f in sorted(have - want):
        fail(f"{d}/{f}", "not a file deploy/run may hold (the five templates and config.env); nothing renders it")
    for f in sorted(want - have):
        fail(f"{d}/{f}", "missing")
    edge = edge_phase(Path(a.gates))
    base = base_mode(a.base_config) if a.base_config else None
    if errs:
        return report()
    # P5 in config.env, by name (the renderer refuses unknown keys too, with a less specific message).
    for n, line in enumerate((d / "config.env").read_text(encoding="utf-8").split("\n"), 1):
        if not line.startswith("#") and (P5_RE.search(line.split("=", 1)[0]) or re.match(r"AUTH_MODE=", line)):
            fail(f"config.env:{n}", f"{line.split('=', 1)[0]} is never set on Cloud Run (P5, design §5.1)")
        if not line.startswith("#") and FAKE_RE.fullmatch(line.split("=", 1)[0]):
            fail(f"config.env:{n}", f"{line.split('=', 1)[0]} is never set on Cloud Run: the fake provider is compose "
                 "only (D257, design §9)")
    lint = subprocess.run([sys.executable, "-I", str(RENDER), "--lint", "--config", str(d / "config.env"),
                           "--templates", str(d)], capture_output=True, text=True)
    if lint.returncode != 0:
        fail("config.env / templates", (lint.stderr or lint.stdout).strip())
        return report()
    committed = (d / "config.env").read_text(encoding="utf-8")
    cfg = fakes(committed)
    pn, ref, host = cfg["GCP_PROJECT_NUMBER"], cfg["SUPABASE_PROJECT_REF"], cfg["SUPABASE_POOLER_HOST"]
    digests = {n: "sha256:" + format(i + 1, "x") * 64 for i, n in enumerate(FILES)}
    with tempfile.TemporaryDirectory() as tmp:
        fake = Path(tmp) / "config.env"
        fake.write_text("".join(f"{k}={v}\n" for k, v in cfg.items()), encoding="utf-8")
        out = Path(tmp) / "out"
        r = subprocess.run([sys.executable, "-I", str(RENDER), "--config", str(fake), "--templates", str(d),
                            "--out", str(out)] + [f"--digest={n}={g}" for n, g in digests.items()],
                           capture_output=True, text=True)
        if r.returncode != 0:
            fail("render", (r.stderr or r.stdout).strip())
            return report()
        pins = {}
        for n in FILES:
            per = dict(cfg)
            if n == "migrate":
                per["DATABASE_URL"] = (f"postgresql://postgres.{ref}@{host}:5432/postgres"
                                       "?sslmode=verify-full&sslrootcert=/etc/ryft/supabase-ca.crt")
            else:
                per["DATABASE_URL"] = (f"postgresql://ryft_{n}.{ref}@{host}:6543/postgres?sslmode=verify-full"
                                       "&sslrootcert=/etc/ryft/supabase-ca.crt&default_query_exec_mode=exec")
                per["PUSH_AUDIENCE"] = f"https://{n}-{pn}.europe-west1.run.app"
            per["SMOKE_OIDC_SA_ID"] = cfg["SMOKE_SA_ID"]  # config.env's key under the env name api and ingest read
            doc = load(yq, out / f"{n}.yaml")
            if doc is None:
                continue
            pins[n] = check_migrate(doc, per, digests[n]) if n == "migrate" else check_service(n, doc, per, digests[n], edge)
            if n in ("api", "ingest"):
                # Equal rendered values alone would accept a literal until the switch changes.
                source = (d / f"{n}.yaml").read_text(encoding="utf-8")
                row = '- { name: CONNECT_GARMIN_PREVIEW, value: "${CONNECT_GARMIN_PREVIEW}" }'
                if not any(line.strip() == row for line in source.splitlines()):
                    fail(f"{n}.yaml", f"{PREVIEW} must read config.env via {row}")
            if n == "api":
                # Each re-delivery pin comes from its slot, so config.env's version is the one reviewed line.
                for env in BACKFILL_PINS:
                    slot = f"${{{env}_ENV}}"
                    if sum(line.strip() == slot for line in source.splitlines()) != 1:
                        fail("api.yaml", f"{env} must come from one line {slot} (the renderer writes the pin)")
            if n == "ingest":
                for name in (APPLY, *SLEEP_SAMPLES):
                    row = f'- {{ name: {name}, value: "${{{name}}}" }}'
                    if not any(line.strip() == row for line in source.splitlines()):
                        fail("ingest.yaml", f"{name} must read config.env via {row}")
        check_waitlist(pins, yq, d / "api.yaml", tmp)
    # design §4: a role's pin in migrate equals the service's own, or the next deploy sets the role back.
    for s in SERVICES:
        mine, theirs = pins.get(s, {}).get("PGPASSWORD"), pins.get("migrate", {}).get(f"DB_PASSWORD_{s.upper()}")
        if mine and theirs and mine[1] != theirs[1]:
            fail(f"{s}.yaml / migrate.yaml", f"db-password-{s} is pinned at {mine[1]} in {s}.yaml and at {theirs[1]} in "
                 f"migrate.yaml: move both in one commit (scripts/rotate_db_password.sh {s} <version>)")
    check_app_attest(cfg["APP_ATTEST"], pins, base)
    check_connect(cfg, pins)
    check_backfill(cfg, pins)
    check_cutoff()
    check_min_build()
    check_smoke()
    if not a.base_config:
        print("check_cloudrun: no --base-config, so the APP_ATTEST order against a base (off -> warn -> on, D245) "
              "is skipped (CI passes the base on a pull request)")
    return report(bool(a.base_config))


def report(based=False):
    gha = os.environ.get("GITHUB_ACTIONS") == "true"
    for e in errs:
        print(f"{'::error title=deploy/run::' if gha else '✗ '}{e}", file=sys.stderr)
    if errs:
        return 1
    order = ", APP_ATTEST's order against the base" if based else ""
    print("check_cloudrun: api, ingest, scoring, notify and migrate render; limits, ingress (against the gate edge), "
          "accounts, h2c, probes, env, secret pins (by number, migrate = the services), accessors, P5, the "
          "connection switch (api = ingest, no fake, garmin only with seven api pins and cap), the smoke identity "
          "(four rows, equal in api and ingest, nowhere else), the re-delivery (api only, pilot only, five pins "
          "with their versions, limits all or none, a template only with them and its push route), the consent cutoff "
          "(ingest only, not after the policy version), the minimum build (api and ingest only, hard not above "
          "soft) and App Attest's ring "
          f"under warn and on{order} hold")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
