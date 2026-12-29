"""Check a field survey of supermarket packs against the RYFT food catalog (read-only, offline tool).

The plan: six retailers (REWE, EDEKA, Lidl, Aldi Nord, Aldi Süd, Kaufland), per retailer 25 private-label and 25 brand
products, 300 in all. The owner fills in a CSV in the shop (see SAMPLE_CHECK.md and sample_check.template.csv), then:

    python sample_check.py survey.local.csv --dry-run
    RYFT_SAMPLE_TOKEN=... python sample_check.py survey.local.csv --api-url https://<api host> --out report.local.json

The dry run validates every row and reports coverage per retailer x product type: the plan's target and the measured
count side by side, never merged into one number. Duplicate GTINs are listed separately and count once (where first
recorded). The real run asks, per unique GTIN, `POST /v1/nutrition/foods/barcode`, `GET /v1/nutrition/foods/{id}` and
`POST /v1/nutrition/foods/search` (market DE, language de) and classifies the barcode as correct, ambiguous, unknown or
wrong. The report holds GTINs, retailers, classes, reasons, kcal values and catalog food IDs; it never holds the
search text, the token or an account ID. Standard library only (plus `transform.gtin` and `off_market.variant_key`
from this folder).

Two reports of the same survey, one before and one after a catalog promote, are compared offline:

    python sample_check.py compare --before before.local.json --after after.local.json [--reasons reasons.local.csv]

Per GTIN: a verified match kept, improved, worse, new or lost. Exit 1 when a verified match got worse and the reasons
file records no reason for that GTIN.
"""

from __future__ import annotations

import argparse
import csv
import hashlib
import http.client
import json
import os
import re
import sys
import time
import unicodedata
import urllib.error
import urllib.parse
import urllib.request
import uuid
from dataclasses import dataclass, field
from datetime import date, datetime, timezone
from decimal import Decimal, InvalidOperation
from email.utils import parsedate_to_datetime
from pathlib import Path

from off_market import variant_key
from transform import gtin as transform_gtin

# v3 (additive to v2): catalog (label, dataset versions), survey.sha256, and per item kcal_deviation,
# within_tolerance, survey_variant, catalog_variant and sources: what `compare` reads.
SCHEMA = "ryft.sample_check.v3"
TOKEN_ENV = "RYFT_SAMPLE_TOKEN"
MARKET = "DE"
LANGUAGE = "de"
COLUMNS = ("date", "retailer", "gtin", "product_type", "brand", "product_name", "variant", "kcal", "reference_amount",
           "reference_unit")
REFERENCE_AMOUNT = Decimal(100)
REFERENCE_UNITS = ("g", "ml")
CLASSES = ("correct", "ambiguous", "unknown", "wrong")

# The owner's plan. Targets are a plan; the report never mixes them with what was measured.
RETAILERS = ("REWE", "EDEKA", "Lidl", "Aldi Nord", "Aldi Süd", "Kaufland")
PRODUCT_TYPES = ("private_label", "brand")
TARGET_PER_CELL = 25
TARGET_TOTAL = len(RETAILERS) * len(PRODUCT_TYPES) * TARGET_PER_CELL  # 300
_RETAILER_KEYS = {unicodedata.normalize("NFC", name).casefold(): name for name in RETAILERS}

# A review heuristic for the survey, not the EU legal tolerance for declared energy.
DEFAULT_TOLERANCE_PCT = Decimal(5)
MIN_TOLERANCE_KCAL = Decimal(2)
MAX_KCAL = Decimal(900)  # 100 g of pure fat; nothing on a label per 100 g or 100 ml lies above it.
TOP_N = 5
# The API's search limits (backend: query up to 100 characters).
MAX_QUERY_CHARS = 100
MAX_NAME_CHARS = 200
MAX_ROWS = 5000

# Accuracy targets: what the survey should show. Printed as targets, never as a measurement.
TARGET_CORRECT_OVERALL_PCT = 95
TARGET_CORRECT_PER_CHAIN_PCT = 90
TARGET_SILENT_WRONG = 0

# Politeness: at most 5 requests per second, bounded retries on 429/503 and on transport errors.
MIN_INTERVAL_S = 0.2
MAX_ATTEMPTS = 4
MAX_RETRY_AFTER_S = 60
TIMEOUT_S = 15
MAX_RESPONSE_BYTES = 2 * 1024**2
USER_AGENT = "RYFT-Sample-Check/2.0"
LOCAL_HOSTS = ("localhost", "127.0.0.1", "::1")  # the same set as off_de_report.py
TEMPLATE = Path(__file__).resolve().with_name("sample_check.template.csv")

KCAL_PATTERN = re.compile(r"^\d{1,4}(?:[.,]\d{1,2})?$")
DATE_PATTERN = re.compile(r"^\d{4}-\d{2}-\d{2}$")
# The operator's name for the catalog a run checked (the release ID or revision `run_etl.py --status` prints), and
# what a source's provider and dataset version may look like before the report keeps them.
CATALOG_LABEL_PATTERN = re.compile(r"^[A-Za-z0-9][A-Za-z0-9._:/-]{0,99}$")
SOURCE_FIELD_PATTERN = re.compile(r"^[A-Za-z0-9][A-Za-z0-9._:/ +-]{0,199}$")
VARIANT_PATTERN = re.compile(r"^[a-z0-9_.,]{1,120}$")  # the catalog's variant key (0129's CHECK)


class SurveyError(Exception):
    """The survey file as a whole cannot be read (not a row problem)."""


class ApiError(Exception):
    """A request failed. The message never holds the token, a request body or the search text."""


# ---------------------------------------------------------------------------------------------------------------
# GTIN


def normalize_gtin(raw: str) -> tuple[str | None, str | None]:
    """Returns (the 14-digit GTIN, None) or (None, a reason). Leading zeros count; nothing is padded from a guess.

    The verdict is `transform.gtin` (the importer's rule, the same as backend/internal/nutrition.GTIN); the checks
    before it only name the reason.
    """
    if raw == "":
        return None, "gtin_missing"
    if not raw.isascii() or not raw.isdigit():
        return None, "gtin_not_digits"
    if len(raw) not in (8, 12, 13, 14):
        return None, "gtin_length"
    if raw.strip("0") == "":
        return None, "gtin_all_zero"
    gtin14 = transform_gtin(raw)
    if gtin14 is None:
        return None, "gtin_check_digit"
    return gtin14, None


# ---------------------------------------------------------------------------------------------------------------
# The survey CSV


@dataclass(frozen=True)
class Row:
    line: int
    gtin: str  # as written (validated)
    gtin14: str
    retailer: str
    survey_date: str
    product_type: str
    brand: str
    product_name: str
    variant: str
    kcal: Decimal
    reference_unit: str

    def query(self) -> str:
        return f"{self.brand} {self.product_name}"


@dataclass
class Survey:
    rows: list[Row] = field(default_factory=list)
    rejected: list[dict] = field(default_factory=list)
    lines: int = 0
    sha256: str = ""  # of the file's bytes: `compare` tells whether two reports checked the same survey


def _clean(value: str) -> str:
    return " ".join(value.split())


def _parse_kcal(raw: str) -> Decimal | None:
    if not KCAL_PATTERN.match(raw):
        return None
    value = Decimal(raw.replace(",", "."))
    return value if value <= MAX_KCAL else None


def _parse_date(raw: str, today: date) -> str | None:
    if not DATE_PATTERN.match(raw):
        return None
    try:
        day = date.fromisoformat(raw)
    except ValueError:
        return None
    return raw if day <= today else None


def parse_row(line: int, values: dict[str, str], today: date) -> tuple[Row | None, str | None]:
    """One data row. Returns (row, None) or (None, the first reason it is rejected)."""
    raw_date = values["date"].strip()
    if raw_date == "":
        return None, "date_missing"
    survey_date = _parse_date(raw_date, today)
    if survey_date is None:
        return None, "date_invalid"
    retailer_raw = _clean(values["retailer"])
    if retailer_raw == "":
        return None, "retailer_missing"
    retailer = _RETAILER_KEYS.get(unicodedata.normalize("NFC", retailer_raw).casefold())
    if retailer is None:
        return None, "retailer_unknown"
    gtin_raw = values["gtin"].strip()
    gtin14, reason = normalize_gtin(gtin_raw)
    if reason:
        return None, reason
    product_type = values["product_type"].strip()
    if product_type == "":
        return None, "product_type_missing"
    if product_type not in PRODUCT_TYPES:
        return None, "product_type_invalid"
    brand = _clean(values["brand"])
    if brand == "":
        return None, "brand_missing"
    if len(brand) > MAX_NAME_CHARS:
        return None, "brand_too_long"
    product_name = _clean(values["product_name"])
    if product_name == "":
        return None, "product_name_missing"
    if len(product_name) > MAX_NAME_CHARS:
        return None, "product_name_too_long"
    variant = _clean(values["variant"])
    if len(variant) > MAX_NAME_CHARS:
        return None, "variant_too_long"
    raw_kcal = values["kcal"].strip()
    if raw_kcal == "":
        return None, "kcal_missing"
    kcal = _parse_kcal(raw_kcal)
    if kcal is None:
        return None, "kcal_invalid"
    raw_amount = values["reference_amount"].strip()
    if raw_amount == "":
        return None, "reference_amount_missing"
    if raw_amount != "100":
        return None, "reference_amount_not_100"
    reference_unit = values["reference_unit"].strip()
    if reference_unit == "":
        return None, "reference_unit_missing"
    if reference_unit not in REFERENCE_UNITS:
        return None, "reference_unit_invalid"
    row = Row(line, gtin_raw, gtin14, retailer, survey_date, product_type, brand, product_name, variant, kcal,
              reference_unit)
    if len(row.query()) > MAX_QUERY_CHARS:
        return None, "search_text_too_long"
    return row, None


def read_survey(path: Path, delimiter: str = ",", today: date | None = None) -> Survey:
    """Reads the survey. Blank lines and lines starting with `#` are skipped; the first other line is the header."""
    today = today or date.today()
    try:
        raw = path.read_bytes()
        text = raw.decode("utf-8-sig")
    except UnicodeDecodeError as exc:
        raise SurveyError("the survey must be UTF-8") from exc
    except OSError as exc:
        raise SurveyError(f"cannot read the survey: {exc.strerror}") from exc
    survey = Survey(sha256=hashlib.sha256(raw).hexdigest())
    header: list[str] | None = None
    for line_no, line in enumerate(text.splitlines(), start=1):
        if line.strip() == "" or line.lstrip().startswith("#"):
            continue
        try:
            records = list(csv.reader([line], delimiter=delimiter, strict=True))
        except csv.Error:
            records = []
        if header is None:
            if len(records) != 1:
                raise SurveyError(f"line {line_no}: the header cannot be read")
            header = [name.strip() for name in records[0]]
            if sorted(header) != sorted(COLUMNS):
                raise SurveyError(f"line {line_no}: the header must be exactly the columns {', '.join(COLUMNS)}")
            continue
        survey.lines += 1
        if survey.lines > MAX_ROWS:
            raise SurveyError(f"more than {MAX_ROWS} data rows")
        if len(records) != 1 or len(records[0]) != len(header):
            survey.rejected.append({"line": line_no, "reason": "column_count"})
            continue
        row, reason = parse_row(line_no, dict(zip(header, records[0])), today)
        if reason:
            survey.rejected.append({"line": line_no, "reason": reason})
        else:
            survey.rows.append(row)
    if header is None:
        raise SurveyError("the survey has no header")
    return survey


@dataclass
class Item:
    """One unique GTIN. It counts where it was first recorded (`row`); later rows of it are `repeats`."""
    row: Row
    repeats: list[Row]
    conflict_fields: list[str]

    @property
    def retailers(self) -> list[str]:
        out: list[str] = []
        for row in [self.row, *self.repeats]:
            if row.retailer not in out:
                out.append(row.retailer)
        return out


_CONFLICT_FIELDS = (
    ("kcal", lambda r: r.kcal),
    ("reference_unit", lambda r: r.reference_unit),
    ("product_type", lambda r: r.product_type),
    ("brand", lambda r: r.brand.casefold()),
    ("variant", lambda r: r.variant.casefold()),
)


def dedupe(rows: list[Row]) -> list[Item]:
    by_gtin: dict[str, Item] = {}
    for row in rows:
        item = by_gtin.get(row.gtin14)
        if item is None:
            by_gtin[row.gtin14] = Item(row, [], [])
            continue
        item.repeats.append(row)
        for name, get in _CONFLICT_FIELDS:
            if get(row) != get(item.row) and name not in item.conflict_fields:
                item.conflict_fields.append(name)
    return list(by_gtin.values())


def duplicates(items: list[Item]) -> list[dict]:
    """Every GTIN recorded more than once, within or across retailers. Counted once, where first recorded."""
    return [{"gtin": item.row.gtin14,
             "lines": [item.row.line] + [r.line for r in item.repeats],
             "retailers": item.retailers,
             "counted_in": {"retailer": item.row.retailer, "product_type": item.row.product_type,
                            "line": item.row.line},
             "conflict_fields": list(item.conflict_fields)}
            for item in items if item.repeats]


# ---------------------------------------------------------------------------------------------------------------
# Coverage: the plan (targets) and what was recorded (measured), kept apart.


def coverage(items: list[Item]) -> dict:
    measured = {retailer: {kind: 0 for kind in PRODUCT_TYPES} for retailer in RETAILERS}
    for item in items:
        measured[item.row.retailer][item.row.product_type] += 1
    status = {retailer: {kind: _cell_status(measured[retailer][kind]) for kind in PRODUCT_TYPES}
              for retailer in RETAILERS}
    return {
        "target": {"per_cell": TARGET_PER_CELL, "total": TARGET_TOTAL,
                   "cells": {retailer: {kind: TARGET_PER_CELL for kind in PRODUCT_TYPES} for retailer in RETAILERS}},
        "measured": {"unique_gtins": len(items), "cells": measured},
        "status": status,
        "complete": all(s == "met" for cells in status.values() for s in cells.values()),
    }


def _cell_status(measured: int) -> str:
    if measured < TARGET_PER_CELL:
        return "short"
    return "met" if measured == TARGET_PER_CELL else "over"


def coverage_lines(cov: dict) -> list[str]:
    lines = [f"PLAN {len(RETAILERS)} retailers x {len(PRODUCT_TYPES)} product types x {cov['target']['per_cell']} "
             f"= {cov['target']['total']} products (targets, not measurements)",
             f"MEASURED {cov['measured']['unique_gtins']} unique GTINs recorded"]
    for retailer in RETAILERS:
        for kind in PRODUCT_TYPES:
            lines.append(f"COVERAGE {retailer} / {kind}: target {cov['target']['cells'][retailer][kind]} | "
                         f"measured {cov['measured']['cells'][retailer][kind]} | {cov['status'][retailer][kind]}")
    lines.append("COVERAGE " + ("complete" if cov["complete"] else "INCOMPLETE"))
    return lines


# ---------------------------------------------------------------------------------------------------------------
# The API client


def validate_api_url(raw: str) -> str:
    """https only; plain http only for localhost and 127.0.0.1. Returns the base without a trailing slash."""
    try:
        parts = urllib.parse.urlsplit(raw)
        host = parts.hostname
        parts.port  # noqa: B018 - raises ValueError on a malformed port
    except ValueError as exc:
        raise ValueError("--api-url is not a valid URL") from exc
    if parts.username is not None or parts.password is not None or parts.query or parts.fragment or not host:
        raise ValueError("--api-url must be scheme://host[:port][/path] without credentials, query or fragment")
    if parts.scheme == "https" or (parts.scheme == "http" and host in LOCAL_HOSTS):
        return urllib.parse.urlunsplit((parts.scheme, parts.netloc, parts.path.rstrip("/"), "", ""))
    raise ValueError("--api-url must use https (plain http only for localhost, 127.0.0.1 or [::1])")


def git_root(path: Path) -> Path | None:
    """The nearest folder above `path` holding `.git` (a directory, or a file in a worktree), else None."""
    for folder in path.resolve().parents:
        if (folder / ".git").exists():
            return folder
    return None


def check_paths(survey: Path, out: Path | None, dry_run: bool) -> None:
    """Inside a git repository a real survey must be `*.local.csv` and a report `*.local.json` (git-ignored)."""
    if git_root(survey) is not None and not survey.name.endswith(".local.csv") and \
            not (dry_run and survey.resolve() == TEMPLATE):
        raise ValueError(f"{survey} is inside a git repository: name it *.local.csv (git-ignored) or move it out")
    if out is not None and not dry_run and git_root(out) is not None and not out.name.endswith(".local.json"):
        raise ValueError(f"{out} is inside a git repository: name it *.local.json (git-ignored) or move it out")


def read_token(env: dict[str, str]) -> str:
    token = env.get(TOKEN_ENV, "")
    if token == "":
        raise ApiError(f"{TOKEN_ENV} is not set")
    if not token.isascii() or any(ch.isspace() or not ch.isprintable() for ch in token):
        raise ApiError(f"{TOKEN_ENV} holds whitespace or control characters")
    return token


class _NoRedirect(urllib.request.HTTPRedirectHandler):
    """A redirect would carry the bearer to another URL: refuse it."""

    def redirect_request(self, req, fp, code, msg, headers, newurl):  # noqa: D102
        return None


def _retry_after(value: str | None, now: datetime) -> float | None:
    if value is None:
        return None
    value = value.strip()
    if value.isascii() and value.isdigit():
        return float(int(value))
    try:
        when = parsedate_to_datetime(value)
    except (TypeError, ValueError, IndexError):
        return None
    if when.tzinfo is None:
        when = when.replace(tzinfo=timezone.utc)
    return max(0.0, (when - now).total_seconds())


class Api:
    """The three read-only catalog routes. The token is held here and only ever sent in the Authorization header."""

    def __init__(self, base_url: str, token: str, *, min_interval: float = MIN_INTERVAL_S, sleep=time.sleep,
                 clock=time.monotonic):
        self._base = base_url
        self._token = token
        self._min_interval = min_interval
        self._sleep = sleep
        self._clock = clock
        self._last_start: float | None = None
        self._opener = urllib.request.build_opener(_NoRedirect())
        self.requests = 0
        self._details: dict[str, dict] = {}

    def __repr__(self) -> str:
        return f"Api({self._base!r})"

    def _pace(self) -> None:
        now = self._clock()
        if self._last_start is not None:
            wait = self._last_start + self._min_interval - now
            if wait > 0:
                self._sleep(wait)
                now = self._clock()
        self._last_start = now

    def _request(self, method: str, path: str, route: str, body: dict | None = None) -> dict:
        data = None if body is None else json.dumps(body).encode("utf-8")
        headers = {"Authorization": f"Bearer {self._token}", "Accept": "application/json", "User-Agent": USER_AGENT}
        if data is not None:
            headers["Content-Type"] = "application/json"
        for attempt in range(1, MAX_ATTEMPTS + 1):
            self._pace()
            self.requests += 1
            request = urllib.request.Request(self._base + path, data=data, headers=headers, method=method)
            wait: float | None = None
            try:
                with self._opener.open(request, timeout=TIMEOUT_S) as response:
                    raw = response.read(MAX_RESPONSE_BYTES + 1)
            except urllib.error.HTTPError as exc:
                status = exc.code
                retry_after = exc.headers.get("Retry-After") if exc.headers else None
                details = _error_details(exc)
                exc.close()
                if status not in (429, 503):
                    raise ApiError(_describe(method, route, status, details)) from None
                if attempt == MAX_ATTEMPTS:
                    raise ApiError(_describe(method, route, status, details) + f" after {MAX_ATTEMPTS} attempts") \
                        from None
                wait = _retry_after(retry_after, datetime.now(timezone.utc))
                if wait is not None and wait > MAX_RETRY_AFTER_S:
                    raise ApiError(_describe(method, route, status, details)
                                   + f": Retry-After {wait:.0f} s is above the {MAX_RETRY_AFTER_S} s bound") from None
            except (urllib.error.URLError, http.client.HTTPException, TimeoutError, ConnectionError) as exc:
                reason = getattr(exc, "reason", exc)
                if attempt == MAX_ATTEMPTS:
                    raise ApiError(f"{method} {route}: {type(reason).__name__} after {MAX_ATTEMPTS} attempts") \
                        from None
            else:
                if len(raw) > MAX_RESPONSE_BYTES:
                    raise ApiError(f"{method} {route}: the response is larger than {MAX_RESPONSE_BYTES} bytes")
                try:
                    return json.loads(raw)
                except ValueError:
                    raise ApiError(f"{method} {route}: the response is not JSON") from None
            self._sleep(wait if wait is not None else float(2 ** (attempt - 1)))
        raise AssertionError("unreachable")

    def barcode(self, gtin: str) -> dict:
        out = self._request("POST", "/v1/nutrition/foods/barcode", "/v1/nutrition/foods/barcode",
                            {"barcode": gtin, "market": MARKET})
        matches = out.get("matches") if isinstance(out, dict) else None
        if not isinstance(matches, list) or not isinstance(out.get("conflicted"), bool) or \
                not all(isinstance(m, dict) and _is_uuid(m.get("id")) for m in matches):
            raise ApiError("POST /v1/nutrition/foods/barcode: unexpected response shape")
        return out

    def search(self, query: str) -> list[dict]:
        out = self._request("POST", "/v1/nutrition/foods/search", "/v1/nutrition/foods/search",
                            {"query": query, "language": LANGUAGE, "market": MARKET, "limit": TOP_N})
        foods = out.get("foods") if isinstance(out, dict) else None
        if not isinstance(foods, list) or not all(isinstance(f, dict) and _is_uuid(f.get("id")) for f in foods):
            raise ApiError("POST /v1/nutrition/foods/search: unexpected response shape")
        return foods[:TOP_N]

    def detail(self, food_id: str) -> dict:
        if not _is_uuid(food_id):
            raise ApiError("GET /v1/nutrition/foods/{id}: not a food ID")
        if food_id not in self._details:
            path = f"/v1/nutrition/foods/{food_id}?language={LANGUAGE}"
            out = self._request("GET", path, "/v1/nutrition/foods/{id}")
            if not isinstance(out, dict) or not isinstance(out.get("nutrients"), list):
                raise ApiError("GET /v1/nutrition/foods/{id}: unexpected response shape")
            self._details[food_id] = out
        return self._details[food_id]


def _is_uuid(value) -> bool:
    if not isinstance(value, str):
        return False
    try:
        return str(uuid.UUID(value)) == value.lower()
    except ValueError:
        return False


def _error_details(exc: urllib.error.HTTPError) -> dict:
    """The error `code` and `request_id` of the v1 error shape, and nothing else of the body."""
    try:
        body = json.loads(exc.read(64 * 1024))
    except (ValueError, OSError):
        return {}
    if not isinstance(body, dict):
        return {}
    out = {}
    for key in ("code", "request_id"):
        value = body.get(key)
        if isinstance(value, str) and re.fullmatch(r"[A-Za-z0-9_.:-]{1,80}", value):
            out[key] = value
    return out


def _describe(method: str, route: str, status: int, details: dict) -> str:
    text = f"{method} {route}: HTTP {status}"
    if status in (401, 403):
        text += f" (check {TOKEN_ENV})"
    for key in ("code", "request_id"):
        if key in details:
            text += f" {key}={details[key]}"
    return text


# ---------------------------------------------------------------------------------------------------------------
# Classification


def within_tolerance(catalog: Decimal, label: Decimal, pct: Decimal) -> bool:
    return abs(catalog - label) <= max(label * pct / 100, MIN_TOLERANCE_KCAL)


def _decimal(value) -> Decimal | None:
    if isinstance(value, bool) or not isinstance(value, (int, float)):
        return None
    try:
        out = Decimal(str(value))
    except InvalidOperation:
        return None
    return out if out.is_finite() else None


def energy_check(detail: dict, label: Decimal, unit: str, pct: Decimal) -> tuple[str, str, Decimal | None]:
    """(class, reason, catalog kcal) for a single catalog food against the label's kcal per 100 g or 100 ml."""
    energies = []
    for nutrient in detail.get("nutrients") or []:
        if not isinstance(nutrient, dict) or nutrient.get("code") != "energy_kcal" or nutrient.get("unit") != "kcal":
            continue
        amount = _decimal(nutrient.get("amount"))
        ref_amount = _decimal(nutrient.get("reference_amount"))
        if amount is None or ref_amount is None:
            continue
        energies.append((amount, ref_amount, nutrient.get("reference_unit")))
    if not energies:
        return "wrong", "no_energy", None
    same = [amount for amount, ref_amount, ref_unit in energies if ref_amount == REFERENCE_AMOUNT and ref_unit == unit]
    if not same:
        if any(ref_unit != unit for _, _, ref_unit in energies):
            return "wrong", "reference_unit_mismatch", energies[0][0]
        return "wrong", "reference_amount_differs", energies[0][0]
    for amount in same:
        if not within_tolerance(amount, label, pct):
            return "wrong", "kcal_out_of_tolerance", amount
    return "correct", "kcal_within_tolerance", same[0]


@dataclass
class Result:
    gtin: str
    retailer: str  # where the GTIN was first recorded: the one cell it counts in
    product_type: str
    klass: str
    reason: str
    food_ids: list[str]
    label_kcal: Decimal
    reference_unit: str
    catalog_kcal: Decimal | None = None
    name_search: str = "not_applicable"  # found | not_found | not_applicable
    name_search_rank: int | None = None
    retailers: list[str] = field(default_factory=list)  # every retailer it was recorded at (information only)
    # v3: catalog - label in kcal, only where both are per 100 of the same unit (else None), and whether that is
    # within the tolerance; the variant key of the survey's name and variant (off_market.variant_key) and the
    # catalog's, when the detail serves one; the matched food's sources ("provider dataset_version").
    kcal_deviation: Decimal | None = None
    within_tolerance: bool | None = None
    survey_variant: str | None = None
    catalog_variant: str | None = None
    sources: list[str] = field(default_factory=list)


def detail_sources(detail: dict) -> list[str]:
    """The matched food's sources as "provider dataset_version", sorted; a value of another shape is left out."""
    out = set()
    for source in detail.get("sources") or []:
        if not isinstance(source, dict):
            continue
        provider, version = source.get("provider"), source.get("dataset_version")
        if isinstance(provider, str) and isinstance(version, str) and SOURCE_FIELD_PATTERN.fullmatch(provider) \
                and SOURCE_FIELD_PATTERN.fullmatch(version):
            out.add(f"{provider} {version}")
    return sorted(out)


def detail_variant(detail: dict) -> str | None:
    """The catalog's variant key, if the detail serves one (the v1 contract does not yet: then None)."""
    value = detail.get("variant")
    return value if isinstance(value, str) and VARIANT_PATTERN.fullmatch(value) else None


def check_item(api: Api, item: Item, pct: Decimal) -> Result:
    row = item.row
    out = api.barcode(row.gtin)
    ids = [match["id"].lower() for match in out["matches"]]
    result = Result(row.gtin14, row.retailer, row.product_type, "unknown", "no_match", ids, row.kcal,
                    row.reference_unit, retailers=item.retailers,
                    survey_variant=variant_key(f"{row.product_name} {row.variant}"))
    if out["conflicted"] or len(ids) > 1:
        result.klass, result.reason = "ambiguous", "truncated" if out.get("truncated") is True else "conflicted"
    elif len(ids) == 1:
        detail = api.detail(ids[0])
        klass, reason, catalog = energy_check(detail, row.kcal, row.reference_unit, pct)
        result.klass, result.reason, result.catalog_kcal = klass, reason, catalog
        if reason in ("kcal_within_tolerance", "kcal_out_of_tolerance"):  # the same basis: a comparable number
            result.kcal_deviation = catalog - row.kcal
            result.within_tolerance = reason == "kcal_within_tolerance"
        result.catalog_variant = detail_variant(detail)
        result.sources = detail_sources(detail)
    _check_name_search(api, row, result)
    return result


def _check_name_search(api: Api, row: Row, result: Result) -> None:
    """With exactly one barcode match: is that food among the top 5 for `brand product_name`?"""
    if len(result.food_ids) != 1 or result.klass == "ambiguous":
        return
    single = result.food_ids[0]
    foods = api.search(row.query())
    result.name_search = "not_found"
    for rank, food in enumerate(foods, start=1):
        if food["id"].lower() == single:
            result.name_search, result.name_search_rank = "found", rank
            return


# ---------------------------------------------------------------------------------------------------------------
# The report


def _share(numerator: int, denominator: int) -> float | None:
    return None if denominator == 0 else round(100 * numerator / denominator, 1)


def summarize(results: list[Result]) -> dict:
    counts = {klass: sum(1 for r in results if r.klass == klass) for klass in CLASSES}
    total = sum(counts.values())
    energy_known = sum(1 for r in results if r.klass == "correct" or r.reason == "kcal_out_of_tolerance")
    found = sum(1 for r in results if r.name_search == "found")
    asked = sum(1 for r in results if r.name_search != "not_applicable")
    return {
        "gtins": total,
        "classes": counts,
        "correct_share_pct": _share(counts["correct"], total),
        "energy_share_pct": _share(counts["correct"], energy_known),
        "energy_comparable": energy_known,
        "name_search": {
            "checked": asked,
            "found": found,
            "found_share_pct": _share(found, asked),
            **{kind: _name_split(results, kind) for kind in PRODUCT_TYPES},
        },
    }


def _name_split(results: list[Result], product_type: str) -> dict:
    part = [r for r in results if r.product_type == product_type and r.name_search != "not_applicable"]
    found = sum(1 for r in part if r.name_search == "found")
    return {"checked": len(part), "found": found, "found_share_pct": _share(found, len(part))}


def _meets(numerator: int, denominator: int, pct: int) -> bool:
    return denominator > 0 and numerator * 100 >= pct * denominator


def targets(results: list[Result], retailers: list[str]) -> list[dict]:
    out = []
    correct = sum(1 for r in results if r.klass == "correct")
    out.append({"target": f"correct overall >= {TARGET_CORRECT_OVERALL_PCT} %", "scope": "overall",
                "measured_pct": _share(correct, len(results)),
                "pass": _meets(correct, len(results), TARGET_CORRECT_OVERALL_PCT)})
    for retailer in retailers:
        part = [r for r in results if r.retailer == retailer]
        hits = sum(1 for r in part if r.klass == "correct")
        out.append({"target": f"correct per retailer >= {TARGET_CORRECT_PER_CHAIN_PCT} %", "scope": retailer,
                    "measured_pct": _share(hits, len(part)),
                    "pass": _meets(hits, len(part), TARGET_CORRECT_PER_CHAIN_PCT)})
    wrong = sum(1 for r in results if r.klass == "wrong")
    out.append({"target": f"silent wrong matches = {TARGET_SILENT_WRONG}", "scope": "overall", "measured": wrong,
                "pass": wrong == TARGET_SILENT_WRONG})
    return out


def _number(value: Decimal | None):
    if value is None:
        return None
    return int(value) if value == value.to_integral_value() else float(value)


def build_report(survey: Survey, items: list[Item], results: list[Result], api_url: str, pct: Decimal,
                 requests: int, catalog_label: str | None = None) -> dict:
    # Retailers with at least one checked GTIN, in plan order; a GTIN counts at the retailer it was first recorded.
    checked_retailers = [retailer for retailer in RETAILERS if any(r.retailer == retailer for r in results)]
    dates = sorted(row.survey_date for row in survey.rows)
    parts = urllib.parse.urlsplit(api_url)
    return {
        "schema": SCHEMA,
        "generated_at": datetime.now(timezone.utc).replace(microsecond=0).isoformat().replace("+00:00", "Z"),
        "api": f"{parts.scheme}://{parts.netloc}",
        "market": MARKET,
        "language": LANGUAGE,
        "requests": requests,
        # Which catalog was checked: the operator's label (--catalog-label) and every source version the matched
        # foods carried (catalog metadata, the same for every account).
        "catalog": {"label": catalog_label,
                    "dataset_versions": sorted({source for r in results for source in r.sources})},
        "tolerance": {"pct": _number(pct), "min_kcal": _number(MIN_TOLERANCE_KCAL),
                      "rule": "|catalog - label| <= max(pct % of label, min_kcal), same reference amount and unit",
                      "note": "a review heuristic for this survey, not the EU legal tolerance"},
        "survey": {
            "data_rows": survey.lines,
            "valid_rows": len(survey.rows),
            "rejected_rows": survey.rejected,
            "unique_gtins": len(items),
            "sha256": survey.sha256,
            "first_date": dates[0] if dates else None,
            "last_date": dates[-1] if dates else None,
        },
        "coverage": coverage(items),
        "duplicates": duplicates(items),
        "overall": summarize(results),
        "retailers": {retailer: summarize([r for r in results if r.retailer == retailer])
                      for retailer in checked_retailers},
        "targets": targets(results, checked_retailers),
        "wrong": [_result_json(r) for r in results if r.klass == "wrong"],
        "items": [_result_json(r) for r in results],
    }


def _result_json(r: Result) -> dict:
    return {"gtin": r.gtin, "retailer": r.retailer, "product_type": r.product_type, "retailers": r.retailers,
            "class": r.klass, "reason": r.reason, "food_ids": r.food_ids, "label_kcal": _number(r.label_kcal),
            "catalog_kcal": _number(r.catalog_kcal), "reference": f"100 {r.reference_unit}",
            "name_search": r.name_search, "name_search_rank": r.name_search_rank,
            "kcal_deviation": _number(r.kcal_deviation), "within_tolerance": r.within_tolerance,
            "survey_variant": r.survey_variant, "catalog_variant": r.catalog_variant, "sources": r.sources}


def _pct(value) -> str:
    return "n/a" if value is None else f"{value:.1f} %"


def duplicate_lines(dups: list[dict]) -> list[str]:
    lines = []
    for dup in dups:
        text = (f"DUPLICATE {dup['gtin']} lines {', '.join(str(n) for n in dup['lines'])} "
                f"({', '.join(dup['retailers'])}): counted once in {dup['counted_in']['retailer']} / "
                f"{dup['counted_in']['product_type']} (line {dup['counted_in']['line']})")
        if dup["conflict_fields"]:
            text += f"; {', '.join(dup['conflict_fields'])} differ, not checked against the catalog"
        lines.append(text)
    return lines


def text_summary(report: dict) -> str:
    s, o = report["survey"], report["overall"]
    conflicts = sum(1 for d in report["duplicates"] if d["conflict_fields"])
    lines = [
        f"Survey: {s['valid_rows']} rows, {s['unique_gtins']} GTINs, {len(report['duplicates'])} duplicate GTINs "
        f"({conflicts} with conflicting values, not checked), {len(s['rejected_rows'])} rejected rows.",
        *coverage_lines(report["coverage"]),
        "Measured overall: " + ", ".join(f"{k} {v}" for k, v in o["classes"].items())
        + f"; correct {_pct(o['correct_share_pct'])}; energy share {_pct(o['energy_share_pct'])} "
        f"of {o['energy_comparable']}; name search {_pct(o['name_search']['found_share_pct'])} "
        f"of {o['name_search']['checked']}.",
    ]
    for retailer, part in report["retailers"].items():
        lines.append(f"Measured {retailer}: {part['gtins']} GTINs, correct {_pct(part['correct_share_pct'])}, "
                     f"wrong {part['classes']['wrong']}, name search {_pct(part['name_search']['found_share_pct'])}.")
    for target in report["targets"]:
        measured = _pct(target["measured_pct"]) if "measured_pct" in target else str(target["measured"])
        lines.append(f"TARGET {target['target']} [{target['scope']}]: measured {measured} -> "
                     f"{'PASS' if target['pass'] else 'FAIL'}")
    for wrong in report["wrong"]:
        lines.append(f"WRONG {wrong['gtin']} ({wrong['retailer']} / {wrong['product_type']}): {wrong['reason']}, "
                     f"label {wrong['label_kcal']} kcal/{wrong['reference']}, catalog {wrong['catalog_kcal']}, "
                     f"food {wrong['food_ids'][0]}")
    lines.extend(duplicate_lines(report["duplicates"]))
    return "\n".join(lines)


def _dry_run_summary(survey: Survey, items: list[Item]) -> str:
    dups = duplicates(items)
    lines = [f"Dry run: {survey.lines} data rows, {len(survey.rows)} valid, {len(survey.rejected)} rejected, "
             f"{len(items)} GTINs, {len(dups)} duplicate GTINs. No request was sent.",
             *coverage_lines(coverage(items)),
             *duplicate_lines(dups)]
    return "\n".join(lines)


def _write_report(path: Path, report: dict) -> None:
    tmp = path.with_name(path.name + ".tmp")
    fd = os.open(tmp, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with os.fdopen(fd, "w", encoding="utf-8") as handle:
        json.dump(report, handle, ensure_ascii=False, indent=2)
        handle.write("\n")
    os.replace(tmp, path)


# ---------------------------------------------------------------------------------------------------------------
# Compare: two reports of the same survey, before and after a catalog promote. Offline, no token, deterministic.

COMPARE_VERDICTS = ("kept", "improved", "worse", "new", "lost", "unchanged")
# What a verified match turned into, by the after report's reason.
WRONG_PROBLEMS = {"kcal_out_of_tolerance": "kcal_out_of_tolerance", "reference_unit_mismatch": "reference_mismatch",
                  "reference_amount_differs": "reference_mismatch", "no_energy": "no_energy"}
MAX_REASON_CHARS = 300


class CompareError(Exception):
    """A report or the reasons file cannot be compared (exit 2). The message names the file, never its content."""


def load_report(path: Path, label: str) -> dict:
    """A sample_check report of this schema, with unique GTIN-14 items of a known class."""
    try:
        report = json.loads(path.read_text(encoding="utf-8"))
    except OSError as exc:
        raise CompareError(f"--{label}: cannot read {path.name}: {exc.strerror}") from None
    except ValueError:  # also UnicodeDecodeError
        raise CompareError(f"--{label}: {path.name} is not a JSON report") from None
    if not isinstance(report, dict):
        raise CompareError(f"--{label}: {path.name} is not a sample_check report")
    schema = report.get("schema")
    if schema != SCHEMA:
        shown = schema if isinstance(schema, str) and re.fullmatch(r"[a-z0-9_.]{1,60}", schema) else "unknown"
        raise CompareError(f"--{label}: schema {shown}; compare reads {SCHEMA} only (run the check again with this "
                           "version of sample_check.py)")
    items = report.get("items")
    if not isinstance(items, list) or not isinstance(report.get("tolerance"), dict) or \
            not isinstance(report.get("catalog"), dict) or not isinstance(report.get("survey"), dict):
        raise CompareError(f"--{label}: {path.name} lacks items, tolerance, catalog or survey")
    seen = set()
    for item in items:
        gtin = item.get("gtin") if isinstance(item, dict) else None
        if not isinstance(gtin, str) or not re.fullmatch(r"[0-9]{14}", gtin):
            raise CompareError(f"--{label}: an item without a GTIN-14")
        if gtin in seen:
            raise CompareError(f"--{label}: GTIN {gtin} appears twice")
        if item.get("class") not in CLASSES or not isinstance(item.get("food_ids"), list):
            raise CompareError(f"--{label}: GTIN {gtin} has no known class or no food_ids")
        seen.add(gtin)
    return report


def read_reasons(path: Path) -> dict[str, str]:
    """The owner's recorded reasons, `gtin,reason` per line (an optional header `gtin,reason`; blank lines and `#`
    comments skipped). The GTIN is normalised as the survey's is, so 13 or 14 digits name the same pack."""
    try:
        text = path.read_text(encoding="utf-8-sig")
    except OSError as exc:
        raise CompareError(f"--reasons: cannot read {path.name}: {exc.strerror}") from None
    except UnicodeDecodeError:
        raise CompareError("--reasons: the file must be UTF-8") from None
    reasons: dict[str, str] = {}
    first = True
    for line_no, line in enumerate(text.splitlines(), start=1):
        if line.strip() == "" or line.lstrip().startswith("#"):
            continue
        try:
            records = list(csv.reader([line], strict=True))
        except csv.Error:
            records = []
        if len(records) != 1 or len(records[0]) != 2:
            raise CompareError(f"--reasons line {line_no}: two fields expected, gtin,reason (quote a reason with a "
                               "comma)")
        raw_gtin, reason = records[0][0].strip(), _clean(records[0][1])
        if first and raw_gtin.casefold() == "gtin" and reason.casefold() == "reason":
            first = False
            continue
        first = False
        gtin14, problem = normalize_gtin(raw_gtin)
        if problem:
            raise CompareError(f"--reasons line {line_no}: {problem}")
        if reason == "":
            raise CompareError(f"--reasons line {line_no}: reason_missing")
        if len(reason) > MAX_REASON_CHARS:
            raise CompareError(f"--reasons line {line_no}: the reason is longer than {MAX_REASON_CHARS} characters")
        if gtin14 in reasons:
            raise CompareError(f"--reasons line {line_no}: GTIN {gtin14} has a reason already")
        reasons[gtin14] = reason
    return reasons


def _variant_mismatch(item: dict) -> bool:
    survey, catalog = item.get("survey_variant"), item.get("catalog_variant")
    return bool(survey) and bool(catalog) and survey != catalog


def worse_problems(before: dict, after: dict) -> list[str]:
    """Why a verified match (`correct` before) is no longer one, or [] when it was kept."""
    problems = []
    if after["class"] == "unknown":
        problems.append("match_lost")
    elif after["class"] == "ambiguous":
        problems.append("now_ambiguous")
    elif after["class"] == "wrong":
        problems.append(WRONG_PROBLEMS.get(after.get("reason"), "wrong"))
    if after["class"] in ("correct", "wrong") and sorted(after["food_ids"]) != sorted(before["food_ids"]):
        problems.append("food_changed")
    if _variant_mismatch(after) and not _variant_mismatch(before):
        problems.append("variant_mismatch")
    return problems


def _side(item: dict | None) -> dict | None:
    if item is None:
        return None
    return {"class": item["class"], "reason": item.get("reason"), "food_ids": list(item["food_ids"]),
            "kcal_deviation": item.get("kcal_deviation")}


def _catalog(report: dict) -> dict:
    catalog = report["catalog"]
    versions = catalog.get("dataset_versions")
    return {"label": catalog.get("label"), "dataset_versions": versions if isinstance(versions, list) else [],
            "generated_at": report.get("generated_at")}


def compare(before: dict, after: dict, reasons: dict[str, str]) -> dict:
    """Every GTIN of either report, by GTIN: kept (verified before and still), improved (verified only after),
    worse (verified before, not after: with its problems and the recorded reason or None), new (only after), lost
    (only before) and unchanged (verified in neither). Pure and deterministic."""
    if before.get("market") != after.get("market"):
        raise CompareError("the two reports are of different markets")
    tolerance = [(report["tolerance"].get("pct"), report["tolerance"].get("min_kcal")) for report in (before, after)]
    if tolerance[0] != tolerance[1]:
        raise CompareError("the two reports use different kcal tolerances: run them with the same "
                           "--kcal-tolerance-pct")
    by_before = {item["gtin"]: item for item in before["items"]}
    by_after = {item["gtin"]: item for item in after["items"]}
    entries = []
    for gtin in sorted(set(by_before) | set(by_after)):
        old, new = by_before.get(gtin), by_after.get(gtin)
        problems: list[str] = []
        if new is None:
            verdict = "lost"
        elif old is None:
            verdict = "new"
        elif old["class"] == "correct":
            problems = worse_problems(old, new)
            verdict = "worse" if problems else "kept"
        else:
            verdict = "improved" if new["class"] == "correct" else "unchanged"
        cell = new or old
        entry = {"gtin": gtin, "retailer": cell.get("retailer"), "product_type": cell.get("product_type"),
                 "verdict": verdict, "problems": problems, "before": _side(old), "after": _side(new)}
        if verdict == "worse":
            entry["reason"] = reasons.get(gtin)
        entries.append(entry)

    def tally(part: list[dict]) -> dict:
        counts = {verdict: sum(1 for e in part if e["verdict"] == verdict) for verdict in COMPARE_VERDICTS}
        counts["worse_without_reason"] = sum(1 for e in part if e["verdict"] == "worse" and e["reason"] is None)
        return counts

    keys = [(retailer, kind) for retailer in RETAILERS for kind in PRODUCT_TYPES]
    keys += sorted({(e["retailer"], e["product_type"]) for e in entries} - set(keys), key=str)
    worse = {e["gtin"] for e in entries if e["verdict"] == "worse"}
    surveys = [report["survey"].get("sha256") for report in (before, after)]
    return {"before": _catalog(before), "after": _catalog(after),
            "same_survey": bool(surveys[0]) and surveys[0] == surveys[1],
            "cells": [{"retailer": retailer, "product_type": kind,
                       **tally([e for e in entries if (e["retailer"], e["product_type"]) == (retailer, kind)])}
                      for retailer, kind in keys],
            "overall": tally(entries), "entries": entries,
            "unused_reasons": sorted(gtin for gtin in reasons if gtin not in worse)}


def _deviation(side: dict | None) -> str:
    value = None if side is None else side.get("kcal_deviation")
    return "n/a" if not isinstance(value, (int, float)) or isinstance(value, bool) else f"{value:+} kcal"


def _counts_text(counts: dict) -> str:
    return (f"kept {counts['kept']} | improved {counts['improved']} | worse {counts['worse']} "
            f"(without a reason {counts['worse_without_reason']}) | new {counts['new']} | lost {counts['lost']} | "
            f"unchanged {counts['unchanged']}")


def compare_lines(result: dict) -> list[str]:
    lines = []
    for name in ("before", "after"):
        catalog = result[name]
        lines.append(f"{name.upper()} catalog {catalog['label'] or 'unlabelled'} "
                     f"({len(catalog['dataset_versions'])} dataset versions), report of {catalog['generated_at']}")
    if not result["same_survey"]:
        lines.append("WARN the reports come from different survey files: new and lost GTINs are survey changes, "
                     "not catalog changes")
    for cell in result["cells"]:
        lines.append(f"COMPARE {cell['retailer']} / {cell['product_type']}: {_counts_text(cell)}")
    lines.append(f"COMPARE overall: {_counts_text(result['overall'])}")
    for entry in result["entries"]:
        where = f"{entry['gtin']} ({entry['retailer']} / {entry['product_type']})"
        if entry["verdict"] == "worse":
            after = entry["after"]
            recorded = f"reason recorded: {entry['reason']}" if entry["reason"] else "NO REASON RECORDED"
            lines.append(f"WORSE {where}: {', '.join(entry['problems'])}; before correct "
                         f"{_deviation(entry['before'])}, after {after['class']}/{after['reason']} "
                         f"{_deviation(after)}; {recorded}")
        elif entry["verdict"] == "lost" and entry["before"]["class"] == "correct":
            lines.append(f"LOST {where}: verified before, not in the after report")
    for gtin in result["unused_reasons"]:
        lines.append(f"NOTE a reason is recorded for {gtin}, which did not get worse")
    missing = result["overall"]["worse_without_reason"]
    lines.append(f"RESULT {'FAIL' if missing else 'PASS'}: {missing} verified matches got worse without a recorded "
                 "reason")
    return lines


def compare_main(argv: list[str]) -> int:
    parser = argparse.ArgumentParser(prog="sample_check.py compare",
                                     description="Compare two sample_check reports of the same survey, before and "
                                                 "after a catalog promote (offline). Exit 1 when a verified match "
                                                 "got worse without a recorded reason, 2 on an input error.")
    parser.add_argument("--before", type=Path, required=True, help="the report before the promote")
    parser.add_argument("--after", type=Path, required=True, help="the report after the promote")
    parser.add_argument("--reasons", type=Path, help="a CSV gtin,reason: why a verified match may get worse")
    args = parser.parse_args(argv)
    try:
        before, after = load_report(args.before, "before"), load_report(args.after, "after")
        reasons = read_reasons(args.reasons) if args.reasons else {}
        result = compare(before, after, reasons)
    except CompareError as exc:
        print(f"sample_check compare: {exc}", file=sys.stderr)
        return 2
    print("\n".join(compare_lines(result)))
    return 1 if result["overall"]["worse_without_reason"] else 0


# ---------------------------------------------------------------------------------------------------------------
# CLI


def _tolerance(raw: str) -> Decimal:
    try:
        value = Decimal(raw)
    except InvalidOperation:
        raise argparse.ArgumentTypeError("must be a number") from None
    if not value.is_finite() or value <= 0 or value > 50:
        raise argparse.ArgumentTypeError("must be above 0 and at most 50")
    return value


def parse_args(argv: list[str] | None) -> argparse.Namespace:
    parser = argparse.ArgumentParser(description="Check a supermarket survey against the RYFT food catalog "
                                                 f"(read-only). The bearer token comes from {TOKEN_ENV} only.")
    parser.add_argument("survey", type=Path, help="the survey CSV (keep real surveys out of git: *.local.csv)")
    parser.add_argument("--api-url", help="the API base URL (https; http only for localhost or 127.0.0.1)")
    parser.add_argument("--out", type=Path, help="where to write the JSON report")
    parser.add_argument("--dry-run", action="store_true", help="validate the CSV only, send no request")
    parser.add_argument("--require-full-plan", action="store_true",
                        help=f"exit 2 (before any request) unless every retailer x product type cell has exactly "
                             f"{TARGET_PER_CELL} unique GTINs")
    parser.add_argument("--kcal-tolerance-pct", type=_tolerance, default=DEFAULT_TOLERANCE_PCT,
                        help="relative tolerance in percent of the label (default 5; at least 2 kcal); "
                             "a review heuristic, not the EU legal tolerance")
    parser.add_argument("--delimiter", choices=[",", ";"], default=",", help="the CSV delimiter (default ,)")
    parser.add_argument("--catalog-label", type=_catalog_label,
                        help="which catalog this run checks, e.g. the active release ID from `run_etl.py --status` "
                             "(kept in the report's `catalog.label`; `compare` prints it)")
    return parser.parse_args(argv)


def _catalog_label(raw: str) -> str:
    if not CATALOG_LABEL_PATTERN.fullmatch(raw):
        raise argparse.ArgumentTypeError("1 to 100 of A-Z a-z 0-9 . _ : / -, starting with a letter or digit")
    return raw


def main(argv: list[str] | None = None, *, env: dict[str, str] | None = None, sleep=time.sleep,
         min_interval: float = MIN_INTERVAL_S, today: date | None = None) -> int:
    argv = sys.argv[1:] if argv is None else list(argv)
    if argv[:1] == ["compare"]:
        return compare_main(argv[1:])
    args = parse_args(argv)
    env = os.environ if env is None else env
    try:
        check_paths(args.survey, args.out, args.dry_run)
    except ValueError as exc:
        print(f"sample_check: {exc}", file=sys.stderr)
        return 2
    try:
        survey = read_survey(args.survey, args.delimiter, today)
    except SurveyError as exc:
        print(f"sample_check: {exc}", file=sys.stderr)
        return 2
    items = dedupe(survey.rows)
    for rejected in survey.rejected:
        print(f"REJECTED line {rejected['line']}: {rejected['reason']}", file=sys.stderr)
    incomplete = args.require_full_plan and not coverage(items)["complete"]
    if args.dry_run:
        print(_dry_run_summary(survey, items))
        if incomplete:
            print("sample_check: the plan is not met (--require-full-plan)", file=sys.stderr)
        return 2 if survey.rejected or incomplete else 0
    if survey.rejected:
        print("sample_check: fix or delete the rejected rows first (nothing was sent)", file=sys.stderr)
        return 2
    if incomplete:
        print("\n".join(coverage_lines(coverage(items))))
        print("sample_check: the plan is not met (--require-full-plan; nothing was sent)", file=sys.stderr)
        return 2
    if not args.api_url or not args.out:
        print("sample_check: --api-url and --out are required without --dry-run", file=sys.stderr)
        return 2
    try:
        base = validate_api_url(args.api_url)
        api = Api(base, read_token(env), min_interval=min_interval, sleep=sleep)
    except (ValueError, ApiError) as exc:
        print(f"sample_check: {exc}", file=sys.stderr)
        return 2
    checked = [item for item in items if not item.conflict_fields]
    results = []
    try:
        for n, item in enumerate(checked, start=1):
            results.append(check_item(api, item, args.kcal_tolerance_pct))
            if n % 25 == 0:
                print(f"checked {n}/{len(checked)} GTINs", file=sys.stderr)
    except ApiError as exc:
        print(f"sample_check: {exc} (after {len(results)} of {len(checked)} GTINs; no report written)",
              file=sys.stderr)
        return 3
    report = build_report(survey, items, results, base, args.kcal_tolerance_pct, api.requests, args.catalog_label)
    _write_report(args.out, report)
    print(text_summary(report))
    print(f"Report: {args.out}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
