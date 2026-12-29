#!/usr/bin/env python3
"""Open Food Facts, Germany by country of sale: a dry-run report and, on a throwaway database, size and latency.

`report` reads the rows whose `countries_tags` contain `en:germany` (the country of sale, not the EAN prefix) at one
immutable dataset revision, runs them through the import's own prefilter and `transform.off_food`, and prints one JSON
object: rows in, accepted, rejected by reason, duplicate GTINs, private labels, variants and leading zeros. It writes
nothing and connects to no database.

`measure` writes a representative batch of those rows with the import path (`import_pg.load_batch` as
`ryft_nutrition_etl`) into a throwaway local database, measures sizes, WAL and temp bytes around it, projects them onto
the whole German subset of a `report`, and times the barcode lookup and `nutrition.search_foods_v2` with EXPLAIN ANALYZE.
It refuses any database that is not on this machine.

No product names are printed: only counts, GTINs (the top 20 duplicates) and one common search word.
"""

from __future__ import annotations

import argparse
import json
import math
import os
import re
import sys
import time
import unicodedata
import uuid
from collections import Counter, defaultdict
from collections.abc import Iterable, Iterator
from dataclasses import dataclass, field
from pathlib import Path
from tempfile import TemporaryDirectory

import duckdb
import httpx

from categorizer import normalize
from download import CLIENT_HEADERS, OFF_REPO, Release, resolve_off
from extract import batches, connection, off_projection
from transform import Reject, gtin, off_food

COUNTRY = "en:germany"
GERMAN_PREFIX = ("400", "440")  # GS1 Germany; informational only, the filter is the country of sale
REVISION = re.compile(r"[a-f0-9]{40}")
GIB = 1024**3
DISK_BYTES = 8 * GIB  # the database disk the projection is set against
TOP_GTINS = 20
PROBE_RUNS = 41  # the first run warms the cache and is dropped, as in nutrition_performance_test.go
ETL_ROLE = "ryft_nutrition_etl"
API_ROLE = "ryft_api"
# A fixed account for the latency probes, so a rerun on the same database reuses its row.
PROBE_ACCOUNT = uuid.uuid5(uuid.NAMESPACE_URL, "https://ryftlab.de/etl/off-de-report")
LOCAL_HOSTS = {"localhost", "127.0.0.1", "::1"}
EXTRA_COLUMNS = ("product_quantity", "quantity")

# German retailers' own brands. A HEURISTIC: an exact match on the folded brand (lowercase, no accents, letters and
# digits only) against this list, for any of a row's comma-separated brands. It misses spellings that are not here and
# cannot tell a retailer's brand from a manufacturer of the same name. Alnatura is a manufacturer and retailer whose
# products are sold elsewhere too: deliberately NOT on the list. Extend it in a reviewed diff, never at run time.
PRIVATE_LABELS = (
    # REWE group (REWE, PENNY)
    "ja!", "REWE", "REWE Bio", "REWE Beste Wahl", "REWE Feine Welt", "REWE to go", "Penny", "Naturgut",
    # EDEKA group (EDEKA, Netto Marken-Discount)
    "EDEKA", "EDEKA Bio", "EDEKA Herzstücke", "Gut & Günstig", "Gut&Günstig", "GUT&GÜNSTIG", "Netto",
    "BioBio",
    # Schwarz group (Lidl, Kaufland)
    "Lidl", "Milbona", "Pilos", "Solevita", "Crownfield", "Favorina", "Freeway", "Alesto", "Chef Select", "Deluxe",
    "Bio Organic", "Vemondo", "Lord Nelson", "Sondey", "Fin Carré", "Kania", "Combino", "Baresa", "Vitasia",
    "Eridanous", "Nautica", "Dulano", "Realvalle", "Snack Day", "Trattoria Alfredo", "Italiamo", "Belbake",
    "K-Classic", "K-Bio", "K-Favourites", "K-to-go", "K-Free",
    # ALDI Nord and ALDI SÜD
    "Aldi", "Milsani", "Gut Bio", "GutBio", "Lyttos", "Moser Roth", "Golden Bridge", "Rio d'Oro", "River",
    "Cucina Nobile", "Asia Green Garden", "Choceur", "Knusperone", "Le Gusto", "Gartenkrone", "Biotrend",
    "Just Veg!", "Mein Veggie Tag",
    # Drugstores and others
    "dm Bio", "dmBio", "Rossmann", "enerBiO", "Norma", "Globus",
)


def fold(value: str) -> str:
    """Lowercase, without accents, letters and digits only: `Gut & Günstig` and `GUT&GÜNSTIG` give `gutgunstig`."""
    decomposed = unicodedata.normalize("NFKD", value.casefold().replace("ß", "ss"))
    return "".join(c for c in decomposed if c.isalnum() and not unicodedata.combining(c))


PRIVATE_LABEL_KEYS = frozenset(fold(brand) for brand in PRIVATE_LABELS) - {""}

# Variants by name or pack size (a heuristic as well). The fat and sugar patterns run on the lowercase name.
FAT = re.compile(r"(\d+(?:[.,]\d+)?)\s*%\s*fett\w*|\b(light|fettarm\w*|halbfett\w*)\b")
SUGAR_FREE = re.compile(r"\b(zuckerfrei\w*|ohne\s+zucker(?:zusatz)?|zero)\b")
QUANTITY = re.compile(r"\b\d+(?:[.,]\d+)?\s*(?:x\s*\d+(?:[.,]\d+)?\s*)?(?:kg|g|ml|cl|dl|l)\b")


@dataclass
class Report:
    """The counters of one `report` run. `add` takes one German row; `result` is the JSON body."""

    rows_in: int = 0
    accepted: int = 0
    prefilter: Counter = field(default_factory=Counter)
    transform: Counter = field(default_factory=Counter)
    barcode_detail: Counter = field(default_factory=Counter)
    german_prefix: int = 0
    starts_with_zero: int = 0
    int_loses_digits: int = 0
    gtin_violations: int = 0
    rows_per_gtin: Counter = field(default_factory=Counter)
    accepted_per_gtin: Counter = field(default_factory=Counter)
    codes_per_gtin: dict = field(default_factory=lambda: defaultdict(set))
    private_label: Counter = field(default_factory=Counter)
    no_brand: int = 0
    groups: dict = field(default_factory=lambda: defaultdict(set))

    def add(self, row: dict, version: str):
        """Count one row whose countries_tags contain en:germany. Returns the accepted Food, or None."""
        self.rows_in += 1
        code = row["code"]
        if code is not None:
            self.starts_with_zero += code.startswith("0")
            # str(int(code)) != code, without int() (which refuses over 4,300 digits): an integer drops leading zeros.
            if len(code) > 1 and code[0] == "0" and re.fullmatch(r"[0-9]+", code):
                self.int_loses_digits += 1
            self.german_prefix += german_prefix(code)
        reason = prefilter_reason(row)
        if reason is not None:
            self.prefilter[reason] += 1
            return None
        normalized = gtin(code)
        if normalized is None:
            self.barcode_detail[barcode_problem(code)] += 1
        else:
            if len(normalized) != 14 or not normalized.endswith(code):
                self.gtin_violations += 1
            self.rows_per_gtin[normalized] += 1
            self.codes_per_gtin[normalized].add(code)
        try:
            food = off_food(row, version)
        except Reject as invalid:
            self.transform[str(invalid)] += 1
            return None
        self.accepted += 1
        self.accepted_per_gtin[food.gtin] += 1
        if food.external_id != code:
            self.gtin_violations += 1
        brand = private_label(row.get("brands"))
        if brand is not None:
            self.private_label[brand] += 1
        brand_key = normalize(food.brand)
        if not brand_key:
            self.no_brand += 1
        else:
            stem, signature = variant_signature(food.name, row.get("product_quantity"), row.get("product_quantity_unit"),
                                                row.get("quantity"))
            if stem:
                self.groups[(brand_key, stem)].add(signature)
        return food

    def result(self) -> dict:
        rejected = {f"prefilter_{reason}": count for reason, count in self.prefilter.items()}
        rejected.update(self.transform)
        multiple = {key: rows for key, rows in self.rows_per_gtin.items() if rows > 1}
        top = sorted(multiple.items(), key=lambda item: (-item[1], item[0]))[:TOP_GTINS]
        variant_groups = [signatures for signatures in self.groups.values() if len(signatures) > 1]
        dimensions = Counter()
        for signatures in variant_groups:
            for index, name in enumerate(("fat", "sugar_free", "pack_size")):
                if len({signature[index] for signature in signatures}) > 1:
                    dimensions[name] += 1
        private = sum(self.private_label.values())
        return {
            "rows_in": self.rows_in,
            "accepted": self.accepted,
            "rejected": sum(rejected.values()),
            "reject_reasons": dict(sorted(rejected.items())),
            "invalid_barcode_checksum_detail": dict(sorted(self.barcode_detail.items())),
            "german_prefix_400_440": self.german_prefix,
            "duplicate_gtins": {
                "gtins_with_several_rows": len(multiple),
                "rows_in_them": sum(multiple.values()),
                "gtins_with_several_codes": sum(len(codes) > 1 for codes in self.codes_per_gtin.values()),
                "gtins_with_several_accepted": sum(count > 1 for count in self.accepted_per_gtin.values()),
                "top": [{"gtin": key, "rows": rows, "codes": len(self.codes_per_gtin[key]),
                         "accepted": self.accepted_per_gtin.get(key, 0)} for key, rows in top],
            },
            "private_label": {
                "heuristic": True,
                "count": private,
                "share_of_accepted": share(private, self.accepted),
                "by_brand": dict(sorted(self.private_label.items(), key=lambda item: (-item[1], item[0]))),
            },
            "variants": {
                "heuristic": True,
                "accepted_without_brand": self.no_brand,
                "groups": len(self.groups),
                "groups_with_variants": len(variant_groups),
                "distinct_variants_in_them": sum(len(signatures) for signatures in variant_groups),
                "by_dimension": {name: dimensions[name] for name in ("fat", "sugar_free", "pack_size")},
            },
            "leading_zeros": {
                "codes_starting_with_0": self.starts_with_zero,
                "int_would_lose_digits": self.int_loses_digits,
                "gtin_violations": self.gtin_violations,
                "gtin_keeps_leading_zeros": self.gtin_violations == 0,
            },
        }


def share(part: int, whole: int) -> float:
    return round(part / whole, 4) if whole else 0.0


def german_prefix(code: str | None) -> bool:
    """A GS1 Germany prefix (400 to 440) on an EAN-13, an EAN-8, or a GTIN-14 with a leading 0. Mirrors PREFIX_SQL."""
    if code is None or not re.fullmatch(r"[0-9]+", code):
        return False
    if len(code) in (8, 13):
        prefix = code[:3]
    elif len(code) == 14 and code[0] == "0":
        prefix = code[1:4]
    else:
        return False
    return GERMAN_PREFIX[0] <= prefix <= GERMAN_PREFIX[1]


PREFIX_SQL = f"""(regexp_full_match(code, '[0-9]+') AND (CASE
    WHEN length(code) IN (8, 13) THEN substr(code, 1, 3)
    WHEN length(code) = 14 AND substr(code, 1, 1) = '0' THEN substr(code, 2, 3) END)
    BETWEEN '{GERMAN_PREFIX[0]}' AND '{GERMAN_PREFIX[1]}')"""


def prefilter_reason(row: dict) -> str | None:
    """Why extract.off_rows' SQL would drop this row, in its order, or None if it passes. `_ryft_obsolete` is its
    `coalesce(TRY_CAST(obsolete AS BOOLEAN), false)`, computed in the same SQL."""
    code = row["code"]
    if code is None:
        return "no_code"
    if not 8 <= len(code) <= 14:
        return "bad_length"
    if not re.fullmatch(r"[0-9]{8,14}", code):
        return "non_digit"
    if row.get("_ryft_obsolete"):
        return "obsolete"
    return None


def barcode_problem(code: str) -> str:
    """Why transform.gtin refused a code that passed the prefilter (all are counted as invalid_barcode_checksum)."""
    if len(code) not in (8, 12, 13, 14):
        return "not_a_gtin_length"
    if not code.strip("0"):
        return "all_zeros"
    return "check_digit"


def private_label(brands: str | None) -> str | None:
    """The folded key of the first of a row's brands on PRIVATE_LABELS, or None."""
    for part in (brands or "").split(","):
        key = fold(part)
        if key in PRIVATE_LABEL_KEYS:
            return key
    return None


def pack_size(quantity, unit, text) -> str | None:
    """`500g` from product_quantity and its unit, else the folded `quantity` text, else None."""
    raw = str(quantity).strip().replace(",", ".") if quantity is not None else ""
    try:
        value = float(raw)
    except ValueError:
        value = None
    if value is not None and math.isfinite(value) and value > 0:
        return f"{value:g}{(unit or '').strip().lower()}"
    folded = fold(text or "")
    return folded or None


def variant_signature(name: str, quantity=None, unit=None, text=None) -> tuple[str, tuple]:
    """The name stem without fat, sugar and quantity markers, and the variant (fat, sugar-free, pack size).

    Two accepted rows with the same normalized brand and stem but different signatures are variants of one product.
    A pack size written in the name counts when product_quantity and quantity are both empty."""
    lower = name.lower()
    fat = tuple(sorted({(number or word).replace(",", ".") for number, word in FAT.findall(lower)}))
    sugar = bool(SUGAR_FREE.search(lower))
    in_name = [re.sub(r"\s+", "", found.replace(",", ".")) for found in QUANTITY.findall(lower)]
    size = pack_size(quantity, unit, text) or (in_name[0] if in_name else None)
    stem = normalize(QUANTITY.sub(" ", SUGAR_FREE.sub(" ", FAT.sub(" ", lower))))
    return stem, (fat, sugar, size)


def nearest_rank(samples: list[float], fraction: float) -> float:
    """The nearest-rank percentile: of 40 samples, p50 is the 20th and p95 the 38th (samples[37] in the Go test)."""
    if not samples:
        raise ValueError("no samples")
    ordered = sorted(samples)
    return ordered[max(math.ceil(fraction * len(ordered)), 1) - 1]


def project(*, growth_bytes: int, wal_bytes: int, temp_bytes: int, batches_written: int, written: int,
            de_accepted: int, batch_foods: int = 0, disk_bytes: int = DISK_BYTES) -> dict:
    """Project a measured batch onto the whole German subset. Pure: the numbers and the arithmetic as text.

    Bytes per food are the growth of the nutrition tables (heap, TOAST and indexes) over the foods written. WAL is
    linear in the foods written and counted in full, as if no segment were recycled during the import (worst case:
    WAL kept for a replica or point-in-time recovery). Temp files live for one batch's transaction, so the peak is the
    mean per batch, not the sum. pg_stat_database.temp_bytes counts sort and hash spill files only, NOT the storage
    of the COPY staging TEMP table (etl_batch, dropped at commit): that is estimated as bytes per food x the largest
    batch (`batch_foods`), the same data without the catalog's indexes, and added to the peak."""
    if written <= 0 or batches_written <= 0:
        raise ValueError("the measured batch wrote no food; nothing to project")
    per_food = growth_bytes / written
    wal_per_food = wal_bytes / written
    temp_per_batch = temp_bytes / batches_written
    staging = per_food * batch_foods
    catalog = per_food * de_accepted
    wal = wal_per_food * de_accepted
    peak = wal + temp_per_batch + staging
    total = catalog + peak
    return {
        "bytes_per_food": round(per_food, 1),
        "wal_bytes_per_food": round(wal_per_food, 1),
        "temp_bytes_per_batch": round(temp_per_batch, 1),
        "staging_table_bytes_estimate": round(staging),
        "projected_catalog_bytes": round(catalog),
        "projected_wal_bytes": round(wal),
        "import_peak_bytes": round(peak),
        "catalog_plus_peak_bytes": round(total),
        "disk_bytes": disk_bytes,
        "share_of_disk": round(total / disk_bytes, 4),
        "arithmetic": [
            f"bytes per food = {growth_bytes} B growth / {written} foods written = {per_food:,.1f} B",
            f"catalog = {per_food:,.1f} B x {de_accepted} accepted DE foods = {catalog:,.0f} B ({catalog / GIB:.3f} GiB)",
            f"WAL = {wal_bytes} B / {written} foods x {de_accepted} = {wal:,.0f} B ({wal / GIB:.3f} GiB)",
            f"temp peak = {temp_bytes} B / {batches_written} batches = {temp_per_batch:,.0f} B "
            "(pg_stat_database.temp_bytes: spill files only, not the COPY staging TEMP table)",
            f"staging TEMP table (estimate) = {per_food:,.1f} B x {batch_foods} foods in the largest batch = {staging:,.0f} B",
            f"import peak = WAL {wal:,.0f} B + temp {temp_per_batch:,.0f} B + staging {staging:,.0f} B = {peak:,.0f} B "
            f"({peak / GIB:.3f} GiB)",
            f"catalog + peak = {total:,.0f} B = {total / GIB:.3f} GiB of {disk_bytes / GIB:.0f} GiB "
            f"({100 * total / disk_bytes:.1f} %)",
        ],
    }


def check_digit(body: str) -> str:
    """The GS1 check digit for `body`, as transform.gtin verifies it."""
    total = sum(int(n) * (3 if pos % 2 == 0 else 1) for pos, n in enumerate(reversed(body)))
    return str((10 - total % 10) % 10)


# --- reading ---------------------------------------------------------------------------------------------------------


def revision(value: str) -> str:
    if not REVISION.fullmatch(value):
        raise argparse.ArgumentTypeError("expected a 40-character lowercase hex dataset revision")
    return value


def release(args: argparse.Namespace) -> Release:
    """The pinned source. A local Parquet never touches the network; --revision is used as given; otherwise the
    immutable revision is resolved once, here, and every read uses its resolve/<sha>/food.parquet URL."""
    if args.off_parquet is not None:
        return resolve_off(None, args.off_parquet)  # local: hashes the file, no client is used
    if args.revision is not None:
        return Release(f"{OFF_REPO}/resolve/{args.revision}/food.parquet", args.revision)
    with httpx.Client(headers=CLIENT_HEADERS, timeout=45, follow_redirects=True, max_redirects=4) as client:
        pinned = resolve_off(client)
    print(f"OFF revision {pinned.version}", file=sys.stderr, flush=True)
    return pinned


def schema(db: duckdb.DuckDBPyConnection, location: str) -> dict[str, str]:
    return {row[0]: row[1] for row in db.execute("DESCRIBE SELECT * FROM read_parquet(?)", [location]).fetchall()}


def german_rows(db: duckdb.DuckDBPyConnection, location: str, limit: int | None, size: int) -> tuple[str, Iterator[list[dict]]]:
    """The Parquet type of `code` and batches of every row sold in Germany, BEFORE the import's prefilter (whose
    reasons the report counts), with the import's projection plus the pack size columns and `_ryft_obsolete`."""
    projection = off_projection(db, location)  # the import's schema check; sets up httpfs for a URL
    columns = schema(db, location)
    selected = list(projection.columns) + [name if name in columns else f"NULL AS {name}" for name in EXTRA_COLUMNS]
    obsolete = ("coalesce(TRY_CAST(obsolete AS BOOLEAN), false)" if projection.has_obsolete else "false")
    sql = (f"SELECT {', '.join(selected)}, {obsolete} AS _ryft_obsolete FROM read_parquet(?) "
           "WHERE list_contains(countries_tags, ?)")
    params: list = [location, COUNTRY]
    if limit is not None:
        sql += " LIMIT ?"
        params.append(limit)
    return columns["code"], batches(db.execute(sql, params), size)


def whole_file(db: duckdb.DuckDBPyConnection, location: str) -> dict:
    """Country of sale against the EAN prefix over every row of the file (two columns only, never limited)."""
    total, sold, prefixed, prefixed_elsewhere, sold_unprefixed = db.execute(f"""
        SELECT count(*),
               count(*) FILTER (WHERE coalesce(list_contains(countries_tags, ?), false)),
               count(*) FILTER (WHERE {PREFIX_SQL}),
               count(*) FILTER (WHERE {PREFIX_SQL} AND NOT coalesce(list_contains(countries_tags, ?), false)),
               count(*) FILTER (WHERE coalesce(list_contains(countries_tags, ?), false) AND NOT coalesce({PREFIX_SQL}, false))
        FROM read_parquet(?)""", [COUNTRY, COUNTRY, COUNTRY, location]).fetchone()
    return {"rows": total, "sold_in_germany": sold, "german_prefix_400_440": prefixed,
            "german_prefix_not_sold_in_germany": prefixed_elsewhere, "sold_in_germany_without_german_prefix": sold_unprefixed}


def run_report(args: argparse.Namespace) -> dict:
    from run_etl import PIPELINE_VERSION  # the import's version string, so off_food sees what a write would

    pinned = release(args)
    limit = None if args.full else args.limit
    tally = Report()
    with TemporaryDirectory(prefix="ryft-off-de-", dir="/tmp") as directory, \
            connection(Path(directory), args.memory_mb) as db:
        code_type, rows = german_rows(db, pinned.location, limit, args.batch_size)
        version = f"{PIPELINE_VERSION}:off:{pinned.version}"
        for batch in rows:
            for row in batch:
                tally.add(row, version)
        prefix = whole_file(db, pinned.location)
    body = tally.result()
    body["leading_zeros"] = {"code_parquet_type": code_type, "code_kept_as_text": code_type.startswith("VARCHAR"),
                             **body["leading_zeros"]}
    return {"kind": "off_de_report", "revision": pinned.version,
            "source": "local" if args.off_parquet else pinned.location, "country": COUNTRY,
            "scan": "full" if limit is None else f"limit {limit}", **body, "whole_file": prefix}


# --- measuring -------------------------------------------------------------------------------------------------------


def local_dsn(dsn: str) -> str:
    """Only a database on this machine: the measurement writes catalog rows."""
    from psycopg.conninfo import conninfo_to_dict

    if os.environ.get("CLOUD_RUN_JOB") or os.environ.get("K_SERVICE"):
        raise ValueError("measure runs only on a CI runner or a workstation, never on Cloud Run")
    params = conninfo_to_dict(dsn)
    # libpq fills what the string leaves out from PGHOST, PGHOSTADDR and a service file, so the string
    # alone is not the target: judge the values libpq will use, and refuse services outright.
    if params.get("service") or os.environ.get("PGSERVICE") or os.environ.get("PGSERVICEFILE"):
        raise ValueError("measure writes catalog rows: a libpq service can point anywhere, name localhost explicitly")
    host = params["host"] if "host" in params else os.environ.get("PGHOST", "")
    hostaddr = params["hostaddr"] if "hostaddr" in params else os.environ.get("PGHOSTADDR", "")
    if not local_target(str(host or ""), str(hostaddr or "")):
        raise ValueError("measure writes catalog rows: use a throwaway database on localhost")
    return dsn


def local_target(host: str, hostaddr: str) -> bool:
    hosts = [item for item in host.split(",") if item]
    addresses = [item for item in hostaddr.split(",") if item]
    return all(item in LOCAL_HOSTS or item.startswith("/") for item in hosts) and \
        all(item in LOCAL_HOSTS for item in addresses)


def check_target(conn, label: str) -> None:
    """Print the server libpq actually reached and refuse anything but localhost, before any write."""
    info = conn.info
    try:
        hostaddr = info.hostaddr or ""
    except Exception:  # libpq < 12 has no PQhostaddr; the host check still applies
        hostaddr = ""
    print(f"{label} target: host={info.host} hostaddr={hostaddr or '-'} port={info.port} dbname={info.dbname}",
          file=sys.stderr, flush=True)
    if not local_target(info.host or "", hostaddr):
        raise ValueError(f"measure writes catalog rows: {label} reached {info.host}, not a database on localhost")


@dataclass(frozen=True)
class Snapshot:
    tables: dict[str, tuple[int, int]]  # name -> (pg_total_relation_size, pg_indexes_size)
    database: int
    lsn: str
    temp_bytes: int
    temp_files: int


def snapshot(admin) -> Snapshot:
    admin.execute("SELECT pg_stat_clear_snapshot()")
    tables = {name: (int(total), int(indexes)) for name, total, indexes in admin.execute("""
        SELECT c.relname, pg_total_relation_size(c.oid), pg_indexes_size(c.oid)
        FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
        WHERE n.nspname='nutrition' AND c.relkind IN ('r','p') ORDER BY c.relname""").fetchall()}
    database, lsn, temp_bytes, temp_files = admin.execute("""
        SELECT pg_database_size(current_database()), pg_current_wal_lsn()::text, d.temp_bytes, d.temp_files
        FROM pg_stat_database d WHERE d.datname=current_database()""").fetchone()
    return Snapshot(tables, int(database), lsn, int(temp_bytes), int(temp_files))


def flush_stats(conn) -> None:
    """Make the writer's temp counters visible to the admin session (PostgreSQL 15+ flushes when a backend idles)."""
    conn.execute("RESET ROLE")
    conn.execute("SELECT pg_stat_force_next_flush()")
    conn.execute("SELECT 1")
    time.sleep(1.5)


def plan_indexes(node) -> set[str]:
    found = set()
    if isinstance(node, dict):
        if "Index Name" in node:
            found.add(node["Index Name"])
        for value in node.values():
            found |= plan_indexes(value)
    elif isinstance(node, list):
        for value in node:
            found |= plan_indexes(value)
    return found


def probe(conn, name: str, statement: str, types: Iterable[str], args: Iterable, *, role: str | None,
          runs: int = PROBE_RUNS) -> dict:
    """EXPLAIN (ANALYZE, FORMAT JSON) `runs` times in one read-only transaction with the API's account scope, as
    nutrition_performance_test.go does. A prepared statement with literal arguments and force_custom_plan: a custom
    plan per run, like the API's exec mode. The first run is dropped."""
    from psycopg import sql

    statement_name = sql.Identifier(f"ryft_probe_{name}")
    values = sql.SQL(", ").join(sql.Literal(value) for value in args)
    durations, indexes, rows = [], set(), None
    # No parameters (the SQL is composed with literals, so its `%` stays as is) and prepare=False: psycopg must not
    # prepare the EXPLAIN itself after five runs.
    with conn.transaction():
        conn.execute("SET TRANSACTION READ ONLY")
        conn.execute("SELECT set_config('ryft.nutrition_user', %s, true)", (str(PROBE_ACCOUNT),))
        conn.execute("SET LOCAL plan_cache_mode = force_custom_plan")
        if role is not None:
            conn.execute(sql.SQL("SET LOCAL ROLE {}").format(sql.Identifier(role)))
        conn.execute(sql.SQL("PREPARE {} ({}) AS ").format(statement_name, sql.SQL(", ").join(
            sql.SQL(kind) for kind in types)) + sql.SQL(statement), prepare=False)
        explain = sql.SQL("EXPLAIN (ANALYZE, FORMAT JSON) EXECUTE {} ({})").format(statement_name, values)
        for _ in range(runs):
            raw = conn.execute(explain, prepare=False).fetchone()[0]
            plan = json.loads(raw) if isinstance(raw, (str, bytes)) else raw
            durations.append(float(plan[0]["Execution Time"]))
            indexes |= plan_indexes(plan)
            rows = plan[0]["Plan"].get("Actual Rows")
    conn.execute(sql.SQL("DEALLOCATE {}").format(statement_name), prepare=False)
    samples = durations[1:]
    return {"p50_ms": round(nearest_rank(samples, 0.50), 3), "p95_ms": round(nearest_rank(samples, 0.95), 3),
            "samples": len(samples), "rows": rows, "indexes": sorted(indexes), "role": role or "owner"}


def search_terms(foods: list) -> tuple[str, str, int]:
    """A selective query (the normalized name of a written food no other written food shares, printed only as its
    length) and a broad one (the most common first word of four or more letters, with its count)."""
    names = Counter(normalize(food.name) for food in foods)
    selective = next((key for key, count in sorted(names.items()) if count == 1 and len(key) >= 8), None)
    first = Counter(key.split()[0] for key in names.elements() if key and len(key.split()[0]) >= 4 and key.split()[0].isalpha())
    if selective is None or not first:
        raise ValueError("the measured batch has no name to search for; raise --rows")
    broad, count = sorted(first.items(), key=lambda item: (-item[1], item[0]))[0]
    return selective, broad, count


def unknown_gtin(admin) -> str:
    """A valid GTIN-14 in the restricted-circulation range 02… that the loaded catalog does not hold."""
    for body in range(299999999999, 299999999999 - 1000, -1):
        candidate = f"0{body}"
        candidate += check_digit(candidate)
        if gtin(candidate) == candidate and not admin.execute(
                "SELECT 1 FROM nutrition.barcodes WHERE gtin=%s", (candidate,)).fetchone():
            return candidate
    raise ValueError("no unused GTIN found")


def run_measure(args: argparse.Namespace) -> dict:
    import psycopg
    from psycopg import sql

    from import_pg import load_batch
    from run_etl import PIPELINE_VERSION

    if not args.throwaway_db:
        raise ValueError("measure writes catalog rows: pass --throwaway-db to confirm the database is disposable")
    dsn = local_dsn(args.dsn or os.environ.get("RYFT_DE_REPORT_DSN", ""))
    report = json.loads(args.report.read_text())
    if report.get("kind") != "off_de_report" or not isinstance(report.get("accepted"), int):
        raise ValueError("--report is not the JSON of an off_de_report report run")
    if report.get("scan") != "full":
        print("warning: the report was a sample, the projection uses its accepted count", file=sys.stderr, flush=True)
    if args.off_parquet is not None:
        pinned = resolve_off(None, args.off_parquet)
    else:
        if not REVISION.fullmatch(str(report.get("revision"))):
            raise ValueError("the report has no immutable revision; rerun it without --off-parquet")
        pinned = Release(f"{OFF_REPO}/resolve/{report['revision']}/food.parquet", report["revision"])
    if pinned.version != report["revision"]:
        raise ValueError(f"the report read revision {report['revision']}, this run would read {pinned.version}")
    version = f"{PIPELINE_VERSION}:off:{pinned.version}"

    with psycopg.connect(dsn, autocommit=True, application_name="off-de-report") as admin, \
            psycopg.connect(dsn, autocommit=True, application_name="off-de-report-etl") as writer, \
            TemporaryDirectory(prefix="ryft-off-de-", dir="/tmp") as directory, \
            connection(Path(directory), args.memory_mb) as db:
        check_target(admin, "admin")
        check_target(writer, "writer")
        admin.execute("INSERT INTO users (id, name) VALUES (%s, 'off-de-report') ON CONFLICT (id) DO NOTHING",
                      (PROBE_ACCOUNT,))
        writer.execute(sql.SQL("SET ROLE {}").format(sql.Identifier(ETL_ROLE)))
        before = snapshot(admin)
        tally, outcomes, written, batches_written, largest = Report(), Counter(), [], 0, 0
        _, rows = german_rows(db, pinned.location, args.rows, args.batch_size)
        for batch in rows:
            foods = [food for food in (tally.add(row, version) for row in batch) if food is not None]
            if foods:
                outcomes.update(load_batch(writer, foods))
                batches_written += 1
                largest = max(largest, len(foods))
                written.extend(foods)
        flush_stats(writer)
        after = snapshot(admin)
        stored = outcomes["inserted"] + outcomes["updated"]
        growth = sum(after.tables[name][0] - before.tables.get(name, (0, 0))[0] for name in after.tables)
        wal = int(admin.execute("SELECT pg_wal_lsn_diff(%s::pg_lsn, %s::pg_lsn)", (after.lsn, before.lsn)).fetchone()[0])
        temp = after.temp_bytes - before.temp_bytes
        projection = project(growth_bytes=growth, wal_bytes=wal, temp_bytes=temp, batches_written=batches_written,
                             written=stored, de_accepted=report["accepted"], batch_foods=largest)

        admin.execute(sql.SQL("VACUUM (ANALYZE) {}").format(sql.SQL(", ").join(
            sql.Identifier("nutrition", name) for name in after.tables)))
        found = admin.execute("SELECT min(gtin) FROM nutrition.barcodes WHERE gtin = ANY(%s)",
                              (sorted({food.gtin for food in written}),)).fetchone()[0]
        if found is None:
            raise ValueError("none of the written batch's GTINs is in nutrition.barcodes")
        known = found
        matches = admin.execute("SELECT count(*) FROM nutrition.barcodes WHERE gtin=%s", (known,)).fetchone()[0]
        unknown = unknown_gtin(admin)
        selective, broad, broad_names = search_terms(written)
        inner = admin.execute("""SELECT split_part(prosrc, '$query$', 2) FROM pg_proc
            WHERE oid='nutrition.search_foods_v2(text,text,text,integer,integer,text)'::regprocedure""").fetchone()[0]
        barcode = ("text", "text", "uuid")
        search = ("text", "text", "text", "integer", "integer", "text")
        call = "SELECT * FROM nutrition.search_foods_v2($1,$2,$3,$4,$5,$6)"
        latency = {
            "barcode_known": probe(admin, "barcode_known", BARCODE_SQL, barcode, (known, "DE", PROBE_ACCOUNT), role=API_ROLE),
            "barcode_unknown": probe(admin, "barcode_unknown", BARCODE_SQL, barcode, (unknown, "DE", PROBE_ACCOUNT), role=API_ROLE),
            "search_selective": probe(admin, "search_selective", call, search, (selective, "de", "DE", 21, 0, ""), role=API_ROLE),
            "search_broad": probe(admin, "search_broad", call, search, (broad, "de", "DE", 21, 0, ""), role=API_ROLE),
            # The function's inner query as its owner: EXPLAIN shows only a Function Scan to the API role.
            "search_selective_inner": probe(admin, "search_selective_inner", inner, search,
                                            (selective, "de", "DE", 21, 0, ""), role=None),
            "search_broad_inner": probe(admin, "search_broad_inner", inner, search, (broad, "de", "DE", 21, 0, ""), role=None),
        }
        server = admin.execute("SHOW server_version").fetchone()[0]

    tables = {name: {"total_before": before.tables.get(name, (0, 0))[0], "total_after": total,
                     "indexes_before": before.tables.get(name, (0, 0))[1], "indexes_after": indexes}
              for name, (total, indexes) in after.tables.items()}
    return {
        "kind": "off_de_measure", "revision": pinned.version, "postgres": server,
        "batch": {"rows_in": tally.rows_in, "accepted": tally.accepted, "batches": batches_written,
                  "outcomes": dict(sorted(outcomes.items())), "reject_reasons": tally.result()["reject_reasons"]},
        "de_accepted_from_report": report["accepted"], "report_scan": report.get("scan"),
        "tables": tables,
        "database_bytes": {"before": before.database, "after": after.database},
        "wal_bytes": wal, "temp_bytes": temp, "temp_files": after.temp_files - before.temp_files,
        "growth_bytes": growth, "projection": projection,
        "latency": latency,
        "probe_terms": {"selective_length": len(selective), "broad": broad, "broad_names_in_batch": broad_names,
                        "known_gtin_matches": matches, "unknown_gtin": unknown},
        "index_check": {
            "barcode_uses_nutrition_barcodes_gtin": "nutrition_barcodes_gtin" in latency["barcode_known"]["indexes"],
            "selective_inner_uses_nutrition_names": any(
                name.startswith("nutrition_names_") for name in latency["search_selective_inner"]["indexes"]),
        },
    }


# The API's barcode lookup, nutritionBarcodeSQL in backend/internal/store/nutrition_catalog.go. A copy: the test
# test_barcode_sql_matches_the_store fails when the Go constant changes.
BARCODE_SQL = """SELECT f.id, f.canonical_name, f.brand, f.food_type, f.quality
FROM (SELECT food_id, bool_or(market=$2 AND $2<>'') AS in_market FROM nutrition.barcodes
      WHERE gtin=$1 GROUP BY food_id) b
JOIN nutrition.foods f ON f.id=b.food_id
WHERE f.status='active' AND (f.owner_user_id IS NULL OR f.owner_user_id=$3)
ORDER BY b.in_market DESC, f.completeness DESC, f.id LIMIT 21"""


# --- CLI -------------------------------------------------------------------------------------------------------------


def bounded_int(low: int, high: int):
    def parse(value: str) -> int:
        result = int(value)
        if not low <= result <= high:
            raise argparse.ArgumentTypeError(f"expected an integer from {low} to {high}")
        return result
    return parse


def arguments(argv: list[str] | None = None) -> argparse.Namespace:
    parser = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
    commands = parser.add_subparsers(dest="command", required=True)
    for name in ("report", "measure"):
        command = commands.add_parser(name)
        command.add_argument("--off-parquet", type=Path, help="local Parquet (tests); no network")
        command.add_argument("--batch-size", type=bounded_int(1, 5_000), default=2_000)
        command.add_argument("--memory-mb", type=bounded_int(128, 4_096), default=1_024)
        command.add_argument("--out", type=Path, help="also write the JSON to this file")
    report = commands.choices["report"]
    report.add_argument("--revision", type=revision, help="immutable dataset revision (40 hex); resolved once if absent")
    size = report.add_mutually_exclusive_group()
    size.add_argument("--limit", type=bounded_int(1, 5_000_000), default=10_000, help="German rows to read (default 10000)")
    size.add_argument("--full", action="store_true", help="every German row")
    measure = commands.choices["measure"]
    measure.add_argument("--report", type=Path, required=True, help="the JSON of a report run (revision, accepted)")
    measure.add_argument("--dsn", help="throwaway local database (default: RYFT_DE_REPORT_DSN)")
    measure.add_argument("--rows", type=bounded_int(1, 500_000), default=20_000, help="German rows to write (default 20000)")
    measure.add_argument("--throwaway-db", action="store_true", help="confirm the database is disposable")
    args = parser.parse_args(argv)
    if args.command == "report" and args.off_parquet is not None and args.revision is not None:
        parser.error("--revision and --off-parquet are exclusive")
    return args


def main(argv: list[str] | None = None) -> int:
    args = arguments(argv)
    try:
        result = run_report(args) if args.command == "report" else run_measure(args)
    except httpx.HTTPStatusError as error:
        print(f"off_de_report failed: revision request returned HTTP {error.response.status_code}", file=sys.stderr)
    except httpx.HTTPError:
        print("off_de_report failed: unable to read the dataset metadata", file=sys.stderr)
    except duckdb.Error as error:
        print(f"off_de_report failed: DuckDB {type(error).__name__}: {error}", file=sys.stderr)
    except ValueError as error:
        print(f"off_de_report failed: {error}", file=sys.stderr)
    else:
        text = json.dumps(result, sort_keys=True, indent=2)
        if args.out is not None:
            args.out.write_text(text + "\n")
        print(text, flush=True)
        return 0
    return 1


if __name__ == "__main__":
    sys.exit(main())
