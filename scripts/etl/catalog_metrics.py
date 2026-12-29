#!/usr/bin/env python3
"""The food catalog's quality metrics (D474): one read-only snapshot as JSON and a Markdown summary.

    python catalog_metrics.py report --json metrics.json --markdown metrics.md [--market DE] [--with-latency]
        [--previous last-month.json]

It connects with --dsn (default RYFT_CATALOG_METRICS_DSN), opens one REPEATABLE READ, READ ONLY transaction (one
snapshot for every number, a statement timeout, never a write), switches to the ETL role (--role, default
ryft_nutrition_etl: it sees the public catalog only, by its row-level security) and reads:

- active public foods, in total and per source provider (a food with two providers counts under each);
- unique barcodes (distinct GTIN among active public foods) and the products sold in the market (`markets`);
- the new and updated products of the market's active OFF release (`nutrition.catalog_releases.counts`), else n/a;
- the share of active foods with all four core nutrients (energy kcal, protein, fat, carbohydrate). A nutrient counts
  only when a value row exists: an unknown value has no row and never counts as 0 (D474 point 3);
- the share of ambiguous barcodes (GTINs with a `conflict` row) and the open conflicts (GTIN and market);
- the unknown barcodes the catalog should gain: only through nutrition.etl_catalog_gaps(5) (migration 0131, the
  ETL role's one read of nutrition.catalog_gaps, k >= 5), as the number of listed GTINs per accounts bucket, never a
  GTIN. No total lookup count is stored, so the share of unknown barcode lookups is "not measured";
- the open review rows (`nutrition.import_review`) per provider, kind (`nutrition.etl_review_kind`) and reason: a row
  is open unless a released accept or reject (`nutrition.review_decisions`) exists for its kind, product and
  revision, exactly as nutrition.food_open_issues has it (a held or unreleased decision leaves it open);
- storage: the nutrition tables and the database;
- growth per month from the release history, and per 30 days against --previous (an earlier report of this tool).

With --with-latency it also times nutrition.search_foods_v2 warm, on a small fixed term set, the way catalog_probe
does (as ryft_api in the store's read-only transaction; where the session cannot become ryft_api it says so).

Aggregates only: counts, shares, sizes, times, reason codes and release IDs. No product name, no GTIN, no account
data. The pure parts (gather over a row source, build, render) are tested with a fake source in
tests/test_catalog_metrics.py; the job is nutrition-de-report.yml (mode metrics, and the end of catalog-at-size).
"""

from __future__ import annotations

import argparse
import json
import os
import sys
import time
from datetime import datetime, timezone
from pathlib import Path

import catalog_probe as probe  # percentile, latency, the Markdown table and the store's search call
from categorizer import normalize

SCHEMA = "ryft.catalog_metrics.v1"
DSN_ENV = "RYFT_CATALOG_METRICS_DSN"
ETL_ROLE = "ryft_nutrition_etl"
MARKET = "DE"
STATEMENT_TIMEOUT = "120s"
CORE_NUTRIENTS = ("energy_kcal", "protein", "fat", "carbohydrate")  # carbohydrate: carbohydrates or _total
# The catalog gaps (0131): read only through this function (ETL role, k-anonymous, the last three months, all markets
# together), never the table nutrition.catalog_gaps. It returns (gtin, accounts, months_seen); the report keeps only
# the number of GTINs per `accounts` bucket. 0131 stores misses only, no lookup total: no share of unknown lookups.
GAP_FUNCTION = "nutrition.etl_catalog_gaps"
GAP_SIGNATURE = f"{GAP_FUNCTION}(integer)"
GAP_K = 5
GAP_BUCKETS = ("5-9", "10-19", "20-49", "50-99", "100-249", "250-499", "500+")  # 0131's labels, in order
REVIEW_TABLE = "nutrition.import_review"
DECISIONS_TABLE = "nutrition.review_decisions"
REVIEW_KIND_SIGNATURE = "nutrition.etl_review_kind(text)"
# When a review row `r` is resolved: the predicate of nutrition.food_open_issues (0129) on `d`, word for word (the
# drift test compares them). Only a released accept or reject of the row's kind and revision; hold is never released.
REVIEW_RESOLVED = ("d.kind = nutrition.etl_review_kind(r.reason) AND d.provider = r.provider "
                   "AND d.external_id = r.external_id AND d.decision IN ('accept', 'reject') "
                   "AND d.released_at IS NOT NULL AND d.revision IS NOT DISTINCT FROM r.revision")
RELEASES_TABLE = "nutrition.catalog_releases"
# The warm latency probe: a few of catalog_probe's terms, German, one dropped run and LATENCY_RUNS measured each.
LATENCY_TERMS = ("Haferflocken", "Magerquark", "Milch 1,5 %", "joghurt")
LATENCY_LANGUAGE = "de-de"
LATENCY_RUNS = 20
DAYS_PER_MONTH = 30

ACTIVE_PUBLIC = "f.status = 'active' AND f.owner_user_id IS NULL"
QUERIES = {
    "clock": "SELECT now(), current_setting('server_version')",
    "active_total": f"SELECT count(*) FROM nutrition.foods f WHERE {ACTIVE_PUBLIC}",
    "active_by_provider": f"""SELECT s.provider, count(DISTINCT s.food_id) FROM nutrition.food_sources s
        JOIN nutrition.foods f ON f.id = s.food_id WHERE {ACTIVE_PUBLIC} GROUP BY s.provider ORDER BY s.provider""",
    "market_products": f"SELECT count(*) FROM nutrition.foods f WHERE {ACTIVE_PUBLIC} AND %(market)s = ANY(f.markets)",
    # all GTINs, the conflicted ones, the open conflicts (GTIN x market), and the same two for the market.
    "barcodes": f"""SELECT count(DISTINCT b.gtin),
            count(DISTINCT b.gtin) FILTER (WHERE b.validation_status = 'conflict'),
            count(DISTINCT b.gtin || ':' || b.market) FILTER (WHERE b.validation_status = 'conflict'),
            count(DISTINCT b.gtin) FILTER (WHERE b.market = %(market)s),
            count(DISTINCT b.gtin) FILTER (WHERE b.market = %(market)s AND b.validation_status = 'conflict')
        FROM nutrition.barcodes b JOIN nutrition.foods f ON f.id = b.food_id WHERE {ACTIVE_PUBLIC}""",
    # A food without a value row for a nutrient has it unknown: the LEFT JOIN gives NULL, which no FILTER counts.
    "core_nutrients": f"""WITH known AS (
            SELECT v.food_id, bool_or(v.code = 'energy_kcal') AS energy_kcal, bool_or(v.code = 'protein') AS protein,
                   bool_or(v.code = 'fat') AS fat,
                   bool_or(v.code IN ('carbohydrates', 'carbohydrates_total')) AS carbohydrate
            FROM nutrition.nutrient_values v GROUP BY v.food_id)
        SELECT count(*),
            count(*) FILTER (WHERE k.energy_kcal AND k.protein AND k.fat AND k.carbohydrate),
            count(*) FILTER (WHERE k.energy_kcal), count(*) FILTER (WHERE k.protein),
            count(*) FILTER (WHERE k.fat), count(*) FILTER (WHERE k.carbohydrate),
            count(*) FILTER (WHERE %(market)s = ANY(f.markets)),
            count(*) FILTER (WHERE %(market)s = ANY(f.markets)
                             AND k.energy_kcal AND k.protein AND k.fat AND k.carbohydrate)
        FROM nutrition.foods f LEFT JOIN known k ON k.food_id = f.id WHERE {ACTIVE_PUBLIC}""",
    # Per provider, kind and reason: every row, and the open ones (no released decision for the row's kind and
    # revision, as food_open_issues). Aggregated in the statement: no external ID leaves the database.
    "review": f"""SELECT r.provider, nutrition.etl_review_kind(r.reason), r.reason, count(*),
            count(*) FILTER (WHERE NOT EXISTS (SELECT FROM {DECISIONS_TABLE} d WHERE {REVIEW_RESOLVED}))
        FROM {REVIEW_TABLE} r GROUP BY 1, 2, 3 ORDER BY 1, 2, 3""",
    "last_release": f"""SELECT id::text, revision, promoted_at, counts FROM {RELEASES_TABLE}
        WHERE provider = 'off' AND market = %(market)s AND state = 'active' ORDER BY promoted_at DESC NULLS LAST
        LIMIT 1""",
    "release_history": f"""SELECT promoted_at, counts FROM {RELEASES_TABLE}
        WHERE provider = 'off' AND market = %(market)s AND promoted_at IS NOT NULL ORDER BY promoted_at, id""",
    # Aggregated in the statement: no GTIN leaves the database.
    "gaps": f"SELECT g.accounts, count(*) FROM {GAP_FUNCTION}(%(k)s) g GROUP BY g.accounts",
    "tables": """SELECT c.relname, pg_total_relation_size(c.oid) FROM pg_class c
        JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = 'nutrition' AND c.relkind IN ('r', 'p')
        ORDER BY c.relname""",
    "database": "SELECT pg_database_size(current_database())",
    "exists": "SELECT to_regclass(%(relation)s) IS NOT NULL",
    "function_exists": "SELECT to_regprocedure(%(signature)s) IS NOT NULL",
}


class Unavailable(Exception):
    """An optional query the database refused (a privilege, a missing object): the metric says so, the rest runs."""


# --- pure helpers ----------------------------------------------------------------------------------------------------


def share(part, whole) -> float | None:
    """A percentage with two decimals; None (shown n/a) when there is nothing to divide by."""
    if part is None or not whole:
        return None
    return round(100 * part / whole, 2)


def count_text(value) -> str:
    return "n/a" if value is None else f"{value:,}"


def share_text(part, whole) -> str:
    pct = share(part, whole)
    if pct is None:
        return f"n/a ({count_text(part)} of {count_text(whole)})"
    return f"{pct:.2f} % ({part:,} of {whole:,})"


def _int(value) -> int | None:
    return value if isinstance(value, int) and not isinstance(value, bool) else None


def release_numbers(counts) -> dict:
    """New, updated, unchanged and retired products of one release from its stored counts (release.promote); a
    missing or malformed number stays None, never 0."""
    counts = counts if isinstance(counts, dict) else {}
    merge = counts.get("merge") if isinstance(counts.get("merge"), dict) else {}
    retirement = counts.get("retirement") if isinstance(counts.get("retirement"), dict) else {}
    return {"new": _int(merge.get("inserted")), "updated": _int(merge.get("updated")),
            "unchanged": _int(merge.get("unchanged")), "retired": _int(retirement.get("foods_inactivated"))}


def monthly(history: list[tuple]) -> list[dict]:
    """The promoted releases per calendar month (UTC): new, updated, retired and the net change of products."""
    months: dict[str, dict] = {}
    for promoted_at, counts in history:
        month = promoted_at.astimezone(timezone.utc).strftime("%Y-%m")
        entry = months.setdefault(month, {"month": month, "releases": 0, "new": 0, "updated": 0, "retired": 0,
                                          "complete": True})
        entry["releases"] += 1
        for key, value in release_numbers(counts).items():
            if key == "unchanged":
                continue
            if value is None:
                entry["complete"] = False  # a release without the number: the month's sum is a lower bound
            else:
                entry[key] += value
    out = []
    for month in sorted(months):
        entry = months[month]
        entry["net"] = entry["new"] - entry["retired"]
        out.append(entry)
    return out


def latency_summary(samples: dict[str, list[float]]) -> dict:
    """Per term p50/p95 (catalog_probe.latency) and over every sample the mean and the nearest-rank p95."""
    every = [value for values in samples.values() for value in values]
    if not every:
        raise ValueError("no samples")
    return {"terms": [{"query": term, **probe.latency(values)} for term, values in samples.items()],
            "runs": len(every), "mean_ms": round(sum(every) / len(every), 3),
            "p95_ms": round(probe.percentile(every, 0.95), 3)}


def growth(current: dict, previous: dict | None) -> dict | None:
    """The change per 30 days against an earlier report of this tool, or None without one."""
    if previous is None:
        return None
    then = datetime.fromisoformat(previous["generated_at"])
    now = datetime.fromisoformat(current["generated_at"])
    days = (now - then).total_seconds() / 86400
    out: dict = {"previous_generated_at": previous["generated_at"], "days": round(days, 2)}
    if days < 1:
        out["note"] = "the reports are less than a day apart: no rate"
        return out
    pairs = {"active_foods": lambda r: r["metrics"]["active_foods"]["total"],
             "market_products": lambda r: r["metrics"]["market_products"],
             "database_bytes": lambda r: r["metrics"]["storage"].get("database_bytes"),
             "nutrition_bytes": lambda r: r["metrics"]["storage"].get("nutrition_bytes")}
    rates = {}
    for name, read in pairs.items():
        try:
            new, old = read(current), read(previous)
        except (KeyError, TypeError):
            new = old = None
        rates[name] = None if _int(new) is None or _int(old) is None else round((new - old) / days * DAYS_PER_MONTH, 1)
    out["per_30_days"] = rates
    return out


def load_previous(path: Path, market: str) -> dict:
    try:
        previous = json.loads(path.read_text(encoding="utf-8"))
    except OSError as error:
        raise ValueError(f"--previous: cannot read {path.name}: {error.strerror}") from None
    except ValueError:
        raise ValueError(f"--previous: {path.name} is not JSON") from None
    if not isinstance(previous, dict) or previous.get("schema") != SCHEMA:
        raise ValueError(f"--previous: {path.name} is not a {SCHEMA} report")
    if previous.get("market") != market:
        raise ValueError(f"--previous: {path.name} is of another market")
    try:
        datetime.fromisoformat(previous["generated_at"])
    except (KeyError, TypeError, ValueError):
        raise ValueError(f"--previous: {path.name} has no generated_at") from None
    return previous


# --- gather: every number from one row source (the database, or a fake in the tests) ---------------------------------


def gather(source, market: str) -> dict:
    """Facts from `source`: fetch(name, params) -> rows (raises Unavailable for a refused optional query),
    exists(relation) -> bool, function_exists(signature) -> bool. Optional objects are looked up first, never
    assumed."""
    params = {"market": market}
    moment, version = source.fetch("clock")[0]
    metrics: dict = {}
    ((total,),) = source.fetch("active_total")
    metrics["active_foods"] = {"total": total,
                               "by_provider": dict(sorted(source.fetch("active_by_provider")))}
    ((metrics["market_products"],),) = source.fetch("market_products", params)
    gtins, conflicted, open_conflicts, market_gtins, market_conflicted = source.fetch("barcodes", params)[0]
    metrics["unique_barcodes"] = {"all_markets": gtins, "market": market_gtins}
    metrics["ambiguous_barcodes"] = {"gtins": conflicted, "of": gtins, "pct": share(conflicted, gtins),
                                     "market": {"gtins": market_conflicted, "of": market_gtins,
                                                "pct": share(market_conflicted, market_gtins)}}
    metrics["open_conflicts"] = {"gtin_markets": open_conflicts}
    foods, complete, *present, market_foods, market_complete = source.fetch("core_nutrients", params)[0]
    metrics["core_nutrients"] = {"foods": foods, "complete": complete, "pct": share(complete, foods),
                                 "present": dict(zip(CORE_NUTRIENTS, present, strict=True)),
                                 "market": {"foods": market_foods, "complete": market_complete,
                                            "pct": share(market_complete, market_foods)}}
    metrics["last_release"], metrics["growth"] = _releases(source, params)
    metrics["unknown_barcodes"] = {"status": "not_measured",
                                   "note": "no total lookup count is stored (0131 keeps misses only)"}
    metrics["catalog_gaps"] = _gaps(source)
    metrics["review"] = _review(source)
    metrics["storage"] = _storage(source)
    return {"generated_at": moment.astimezone(timezone.utc).isoformat(timespec="seconds"), "postgres": version,
            "metrics": metrics}


def _releases(source, params) -> tuple[dict, dict]:
    if not source.exists(RELEASES_TABLE):
        return ({"status": "n/a", "note": f"no {RELEASES_TABLE} (before migration 0130)"},
                {"months": [], "note": "no release history"})
    try:
        rows = source.fetch("last_release", params)
        history = source.fetch("release_history", params)
    except Unavailable as refused:
        note = f"not readable ({refused})"
        return {"status": "n/a", "note": note}, {"months": [], "note": note}
    if not rows:
        last = {"status": "n/a", "note": f"no active OFF release for {params['market']}"}
    else:
        release_id, revision, promoted_at, counts = rows[0]
        last = {"status": "measured", "release_id": release_id, "revision": revision,
                "promoted_at": promoted_at.astimezone(timezone.utc).isoformat(timespec="seconds") if promoted_at
                else None, **release_numbers(counts)}
    return last, {"months": monthly(history)}


def _gaps(source) -> dict:
    """GTINs etl_catalog_gaps(GAP_K) lists, per accounts bucket. None listed is still a measurement: the counter may
    be off (its switch) or no GTIN reached k, and the report cannot tell which."""
    if not source.function_exists(GAP_SIGNATURE):
        return {"status": "n/a", "note": f"no {GAP_FUNCTION} (before migration 0131)"}
    try:
        rows = source.fetch("gaps", {"k": GAP_K})
    except Unavailable as refused:
        return {"status": "n/a", "note": f"not readable ({refused})"}
    counted = {bucket: int(n) for bucket, n in rows}
    by_accounts = {bucket: counted.get(bucket, 0) for bucket in GAP_BUCKETS}
    by_accounts.update({bucket: counted[bucket] for bucket in sorted(set(counted) - set(GAP_BUCKETS))})
    return {"status": "measured", "k": GAP_K, "gtins": sum(counted.values()), "by_accounts": by_accounts}


def _review(source) -> dict:
    """Open review rows (0129's definition) per provider, kind and reason, with every row for comparison."""
    for relation in (REVIEW_TABLE, DECISIONS_TABLE):
        if not source.exists(relation):
            return {"status": "n/a", "note": f"no {relation} (before migration 0129)"}
    if not source.function_exists(REVIEW_KIND_SIGNATURE):
        return {"status": "n/a", "note": f"no {REVIEW_KIND_SIGNATURE} (before migration 0129)"}
    try:
        rows = source.fetch("review")
    except Unavailable as refused:
        return {"status": "n/a", "note": f"not readable ({refused})"}
    by_reason = [{"provider": provider, "kind": kind, "reason": reason, "rows": int(total), "open": int(open_)}
                 for provider, kind, reason, total, open_ in rows]
    by_provider: dict[str, int] = {}
    by_kind: dict[str, int] = {}
    for entry in by_reason:
        by_provider[entry["provider"]] = by_provider.get(entry["provider"], 0) + entry["open"]
        by_kind[entry["kind"]] = by_kind.get(entry["kind"], 0) + entry["open"]
    total_open = sum(entry["open"] for entry in by_reason)
    total_rows = sum(entry["rows"] for entry in by_reason)
    return {"status": "measured", "open": total_open, "rows": total_rows, "resolved": total_rows - total_open,
            "by_provider": dict(sorted(by_provider.items())), "by_kind": dict(sorted(by_kind.items())),
            "by_reason": by_reason}


def _storage(source) -> dict:
    out: dict = {}
    try:
        tables = dict(source.fetch("tables"))
        out["tables"] = dict(sorted(tables.items()))
        out["nutrition_bytes"] = sum(tables.values())
    except Unavailable as refused:
        out["tables_note"] = f"not readable ({refused})"
    try:
        ((out["database_bytes"],),) = source.fetch("database")
    except Unavailable as refused:
        out["database_note"] = f"not readable ({refused})"
    return out


def build(facts: dict, market: str, latency: dict, previous: dict | None) -> dict:
    """The report: the gathered facts, the latency and the growth against --previous. Pure."""
    report = {"kind": "catalog_metrics", "schema": SCHEMA, "market": market, "generated_at": facts["generated_at"],
              "postgres": facts["postgres"], "metrics": dict(facts["metrics"])}
    report["metrics"]["latency"] = latency
    report["metrics"]["growth"] = {**report["metrics"]["growth"], "previous": growth(report, previous)}
    return report


# --- Markdown ----------------------------------------------------------------------------------------------------------


def _status(entry: dict) -> str | None:
    return None if entry.get("status") == "measured" else f"{entry.get('status', 'n/a')}: {entry.get('note', '')}"


def render(report: dict) -> str:
    """The job summary. Pure."""
    m, market = report["metrics"], report["market"]
    active, core, ambiguous = m["active_foods"], m["core_nutrients"], m["ambiguous_barcodes"]
    rows = [["Active public foods", count_text(active["total"])]]
    rows += [[f"… source {provider}", count_text(n)] for provider, n in active["by_provider"].items()]
    rows += [["Unique barcodes (GTIN, active public foods)", count_text(m["unique_barcodes"]["all_markets"])],
             [f"… sold in {market}", count_text(m["unique_barcodes"]["market"])],
             [f"Products sold in {market}", count_text(m["market_products"])]]
    last = m["last_release"]
    if _status(last):
        rows.append(["Last release: new / updated", _status(last)])
    else:
        rows.append([f"Last release `{last['release_id']}` ({last['promoted_at']}): new / updated",
                     f"{count_text(last['new'])} / {count_text(last['updated'])}"])
    rows += [["Complete core nutrients (energy, protein, fat, carbohydrate)", share_text(core["complete"], core["foods"])],
             [f"… of products sold in {market}", share_text(core["market"]["complete"], core["market"]["foods"])],
             ["Ambiguous barcodes (GTIN with a conflict)", share_text(ambiguous["gtins"], ambiguous["of"])],
             [f"… sold in {market}", share_text(ambiguous["market"]["gtins"], ambiguous["market"]["of"])],
             ["Open conflicts (GTIN x market)", count_text(m["open_conflicts"]["gtin_markets"])]]
    rows.append(["Unknown barcode lookups (share)", _status(m["unknown_barcodes"]) or "n/a"])
    gaps = m["catalog_gaps"]
    rows.append([f"Unknown barcodes with at least {GAP_K} accounts (GTINs, last 3 months)",
                 _status(gaps) or count_text(gaps["gtins"])])
    review = m["review"]
    rows.append(["Open review rows (no released decision for their revision)", _status(review) or
                 f"{count_text(review['open'])} of {count_text(review['rows'])}"])
    if not _status(review):
        rows += [[f"… open, source {provider}", count_text(n)] for provider, n in review["by_provider"].items()]
        rows += [[f"… open, kind {kind}", count_text(n)] for kind, n in review["by_kind"].items()]
    latency = m["latency"]
    rows.append(["Search, warm: mean / p95", _status(latency) or
                 f"{latency['mean_ms']:.1f} / {latency['p95_ms']:.1f} ms ({latency['runs']} runs)"])
    storage = m["storage"]
    rows += [["Nutrition tables", probe.human_bytes(storage.get("nutrition_bytes"))],
             ["Database", probe.human_bytes(storage.get("database_bytes"))]]
    out = [f"## Catalog quality metrics, market {market}", "",
           f"One read-only snapshot at {report['generated_at']} (Postgres {report['postgres']}). Aggregates only: no "
           "product name, no GTIN, no account. A nutrient counts only where a value exists: unknown is never 0.", "",
           probe.table(["Metric", "Value"], rows)]
    core_present = ", ".join(f"{name} {count_text(n)}" for name, n in core["present"].items())
    out += ["", f"Core nutrients present (of {count_text(core['foods'])} active foods): {core_present}."]
    if review.get("by_reason"):
        out += ["", "<details><summary>Open review rows by reason</summary>", "",
                probe.table(["Provider", "Kind", "Reason", "Open", "Rows"],
                            [[e["provider"], e["kind"], e["reason"], count_text(e["open"]), count_text(e["rows"])]
                             for e in review["by_reason"]]),
                "", "</details>"]
    if gaps.get("gtins"):
        out += ["", "<details><summary>Unknown barcodes by accounts (k-anonymous buckets)</summary>", "",
                probe.table(["Accounts", "GTINs"], [[b, count_text(n)] for b, n in gaps["by_accounts"].items()]),
                "", "</details>"]
    if latency.get("terms"):
        out += ["", probe.table(["Search term (warm)", "p50 ms", "p95 ms", "Runs"],
                                [[t["query"], t["p50_ms"], t["p95_ms"], t["n"]] for t in latency["terms"]])]
    months = m["growth"].get("months") or []
    out += ["", "### Growth"]
    if months:
        out.append(probe.table(["Month", "Releases", "New", "Updated", "Retired", "Net"],
                               [[e["month"], e["releases"], count_text(e["new"]), count_text(e["updated"]),
                                 count_text(e["retired"]), f"{e['net']:+,}" + ("" if e["complete"] else " (at least)")]
                                for e in months]))
    else:
        out.append(f"Release history: {m['growth'].get('note') or 'no promoted release'}.")
    previous = m["growth"].get("previous")
    if previous is None:
        out.append("No previous report (`--previous`): no rate per 30 days.")
    elif "per_30_days" not in previous:
        out.append(f"Against the report of {previous['previous_generated_at']}: {previous['note']}.")
    else:
        rates = previous["per_30_days"]
        text = ", ".join(f"{name.replace('_', ' ')} "
                         + ("n/a" if value is None else
                            probe.human_bytes(round(value)) if name.endswith("_bytes") else f"{value:+,.1f}")
                         for name, value in rates.items())
        out.append(f"Per 30 days against the report of {previous['previous_generated_at']} "
                   f"({previous['days']} days): {text}.")
    tables = storage.get("tables") or {}
    if tables:
        ordered = sorted(tables.items(), key=lambda item: (-item[1], item[0]))
        out += ["", "<details><summary>Nutrition tables</summary>", "",
                probe.table(["Table", "Total"], [[name, probe.human_bytes(size)] for name, size in ordered]),
                "", "</details>"]
    return "\n".join(out) + "\n"


# --- the database ------------------------------------------------------------------------------------------------------


class Database:
    """The row source over one psycopg connection inside the report's read-only transaction."""

    def __init__(self, conn):
        self.conn = conn

    def fetch(self, name: str, params: dict | None = None) -> list[tuple]:
        import psycopg

        try:
            with self.conn.transaction():  # a savepoint: a refused query leaves the snapshot usable
                return self.conn.execute(QUERIES[name], params).fetchall()
        except psycopg.errors.QueryCanceled:
            raise  # the statement timeout: the whole report fails rather than a number silently missing
        except psycopg.Error as error:
            raise Unavailable(getattr(error, "sqlstate", None) or type(error).__name__) from None

    def exists(self, relation: str) -> bool:
        return bool(self.fetch("exists", {"relation": relation})[0][0])

    def function_exists(self, signature: str) -> bool:
        return bool(self.fetch("function_exists", {"signature": signature})[0][0])


def snapshot(dsn: str, role: str, market: str) -> dict:
    import psycopg
    from psycopg import sql

    facts: dict = {}
    with psycopg.connect(dsn, autocommit=True, application_name="catalog-metrics", connect_timeout=10) as conn:
        with conn.transaction():
            # The first statement of the transaction: one snapshot for every number, and no write can happen.
            conn.execute("SET TRANSACTION ISOLATION LEVEL REPEATABLE READ, READ ONLY")
            conn.execute(sql.SQL("SET LOCAL statement_timeout = {}").format(sql.Literal(STATEMENT_TIMEOUT)))
            conn.execute(sql.SQL("SET LOCAL ROLE {}").format(sql.Identifier(role)))
            facts = gather(Database(conn), market)
            raise psycopg.Rollback()  # nothing to keep: ends the transaction, the block returns normally
    return facts


def measure_latency(dsn: str, market: str) -> dict:
    """Warm search latency as catalog_probe measures it (probe.timed: ryft_api, read only, the account scope)."""
    import psycopg

    samples: dict[str, list[float]] = {}
    try:
        with probe.connect(dsn, "catalog-metrics-latency") as conn:
            for term in LATENCY_TERMS:
                text = normalize(term)
                params = (text, LATENCY_LANGUAGE, market, probe.SEARCH_LIMIT, 0,
                          probe.catalog_search_alias(text, LATENCY_LANGUAGE, market))
                probe.timed(conn, probe.SEARCH_CALL, params, repeatable=True)  # fills the caches; dropped
                samples[term] = [probe.timed(conn, probe.SEARCH_CALL, params, repeatable=True)[0]
                                 for _ in range(LATENCY_RUNS)]
    except psycopg.Error as error:
        return {"status": "not_measured",
                "note": f"the search could not run as {probe.API_ROLE} "
                        f"({getattr(error, 'sqlstate', None) or type(error).__name__})"}
    return {"status": "measured", "language": LATENCY_LANGUAGE, "limit": probe.SEARCH_LIMIT,
            **latency_summary(samples)}


def cmd_report(args: argparse.Namespace) -> int:
    if not args.dsn:
        raise ValueError(f"set --dsn or {DSN_ENV}")
    previous = load_previous(args.previous, args.market) if args.previous else None
    started = time.monotonic()
    facts = snapshot(args.dsn, args.role, args.market)
    latency = measure_latency(args.dsn, args.market) if args.with_latency else \
        {"status": "not_measured", "note": "run with --with-latency"}
    report = build(facts, args.market, latency, previous)
    report["seconds"] = round(time.monotonic() - started, 1)
    for path in (args.json, args.markdown):
        path.parent.mkdir(parents=True, exist_ok=True)
    args.json.write_text(json.dumps(report, sort_keys=True, indent=2, default=str) + "\n")
    args.markdown.write_text(render(report))
    print(f"catalog_metrics: report written to {args.json} and {args.markdown}", file=sys.stderr)
    return 0


def arguments(argv: list[str] | None = None) -> argparse.Namespace:
    parser = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
    commands = parser.add_subparsers(dest="command_name", required=True)
    report = commands.add_parser("report", help="one read-only snapshot of the catalog's quality metrics")
    report.add_argument("--dsn", default=os.environ.get(DSN_ENV, ""), help=f"the database (default: {DSN_ENV})")
    report.add_argument("--role", default=ETL_ROLE, help=f"the role the snapshot reads as (default {ETL_ROLE})")
    report.add_argument("--market", default=MARKET, help=f"the market (default {MARKET})")
    report.add_argument("--json", type=Path, required=True)
    report.add_argument("--markdown", type=Path, required=True)
    report.add_argument("--with-latency", action="store_true", help="also time the search warm (as ryft_api)")
    report.add_argument("--previous", type=Path, help="an earlier report of this tool: the growth per 30 days")
    args = parser.parse_args(argv)
    if len(args.market) != 2 or not args.market.isascii() or not args.market.isupper():
        parser.error("--market is two capital letters")
    return args


def main(argv: list[str] | None = None) -> int:
    args = arguments(argv)
    try:
        return cmd_report(args)
    except ValueError as error:
        print(f"catalog_metrics failed: {error}", file=sys.stderr)
        return 2
    except Unavailable as refused:
        print(f"catalog_metrics failed: a required query was refused ({refused})", file=sys.stderr)
        return 1
    except Exception as error:
        # A database error: its class and SQLSTATE only (a message can quote the statement or its values).
        if type(error).__module__.split(".")[0] != "psycopg":
            raise
        print(f"catalog_metrics failed: database error {type(error).__name__} "
              f"({getattr(error, 'sqlstate', None) or 'connection'})", file=sys.stderr)
        return 1


if __name__ == "__main__":
    sys.exit(main())
