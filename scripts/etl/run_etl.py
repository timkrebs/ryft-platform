#!/usr/bin/env python3
"""Offline validation or explicit bulk import of OFF and FDC releases."""

from __future__ import annotations

import argparse
import json
import sys
import zipfile
from collections import Counter
from contextlib import ExitStack
from dataclasses import dataclass
from functools import partial
from pathlib import Path
from tempfile import TemporaryDirectory

import duckdb
import httpx
import psycopg
from tqdm import tqdm

from download import (CLIENT_HEADERS, SHA256_PATTERN, check_digest, extract_usda, file_sha256, resolve_off, resolve_usda,
                      stage_usda)
from extract import connection, off_rows, usda_rows
from import_pg import connect, load_batch, retire_superseded
from superseded import IdTracker, load_superseded, plan, report
from transform import (BLS_CSV_PATH, STAPLES, BlsNotes, ImportNotes, Reject, Skip, bls_csv_rows, bls_food,
                       bls_input_digest, bls_row_food, load_curation, off_food, usda_food, verify_bls_extract)

PIPELINE_VERSION = "py-etl4"
USDA_KINDS = ("foundation_food", "sr_legacy_food")
KINDS_BY_SOURCE = {"all": USDA_KINDS, "usda": USDA_KINDS, "foundation": USDA_KINDS[:1], "sr-legacy": USDA_KINDS[1:]}
DIGEST_FLAGS = {"foundation_food": "--foundation-sha256", "sr_legacy_food": "--sr-legacy-sha256"}


@dataclass(frozen=True)
class StagedUSDA:
    """One USDA kind, extracted and verified in a temporary directory the run's ExitStack owns."""

    kind: str
    directory: Path
    files: dict[str, Path]
    digest: str
    source_release: str | None  # the official release's date; None for a local archive


def bounded_int(low: int, high: int):
    def parse(value: str) -> int:
        result = int(value)
        if not low <= result <= high:
            raise argparse.ArgumentTypeError(f"expected an integer from {low} to {high}")
        return result
    return parse


def sha256_hex(value: str) -> str:
    if not SHA256_PATTERN.fullmatch(value):
        raise argparse.ArgumentTypeError("expected exactly 64 lowercase hex characters")
    return value


def arguments() -> argparse.Namespace:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--source", choices=("all", "off", "usda", "foundation", "sr-legacy", "bls"), default="all")
    size = parser.add_mutually_exclusive_group()
    size.add_argument("--limit", type=bounded_int(1, 5_000_000), default=10_000,
                      help="raw rows per release after source pushdowns (default 10000)")
    size.add_argument("--full", action="store_true", help="scan all matched rows in the selected releases")
    parser.add_argument("--batch-size", type=bounded_int(1, 5_000), default=2_000)
    parser.add_argument("--memory-mb", type=bounded_int(128, 2_048), default=768)
    parser.add_argument("--off-parquet", type=Path, help="local parquet artifact")
    parser.add_argument("--foundation-zip", type=Path, help="local Foundation Foods CSV archive")
    parser.add_argument("--sr-legacy-zip", type=Path, help="local SR Legacy CSV archive")
    parser.add_argument("--foundation-sha256", type=sha256_hex,
                        help="SHA-256 of the Foundation archive the dry run checked; required with --write and an official download")
    parser.add_argument("--sr-legacy-sha256", type=sha256_hex,
                        help="SHA-256 of the SR Legacy archive the dry run checked; required with --write and an official download")
    bls = parser.add_mutually_exclusive_group()
    bls.add_argument("--bls-csv", type=Path, help="BLS extract to import (default: data/bls_4_0.csv when present)")
    bls.add_argument("--no-bls-csv", action="store_true", help="import only the curated BLS staples, even if the extract exists")
    parser.add_argument("--write", action="store_true", help="merge results into PostgreSQL")
    return parser.parse_args()


def refuse_staples_over_full_bls(conn) -> None:
    """The staples-only BLS path must not write over a full BLS import: it would replace the three staples' CSV
    nutrients with the curated subset (a new version, so `updated`). Only a full import writes BLS foods other than
    the curated staples, so any such source marks one, whatever the version. Read-only; without a connection (a dry
    run) there is nothing to protect."""
    if conn is None:
        return
    if conn.execute("SELECT 1 FROM nutrition.food_sources WHERE provider='bls' AND NOT (external_id = ANY(%s)) LIMIT 1",
                    (sorted(STAPLES["bls"]),)).fetchone():
        raise ValueError("the catalog holds the full BLS import; the staples-only path (--no-bls-csv, or an image "
                         "without data/bls_4_0.csv) would overwrite its staples. Use the image with the extract.")


def process(rows, normalize_row, version: str, conn, label: str, summary=None) -> dict:
    """`summary`, when given, returns extra counters for the report. It reads what normalize_row noted."""
    outcomes: Counter = Counter()
    categories: Counter = Counter()
    rejects: Counter = Counter()
    warnings: Counter = Counter()
    with tqdm(desc=label, unit="rows", disable=not sys.stderr.isatty(), file=sys.stderr) as progress:
        for batch in rows:
            foods = []
            for row in batch:
                outcomes["processed"] += 1
                try:
                    food = normalize_row(row, version)
                except Skip:
                    outcomes["skipped"] += 1  # a deliberate omission the summary explains, no quality reject
                    continue
                except Reject as invalid:
                    rejects[str(invalid)] += 1
                    outcomes["rejected"] += 1
                    continue
                foods.append(food)
                outcomes["accepted"] += 1
                categories[food.category.name] += 1
                warnings.update(food.warnings)
            if conn is not None:
                outcomes.update(load_batch(conn, foods))
            progress.update(len(batch))
    for name in ("processed", "accepted", "rejected", "inserted", "updated", "unchanged", "conflict", "duplicates"):
        outcomes.setdefault(name, 0)
    return {"release": label, "version": version, "counts": dict(outcomes),
            "categories": dict(categories), "reject_reasons": dict(rejects), "warnings": dict(warnings),
            **(summary() if summary else {})}


def pinned_digests(args: argparse.Namespace) -> dict[str, str | None]:
    """The digest flag per USDA kind. A write of an official download needs one, and is refused before anything runs."""
    pins = dict(zip(USDA_KINDS, (args.foundation_sha256, args.sr_legacy_sha256), strict=True))
    local = dict(zip(USDA_KINDS, (args.foundation_zip, args.sr_legacy_zip), strict=True))
    if args.write:
        for kind in KINDS_BY_SOURCE.get(args.source, ()):
            if local[kind] is None and pins[kind] is None:
                raise ValueError(f"refusing to write the official {kind} download without a digest: pass "
                                 f"{DIGEST_FLAGS[kind]} <sha256 from the dry run>")
    return pins


def stage_kind(stack: ExitStack, client: httpx.Client, kind: str, official: dict, local: Path | None,
               pin: str | None) -> StagedUSDA:
    """Download or open, extract and verify one USDA kind. Nothing is read as rows and nothing is written."""
    directory = Path(stack.enter_context(TemporaryDirectory(prefix=f"ryft-{kind}-", dir="/tmp")))
    if local is not None:
        digest = file_sha256(local)
        check_digest(kind, digest, pin)  # before the archive is opened
        return StagedUSDA(kind, directory, extract_usda(local, directory), digest, None)
    if kind not in official:
        raise ValueError(f"USDA did not publish a matching CSV release for {kind}")
    archive, files, release, digest = stage_usda(client, official[kind], directory, kind, pin)  # pin checked before extracting
    archive.unlink()  # /tmp is memory on Cloud Run; the extracted tables are all the run needs
    return StagedUSDA(kind, directory, files, digest, release.version)


def run(args: argparse.Namespace) -> None:
    limit = None if args.full else args.limit
    kinds = KINDS_BY_SOURCE.get(args.source, ())
    pins = pinned_digests(args)
    local = dict(zip(USDA_KINDS, (args.foundation_zip, args.sr_legacy_zip), strict=True))
    with ExitStack() as stack:
        conn = stack.enter_context(connect()) if args.write else None
        bls_csv = args.bls_csv or (None if args.no_bls_csv or not BLS_CSV_PATH.is_file() else BLS_CSV_PATH)
        # Staging phase: everything a run can check without reading rows is checked and staged before the first
        # batch is written, so a failure here leaves the catalog as it was (no mix of old and new releases).
        if args.source in ("all", "bls") and bls_csv is None:
            refuse_staples_over_full_bls(conn)  # before any source runs, so a refused run writes nothing
        client = stack.enter_context(httpx.Client(headers=CLIENT_HEADERS, timeout=45, follow_redirects=True, max_redirects=4))
        off_release = resolve_off(client, args.off_parquet) if args.source in ("all", "off") else None
        if args.source in ("all", "bls") and bls_csv is not None:
            # The extract must be the one its manifest describes, and the whole file is checked before the first batch.
            verify_bls_extract(bls_csv)
        superseded = load_superseded() if "foundation_food" in kinds else ()
        official = resolve_usda(client) if any(not local[kind] for kind in kinds) else {}
        staged = [stage_kind(stack, client, kind, official, local[kind], pins[kind]) for kind in kinds]
        # Processing phase: the USDA kinds, BLS, then OFF. USDA and BLS are local and small, so a failure processing
        # them (a malformed CSV, a non-Reject error, the retirement) happens before OFF writes anything. The residual
        # is a failure while OFF streams, or a database error, after earlier sources committed. Batches are
        # idempotent: the rerun finds them `unchanged` and completes the rest.
        for usda in staged:
            kind = usda.kind
            tag = "foundation" if kind == "foundation_food" else "sr-legacy"
            version = f"{PIPELINE_VERSION}:staples{STAPLES['version']}:{tag}:{usda.digest}"
            with connection(usda.directory, args.memory_mb) as db:
                rows = usda_rows(db, usda.files, limit, args.batch_size, data_type=kind)
                notes = ImportNotes()
                normalize_row = partial(usda_food, notes=notes)
                if kind == "foundation_food":
                    normalize_row = tracker = IdTracker(normalize_row)
                result = process(rows, normalize_row, version, conn, kind, notes.summary)
            if kind == "foundation_food":
                applicable, skipped = plan(superseded, usda.source_release, limit is None, tracker)
                retired = None
                if conn is not None:
                    # The "no other source" exemption covers the applicable predecessors only: a food whose other
                    # source is a listed-but-skipped ID keeps that source and stays active.
                    retired = retire_superseded(conn, [(entry.fdc_id, entry.successor_fdc_id) for entry in applicable],
                                                [entry.fdc_id for entry in applicable]) if applicable else 0
                result["superseded"] = report(len(superseded), applicable, skipped, retired)
            print(json.dumps({"mode": "write" if args.write else "dry-run", "sha256": usda.digest,
                              "has_category_table": "food_category.csv" in usda.files,
                              **({"source_release": usda.source_release} if usda.source_release else {}), **result},
                             sort_keys=True), flush=True)
        if args.source in ("all", "bls"):
            csv_path = bls_csv
            if csv_path is None:
                # Without the extract (or with --no-bls-csv): the three curated staples under the staples-only version.
                # The version carries the staples version, so after a staples bump (3 since D313) these rows are a new
                # dataset version: `updated` where their content changed since the last write (the full citation as
                # attribution since D296's data commit), else `unchanged`, never `conflict`. Over a full import run()
                # refused it above.
                ids = list(STAPLES["bls"])[:limit]
                batches = ([{"external_id": external_id} for external_id in ids[start:start + args.batch_size]]
                           for start in range(0, len(ids), args.batch_size))
                version = f"{PIPELINE_VERSION}:bls_4_0:staples{STAPLES['version']}"
                result = process(batches, bls_food, version, conn, "bls", lambda: {"bls_full": False})
            else:
                # The version carries the digest of the CSV, the curation, the staples and the transform version, so a
                # changed input is an update, never a conflict.
                version = f"{PIPELINE_VERSION}:bls_4_0:staples{STAPLES['version']}:{bls_input_digest(csv_path)}"
                notes = BlsNotes()
                batches = bls_csv_rows(csv_path, args.batch_size, limit)
                result = process(batches, partial(bls_row_food, curation=load_curation(), notes=notes), version, conn,
                                 "bls", partial(notes.summary, conn))
            print(json.dumps({"mode": "write" if args.write else "dry-run", **result}, sort_keys=True), flush=True)
        if off_release is not None:
            with TemporaryDirectory(prefix="ryft-off-", dir="/tmp") as path, connection(Path(path), args.memory_mb) as db:
                result = process(off_rows(db, off_release.location, limit, args.batch_size), off_food,
                                 f"{PIPELINE_VERSION}:off:{off_release.version}", conn, "off")
                print(json.dumps({"mode": "write" if args.write else "dry-run", **result}, sort_keys=True), flush=True)


def main() -> int:
    args = arguments()
    try:
        run(args)
    except httpx.HTTPStatusError as error:
        print(f"ETL failed: release request returned HTTP {error.response.status_code}", file=sys.stderr)
    except httpx.HTTPError:
        print("ETL failed: unable to read official release metadata or artifact", file=sys.stderr)
    except psycopg.Error as error:
        print(f"ETL failed: database error ({error.sqlstate or 'connection'}). Check migration and import role.", file=sys.stderr)
    except duckdb.Error as error:
        print(f"ETL failed: DuckDB {type(error).__name__}. Check the artifact schema, HTTP range access or temporary memory limits.", file=sys.stderr)
    except ValueError as error:
        print(f"ETL failed: {error}", file=sys.stderr)
    except (OSError, zipfile.BadZipFile):
        print("ETL failed: could not read or stage an artifact", file=sys.stderr)
    else:
        return 0
    return 1


if __name__ == "__main__":
    sys.exit(main())
