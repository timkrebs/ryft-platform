"""Check a field survey of supermarket packs against the RYFT food catalog (read-only, offline tool).

The owner fills in a CSV in the shop (see SAMPLE_CHECK.md and sample_check.template.csv), then runs:

    RYFT_SAMPLE_TOKEN=... python sample_check.py survey.local.csv --api-url https://<api host> --out report.local.json
    python sample_check.py survey.local.csv --dry-run

Per GTIN (deduplicated) it asks `POST /v1/nutrition/foods/barcode`, `GET /v1/nutrition/foods/{id}` and
`POST /v1/nutrition/foods/search` (market DE, language de) and classifies the barcode as correct, ambiguous, unknown
or wrong. The report holds GTINs, chains, classes, reasons, kcal values and catalog food IDs; it never holds the
search text, the token or an account ID. Standard library only.
"""

from __future__ import annotations

import argparse
import csv
import http.client
import json
import os
import re
import sys
import time
import urllib.error
import urllib.parse
import urllib.request
import uuid
from dataclasses import dataclass, field
from datetime import date, datetime, timezone
from decimal import Decimal, InvalidOperation
from email.utils import parsedate_to_datetime
from pathlib import Path

TOKEN_ENV = "RYFT_SAMPLE_TOKEN"
MARKET = "DE"
LANGUAGE = "de"
COLUMNS = ("gtin", "chain", "survey_date", "product_name", "brand", "variant", "kcal", "reference_amount",
           "reference_unit")
REFERENCE_AMOUNT = Decimal(100)
REFERENCE_UNITS = ("g", "ml")
CLASSES = ("correct", "ambiguous", "unknown", "wrong")

# A review heuristic for the survey, not the EU legal tolerance for declared energy.
DEFAULT_TOLERANCE_PCT = Decimal(5)
MIN_TOLERANCE_KCAL = Decimal(2)
MAX_KCAL = Decimal(900)  # 100 g of pure fat; nothing on a label per 100 g or 100 ml lies above it.
TOP_N = 5
# The API's search limits (backend: query up to 100 characters).
MAX_QUERY_CHARS = 100
MAX_NAME_CHARS = 200
MAX_CHAIN_CHARS = 40
MAX_ROWS = 5000

# Targets: what the survey should show. Printed as targets, never as a measurement.
TARGET_CORRECT_OVERALL_PCT = 95
TARGET_CORRECT_PER_CHAIN_PCT = 90
TARGET_SILENT_WRONG = 0

# Politeness: at most 5 requests per second, bounded retries on 429/503 and on transport errors.
MIN_INTERVAL_S = 0.2
MAX_ATTEMPTS = 4
MAX_RETRY_AFTER_S = 60
TIMEOUT_S = 15
MAX_RESPONSE_BYTES = 2 * 1024**2
USER_AGENT = "RYFT-Sample-Check/1.0"
LOCAL_HOSTS = ("localhost", "127.0.0.1", "::1")  # the same set as off_de_report.py
TEMPLATE = Path(__file__).resolve().with_name("sample_check.template.csv")

# The spelling every report uses for the chains in the survey brief; other chains are kept as written.
KNOWN_CHAINS = {name.casefold(): name for name in (
    "Rewe", "Edeka", "Aldi Süd", "Aldi Nord", "Lidl", "Kaufland", "dm", "Rossmann", "Netto", "Penny", "Norma",
    "Globus", "Marktkauf", "Tegut",
)}

KCAL_PATTERN = re.compile(r"^\d{1,4}(?:[.,]\d{1,2})?$")
DATE_PATTERN = re.compile(r"^\d{4}-\d{2}-\d{2}$")


class SurveyError(Exception):
    """The survey file as a whole cannot be read (not a row problem)."""


class ApiError(Exception):
    """A request failed. The message never holds the token, a request body or the search text."""


# ---------------------------------------------------------------------------------------------------------------
# GTIN


def gs1_valid(digits: str) -> bool:
    """The GS1 check digit, the same rule as the API (backend/internal/nutrition.GTIN)."""
    total = 0
    for i, ch in enumerate(digits):
        n = ord(ch) - ord("0")
        if (len(digits) - i) % 2 == 0:
            n *= 3
        total += n
    return total % 10 == 0


def normalize_gtin(raw: str) -> tuple[str | None, str | None]:
    """Returns (the 14-digit GTIN, None) or (None, a reason). Leading zeros count; nothing is padded from a guess."""
    if raw == "":
        return None, "gtin_missing"
    if not raw.isascii() or not raw.isdigit():
        return None, "gtin_not_digits"
    if len(raw) not in (8, 12, 13, 14):
        return None, "gtin_length"
    if raw.strip("0") == "":
        return None, "gtin_all_zero"
    if not gs1_valid(raw):
        return None, "gtin_check_digit"
    return raw.rjust(14, "0"), None


# ---------------------------------------------------------------------------------------------------------------
# The survey CSV


@dataclass(frozen=True)
class Row:
    line: int
    gtin: str  # as written (validated)
    gtin14: str
    chain: str
    survey_date: str
    product_name: str
    brand: str
    variant: str
    kcal: Decimal
    reference_unit: str

    @property
    def staple(self) -> bool:
        return self.brand == ""

    def query(self) -> str:
        return f"{self.brand} {self.product_name}" if self.brand else self.product_name


@dataclass
class Survey:
    rows: list[Row] = field(default_factory=list)
    rejected: list[dict] = field(default_factory=list)
    lines: int = 0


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
    gtin_raw = values["gtin"].strip()
    gtin14, reason = normalize_gtin(gtin_raw)
    if reason:
        return None, reason
    chain_raw = _clean(values["chain"])
    if chain_raw == "":
        return None, "chain_missing"
    if len(chain_raw) > MAX_CHAIN_CHARS:
        return None, "chain_too_long"
    chain = KNOWN_CHAINS.get(chain_raw.casefold(), chain_raw)
    survey_date = _parse_date(values["survey_date"].strip(), today)
    if survey_date is None:
        return None, "survey_date_invalid"
    product_name = _clean(values["product_name"])
    if product_name == "":
        return None, "product_name_missing"
    if len(product_name) > MAX_NAME_CHARS:
        return None, "product_name_too_long"
    brand = _clean(values["brand"])
    if len(brand) > MAX_NAME_CHARS:
        return None, "brand_too_long"
    variant = _clean(values["variant"])
    if len(variant) > MAX_NAME_CHARS:
        return None, "variant_too_long"
    kcal = _parse_kcal(values["kcal"].strip())
    if kcal is None:
        return None, "kcal_invalid"
    if values["reference_amount"].strip() != "100":
        return None, "reference_amount_not_100"
    reference_unit = values["reference_unit"].strip()
    if reference_unit not in REFERENCE_UNITS:
        return None, "reference_unit_invalid"
    row = Row(line, gtin_raw, gtin14, chain, survey_date, product_name, brand, variant, kcal, reference_unit)
    if len(row.query()) > MAX_QUERY_CHARS:
        return None, "search_text_too_long"
    return row, None


def read_survey(path: Path, delimiter: str = ",", today: date | None = None) -> Survey:
    """Reads the survey. Blank lines and lines starting with `#` are skipped; the first other line is the header."""
    today = today or date.today()
    try:
        text = path.read_text(encoding="utf-8-sig")
    except UnicodeDecodeError as exc:
        raise SurveyError("the survey must be UTF-8") from exc
    except OSError as exc:
        raise SurveyError(f"cannot read the survey: {exc.strerror}") from exc
    survey = Survey()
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
    """One deduplicated GTIN: the first row it was written in, and every chain it was surveyed in."""
    row: Row
    chains: list[str]
    conflict_fields: list[str]


def dedupe(rows: list[Row]) -> list[Item]:
    by_gtin: dict[str, Item] = {}
    for row in rows:
        item = by_gtin.get(row.gtin14)
        if item is None:
            by_gtin[row.gtin14] = Item(row, [row.chain], [])
            continue
        if row.chain not in item.chains:
            item.chains.append(row.chain)
        first = item.row
        if row.kcal != first.kcal and "kcal" not in item.conflict_fields:
            item.conflict_fields.append("kcal")
        if row.reference_unit != first.reference_unit and "reference_unit" not in item.conflict_fields:
            item.conflict_fields.append("reference_unit")
        if row.variant.casefold() != first.variant.casefold() and "variant" not in item.conflict_fields:
            item.conflict_fields.append("variant")
    return list(by_gtin.values())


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
    chains: list[str]
    staple: bool
    klass: str
    reason: str
    food_ids: list[str]
    label_kcal: Decimal
    reference_unit: str
    catalog_kcal: Decimal | None = None
    name_search: str = "not_applicable"  # found | not_found | not_applicable
    name_search_rank: int | None = None


def check_item(api: Api, item: Item, pct: Decimal) -> Result:
    row = item.row
    out = api.barcode(row.gtin)
    ids = [match["id"].lower() for match in out["matches"]]
    result = Result(row.gtin14, list(item.chains), row.staple, "unknown", "no_match", ids, row.kcal,
                    row.reference_unit)
    if out["conflicted"] or len(ids) > 1:
        result.klass, result.reason = "ambiguous", "truncated" if out.get("truncated") is True else "conflicted"
    elif len(ids) == 1:
        klass, reason, catalog = energy_check(api.detail(ids[0]), row.kcal, row.reference_unit, pct)
        result.klass, result.reason, result.catalog_kcal = klass, reason, catalog
    _check_name_search(api, row, result, pct)
    return result


def _check_name_search(api: Api, row: Row, result: Result, pct: Decimal) -> None:
    """Branded: the barcode's single food is among the top 5. Staple: a generic top-5 food has the label's kcal."""
    single = result.food_ids[0] if len(result.food_ids) == 1 and result.klass != "ambiguous" else None
    if not row.staple and single is None:
        return
    foods = api.search(row.query())
    result.name_search = "not_found"
    for rank, food in enumerate(foods, start=1):
        food_id = food["id"].lower()
        if row.staple:
            if food.get("type") != "generic":
                continue
            klass, _, _ = energy_check(api.detail(food_id), row.kcal, row.reference_unit, pct)
            hit = klass == "correct"
        else:
            hit = food_id == single
        if hit:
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
            "branded": _name_split(results, staple=False),
            "staples": _name_split(results, staple=True),
        },
    }


def _name_split(results: list[Result], *, staple: bool) -> dict:
    part = [r for r in results if r.staple == staple and r.name_search != "not_applicable"]
    found = sum(1 for r in part if r.name_search == "found")
    return {"checked": len(part), "found": found, "found_share_pct": _share(found, len(part))}


def _meets(numerator: int, denominator: int, pct: int) -> bool:
    return denominator > 0 and numerator * 100 >= pct * denominator


def targets(results: list[Result], chains: list[str]) -> list[dict]:
    out = []
    correct = sum(1 for r in results if r.klass == "correct")
    out.append({"target": f"correct overall >= {TARGET_CORRECT_OVERALL_PCT} %", "scope": "overall",
                "measured_pct": _share(correct, len(results)),
                "pass": _meets(correct, len(results), TARGET_CORRECT_OVERALL_PCT)})
    for chain in chains:
        part = [r for r in results if chain in r.chains]
        hits = sum(1 for r in part if r.klass == "correct")
        out.append({"target": f"correct per chain >= {TARGET_CORRECT_PER_CHAIN_PCT} %", "scope": chain,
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
                 requests: int) -> dict:
    # Chains with at least one checked GTIN; a GTIN that is only a survey conflict is listed under `conflicts`.
    chains = sorted({chain for r in results for chain in r.chains}, key=str.casefold)
    dates = sorted(row.survey_date for row in survey.rows)
    parts = urllib.parse.urlsplit(api_url)
    return {
        "schema": "ryft.sample_check.v1",
        "generated_at": datetime.now(timezone.utc).replace(microsecond=0).isoformat().replace("+00:00", "Z"),
        "api": f"{parts.scheme}://{parts.netloc}",
        "market": MARKET,
        "language": LANGUAGE,
        "requests": requests,
        "tolerance": {"pct": _number(pct), "min_kcal": _number(MIN_TOLERANCE_KCAL),
                      "rule": "|catalog - label| <= max(pct % of label, min_kcal), same reference amount and unit",
                      "note": "a review heuristic for this survey, not the EU legal tolerance"},
        "survey": {
            "data_rows": survey.lines,
            "valid_rows": len(survey.rows),
            "rejected_rows": survey.rejected,
            "unique_gtins": len(items),
            "first_date": dates[0] if dates else None,
            "last_date": dates[-1] if dates else None,
            "conflicts": [{"gtin": item.row.gtin14, "chains": item.chains, "fields": item.conflict_fields}
                          for item in items if item.conflict_fields],
        },
        "overall": summarize(results),
        "chains": {chain: summarize([r for r in results if chain in r.chains]) for chain in chains},
        "targets": targets(results, chains),
        "wrong": [_result_json(r) for r in results if r.klass == "wrong"],
        "items": [_result_json(r) for r in results],
    }


def _result_json(r: Result) -> dict:
    return {"gtin": r.gtin, "chains": r.chains, "staple": r.staple, "class": r.klass, "reason": r.reason,
            "food_ids": r.food_ids, "label_kcal": _number(r.label_kcal), "catalog_kcal": _number(r.catalog_kcal),
            "reference": f"100 {r.reference_unit}", "name_search": r.name_search,
            "name_search_rank": r.name_search_rank}


def _pct(value) -> str:
    return "n/a" if value is None else f"{value:.1f} %"


def text_summary(report: dict) -> str:
    s, o = report["survey"], report["overall"]
    lines = [
        f"Survey: {s['valid_rows']} rows, {s['unique_gtins']} GTINs, {len(s['conflicts'])} survey conflicts "
        f"(not counted), {len(s['rejected_rows'])} rejected rows.",
        "Measured overall: " + ", ".join(f"{k} {v}" for k, v in o["classes"].items())
        + f"; correct {_pct(o['correct_share_pct'])}; energy share {_pct(o['energy_share_pct'])} "
        f"of {o['energy_comparable']}; name search {_pct(o['name_search']['found_share_pct'])} "
        f"of {o['name_search']['checked']}.",
    ]
    for chain, part in report["chains"].items():
        lines.append(f"Measured {chain}: {part['gtins']} GTINs, correct {_pct(part['correct_share_pct'])}, "
                     f"wrong {part['classes']['wrong']}, name search {_pct(part['name_search']['found_share_pct'])}.")
    for target in report["targets"]:
        measured = _pct(target["measured_pct"]) if "measured_pct" in target else str(target["measured"])
        lines.append(f"TARGET {target['target']} [{target['scope']}]: measured {measured} -> "
                     f"{'PASS' if target['pass'] else 'FAIL'}")
    for wrong in report["wrong"]:
        lines.append(f"WRONG {wrong['gtin']} ({', '.join(wrong['chains'])}): {wrong['reason']}, label "
                     f"{wrong['label_kcal']} kcal/{wrong['reference']}, catalog {wrong['catalog_kcal']}, "
                     f"food {wrong['food_ids'][0]}")
    for conflict in s["conflicts"]:
        lines.append(f"SURVEY CONFLICT {conflict['gtin']} ({', '.join(conflict['chains'])}): "
                     f"{', '.join(conflict['fields'])} differ between rows")
    return "\n".join(lines)


def _dry_run_summary(survey: Survey, items: list[Item]) -> str:
    chains = sorted({chain for item in items for chain in item.chains}, key=str.casefold)
    unknown = [chain for chain in chains if chain.casefold() not in KNOWN_CHAINS]
    conflicts = [item for item in items if item.conflict_fields]
    lines = [f"Dry run: {survey.lines} data rows, {len(survey.rows)} valid, {len(survey.rejected)} rejected, "
             f"{len(items)} GTINs, {len(conflicts)} survey conflicts. No request was sent.",
             f"Chains: {', '.join(chains) if chains else '-'}"]
    if unknown:
        lines.append(f"Chains not in the known list (check the spelling): {', '.join(unknown)}")
    for item in conflicts:
        lines.append(f"SURVEY CONFLICT {item.row.gtin14} ({', '.join(item.chains)}): "
                     f"{', '.join(item.conflict_fields)} differ between rows")
    return "\n".join(lines)


def _write_report(path: Path, report: dict) -> None:
    tmp = path.with_name(path.name + ".tmp")
    fd = os.open(tmp, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with os.fdopen(fd, "w", encoding="utf-8") as handle:
        json.dump(report, handle, ensure_ascii=False, indent=2)
        handle.write("\n")
    os.replace(tmp, path)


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
    parser.add_argument("--kcal-tolerance-pct", type=_tolerance, default=DEFAULT_TOLERANCE_PCT,
                        help="relative tolerance in percent of the label (default 5; at least 2 kcal); "
                             "a review heuristic, not the EU legal tolerance")
    parser.add_argument("--delimiter", choices=[",", ";"], default=",", help="the CSV delimiter (default ,)")
    return parser.parse_args(argv)


def main(argv: list[str] | None = None, *, env: dict[str, str] | None = None, sleep=time.sleep,
         min_interval: float = MIN_INTERVAL_S, today: date | None = None) -> int:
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
    if args.dry_run:
        print(_dry_run_summary(survey, items))
        return 2 if survey.rejected else 0
    if survey.rejected:
        print("sample_check: fix or delete the rejected rows first (nothing was sent)", file=sys.stderr)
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
    report = build_report(survey, items, results, base, args.kcal_tolerance_pct, api.requests)
    _write_report(args.out, report)
    print(text_summary(report))
    print(f"Report: {args.out}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
