#!/usr/bin/env python3
"""The food catalog at realistic size (BLS + OFF DE): phase times, counts, storage, and the latency of the search and
the barcode lookup, on a throwaway local Postgres (the `catalog-at-size` job of nutrition-de-report.yml).

Subcommands (every database one refuses a host that is not this machine, as off_de_report.measure does):

- `sample`: every --interval seconds until SIGTERM, one JSON line of pg_database_size, the WAL and temp directories
  and the WAL position. The job runs it in the background over the whole import, so the peak is measured, not
  projected.
- `phase --name N -- <command>`: a storage snapshot, the command (the real CLI, `run_etl.py ...`; its stdout is passed
  through and its JSON lines kept), its wall time and exit, a second snapshot; one record into phases.jsonl.
- `input-sha256 --phase N`: the input_sha256 a phase's run printed (what the next step of the release path pins).
- `checks`: the release's validation queries (release.VALIDATE_BATCH_SQL per staged batch, and the staged-row count),
  timed again as one phase: in run_etl they run inside the staging transactions, so the stage phase includes them.
- `probe`: as `ryft_api` with the account scope a request sets (the store's nutritionTx: set_config of
  ryft.nutrition_user, local to a read-only transaction), cold and warm latency of nutrition.search_foods_v2 and of the
  store's barcode lookup, with the function's enable_seqscan=off as shipped (0128) and RESET, and an EXPLAIN (ANALYZE,
  BUFFERS) of the function's inner query per case: which indexes the planner chose.
- `report`: phases.jsonl, samples.jsonl and probe.json into one JSON and a Markdown summary. Standard library only,
  so it runs (and says what is missing) even when an earlier step failed.

Output holds counts, sizes, times, index names and the probe terms; no product name (the selective query is printed
only as its length) and no account data (there is none: the probe account is a fixed UUID with no rows).
"""

from __future__ import annotations

import argparse
import json
import math
import os
import re
import signal
import subprocess
import sys
import time
import uuid
from pathlib import Path

from categorizer import normalize  # the catalog's normalisation, the same folding as Go's nutrition.Normalize

API_ROLE = "ryft_api"
# A fixed account for the probes (its own, not off_de_report's), so a rerun on the same database reuses its row.
PROBE_ACCOUNT = uuid.uuid5(uuid.NAMESPACE_URL, "https://ryftlab.de/etl/catalog-probe")
SEARCH_FUNCTION = "nutrition.search_foods_v2(text,text,text,integer,integer,text)"
SEARCH_TYPES = ("text", "text", "text", "integer", "integer", "text")
BARCODE_TYPES = ("text", "text", "uuid")
# The store's call, with explicit types (psycopg sends str untyped).
SEARCH_CALL = ("SELECT * FROM nutrition.search_foods_v2(%s::text, %s::text, %s::text, %s::integer, %s::integer, "
               "%s::text)")
MARKET = "DE"
# What the store passes as $2: the app's tag (de-DE, en-US) lowercased by store.searchFoods.
LANGUAGES = ("de-de", "en-us")
# The store asks for one more than the page (20 by default) to know whether there is a next page.
SEARCH_LIMIT = 21
WARM_RUNS = 50
COLD_RUNS = 5
SELECTIVE_LENGTH = 24
# The brief's terms, as a person types them; the store normalises them (and so does the probe) before the call.
TERMS = ("Brokkoli", "Broccoli", "Möhre", "Karotte", "Müsli", "Muesli", "Haferflocken", "Magerquark", "Skyr natur",
         "Milch 1,5 %", "Haferdrink ungesüßt", "joghurt")
VARIANTS = ("shipped", "seqscan_reset")
LOCAL_HOSTS = {"localhost", "127.0.0.1", "::1"}
SHA256 = re.compile(r"[0-9a-f]{64}")
LSN = re.compile(r"([0-9A-Fa-f]{1,8})/([0-9A-Fa-f]{1,8})")
# What a phase record keeps of the CLI's JSON lines: counts and identities, never rows.
LINE_KEYS = ("mode", "release", "market", "revision", "scope", "outcome", "state", "counts", "reject_reasons",
             "review_queue", "review_share", "release_check", "retirement", "restored", "reviews", "reviews_written",
             "reviews_purged", "purged_releases", "merge", "storage", "resumed_at_row", "input_sha256", "bls_full",
             "rejected_present", "accepted_split")


# --- the store's alias (a copy of backend/internal/nutrition/search.go; tests/test_catalog_probe.py fails when the
# Go tables change) --------------------------------------------------------------------------------------------------

MINIMUM_ALIAS_PREFIX = 4  # D283, in bytes as Go's len()
COMMON_GERMAN_ENGLISH = (
    ("apfel", "apple"), ("apfelsaft", "apple juice"), ("banane", "banana"), ("birne", "pear"),
    ("erdbeere", "strawberry"), ("heidelbeere", "blueberry"),
    ("weintrauben", "grapes"), ("karotte", "carrot"), ("gurke", "cucumber"),
    ("tomate", "tomato"), ("paprika", "sweet pepper"), ("kartoffel", "potato"),
    ("susskartoffel", "sweet potato"), ("reis", "rice"), ("naturreis", "brown rice"),
    ("haferflocken", "oats"), ("vollkornbrot", "whole wheat bread"),
    ("hahnchenbrust", "chicken breast"), ("lachs", "salmon"), ("thunfisch", "tuna"),
    ("linsen", "lentils"), ("kichererbsen", "chickpeas"), ("mandeln", "almonds"),
    ("walnusse", "walnuts"), ("joghurt", "yogurt"), ("milch", "milk"),
    ("ei", "egg"), ("olivenol", "olive oil"), ("rapsol", "canola oil"),
)
TRANSLATION_ALIASES = tuple(entry for pair in COMMON_GERMAN_ENGLISH for entry in (pair, (pair[1], pair[0])))
SPELLING_VARIANTS = (
    ("brokkoli", "broccoli"), ("jogurt", "joghurt"), ("yoghurt", "joghurt"),
    ("spagetti", "spaghetti"), ("majonase", "mayonnaise"), ("ketschup", "ketchup"),
    ("kuskus", "couscous"), ("humus", "hummus"), ("zuchini", "zucchini"),
    ("mozarella", "mozzarella"), ("huttenkase", "korniger frischkase"),
)
DIGRAPHS = re.compile("ae|oe|ue")


def _length(text: str) -> int:
    return len(text.encode())


def _exact_alias(query: str, entries) -> str:
    for source, target in entries:
        if query == source:
            return target
    return ""


def _directed_alias(query: str, entries) -> str:
    alias = _exact_alias(query, entries)
    if alias:
        return alias
    first, space, qualifiers = query.partition(" ")
    if space:
        alias = _exact_alias(first, entries)
        if alias:
            return alias + " " + qualifiers
    if _length(query) < MINIMUM_ALIAS_PREFIX:
        return ""
    alternatives = [target for source, target in entries if source.startswith(query)]
    if not alternatives:
        return ""
    shortest = min(alternatives, key=_length)  # the first of the shortest, as Go's strict < keeps it
    return shortest if all(alternative.startswith(shortest) for alternative in alternatives) else ""


def catalog_search_alias(query: str, language: str, market: str) -> str:
    """nutrition.CatalogSearchAlias: the store's sixth argument to search_foods_v2, for a normalised query."""
    base = language.partition("-")[0]
    if not (base in ("de", "en") or market in ("DE", "AT", "CH")):
        return ""
    alias = _directed_alias(query, SPELLING_VARIANTS) or _directed_alias(query, TRANSLATION_ALIASES)
    if alias:
        return alias
    if _length(query) < MINIMUM_ALIAS_PREFIX:
        return ""
    folded = DIGRAPHS.sub(lambda match: match.group()[0], query)
    if folded != query and _length(folded) >= 3:
        return _directed_alias(folded, SPELLING_VARIANTS) or folded
    return ""


# --- pure helpers ----------------------------------------------------------------------------------------------------


def percentile(samples: list[float], fraction: float) -> float:
    """The nearest-rank percentile (off_de_report.nearest_rank): of 50 samples p50 is the 25th and p95 the 48th; of
    5 cold samples p50 is the 3rd and p95 the 5th, the largest."""
    if not samples:
        raise ValueError("no samples")
    if not 0 < fraction <= 1:
        raise ValueError("the fraction is in (0, 1]")
    ordered = sorted(samples)
    return ordered[max(math.ceil(fraction * len(ordered)), 1) - 1]


def latency(samples: list[float]) -> dict:
    return {"p50_ms": round(percentile(samples, 0.50), 3), "p95_ms": round(percentile(samples, 0.95), 3),
            "max_ms": round(max(samples), 3), "n": len(samples)}


def lsn_bytes(value: str) -> int:
    """A pg_lsn as a byte position, so two snapshots give the WAL written between them without the database."""
    match = LSN.fullmatch(value or "")
    if match is None:
        raise ValueError(f"not a pg_lsn: {value!r}")
    return (int(match.group(1), 16) << 32) | int(match.group(2), 16)


def human_bytes(value) -> str:
    if value is None:
        return "–"
    size, sign = abs(int(value)), "-" if value < 0 else ""
    if size < 1024:
        return f"{sign}{size} B"
    for unit, scale, digits in (("GiB", 1024**3, 2), ("MiB", 1024**2, 1), ("KiB", 1024, 1)):
        if size >= scale:
            return f"{sign}{size / scale:.{digits}f} {unit}"
    raise AssertionError("unreachable")


def duration(seconds) -> str:
    if seconds is None:
        return "–"
    if seconds < 60:
        return f"{seconds:.1f} s"
    minutes, rest = divmod(seconds, 60)
    return f"{int(minutes)} min {rest:04.1f} s"


def cell(value) -> str:
    """A Markdown table cell: no pipe or line break of the value breaks the table."""
    if value is None:
        return "–"
    if isinstance(value, float):
        value = f"{value:.2f}"
    return str(value).replace("\\", "\\\\").replace("|", "\\|").replace("\n", " ")


def table(headers: list[str], rows: list[list]) -> str:
    lines = ["| " + " | ".join(cell(header) for header in headers) + " |",
             "|" + "|".join(" --- " for _ in headers) + "|"]
    lines += ["| " + " | ".join(cell(value) for value in row) + " |" for row in rows]
    return "\n".join(lines)


def parse_line(line: str):
    """A JSON object line of the CLI, reduced to LINE_KEYS, or None for anything else."""
    text = line.strip()
    if not text.startswith("{"):
        return None
    try:
        value = json.loads(text)
    except ValueError:
        return None
    if not isinstance(value, dict):
        return None
    return {key: value[key] for key in LINE_KEYS if key in value}


def load_jsonl(path: Path) -> list[dict]:
    """The JSON object lines of a file; a missing file is empty, a torn last line (a killed sampler) is skipped."""
    if not path.is_file():
        return []
    records = []
    for line in path.read_text().splitlines():
        try:
            value = json.loads(line)
        except ValueError:
            continue
        if isinstance(value, dict):
            records.append(value)
    return records


def plan_summary(raw) -> dict:
    """An EXPLAIN (ANALYZE, BUFFERS, FORMAT JSON) result reduced to what the report shows: the indexes and the
    relations read by a sequential scan, whether a names index (nutrition_names_*) was used, the times and buffers."""
    plan = json.loads(raw) if isinstance(raw, (str, bytes)) else raw
    top = plan[0]
    indexes, seq_scans = set(), set()

    def walk(node: dict) -> None:
        if "Index Name" in node:
            indexes.add(node["Index Name"])
        if node.get("Node Type") == "Seq Scan" and "Relation Name" in node:
            seq_scans.add(node["Relation Name"])
        for child in node.get("Plans", ()):
            walk(child)

    walk(top["Plan"])
    return {"indexes": sorted(indexes), "seq_scans": sorted(seq_scans),
            "names_index": any(name.startswith("nutrition_names_") for name in indexes),
            "execution_ms": round(float(top.get("Execution Time", 0.0)), 3),
            "planning_ms": round(float(top.get("Planning Time", 0.0)), 3),
            "shared_hit_blocks": top["Plan"].get("Shared Hit Blocks"),
            "shared_read_blocks": top["Plan"].get("Shared Read Blocks"),
            "temp_written_blocks": top["Plan"].get("Temp Written Blocks"),
            "rows": top["Plan"].get("Actual Rows")}


def peak(samples: list[dict]) -> dict | None:
    """The largest footprint the sampler saw: database + WAL directory + temp directory, against the first sample."""
    valid = [sample for sample in samples if isinstance(sample.get("database_bytes"), int)]
    if not valid:
        return None

    def footprint(sample: dict) -> int:
        return sample["database_bytes"] + (sample.get("wal_dir_bytes") or 0) + (sample.get("tmp_dir_bytes") or 0)

    top = max(valid, key=footprint)
    return {"samples": len(valid), "first_t": valid[0].get("t"), "last_t": valid[-1].get("t"),
            "baseline_bytes": footprint(valid[0]), "peak_bytes": footprint(top), "peak_t": top.get("t"),
            "growth_bytes": footprint(top) - footprint(valid[0]),
            "peak_database_bytes": max(sample["database_bytes"] for sample in valid),
            "peak_wal_dir_bytes": max((sample.get("wal_dir_bytes") or 0) for sample in valid),
            "peak_tmp_dir_bytes": max((sample.get("tmp_dir_bytes") or 0) for sample in valid)}


def phase_at(phases: list[dict], moment) -> str | None:
    """The phase whose snapshots enclose a sample time (epoch seconds of the database clock)."""
    if moment is None:
        return None
    for record in phases:
        before, after = record.get("before") or {}, record.get("after") or {}
        if before.get("t") is not None and after.get("t") is not None and before["t"] <= moment <= after["t"]:
            return record["phase"]
    return None


def phase_row(record: dict) -> dict:
    """One phase's time and storage deltas from its two snapshots (None where a snapshot is missing)."""
    before, after = record.get("before"), record.get("after")
    row = {"phase": record.get("phase"), "seconds": record.get("seconds"), "exit": record.get("exit"),
           "database_bytes_after": None, "growth_bytes": None, "wal_bytes": None, "temp_bytes": None,
           "temp_files": None}
    if before and after:
        row.update(database_bytes_after=after["database_bytes"],
                   growth_bytes=after["database_bytes"] - before["database_bytes"],
                   wal_bytes=lsn_bytes(after["lsn"]) - lsn_bytes(before["lsn"]),
                   temp_bytes=after["temp_bytes"] - before["temp_bytes"],
                   temp_files=after["temp_files"] - before["temp_files"])
    return row


def last_line(record: dict | None, key: str = "counts") -> dict:
    """The last JSON line of a phase that has `key` (run_etl prints one per source; the release line is last)."""
    for line in reversed((record or {}).get("lines", [])):
        if key in line:
            return line
    return {}


def build(phases: list[dict], samples: list[dict], probe: dict | None) -> dict:
    """The report's JSON: phases, counts, storage and latency. Pure."""
    by_name = {record.get("phase"): record for record in phases}
    snapshots = [record for record in phases if record.get("before") and record.get("after")]
    storage: dict = {"peak": peak(samples)}
    if storage["peak"] is not None:
        storage["peak"]["phase"] = phase_at(phases, storage["peak"]["peak_t"])
    if snapshots:
        first, last = snapshots[0]["before"], snapshots[-1]["after"]
        storage["database_bytes"] = {"before_import": first["database_bytes"],
                                     **{f"after_{record['phase']}": record["after"]["database_bytes"]
                                        for record in snapshots}}
        storage["wal_bytes_import"] = lsn_bytes(last["lsn"]) - lsn_bytes(first["lsn"])
        storage["temp_bytes_import"] = last["temp_bytes"] - first["temp_bytes"]
        storage["tables"] = last["tables"]
        storage["indexes"] = last["indexes"]
    staged = (by_name.get("stage") or {}).get("after")
    if staged:
        storage["staging_before_promote"] = {name: staged["tables"][name] for name in
                                             ("catalog_release_rows", "catalog_release_reviews")
                                             if name in staged["tables"]}
    scan = last_line(by_name.get("scan"))
    if scan.get("storage"):
        storage["extract"] = scan["storage"]
    counts = {name: last_line(by_name.get(name)) for name in ("bls", "scan", "stage")}
    counts["promote"] = last_line(by_name.get("promote"), "outcome")
    counts["validate_checks"] = (by_name.get("validate_checks") or {}).get("detail", {})
    return {"kind": "catalog_at_size", "revision": scan.get("revision") or counts["stage"].get("revision"),
            "market": MARKET, "phases": [phase_row(record) for record in phases], "counts": counts,
            "storage": storage, "probe": probe}


def _reasons(reasons: dict, top: int = 8) -> str:
    ordered = sorted((reasons or {}).items(), key=lambda item: (-item[1], item[0]))
    text = ", ".join(f"{name} {count:,}" for name, count in ordered[:top])
    return text + (f", {len(ordered) - top} more" if len(ordered) > top else "") if text else "none"


def _counts_line(label: str, line: dict) -> str:
    if not line:
        return f"- **{label}**: no output (the phase failed or did not run)."
    counts = line.get("counts", {})
    text = (f"- **{label}**: processed {counts.get('processed', 0):,}, accepted {counts.get('accepted', 0):,}, "
            f"rejected {counts.get('rejected', 0):,}")
    for key in ("inserted", "updated", "unchanged", "conflict", "duplicates", "skipped"):
        if counts.get(key):
            text += f", {key} {counts[key]:,}"
    if "review_queue" in line:
        text += f"; review queue {line['review_queue']:,}"
    if "review_share" in line:
        text += f" (share {line['review_share']:.3f})"
    if line.get("release_check"):
        text += f"; release check {line['release_check']}"
    return text + f". Reject reasons: {_reasons(line.get('reject_reasons'))}."


def render(report: dict) -> str:
    """The job summary: Markdown. Pure."""
    out = [f"## Catalog at size: BLS + OFF {report['market']}, revision `{report.get('revision') or 'unknown'}`", "",
           "A throwaway Postgres 17 (the job's service container), the real CLI and release path "
           "(`run_etl.py`: BLS write; OFF dry run with the extract; `--write --stage-only`; `--promote`). "
           "Nothing here reaches production."]
    phases = report.get("phases") or []
    out += ["", "### Phases"]
    if phases:
        out.append(table(["Phase", "Time", "Exit", "DB after", "DB growth", "WAL written", "Temp spilled"],
                         [[row["phase"], duration(row["seconds"]), row["exit"], human_bytes(row["database_bytes_after"]),
                           human_bytes(row["growth_bytes"]), human_bytes(row["wal_bytes"]),
                           human_bytes(row["temp_bytes"])] for row in phases]))
        out.append("")
        out.append("`stage` includes the per-batch checks (they run in each staging transaction) and the release "
                   "check; `validate_checks` times the same queries again on their own.")
    else:
        out.append("No phase ran (see the log).")
    counts = report.get("counts") or {}
    out += ["", "### Counts"]
    for name, label in (("bls", "BLS write"), ("scan", "OFF DE dry run (full scan, extract)"),
                        ("stage", "OFF DE staged release")):
        out.append(_counts_line(label, counts.get(name) or {}))
    promote = counts.get("promote") or {}
    if promote:
        merge = promote.get("merge") or {}
        out.append(f"- **Promote**: {promote.get('outcome')}; merge "
                   + (", ".join(f"{key} {value:,}" for key, value in sorted(merge.items())) or "none")
                   + f"; restored {promote.get('restored', 0):,}; review rows {promote.get('reviews', 0):,} "
                   f"(purged {promote.get('reviews_purged', 0):,}); retirement "
                   f"`{json.dumps(promote.get('retirement') or {}, sort_keys=True)}`.")
    else:
        out.append("- **Promote**: no output (the phase failed or did not run).")
    checks = counts.get("validate_checks") or {}
    if checks:
        out.append(f"- **Validation queries**: {checks.get('batches', 0):,} batch checks in "
                   f"{duration(checks.get('batch_checks_seconds'))}, the staged-row count "
                   f"({checks.get('staged_rows', 0):,}) in {duration(checks.get('count_seconds'))}; "
                   f"rows outside the release: {checks.get('outside', 0):,}.")
    storage = report.get("storage") or {}
    out += ["", "### Storage"]
    sizes = storage.get("database_bytes") or {}
    if sizes:
        out.append("- Database: " + ", ".join(f"{name.replace('_', ' ')} {human_bytes(value)}"
                                              for name, value in sizes.items()) + ".")
        out.append(f"- WAL written over the import: {human_bytes(storage.get('wal_bytes_import'))}; temp spilled: "
                   f"{human_bytes(storage.get('temp_bytes_import'))} (pg_stat_database: sort and hash files only, "
                   "not TEMP tables).")
    top = storage.get("peak")
    if top:
        out.append(f"- Peak during the import ({top['samples']} samples): {human_bytes(top['peak_bytes'])} "
                   f"(database + WAL directory + temp directory) in phase `{top.get('phase') or 'between phases'}`, "
                   f"{human_bytes(top['growth_bytes'])} above the first sample; largest database "
                   f"{human_bytes(top['peak_database_bytes'])}, WAL directory {human_bytes(top['peak_wal_dir_bytes'])}, "
                   f"temp directory {human_bytes(top['peak_tmp_dir_bytes'])}. TEMP tables (the COPY staging, the "
                   "promote's etl_batch) are inside the database size while they live.")
    staging = storage.get("staging_before_promote") or {}
    if staging:
        out.append("- Staging before the promote: " + ", ".join(
            f"{name} {human_bytes(value['total'])} (indexes {human_bytes(value['indexes'])})"
            for name, value in staging.items()) + ".")
    extract = storage.get("extract") or {}
    if extract:
        out.append(f"- DE extract (local storage, Parquet ZSTD): {extract.get('rows', 0):,} rows, "
                   f"{human_bytes(extract.get('bytes'))}.")
    tables = storage.get("tables") or {}
    if tables:
        ordered = sorted(tables.items(), key=lambda item: (-item[1]["total"], item[0]))
        out += ["", "<details><summary>Nutrition tables after the last phase</summary>", "",
                table(["Table", "Total", "Heap", "Indexes", "TOAST and maps"],
                      [[name, human_bytes(value["total"]), human_bytes(value["heap"]), human_bytes(value["indexes"]),
                        human_bytes(value["total"] - value["heap"] - value["indexes"])] for name, value in ordered]),
                "", "</details>"]
    indexes = storage.get("indexes") or {}
    if indexes:
        ordered = sorted(indexes.items(), key=lambda item: (-item[1]["bytes"], item[0]))
        out += ["", "<details><summary>Nutrition indexes after the last phase</summary>", "",
                table(["Index", "Table", "Size"], [[name, value["table"], human_bytes(value["bytes"])]
                                                   for name, value in ordered]),
                "", "</details>"]
    out += ["", "### Latency"]
    probe = report.get("probe")
    if not probe:
        out.append("No probe (the step failed or did not run).")
        return "\n".join(out) + "\n"
    out.append(f"As `{API_ROLE}` in the store's transaction (read only; search repeatable read; "
               f"`ryft.nutrition_user` set locally), market {MARKET}, limit {SEARCH_LIMIT}, client-side time of the "
               f"statement on localhost. Warm: {WARM_RUNS} runs on one connection after one dropped run. Cold: "
               f"{COLD_RUNS} runs, each on a fresh connection after `DISCARD ALL` (empty catalog and plan caches of "
               "the backend). Shared buffers and the OS page cache stay warm: a runner cannot drop the OS cache, and "
               "the server is not restarted, so cold here is a new backend, not cold storage. Before the first "
               "measurement one dropped pass runs every search under each setting; then each case is measured under "
               "both settings back to back, which one first alternating from case to case.")
    rows = []
    for variant in VARIANTS:
        for entry in (probe.get("search") or {}).get(variant, []):
            plan = entry.get("plan") or {}
            rows.append([entry["query"], entry["language"], "off" if variant == "shipped" else "default",
                         entry["cold"]["p50_ms"], entry["cold"]["p95_ms"], entry["warm"]["p50_ms"],
                         entry["warm"]["p95_ms"], entry["rows"], plan.get("execution_ms"),
                         "yes" if plan.get("names_index") else "no", ", ".join(plan.get("seq_scans") or []) or "none"])
    if rows:
        out += ["", table(["Query", "Lang", "enable_seqscan", "Cold p50", "Cold p95", "Warm p50", "Warm p95", "Rows",
                           "Inner (ms)", "Names index", "Seq scans (inner)"], rows)]
    verdict = probe.get("planner") or {}
    if verdict:
        out += ["", f"With enable_seqscan at its default the planner chose a names index on its own for "
                    f"{verdict.get('reset_names_index', 0)} of {verdict.get('cases', 0)} cases (as shipped: "
                    f"{verdict.get('shipped_names_index', 0)}). The function's setting was restored afterwards: "
                    f"{'yes' if probe.get('function_restored') else 'NO'}."]
    barcode = probe.get("barcode") or []
    if barcode:
        out += ["", table(["Barcode lookup", "Cold p50", "Cold p95", "Warm p50", "Warm p95", "Rows", "Indexes"],
                          [[entry["query"], entry["cold"]["p50_ms"], entry["cold"]["p95_ms"], entry["warm"]["p50_ms"],
                            entry["warm"]["p95_ms"], entry["rows"], ", ".join(entry["plan"]["indexes"]) or "none"]
                           for entry in barcode]),
                "", "The barcode lookup is plain SQL (no function), so the function's enable_seqscan does not apply "
                    "to it: it runs once."]
    catalog = probe.get("catalog") or {}
    if catalog:
        out += ["", "Catalog probed: " + ", ".join(f"{key.replace('_', ' ')} {value:,}"
                                                   for key, value in catalog.items()) + "."]
    return "\n".join(out) + "\n"


# --- the database ----------------------------------------------------------------------------------------------------


def local_dsn(dsn: str) -> str:
    """Only a database on this machine (the probe alters a function and the phases write catalog rows)."""
    from psycopg.conninfo import conninfo_to_dict

    if not dsn:
        raise ValueError("set --dsn or RYFT_CATALOG_DSN to the throwaway database")
    if os.environ.get("CLOUD_RUN_JOB") or os.environ.get("K_SERVICE"):
        raise ValueError("catalog_probe runs only on a CI runner or a workstation, never on Cloud Run")
    params = conninfo_to_dict(dsn)
    hosts = [host for host in str(params.get("host") or "").split(",") if host]
    addresses = [address for address in str(params.get("hostaddr") or "").split(",") if address]
    if not hosts and not addresses:
        raise ValueError("name the host (localhost) in the DSN")
    if any(not (host in LOCAL_HOSTS or host.startswith("/")) for host in hosts) or \
            any(address not in LOCAL_HOSTS for address in addresses):
        raise ValueError("catalog_probe changes the database: use a throwaway database on localhost")
    return dsn


def connect(dsn: str, name: str):
    import psycopg

    return psycopg.connect(dsn, autocommit=True, application_name=name, connect_timeout=10)


SNAPSHOT_RELATIONS = """
SELECT c.relname, c.relkind, pg_relation_size(c.oid),
       CASE WHEN c.relkind IN ('r','p') THEN pg_total_relation_size(c.oid) END,
       CASE WHEN c.relkind IN ('r','p') THEN pg_indexes_size(c.oid) END,
       t.relname
FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
LEFT JOIN pg_index i ON i.indexrelid=c.oid LEFT JOIN pg_class t ON t.oid=i.indrelid
WHERE n.nspname='nutrition' AND c.relkind IN ('r','p','i','I')
ORDER BY c.relname"""
SNAPSHOT_DATABASE = """
SELECT extract(epoch FROM clock_timestamp())::float8, pg_database_size(current_database()), pg_current_wal_lsn()::text,
       d.temp_bytes, d.temp_files
FROM pg_stat_database d WHERE d.datname=current_database()"""


def directory_bytes(conn, function: str) -> int | None:
    """The size of the WAL or temp directory (superuser or pg_monitor); None where the server refuses."""
    import psycopg

    try:
        return int(conn.execute(f"SELECT coalesce(sum(size), 0) FROM {function}()").fetchone()[0])
    except psycopg.Error:
        return None


def snapshot(conn) -> dict:
    conn.execute("SELECT pg_stat_clear_snapshot()")
    tables, indexes = {}, {}
    for name, kind, size, total, index_size, table_name in conn.execute(SNAPSHOT_RELATIONS).fetchall():
        if kind in ("r", "p"):
            tables[name] = {"total": int(total), "heap": int(size), "indexes": int(index_size)}
        else:
            indexes[name] = {"table": table_name, "bytes": int(size)}
    moment, database, lsn, temp_bytes, temp_files = conn.execute(SNAPSHOT_DATABASE).fetchone()
    return {"t": float(moment), "database_bytes": int(database), "lsn": lsn, "temp_bytes": int(temp_bytes),
            "temp_files": int(temp_files), "wal_dir_bytes": directory_bytes(conn, "pg_ls_waldir"),
            "tmp_dir_bytes": directory_bytes(conn, "pg_ls_tmpdir"), "tables": tables, "indexes": indexes}


def append_jsonl(path: Path, record: dict) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    with path.open("a") as stream:
        stream.write(json.dumps(record, sort_keys=True, default=str) + "\n")


def cmd_sample(args: argparse.Namespace) -> int:
    import psycopg

    stop = []
    signal.signal(signal.SIGTERM, lambda *_: stop.append(True))
    signal.signal(signal.SIGINT, lambda *_: stop.append(True))
    args.out.parent.mkdir(parents=True, exist_ok=True)
    with connect(local_dsn(args.dsn), "catalog-probe-sampler") as conn, args.out.open("a") as stream:
        while not stop:
            try:
                moment, database, lsn = conn.execute(
                    "SELECT extract(epoch FROM clock_timestamp())::float8, pg_database_size(current_database()), "
                    "pg_current_wal_lsn()::text").fetchone()
                record = {"t": float(moment), "database_bytes": int(database), "lsn": lsn,
                          "wal_dir_bytes": directory_bytes(conn, "pg_ls_waldir"),
                          "tmp_dir_bytes": directory_bytes(conn, "pg_ls_tmpdir")}
            except psycopg.Error as error:
                record = {"t": time.time(), "error": type(error).__name__}
                if conn.closed:
                    stream.write(json.dumps(record) + "\n")
                    return 1
            stream.write(json.dumps(record, sort_keys=True) + "\n")
            stream.flush()
            deadline = time.monotonic() + args.interval
            while not stop and time.monotonic() < deadline:
                time.sleep(0.25)
    return 0


def cmd_phase(args: argparse.Namespace) -> int:
    command = args.command[1:] if args.command[:1] == ["--"] else args.command
    if not command:
        raise ValueError("phase needs a command after --")
    dsn = local_dsn(args.dsn)
    with connect(dsn, "catalog-probe") as conn:
        before = snapshot(conn)
    lines, started = [], time.monotonic()
    try:
        process = subprocess.Popen(command, stdout=subprocess.PIPE, text=True, bufsize=1)
    except OSError as error:
        print(f"catalog_probe: {args.name}: could not start the command ({type(error).__name__})", file=sys.stderr)
        code = 127
    else:
        for line in process.stdout:
            sys.stdout.write(line)
            sys.stdout.flush()
            parsed = parse_line(line)
            if parsed is not None:
                lines.append(parsed)
        code = process.wait()
    seconds = time.monotonic() - started
    time.sleep(1.5)  # the command's backend has exited; give its statistics (temp bytes) time to land
    with connect(dsn, "catalog-probe") as conn:
        after = snapshot(conn)
    append_jsonl(args.state / "phases.jsonl", {"phase": args.name, "seconds": round(seconds, 1), "exit": code,
                                               "before": before, "after": after, "lines": lines})
    print(f"catalog_probe: phase {args.name}: {duration(seconds)}, exit {code}", file=sys.stderr, flush=True)
    return 0 if code == 0 else 1


def cmd_input_sha256(args: argparse.Namespace) -> int:
    for record in reversed(load_jsonl(args.state / "phases.jsonl")):
        if record.get("phase") != args.phase:
            continue
        for line in reversed(record.get("lines", [])):
            value = line.get("input_sha256")
            if isinstance(value, str) and SHA256.fullmatch(value):
                print(value)
                return 0
    print(f"catalog_probe: phase {args.phase} printed no input_sha256", file=sys.stderr)
    return 1


def cmd_checks(args: argparse.Namespace) -> int:
    from release import VALIDATE_BATCH_SQL

    with connect(local_dsn(args.dsn), "catalog-probe") as conn:
        row = conn.execute("""SELECT id, dataset_version, batches_done FROM nutrition.catalog_releases
            WHERE provider='off' AND market=%s AND state='validated' ORDER BY created_at DESC LIMIT 1""",
                           (args.market,)).fetchone()
        if row is None:
            print(f"catalog_probe: no validated off/{args.market} release to check", file=sys.stderr)
            return 1
        release_id, version, batches = row
        started, outside = time.perf_counter(), 0
        for batch in range(batches):
            outside += conn.execute(VALIDATE_BATCH_SQL, {"id": release_id, "batch": batch, "provider": "off",
                                                         "market": args.market, "version": version}).fetchone()[0]
        checks = time.perf_counter() - started
        started = time.perf_counter()
        staged = conn.execute("SELECT count(*) FROM nutrition.catalog_release_rows WHERE release_id=%s",
                              (release_id,)).fetchone()[0]
        counted = time.perf_counter() - started
    detail = {"batches": batches, "batch_checks_seconds": round(checks, 3), "count_seconds": round(counted, 3),
              "staged_rows": staged, "outside": outside}
    append_jsonl(args.state / "phases.jsonl", {"phase": "validate_checks", "seconds": round(checks + counted, 1),
                                               "exit": 0, "detail": detail})
    print(f"catalog_probe: validation queries: {json.dumps(detail, sort_keys=True)}", file=sys.stderr)
    return 0 if outside == 0 else 1


def timed(conn, statement, params, *, repeatable: bool) -> tuple[float, int]:
    """One call in the store's transaction: read only (search: repeatable read), the account scope local to it, as
    ryft_api. Only the statement is timed."""
    from psycopg import sql

    with conn.transaction():
        conn.execute("SET TRANSACTION ISOLATION LEVEL REPEATABLE READ, READ ONLY" if repeatable
                     else "SET TRANSACTION READ ONLY", prepare=False)
        conn.execute("SELECT set_config('ryft.nutrition_user', %s, true)", (str(PROBE_ACCOUNT),))
        conn.execute(sql.SQL("SET LOCAL ROLE {}").format(sql.Identifier(API_ROLE)), prepare=False)
        # The statement itself may be prepared after psycopg's threshold, as pgx caches the store's statements.
        started = time.perf_counter()
        rows = conn.execute(statement, params).fetchall()
        elapsed = (time.perf_counter() - started) * 1000
    return elapsed, len(rows)


def measure(dsn: str, statement, params, *, repeatable: bool) -> dict:
    cold, rows = [], 0
    for _ in range(COLD_RUNS):
        with connect(dsn, "catalog-probe-cold") as conn:
            conn.execute("DISCARD ALL")
            elapsed, rows = timed(conn, statement, params, repeatable=repeatable)
        cold.append(elapsed)
    with connect(dsn, "catalog-probe-warm") as conn:
        timed(conn, statement, params, repeatable=repeatable)  # fills this backend's caches; dropped
        warm = [timed(conn, statement, params, repeatable=repeatable)[0] for _ in range(WARM_RUNS)]
    return {"cold": latency(cold), "warm": latency(warm), "rows": rows}


def explain(conn, statement: str, types, args, *, role: str | None, seqscan_off: bool, number: int) -> dict:
    """EXPLAIN (ANALYZE, BUFFERS) of `statement` with literal arguments in a read-only transaction that is rolled
    back, with the account scope; as the function runs its inner query (search_path pg_catalog, and enable_seqscan
    off when `seqscan_off`), or as `role`. A prepared statement with a custom plan, as plpgsql's EXECUTE plans."""
    from psycopg import Rollback, sql

    name = sql.Identifier(f"catalog_probe_{number}")  # one name per call: a PREPARE is not undone by a rollback
    values = sql.SQL(", ").join(sql.Literal(value) for value in args)
    raw = None
    with conn.transaction():
        conn.execute("SET TRANSACTION READ ONLY", prepare=False)
        conn.execute("SELECT set_config('ryft.nutrition_user', %s, true)", (str(PROBE_ACCOUNT),))
        conn.execute("SET LOCAL plan_cache_mode = force_custom_plan", prepare=False)
        if role is not None:
            conn.execute(sql.SQL("SET LOCAL ROLE {}").format(sql.Identifier(role)), prepare=False)
        else:
            conn.execute("SET LOCAL search_path = pg_catalog", prepare=False)
        if seqscan_off:
            conn.execute("SET LOCAL enable_seqscan = off", prepare=False)
        # Composed with literals and no parameters, so the query's own `%` stays as is; prepare=False so psycopg does
        # not prepare the EXPLAIN itself.
        conn.execute(sql.SQL("PREPARE {} ({}) AS ").format(name, sql.SQL(", ").join(sql.SQL(kind) for kind in types))
                     + sql.SQL(statement), prepare=False)
        raw = conn.execute(sql.SQL("EXPLAIN (ANALYZE, BUFFERS, FORMAT JSON) EXECUTE {} ({})").format(name, values),
                           prepare=False).fetchone()[0]
        conn.execute(sql.SQL("DEALLOCATE {}").format(name), prepare=False)
        raise Rollback()
    return plan_summary(raw)


def function_config(conn) -> list[str]:
    return list(conn.execute(f"SELECT coalesce(proconfig, '{{}}') FROM pg_proc WHERE oid='{SEARCH_FUNCTION}'"
                             "::regprocedure").fetchone()[0])


def selective_term(conn) -> str:
    """A normalised public name of SELECTIVE_LENGTH characters that exactly one name row carries, the first in order:
    deterministic for a revision. Printed only as its length."""
    row = conn.execute("""SELECT n.normalized FROM nutrition.food_names n JOIN nutrition.foods f ON f.id=n.food_id
        WHERE f.status='active' AND f.owner_user_id IS NULL AND length(n.normalized)=%s
          AND n.normalized ~ '^[a-z0-9]+( [a-z0-9]+)*$'
        GROUP BY n.normalized HAVING count(*)=1 ORDER BY n.normalized LIMIT 1""", (SELECTIVE_LENGTH,)).fetchone()
    if row is None or normalize(row[0]) != row[0]:
        raise ValueError(f"no unique public name of {SELECTIVE_LENGTH} characters to search for")
    return row[0]


def cmd_probe(args: argparse.Namespace) -> int:
    from psycopg import sql

    from off_de_report import BARCODE_SQL, unknown_gtin  # the store's lookup, pinned to the Go constant by its test

    dsn = local_dsn(args.dsn)
    result: dict = {"kind": "catalog_probe", "market": MARKET, "warm_runs": WARM_RUNS, "cold_runs": COLD_RUNS}
    with connect(dsn, "catalog-probe") as admin:
        admin.execute("INSERT INTO users (id, name) VALUES (%s, 'catalog-probe') ON CONFLICT (id) DO NOTHING",
                      (PROBE_ACCOUNT,))
        tables = [name for (name,) in admin.execute("""SELECT c.relname FROM pg_class c
            JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='nutrition' AND c.relkind='r'
            ORDER BY c.relname""").fetchall()]
        started = time.perf_counter()
        admin.execute(sql.SQL("VACUUM (ANALYZE) {}").format(sql.SQL(", ").join(
            sql.Identifier("nutrition", name) for name in tables)))
        result["analyze_seconds"] = round(time.perf_counter() - started, 1)
        shipped = function_config(admin)
        if "enable_seqscan=off" not in shipped:
            raise ValueError(f"{SEARCH_FUNCTION} is not as 0128 ships it (proconfig {shipped})")
        result["function_config"] = shipped
        inner = admin.execute(f"SELECT split_part(prosrc, '$query$', 2) FROM pg_proc WHERE oid='{SEARCH_FUNCTION}'"
                              "::regprocedure").fetchone()[0]
        if not inner.strip():
            raise ValueError("the function's inner query ($query$ … $query$) was not found")
        selective = selective_term(admin)
        queries = [(term, normalize(term)) for term in TERMS] + [(f"selective ({SELECTIVE_LENGTH} chars)", selective)]
        result["terms"] = [{"query": label, "normalized_length": len(text),
                            "alias": {language: bool(catalog_search_alias(text, language, MARKET))
                                      for language in LANGUAGES}} for label, text in queries]

        explained = []  # the number of EXPLAINs so far: each prepares under its own name

        def plan(statement, types, values, *, role, seqscan_off) -> dict:
            explained.append(None)
            return explain(admin, statement, types, values, role=role, seqscan_off=seqscan_off,
                           number=len(explained))

        cases = [(label, language, (text, language, MARKET, SEARCH_LIMIT, 0,
                                    catalog_search_alias(text, language, MARKET)))
                 for label, text in queries for language in LANGUAGES]

        def configure(variant: str) -> None:
            # Committed (admin is autocommit): the cold runs need fresh connections, which see only committed state.
            admin.execute(f"ALTER FUNCTION {SEARCH_FUNCTION} SET enable_seqscan = off" if variant == "shipped"
                          else f"ALTER FUNCTION {SEARCH_FUNCTION} RESET enable_seqscan")

        def warm_up() -> None:
            with connect(dsn, "catalog-probe-warm-up") as conn:
                for _, _, params in cases:
                    timed(conn, SEARCH_CALL, params, repeatable=True)

        # The setting is changed on this throwaway database only, and the shipped one is put back in the finally;
        # the result says whether it was.
        search: dict[str, list[dict]] = {variant: [] for variant in VARIANTS}
        try:
            # One throwaway pass over every case under each setting before anything is measured, so the first
            # measured case does not pay for bringing the catalog's pages into the caches.
            for variant in VARIANTS:
                configure(variant)
                warm_up()
            # Both settings per case, back to back, their order alternating from case to case: neither setting is
            # always measured on the caches the other one just warmed.
            for number, (label, language, params) in enumerate(cases):
                for variant in VARIANTS if number % 2 == 0 else VARIANTS[::-1]:
                    configure(variant)
                    entry = {"query": label, "language": language,
                             **measure(dsn, SEARCH_CALL, params, repeatable=True),
                             "plan": plan(inner, SEARCH_TYPES, params, role=None, seqscan_off=variant == "shipped")}
                    search[variant].append(entry)
                    print(f"catalog_probe: {variant} {label}/{language}: warm p95 {entry['warm']['p95_ms']} ms",
                          file=sys.stderr, flush=True)
        finally:
            configure("shipped")
        result["function_restored"] = sorted(function_config(admin)) == sorted(shipped)
        result["search"] = search
        result["planner"] = {"cases": len(search["shipped"]),
                             "shipped_names_index": sum(entry["plan"]["names_index"] for entry in search["shipped"]),
                             "reset_names_index": sum(entry["plan"]["names_index"]
                                                      for entry in search["seqscan_reset"])}

        known = admin.execute("""SELECT min(b.gtin) FROM nutrition.barcodes b JOIN nutrition.foods f ON f.id=b.food_id
            WHERE b.market=%s AND f.status='active' AND f.owner_user_id IS NULL""", (MARKET,)).fetchone()[0]
        if known is None:
            raise ValueError(f"no active {MARKET} barcode in the catalog")
        # The store's $1..$3 as named parameters: $2 comes twice, and before $1, in the SQL.
        barcode_sql = re.sub(r"\$([1-3])(?![0-9])", r"%(p\1)s", BARCODE_SQL)
        if "$" in barcode_sql or "%" in BARCODE_SQL:
            raise ValueError("the barcode lookup's parameters changed; update catalog_probe")
        barcode = []
        for label, gtin in (("known GTIN", known), ("unknown GTIN", unknown_gtin(admin))):
            params = {"p1": gtin, "p2": MARKET, "p3": PROBE_ACCOUNT}
            barcode.append({"query": label, **measure(dsn, barcode_sql, params, repeatable=False),
                            "plan": plan(BARCODE_SQL, BARCODE_TYPES, (gtin, MARKET, PROBE_ACCOUNT), role=API_ROLE,
                                         seqscan_off=False)})
        result["barcode"] = barcode

        result["catalog"] = dict(zip(
            ("active_public_foods", "name_rows", "barcode_rows", "off_sources", "bls_sources"),
            (int(value) for value in admin.execute("""SELECT
                (SELECT count(*) FROM nutrition.foods WHERE status='active' AND owner_user_id IS NULL),
                (SELECT count(*) FROM nutrition.food_names), (SELECT count(*) FROM nutrition.barcodes),
                (SELECT count(*) FROM nutrition.food_sources WHERE provider='off'),
                (SELECT count(*) FROM nutrition.food_sources WHERE provider='bls')""").fetchone()), strict=True))
        result["releases"] = [
            {"state": state, "rows_read": rows_read, "batches": batches, "staged_rows": staged,
             "created_at": created.isoformat(), "validated_at": validated.isoformat() if validated else None,
             "promoted_at": promoted.isoformat() if promoted else None,
             "staging_and_validation_seconds": round((validated - created).total_seconds(), 1) if validated else None}
            for state, rows_read, batches, staged, created, validated, promoted in admin.execute(
                """SELECT state, rows_read, batches_done, staged_rows, created_at, validated_at, promoted_at
                   FROM nutrition.catalog_releases WHERE provider='off' AND market=%s ORDER BY created_at""",
                (MARKET,)).fetchall()]
        result["postgres"] = admin.execute("SHOW server_version").fetchone()[0]
        result["settings"] = {name: f"{setting}{unit or ''}" for name, setting, unit in admin.execute(
            """SELECT name, setting, unit FROM pg_settings WHERE name IN ('shared_buffers', 'work_mem',
               'effective_cache_size', 'random_page_cost', 'max_wal_size', 'jit') ORDER BY name""").fetchall()}
    args.out.parent.mkdir(parents=True, exist_ok=True)
    args.out.write_text(json.dumps(result, sort_keys=True, indent=2) + "\n")
    print(f"catalog_probe: probe written to {args.out}", file=sys.stderr)
    return 0 if result["function_restored"] else 1


def cmd_report(args: argparse.Namespace) -> int:
    probe_path = args.state / "probe.json"
    probe = json.loads(probe_path.read_text()) if probe_path.is_file() else None
    report = build(load_jsonl(args.state / "phases.jsonl"), load_jsonl(args.state / "samples.jsonl"), probe)
    args.json.write_text(json.dumps(report, sort_keys=True, indent=2) + "\n")
    args.markdown.write_text(render(report))
    return 0


# --- CLI -------------------------------------------------------------------------------------------------------------


def arguments(argv: list[str] | None = None) -> argparse.Namespace:
    parser = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
    commands = parser.add_subparsers(dest="command_name", required=True)

    def database(command):
        command.add_argument("--dsn", default=os.environ.get("RYFT_CATALOG_DSN", ""),
                             help="the throwaway local database, as a superuser (default: RYFT_CATALOG_DSN)")

    sample = commands.add_parser("sample", help="sample the database footprint until SIGTERM")
    database(sample)
    sample.add_argument("--out", type=Path, required=True)
    sample.add_argument("--interval", type=float, default=5.0)
    for name in ("phase", "input-sha256", "checks", "report"):
        commands.add_parser(name).add_argument("--state", type=Path, required=True,
                                               help="the directory of phases.jsonl, samples.jsonl and probe.json")
    phase = commands.choices["phase"]
    database(phase)
    phase.add_argument("--name", required=True)
    phase.add_argument("command", nargs=argparse.REMAINDER, help="-- and the command to run")
    commands.choices["input-sha256"].add_argument("--phase", required=True)
    database(commands.choices["checks"])
    commands.choices["checks"].add_argument("--market", default=MARKET)
    probe = commands.add_parser("probe", help="search and barcode latency, as ryft_api")
    database(probe)
    probe.add_argument("--out", type=Path, required=True)
    report = commands.choices["report"]
    report.add_argument("--json", type=Path, required=True)
    report.add_argument("--markdown", type=Path, required=True)
    args = parser.parse_args(argv)
    if args.command_name == "sample" and not 0.5 <= args.interval <= 300:
        parser.error("--interval is from 0.5 to 300 seconds")
    return args


def main(argv: list[str] | None = None) -> int:
    args = arguments(argv)
    handlers = {"sample": cmd_sample, "phase": cmd_phase, "input-sha256": cmd_input_sha256, "checks": cmd_checks,
                "probe": cmd_probe, "report": cmd_report}
    try:
        return handlers[args.command_name](args)
    except ValueError as error:
        print(f"catalog_probe failed: {error}", file=sys.stderr)
        return 1
    except Exception as error:
        # A database error: its class and SQLSTATE only (a message can quote the statement or its values).
        if type(error).__module__.split(".")[0] != "psycopg":
            raise
        print(f"catalog_probe failed: database error {type(error).__name__} "
              f"({getattr(error, 'sqlstate', None) or 'connection'})", file=sys.stderr)
        return 1


if __name__ == "__main__":
    sys.exit(main())
