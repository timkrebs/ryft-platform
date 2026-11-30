#!/usr/bin/env python3
"""Offline validation or explicit bulk import of OFF and FDC releases."""

from __future__ import annotations

import argparse
import json
import shutil
import sys
import zipfile
from collections import Counter
from collections.abc import Callable, Iterable
from contextlib import ExitStack
from dataclasses import dataclass, field
from functools import partial
from pathlib import Path
from tempfile import TemporaryDirectory

import duckdb
import httpx
import psycopg
from tqdm import tqdm

from download import (CLIENT_HEADERS, SHA256_PATTERN, check_digest, extract_usda, file_sha256, resolve_off, resolve_usda,
                      stage_usda)
from extract import connection, off_projection, off_rows, usda_rows
from import_pg import connect, load_batch
from transform import (BLS_CSV_PATH, STAPLES, BlsNotes, Food, ImportNotes, Reject, Skip, bls_csv_rows, bls_food,
                       bls_input_digest, bls_row_food, load_curation, off_food, usda_food, usda_version,
                       verify_bls_extract)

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
                        help="SHA-256 of the Foundation archive the dry run checked; required with --write")
    parser.add_argument("--sr-legacy-sha256", type=sha256_hex,
                        help="SHA-256 of the SR Legacy archive the dry run checked; required with --write")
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


@dataclass
class Tally:
    """The counters of one source. `normalize` feeds them; `result` is the report line's body."""

    outcomes: Counter = field(default_factory=Counter)
    categories: Counter = field(default_factory=Counter)
    rejects: Counter = field(default_factory=Counter)
    warnings: Counter = field(default_factory=Counter)

    def normalize(self, batch: list[dict], normalize_row, version: str) -> list[Food]:
        """The accepted foods of one batch of rows. No database."""
        foods = []
        for row in batch:
            self.outcomes["processed"] += 1
            try:
                food = normalize_row(row, version)
            except Skip:
                self.outcomes["skipped"] += 1  # a deliberate omission the summary explains, no quality reject
                continue
            except Reject as invalid:
                self.rejects[str(invalid)] += 1
                self.outcomes["rejected"] += 1
                continue
            foods.append(food)
            self.outcomes["accepted"] += 1
            self.categories[food.category.name] += 1
            self.warnings.update(food.warnings)
        return foods

    def result(self, label: str, version: str, summary: Callable[[], dict] | None) -> dict:
        for name in ("processed", "accepted", "rejected", "inserted", "updated", "unchanged", "conflict", "duplicates"):
            self.outcomes.setdefault(name, 0)
        return {"release": label, "version": version, "counts": dict(self.outcomes),
                "categories": dict(self.categories), "reject_reasons": dict(self.rejects),
                "warnings": dict(self.warnings), **(summary() if summary else {})}


@dataclass
class Prepared:
    """One source, normalised and counted but not written: the accepted foods per batch, held in memory (USDA kinds
    and BLS are small and local; OFF is never prepared, it streams through `process`)."""

    label: str
    version: str
    batches: list[list[Food]]
    tally: Tally
    summary: Callable[[], dict] | None = None


def prepare(rows: Iterable[list[dict]], normalize_row, version: str, label: str, summary=None) -> Prepared:
    """Read every row of a source, normalise it and count it. No database: a malformed source fails here, in the
    staging phase, before anything has been written. `summary`, when given, returns extra counters for the report; it
    is called by `write`, after the batches are written."""
    tally = Tally()
    batches = []
    with tqdm(desc=label, unit="rows", disable=not sys.stderr.isatty(), file=sys.stderr) as progress:
        for batch in rows:
            batches.append(tally.normalize(batch, normalize_row, version))
            progress.update(len(batch))
    return Prepared(label, version, batches, tally, summary)


def write(prepared: Prepared, conn) -> dict:
    """Merge the prepared batches, one transaction each (`conn` None, a dry run, merges nothing), and report."""
    if conn is not None:
        for foods in prepared.batches:
            prepared.tally.outcomes.update(load_batch(conn, foods))
    prepared.batches.clear()  # written (or a dry run): free the foods before OFF streams
    return prepared.tally.result(prepared.label, prepared.version, prepared.summary)


def process(rows, normalize_row, version: str, conn, label: str, summary=None) -> dict:
    """Normalise and write batch by batch, for a source too large to hold (OFF). `summary`, when given, returns extra
    counters for the report. It reads what normalize_row noted."""
    tally = Tally()
    with tqdm(desc=label, unit="rows", disable=not sys.stderr.isatty(), file=sys.stderr) as progress:
        for batch in rows:
            foods = tally.normalize(batch, normalize_row, version)
            if conn is not None:
                tally.outcomes.update(load_batch(conn, foods))
            progress.update(len(batch))
    return tally.result(label, version, summary)


def pinned_digests(args: argparse.Namespace) -> dict[str, str | None]:
    """The digest flag per USDA kind. A write of any selected kind needs one, a local ZIP or not, and is refused
    before anything runs."""
    pins = dict(zip(USDA_KINDS, (args.foundation_sha256, args.sr_legacy_sha256), strict=True))
    if args.write:
        for kind in KINDS_BY_SOURCE.get(args.source, ()):
            if pins[kind] is None:
                raise ValueError(f"refusing to write {kind} without a digest: pass "
                                 f"{DIGEST_FLAGS[kind]} <sha256 from the dry run>")
    return pins


def stage_kind(stack: ExitStack, client: httpx.Client, kind: str, official: dict, local: Path | None,
               pin: str | None) -> StagedUSDA:
    """Download or open, extract and verify one USDA kind. Nothing is read as rows and nothing is written."""
    directory = Path(stack.enter_context(TemporaryDirectory(prefix=f"ryft-{kind}-", dir="/tmp")))
    if local is not None:
        # Copy first, then hash and extract that one copy: the bytes checked against the pin are the bytes imported,
        # even if the source file is replaced meanwhile.
        archive = directory / "release.zip"
        shutil.copyfile(local, archive)
        digest = file_sha256(archive)
        check_digest(kind, digest, pin)  # before the archive is opened
        files = extract_usda(archive, directory)
        archive.unlink()  # /tmp is memory on Cloud Run
        return StagedUSDA(kind, directory, files, digest, None)
    if kind not in official:
        raise ValueError(f"USDA did not publish a matching CSV release for {kind}")
    archive, files, release, digest = stage_usda(client, official[kind], directory, kind, pin)  # pin checked before extracting
    archive.unlink()  # /tmp is memory on Cloud Run; the extracted tables are all the run needs
    return StagedUSDA(kind, directory, files, digest, release.version)


def prepare_usda(usda: StagedUSDA, limit: int | None, batch_size: int, memory_mb: int) -> Prepared:
    """Read, normalise and count one staged USDA kind. No database."""
    tag = "foundation" if usda.kind == "foundation_food" else "sr-legacy"
    version = usda_version(PIPELINE_VERSION, tag, usda.digest)
    notes = ImportNotes()
    with connection(usda.directory, memory_mb) as db:
        return prepare(usda_rows(db, usda.files, limit, batch_size, data_type=usda.kind),
                       partial(usda_food, notes=notes), version, usda.kind, notes.summary)


def prepare_bls(csv_path: Path | None, limit: int | None, batch_size: int, conn) -> Prepared:
    """Read, normalise and count the BLS source: the extract, or the curated staples without one. Nothing is
    written; `conn` is only what the summary reads after the write."""
    if csv_path is None:
        # Without the extract (or with --no-bls-csv): the three curated staples under the staples-only version.
        # The version carries the staples version, so after a staples bump (3 since D313) these rows are a new
        # dataset version: `updated` where their content changed since the last write (the full citation as
        # attribution since D296's data commit), else `unchanged`, never `conflict`. Over a full import run()
        # refuses it in its staging phase.
        ids = list(STAPLES["bls"])[:limit]
        batches = ([{"external_id": external_id} for external_id in ids[start:start + batch_size]]
                   for start in range(0, len(ids), batch_size))
        version = f"{PIPELINE_VERSION}:bls_4_0:staples{STAPLES['version']}"
        return prepare(batches, bls_food, version, "bls", lambda: {"bls_full": False})
    # The version carries the digest of the CSV, the curation, the staples and the transform version, so a changed
    # input is an update, never a conflict.
    version = f"{PIPELINE_VERSION}:bls_4_0:staples{STAPLES['version']}:{bls_input_digest(csv_path)}"
    notes = BlsNotes()
    return prepare(bls_csv_rows(csv_path, batch_size, limit),
                   partial(bls_row_food, curation=load_curation(), notes=notes), version, "bls",
                   partial(notes.summary, conn))


def run(args: argparse.Namespace) -> None:
    limit = None if args.full else args.limit
    kinds = KINDS_BY_SOURCE.get(args.source, ())
    pins = pinned_digests(args)
    local = dict(zip(USDA_KINDS, (args.foundation_zip, args.sr_legacy_zip), strict=True))
    mode = "write" if args.write else "dry-run"
    with ExitStack() as stack:
        conn = stack.enter_context(connect()) if args.write else None
        bls_csv = args.bls_csv or (None if args.no_bls_csv or not BLS_CSV_PATH.is_file() else BLS_CSV_PATH)
        # Staging phase: every selected source is checked, staged and read (normalised and counted, in memory) before
        # the first batch is written, so a failure here leaves the catalog as it was (no mix of old and new releases).
        # In order: the digest pins, the OFF revision, the BLS extract's hash, each USDA archive, the OFF Parquet
        # schema, then every USDA row (its CSV columns with it) and every BLS row.
        if args.source in ("all", "bls") and bls_csv is None:
            refuse_staples_over_full_bls(conn)  # before any source runs, so a refused run writes nothing
        client = stack.enter_context(httpx.Client(headers=CLIENT_HEADERS, timeout=45, follow_redirects=True, max_redirects=4))
        off_release = resolve_off(client, args.off_parquet) if args.source in ("all", "off") else None
        if args.source in ("all", "bls") and bls_csv is not None:
            # The extract must be the one its manifest describes, and the whole file is checked before the first batch.
            verify_bls_extract(bls_csv)
        official = resolve_usda(client) if any(not local[kind] for kind in kinds) else {}
        staged = [stage_kind(stack, client, kind, official, local[kind], pins[kind]) for kind in kinds]
        off_source = off_db = None
        if off_release is not None:
            # The OFF connection stays open on the stack until the run ends: off_rows streams from it after the
            # writes begin, over the schema checked here. It sits idle while the USDA kinds are prepared.
            off_directory = Path(stack.enter_context(TemporaryDirectory(prefix="ryft-off-", dir="/tmp")))
            off_db = stack.enter_context(connection(off_directory, args.memory_mb))
            off_source = off_projection(off_db, off_release.location)
        # USDA and BLS are local and small (a few thousand rows each): all their rows are read here, and the accepted
        # foods are held in memory until the write phase.
        usda_prepared = [prepare_usda(usda, limit, args.batch_size, args.memory_mb) for usda in staged]
        bls_prepared = prepare_bls(bls_csv, limit, args.batch_size, conn) if args.source in ("all", "bls") else None
        # Write phase: the USDA kinds, BLS, then OFF. The residual risk is what no check can see before writing: a
        # database error, or a failure while OFF streams (it is too large to hold, so it is read and written batch by
        # batch), after earlier sources committed. Batches are idempotent: the rerun finds them `unchanged` and
        # completes the rest.
        for usda, prepared in zip(staged, usda_prepared, strict=True):
            result = write(prepared, conn)
            print(json.dumps({"mode": mode, "sha256": usda.digest,
                              "has_category_table": "food_category.csv" in usda.files,
                              **({"source_release": usda.source_release} if usda.source_release else {}), **result},
                             sort_keys=True), flush=True)
        if bls_prepared is not None:
            print(json.dumps({"mode": mode, **write(bls_prepared, conn)}, sort_keys=True), flush=True)
        if off_release is not None:
            result = process(off_rows(off_db, off_source, limit, args.batch_size), off_food,
                             f"{PIPELINE_VERSION}:off:{off_release.version}", conn, "off")
            print(json.dumps({"mode": mode, **result}, sort_keys=True), flush=True)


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
