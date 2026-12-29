#!/usr/bin/env python3
"""Offline validation or explicit bulk import of OFF and FDC releases."""

from __future__ import annotations

import argparse
import json
import os
import shutil
import signal
import sys
import time
import uuid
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

import catalog_storage
from comparison import Comparer
from download import (CLIENT_HEADERS, OFF_REVISION, SHA256_PATTERN, Release, check_digest, extract_usda, fetch_off,
                      file_sha256, off_parquet_lfs, off_parquet_sha256, pinned_off, resolve_off, resolve_usda,
                      stage_usda)
from extract import connection, describe_duckdb_error, off_projection, off_rows, off_select, usda_rows
from import_pg import connect, load_batch, mark_rejected, mark_seen, retire_unseen, write_reviews
from off_market import MARKETS, AcceptedSplit, market_tag
from release import (BACKUP_REF, COMPLETE, INCREMENTAL, LEASE_RENEW_SECONDS, MAX_DB_BYTES, MAX_REVIEW_SHARE,
                     NO_RETIREMENT, PROVIDERS, RELEASE_DUPLICATES, RETIRE_SHARE_CAP, BatchInvalid, ReadCursor,
                     ReleaseKey, ReleaseRefused, check_backup_ref, check_database_size, check_release, database_size,
                     fail_release, find_validated, first_release_refusal, is_first_promotion, open_release,
                     open_release_of, plan_batch, promote, release_lease, renew, restore_tally, review_share, rollback,
                     run_holder, stage_batch, status, tally_state, validate_release, written_counts)
from transform import (BLS_CSV_PATH, OFF_TRANSFORM_VERSION, STAPLES, BlsNotes, Food, ImportNotes, Reject, Skip,
                       bls_csv_rows, bls_food,
                       bls_input_digest, bls_row_food, load_curation, off_food, off_version, source_revision, usda_food,
                       usda_version, verify_bls_extract)

PIPELINE_VERSION = "py-etl4"
# A complete market run retires at most this share of the market's active OFF foods (rejected and not sold together)
# unless --max-retire-share says otherwise, never more than MAX_RETIRE_SHARE_CAP (the database caps it too); above it
# nothing is retired (nutrition.etl_retire_unseen refuses) and the run fails.
MAX_RETIRE_SHARE = 0.2
MAX_RETIRE_SHARE_CAP = RETIRE_SHARE_CAP  # 0.5, 0129's etl_retire_unseen cap
# A staging run writes one progress line (stderr, counts and elapsed seconds only) every this many batches: with the
# default 2,000 rows a batch, every 50,000 rows, about nine lines for DE.
PROGRESS_BATCHES = 25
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


def off_revision(value: str) -> str:
    if not OFF_REVISION.fullmatch(value):
        raise argparse.ArgumentTypeError("expected exactly 40 lowercase hex characters (a dataset revision)")
    return value


def share(value: str) -> float:
    result = float(value)
    if not 0 <= result <= MAX_RETIRE_SHARE_CAP:
        raise argparse.ArgumentTypeError(f"expected a share from 0 to {MAX_RETIRE_SHARE_CAP}")
    return result


def fraction(value: str) -> float:
    """The review share: a fraction of the rows read, 0 to 1 (not the retire share's cap)."""
    result = float(value)
    if not 0 <= result <= 1:
        raise argparse.ArgumentTypeError("expected a share from 0 to 1")
    return result


def backup_ref(value: str) -> str:
    if not BACKUP_REF.fullmatch(value):
        raise argparse.ArgumentTypeError("expected a Supabase backup ID, a PITR timestamp or dump-sha256:<64 hex> "
                                         "(1 to 200 letters, digits or :._+/-)")
    try:
        return check_backup_ref(value)
    except ReleaseRefused as refused:
        raise argparse.ArgumentTypeError(str(refused)) from None


def progress(**fields) -> None:
    """One progress line on stderr as JSON (Cloud Logging reads it as jsonPayload, message "etl progress"). Counts,
    phases, sizes and elapsed seconds only: never a product, a code or a value."""
    print(json.dumps({"message": "etl progress", "severity": "INFO", **fields}, sort_keys=True, default=str),
          file=sys.stderr, flush=True)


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
    parser.add_argument("--market", choices=sorted(MARKETS),
                        help="OFF only: the rows sold in this market (countries_tags, not the barcode prefix); with "
                             "--full and --write, OFF foods of the market the run did not see lose it")
    parser.add_argument("--off-revision", type=off_revision,
                        help="the OFF dataset revision (40 hex) the dry run printed; required for an OFF write")
    parser.add_argument("--max-retire-share", type=share, default=MAX_RETIRE_SHARE,
                        help=f"a complete market run retires at most this share of the market (default {MAX_RETIRE_SHARE})")
    parser.add_argument("--write", action="store_true", help="merge results into PostgreSQL")
    # Catalog releases (D474, migration 0130): an OFF market write stages, validates and promotes a release.
    group = parser.add_argument_group("catalog releases (OFF market writes)")
    group.add_argument("--input-sha256", type=sha256_hex,
                         help="the input_sha256 the dry run printed (the Parquet's, or the storage extract's); "
                              "required for an OFF market write and for --promote and --from-storage")
    group.add_argument("--max-review-share", type=fraction, default=MAX_REVIEW_SHARE,
                         help=f"a release whose review share is above this fails validation (default {MAX_REVIEW_SHARE})")
    group.add_argument("--first-release-backup", type=backup_ref,
                         help="the first promotion of a market only (nothing to roll back to yet): the catalog dump "
                              "(dump-sha256:<sha256 of its SHA256SUMS>), or the Supabase backup ID or PITR timestamp, "
                              "taken just before; recorded with the release")
    group.add_argument("--max-db-bytes", type=bounded_int(1, 1 << 50), default=MAX_DB_BYTES,
                         help=f"refuse a market write or --promote while pg_database_size is above this (default "
                              f"{MAX_DB_BYTES}, 5 GiB, against the 8 GB disk)")
    group.add_argument("--stage-only", action="store_true",
                         help="stage and validate the release, do not promote it (production: the owner promotes)")
    group.add_argument("--resolve-latest", action="store_true",
                         help="the scheduled run: resolve the latest OFF revision and its input digest once, pin "
                              "them as the release's identity and stage only (needs --stage-only; never promotes)")
    group.add_argument("--incremental", action="store_true",
                         help="an incremental release: only new and changed products reach the catalog and nothing "
                              "is retired (only a complete release retires); with a market write, and with --promote "
                              "of such a release")
    group.add_argument("--new-release", action="store_true",
                         help="abandon an open release of another input, stage a validated one of the same input "
                              "again (after a refused promote), or stage a failed or rolled-back one again")
    group.add_argument("--from-storage", action="store_true",
                         help="read the market extract from storage (RYFT_ETL_STORAGE) by --off-revision and "
                              "--input-sha256, after checking its manifest and sha256")
    group.add_argument("--publish-extract", action="store_true",
                         help="complete OFF market dry run: publish the rows read to storage, then count from there")
    group.add_argument("--provider", choices=PROVIDERS, default="off", help="the release provider (default off)")
    actions = group.add_mutually_exclusive_group()
    actions.add_argument("--promote", action="store_true",
                         help="promote the validated release of --market, --off-revision and --input-sha256")
    actions.add_argument("--rollback", action="store_true",
                         help="promote the previous release of --market again (its staged rows are kept)")
    actions.add_argument("--status", action="store_true", help="print the newest releases of --market")
    parser.add_argument("--compare-out", type=Path,
                        help="with a database: one JSON line per food (stable ID, external ID, class, changed parts, "
                             "reasons) of the import comparison")
    return parser.parse_args()


def database_configured() -> bool:
    return bool(os.environ.get("DATABASE_URL") or os.environ.get("INSTANCE_CONNECTION_NAME"))


def comparison_reader(stack: ExitStack, conn):
    """The connection the import comparison reads from: the write's own, or for a dry run with a database configured a
    connection of its own. Every comparison read is a read-only transaction (comparison.read_only: BEGIN, then SET
    TRANSACTION READ ONLY), never a session setting, which over the session pooler a backend handed on without a reset
    would leave to the next client. Without a database a dry run compares nothing."""
    if conn is not None:
        return conn
    if not database_configured():
        return None
    return stack.enter_context(connect())


def comparer_for(reader, provider: str, scope: Scope, max_share: float, tag: str | None = None,
                 market: str | None = None) -> Comparer | None:
    return None if reader is None else Comparer(reader, provider, market, scope.complete, max_share, tag)


def save_comparison(stream, comparer: Comparer | None) -> None:
    """The comparison's lines, after the source's report line (deterministic: sorted by external ID)."""
    if stream is not None and comparer is not None and comparer.comparison is not None:
        comparer.comparison.write_jsonl(stream)
        stream.flush()


def check_off_arguments(args: argparse.Namespace) -> None:
    """Refused before anything runs: a market without OFF, two OFF sources at once, an OFF write without a market
    (CB1: it would bypass the catalog release, its checks, its single promotion and its rollback) and an OFF write
    that is not pinned. `--source all` includes OFF, so it never writes. A write binds to an immutable source:
    --off-revision, or a local Parquet (its version is its sha256)."""
    off = args.source in ("all", "off")
    if args.market is not None and args.source != "off":
        raise ValueError("--market selects OFF rows: use it with --source off")
    if args.write and off and args.market is None:
        raise ValueError("refusing to write OFF without --market: an OFF write is a catalog release of one market "
                         "(--source off --market <M> --full --write); write USDA and BLS on their own "
                         "(--source usda, foundation, sr-legacy or bls), never with --source all")
    if args.off_revision is not None and args.off_parquet is not None:
        raise ValueError("--off-revision and --off-parquet are exclusive")
    latest = getattr(args, "resolve_latest", False)  # checked by check_release_arguments: stage-only market writes
    if latest and (args.off_revision is not None or args.off_parquet is not None):
        raise ValueError("--resolve-latest pins the latest revision itself: no --off-revision or --off-parquet")
    if args.write and off and args.off_revision is None and args.off_parquet is None and not latest:
        raise ValueError("refusing to write OFF without a pinned revision: pass --off-revision <the 40-hex revision "
                         "from the dry run>")


def market_write(args: argparse.Namespace) -> bool:
    """An OFF write for one market: it goes through a catalog release (release.py), never batch by batch."""
    return args.write and args.source == "off" and args.market is not None


def release_action(args: argparse.Namespace) -> bool:
    return args.promote or args.rollback or args.status


def check_release_arguments(args: argparse.Namespace) -> None:
    """Refused before anything runs. A market write is complete (--full) and pinned to its input (--input-sha256, the
    digest its dry run printed); a promote names what it approves; storage flags fit only the runs they serve."""
    if release_action(args):
        if args.market is None:
            raise ValueError("--promote, --rollback and --status need --market")
        if (args.write or args.from_storage or args.publish_extract or args.stage_only or args.new_release
                or args.resolve_latest):
            raise ValueError("--promote, --rollback and --status run on their own, without a write or storage flag")
        if args.promote and (args.off_revision is None or args.input_sha256 is None):
            raise ValueError("--promote names the release it approves: pass --off-revision and --input-sha256 of "
                             "the validated release")
        if args.first_release_backup is not None and not args.promote:
            raise ValueError("--first-release-backup belongs to a promotion (--promote, or a market write without "
                             "--stage-only)")
        if args.incremental and not args.promote:
            raise ValueError("--incremental names an incremental release: use it with a market write or --promote "
                             "(a rollback takes the previous release, whatever its scope)")
        return
    if args.incremental and not market_write(args):
        raise ValueError("--incremental belongs to an OFF market write (--source off --market <M> --full --write "
                         "--incremental) or to --promote of such a release")
    if args.first_release_backup is not None and not (market_write(args) and not args.stage_only):
        raise ValueError("--first-release-backup belongs to a promotion (--promote, or a market write without "
                         "--stage-only)")
    if args.resolve_latest:
        # The one unpinned write there is: it pins the revision it resolves, stages, and never promotes.
        if not (market_write(args) and args.stage_only):
            raise ValueError("--resolve-latest belongs to a stage-only OFF market write (--source off --market <M> "
                             "--full --write --stage-only): a scheduled run never promotes")
        if args.off_revision is not None or args.input_sha256 is not None or args.from_storage or args.new_release:
            raise ValueError("--resolve-latest pins what it resolves: no --off-revision, --input-sha256, "
                             "--from-storage or --new-release")
    if market_write(args):
        if not args.full:
            raise ValueError("an OFF market write stages a complete release: pass --full (a --limit run is a dry run)")
        if args.input_sha256 is None and not args.resolve_latest:
            raise ValueError("refusing to write OFF without the input digest: pass --input-sha256 <the input_sha256 "
                             "the dry run printed>")
    elif args.stage_only or args.new_release:
        raise ValueError("--stage-only and --new-release belong to an OFF market write (--source off --market <M> "
                         "--full --write)")
    if args.from_storage:
        if args.source != "off" or args.market is None or args.off_revision is None or args.input_sha256 is None:
            raise ValueError("--from-storage reads one extract: pass --source off, --market, --off-revision and "
                             "--input-sha256")
        if args.off_parquet is not None or args.publish_extract:
            raise ValueError("--from-storage, --off-parquet and --publish-extract are exclusive")
    if args.publish_extract and (args.write or args.source != "off" or args.market is None or not args.full):
        raise ValueError("--publish-extract runs on a complete OFF market dry run (--source off --market <M> --full, "
                         "no --write)")
    if (args.from_storage or args.publish_extract) and catalog_storage.from_env() is None:
        raise ValueError("storage is off: set RYFT_ETL_STORAGE (local or supabase) for --from-storage or "
                         "--publish-extract")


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
    # The rejected rows bound for the review queue (external ID, reason, minimal fields), until they are written.
    reviews: list = field(default_factory=list)
    review_queue: int = 0
    # The external IDs of the rejected rows of a batch (a complete market run records them: read, not accepted),
    # until they are written, and their count over the run.
    rejected_ids: list = field(default_factory=list)
    rejected_present: int = 0
    restored: int = 0
    accepted_hook: Callable[[dict, Food], None] | None = None
    # (external ID, reason or "skipped") of every row the transform did not accept, for the import comparison,
    # until they are taken.
    rejected_items: list = field(default_factory=list)

    def normalize(self, batch: list[dict], normalize_row, version: str) -> list[Food]:
        """The accepted foods of one batch of rows. No database."""
        foods = []
        for row in batch:
            self.outcomes["processed"] += 1
            try:
                food = normalize_row(row, version)
            except Skip as skipped:
                self.outcomes["skipped"] += 1  # a deliberate omission the summary explains, no quality reject
                if skipped.args:
                    self.rejected_items.append((str(skipped.args[0])[:200], "skipped"))
                continue
            except Reject as invalid:
                self.rejects[invalid.reason] += 1
                self.outcomes["rejected"] += 1
                if item := (invalid.external_id or row.get("code") or row.get("bls_code") or row.get("fdc_id")
                            or row.get("external_id")):
                    self.rejected_items.append((str(item)[:200], invalid.reason))
                if external_id := invalid.external_id or row.get("code"):
                    self.rejected_ids.append(str(external_id)[:200])
                    self.rejected_present += 1
                if invalid.fields is not None and invalid.external_id:
                    self.reviews.append((str(invalid.external_id)[:200], invalid.reason, invalid.fields))
                    self.review_queue += 1
                continue
            foods.append(food)
            self.outcomes["accepted"] += 1
            self.categories[food.category.name] += 1
            self.warnings.update(food.warnings)
            if self.accepted_hook is not None:
                self.accepted_hook(row, food)
        return foods

    def take_reviews(self) -> list:
        reviews, self.reviews = self.reviews, []
        return reviews

    def take_rejected(self) -> list:
        rejected, self.rejected_ids = self.rejected_ids, []
        return rejected

    def take_rejected_items(self) -> list:
        items, self.rejected_items = self.rejected_items, []
        return items

    def result(self, label: str, version: str, summary: Callable[[], dict] | None) -> dict:
        for name in ("processed", "accepted", "rejected", "inserted", "updated", "unchanged", "conflict", "duplicates"):
            self.outcomes.setdefault(name, 0)
        return {"release": label, "version": version, "counts": dict(self.outcomes),
                "categories": dict(self.categories), "reject_reasons": dict(self.rejects),
                "warnings": dict(self.warnings), "review_queue": self.review_queue,
                **({"restored": self.restored} if self.restored else {}), **(summary() if summary else {})}


@dataclass(frozen=True)
class Scope:
    """One run's identity and, for OFF, its market. `run` keys the review rows and the seen rows; `complete` is a run
    without --limit (only such a run may retire anything)."""

    run: uuid.UUID
    market: str | None = None
    complete: bool = False


def provider_of(foods_or_label: str) -> str:
    return {"off": "off", "bls": "bls"}.get(foods_or_label, "usda")


def sync_market(conn, scope: Scope | None, foods: list[Food], rejected: list[str] = ()) -> int:
    """A market run tells the catalog which of its OFF foods it saw (a complete run records them for the retirement)
    and gets back what an earlier retirement took from a food that is here again. A complete run also records the
    rows it read but rejected, so their retirement says `rejected`, not `not_sold`. Without a market: nothing."""
    if conn is None or scope is None or scope.market is None:
        return 0
    if scope.complete:
        mark_rejected(conn, scope.run, "off", scope.market, list(rejected))
    seen = [food.external_id for food in foods if food.provider == "off" and scope.market in food.markets]
    return mark_seen(conn, scope.run if scope.complete else None, "off", scope.market, seen)


def write_batch(conn, tally: Tally, foods: list[Food], version: str, label: str, scope: Scope | None,
                comparer: Comparer | None = None) -> None:
    """One batch: the comparison (when given), the merge of what it lets through, the review rows, the market. Each
    write its own transaction under the import lock. A food the comparison holds back for review is not merged, but
    a market run still records it as seen: it is on sale. run() calls it (through `process`) only for OFF and never
    with a connection there (an OFF write is a catalog release, write_release), so in production it only compares.
    With a connection it is reached by the tests: BLS through `process` (test_bls), and the merge and 0129's market
    functions through sync_market and `retirement` (test_market, test_conditions)."""
    written, extra = foods, []
    if comparer is not None:
        comparer.add(foods)
        comparer.add_rejected(tally.take_rejected_items())
        written, extra = comparer.writable(foods), comparer.take_reviews()
    else:
        tally.take_rejected_items()
    reviews, rejected = tally.take_reviews(), tally.take_rejected()
    if conn is None:
        return
    tally.outcomes.update(load_batch(conn, written, scope.market if scope else None))
    write_reviews(conn, provider_of(label), source_revision(version), (scope or Scope(uuid.uuid4())).run,
                  reviews + extra)
    tally.restored += sync_market(conn, scope, foods, rejected)


@dataclass
class Prepared:
    """One source, normalised and counted but not written: the accepted foods per batch, held in memory (USDA kinds
    and BLS are small and local; OFF is never prepared, it streams through `process`)."""

    label: str
    version: str
    batches: list[list[Food]]
    tally: Tally
    summary: Callable[[], dict] | None = None
    reviews: list = field(default_factory=list)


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
    return Prepared(label, version, batches, tally, summary, tally.take_reviews())


def write(prepared: Prepared, conn, scope: Scope | None = None, comparer: Comparer | None = None) -> dict:
    """Compare every prepared batch with the catalog first (when a comparer is given), then merge what the comparison
    lets through, one transaction each (`conn` None, a dry run, merges nothing), then the review rows, and report."""
    extra = []
    if comparer is not None:
        for foods in prepared.batches:
            comparer.add(foods)
        comparer.add_rejected(prepared.tally.take_rejected_items())
        extra = comparer.take_reviews()
    if conn is not None:
        for foods in prepared.batches:
            written = comparer.writable(foods) if comparer is not None else foods
            prepared.tally.outcomes.update(load_batch(conn, written))
        write_reviews(conn, provider_of(prepared.label), source_revision(prepared.version),
                      (scope or Scope(uuid.uuid4())).run, prepared.reviews + extra)
    prepared.batches.clear()  # written (or a dry run): free the foods before OFF streams
    prepared.reviews.clear()
    result = prepared.tally.result(prepared.label, prepared.version, prepared.summary)
    if comparer is not None:
        result["comparison"] = comparer.finish().summary()
    return result


def process(rows, normalize_row, version: str, conn, label: str, summary=None, *, scope: Scope | None = None,
            accepted_hook=None, comparer: Comparer | None = None) -> dict:
    """Normalise, compare (when a comparer is given) and write batch by batch, for a source too large to hold (OFF).
    `summary`, when given, returns extra counters for the report. It reads what normalize_row noted.
    `accepted_hook(row, food)` sees each accepted row."""
    tally = Tally(accepted_hook=accepted_hook)
    with tqdm(desc=label, unit="rows", disable=not sys.stderr.isatty(), file=sys.stderr) as progress:
        for batch in rows:
            foods = tally.normalize(batch, normalize_row, version)
            write_batch(conn, tally, foods, version, label, scope, comparer)
            progress.update(len(batch))
    result = tally.result(label, version, summary)
    if scope is not None and scope.market is not None:
        result["rejected_present"] = tally.rejected_present  # read in the market but rejected: leaves it as `rejected`
    if comparer is not None:
        # After the last batch and before the retirement: the market's foods this run did not accept.
        result["comparison"] = comparer.finish().summary()
    return result


def retirement(conn, scope: Scope, result: dict, max_share: float) -> dict:
    """The market step after OFF streamed. Only a complete (no --limit), written market run that accepted rows
    retires; every other run says why it did not. Every market run prints the share guard: at most `max_share` of the
    market's active OFF-only foods leave it, rows the run read but rejected and foods it did not read (not sold)
    together. The dry run knows the rejected rows of its input (`rejected_in_input`); which catalog foods are not
    sold is known only against the catalog, so the write reports `rejected_foods` and `not_sold_foods`, and a refusal
    by the database (the share guard) names both, fails the run and retires nothing."""
    if scope.market is None:
        return {"skipped": "no --market"}
    guard = {"max_share": max_share, "share_of": "rejected + not_sold",
             "rejected_in_input": result.get("rejected_present", 0)}
    if not scope.complete:
        return {"skipped": "partial run (--limit)", **guard}
    if conn is None:
        return {"skipped": "dry run", **guard}
    if result["counts"]["accepted"] == 0:
        return {"skipped": "no accepted row", **guard}
    try:
        return {**guard, **retire_unseen(conn, scope.run, "off", scope.market, max_share)}
    except psycopg.errors.InvalidParameterValue as refused:
        return {"refused": refused.diag.message_primary or "refused", **guard}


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


@dataclass(frozen=True)
class OffSource:
    """What an OFF run reads: the location and revision, and for a market run the input digest (the local file's
    sha256, the storage extract's, or the one Hugging Face records for the revision's Parquet)."""

    release: Release
    input_sha256: str | None = None
    storage: dict | None = None


def resolve_off_source(args: argparse.Namespace, client: httpx.Client, stack: ExitStack) -> OffSource:
    """The OFF input, checked as far as it can be before a row is read. From storage: the manifest, then the
    downloaded copy's sha256 and size (catalog_storage.fetch); the run reads exactly that copy."""
    if args.from_storage:
        directory = Path(stack.enter_context(TemporaryDirectory(prefix="ryft-extract-", dir="/tmp")))
        path, manifest, manifest_digest = catalog_storage.fetch(catalog_storage.from_env(), "off", args.market,
                                                                args.off_revision, args.input_sha256, directory)
        return OffSource(Release(str(path), args.off_revision), args.input_sha256,
                         {"object": manifest["object"], "manifest_sha256": manifest_digest, "rows": manifest["rows"]})
    if getattr(args, "resolve_latest", False):
        # The scheduled stage-only run: the latest revision, resolved once and pinned from here on (the run reads
        # exactly that commit and records it as the release's identity; the owner promotes it by those values).
        latest = resolve_off(client)
        return OffSource(pinned_off(latest.version), off_parquet_sha256(client, latest.version))
    release = (pinned_off(args.off_revision) if args.off_revision is not None
               else resolve_off(client, args.off_parquet))
    if args.market is None:
        return OffSource(release)
    if args.off_parquet is not None:
        return OffSource(release, release.version.removeprefix("local-"))
    # A pinned revision downloaded once to disk (CI): its bytes are checked against the revision's LFS SHA-256
    # before anything reads them. Unset on Cloud Run, whose /tmp is memory: the run reads over HTTP ranges.
    if download_dir := os.environ.get("RYFT_ETL_OFF_DOWNLOAD_DIR"):
        lfs = off_parquet_lfs(client, release.version)
        return OffSource(fetch_off(client, release, lfs, Path(download_dir)), lfs.sha256)
    return OffSource(release, off_parquet_sha256(client, release.version))


def publish_extract(args: argparse.Namespace, source: OffSource, db, projection, directory: Path):
    """Write the market's rows (the projected columns, the import's prefilter) as one Parquet, publish it with its
    manifest, prune old extracts, and read on from the published bytes. Returns the new source and projection."""
    path = directory / "extract.parquet"
    sql, params = off_select(projection, [market_tag(args.market)], None)
    db.execute(f"COPY ({sql}) TO ? (FORMAT PARQUET, COMPRESSION ZSTD)", [*params, str(path)])
    schema = {name: str(kind) for name, kind, *_ in db.execute("DESCRIBE SELECT * FROM read_parquet(?)",
                                                                [str(path)]).fetchall()}
    rows = db.execute("SELECT count(*) FROM read_parquet(?)", [str(path)]).fetchone()[0]
    revision = source.release.version
    manifest = catalog_storage.build_manifest(
        path, provider="off", market=args.market, revision=revision,
        source=source.release.location if source.release.location.startswith("https://")
        else pinned_off(revision).location if OFF_REVISION.fullmatch(revision or "") else "local file",
        source_sha256=source.input_sha256,
        rows=rows, schema=schema, tool_version=f"{PIPELINE_VERSION}:off:{OFF_TRANSFORM_VERSION}")
    storage = catalog_storage.from_env()
    published = catalog_storage.publish(storage, path, manifest)
    pruned = catalog_storage.prune(storage, "off", args.market)
    extract = OffSource(Release(str(path), revision), manifest["sha256"],
                        {**published, "rows": rows, "bytes": manifest["bytes"], "pruned": pruned})
    return extract, off_projection(db, str(path))


def terminate(signum, _frame) -> None:
    """SIGTERM (a Cloud Run task timeout or cancel) ends the run through its finally blocks: the open batch's
    transaction rolls back and the release lease is given back, so the retry resumes at once."""
    raise SystemExit(128 + signum)


def stage_market(conn, release, lease: uuid.UUID, rows: Iterable[list[dict]], version: str, tally: Tally,
                 split: AcceptedSplit | None = None, report=None, comparer: Comparer | None = None) -> dict:
    """Stage an OFF market source into an open release, batch by batch (one transaction each, with the progress).
    A resumed release skips the rows already staged (ReadCursor checks their digest) and renews its lease meanwhile.
    The codes read but rejected are staged with their batch, for the promotion's etl_mark_rejected. The catalog is
    not touched. `report(**fields)` gets a progress line every PROGRESS_BATCHES batches and at the end (counts and
    elapsed seconds only).

    With a `comparer` (write_release: always) every batch is compared with the catalog first (read-only) and written
    incrementally (release.plan_batch): only what the merge would change is staged, the rest is carried as seen
    codes. The full comparison covers every row read, the skipped rows of a resume too (normalised again into a
    scratch tally: their counts are already in `tally`). Returns {"staged": rows, "carried": codes} of this run."""
    cursor = ReadCursor(release.rows_read, release.read_digest)
    batch_no = release.batches_done
    started = renewed = time.monotonic()
    report = report or (lambda **_fields: None)
    written = {"staged": 0, "carried": 0}

    def line(phase: str) -> None:
        report(phase=phase, release_id=str(release.id), batches_done=batch_no, rows_read=cursor.rows,
               accepted=tally.outcomes["accepted"], rejected=tally.outcomes["rejected"],
               elapsed_s=round(time.monotonic() - started, 1), **written)

    with tqdm(desc="off", unit="rows", disable=not sys.stderr.isatty(), file=sys.stderr) as bar:
        for raw in rows:
            skipped, fresh = cursor.split(raw)
            bar.update(len(raw))
            if skipped and comparer is not None:
                scratch = Tally()
                comparer.add(scratch.normalize(skipped, off_food, version))
                comparer.add_rejected(scratch.take_rejected_items())
                comparer.take_reviews()  # staged with their batch by the run that staged it
            if not fresh:
                if time.monotonic() - renewed > LEASE_RENEW_SECONDS:
                    renew(conn, release, lease)
                    renewed = time.monotonic()
                continue
            foods = tally.normalize(fresh, off_food, version)
            plan, reviews = None, tally.take_reviews()
            if comparer is None:
                tally.take_rejected_items()  # only the comparison reads them
            else:
                known = set(comparer.items)
                comparer.add(foods)
                comparer.add_rejected(tally.take_rejected_items())
                plan = plan_batch(foods, known, comparer.items)
                reviews += comparer.take_reviews()  # a change held for review: change_needs_review
                tally.outcomes[RELEASE_DUPLICATES] += plan.duplicates
            staged, carried = stage_batch(conn, release, lease, batch_no, foods, reviews, cursor,
                                          tally_state(tally, split), rejected=tally.take_rejected(), plan=plan)
            written["staged"] += staged
            written["carried"] += carried
            batch_no += 1
            renewed = time.monotonic()
            if (batch_no - release.batches_done) % PROGRESS_BATCHES == 0:
                line("stage")
    cursor.finish()
    line("staged")
    return written


def write_release(args: argparse.Namespace) -> None:
    """An OFF market write (D474): check the input, open (or resume) the release, compare and stage it, validate it
    (storing the comparison's summary) and, unless --stage-only, promote it in one transaction. A replay of the active
    release is `unchanged`; a validation failure fails the release; a refused retirement or a catalog that drifted
    from the comparison leaves it validated. The catalog changes only in the promotion. --incremental: the same, but
    the comparison is not complete and the promote retires nothing."""
    lease = uuid.uuid4()
    holder = run_holder()
    scope = INCREMENTAL if args.incremental else COMPLETE
    with ExitStack() as stack:
        client = stack.enter_context(httpx.Client(headers=CLIENT_HEADERS, timeout=45, follow_redirects=True, max_redirects=4))
        source = resolve_off_source(args, client, stack)
        check_digest("off", source.input_sha256, args.input_sha256)  # before the file is opened as Parquet
        off_directory = Path(stack.enter_context(TemporaryDirectory(prefix="ryft-off-", dir="/tmp")))
        off_db = stack.enter_context(connection(off_directory, args.memory_mb))
        projection = off_projection(off_db, source.release.location)  # a truncated or foreign file fails here
        version = off_version(PIPELINE_VERSION, source.release.version)
        key = ReleaseKey(args.provider, args.market, source.release.version, source.input_sha256, version, scope)
        conn = stack.enter_context(connect())  # nothing above wrote anything, or connected
        compare_out = stack.enter_context(args.compare_out.open("w", encoding="utf-8")) if args.compare_out else None
        # The disk before anything is staged or opened (a refusal leaves no release behind), again after the staging
        # and after the promote: pg_database_size, a read.
        sizes = {"before": database_size(conn)}
        progress(phase="disk", when="before", db_bytes=sizes["before"], max_db_bytes=args.max_db_bytes)
        check_database_size(sizes["before"], args.max_db_bytes)
        if (not args.stage_only and args.first_release_backup is None
                and is_first_promotion(conn, key.provider, key.market)):
            raise first_release_refusal(f"{key.provider}/{key.market}")  # before an hour of staging, not after it
        if args.resolve_latest and (waiting := open_release_of(conn, key.provider, key.market)) is not None \
                and waiting.state == "validated" and not key.matches(waiting):
            # The scheduled run never abandons a release that waits for the owner's promote: it reports and ends.
            print(json.dumps({"mode": "write", "release": "off", "market": key.market, "revision": key.revision,
                              "input_sha256": key.input_sha256, "outcome": "waiting", "release_scope": key.scope,
                              "waiting_release_id": str(waiting.id), "waiting_revision": waiting.key.revision},
                             sort_keys=True), flush=True)
            return
        action, release = open_release(conn, key, lease, new_release=args.new_release, holder=holder)
        line = {"mode": "write", "release": "off", "version": version, "revision": key.revision, "market": key.market,
                "scope": "complete", "release_scope": key.scope, "input_sha256": key.input_sha256,
                "release_id": str(release.id),
                "run_id": str(release.id), **({"storage": source.storage} if source.storage else {})}
        if action == "unchanged":
            print(json.dumps({**line, "outcome": "unchanged", "state": "active"}, sort_keys=True), flush=True)
            return
        stack.callback(release_lease, conn, release.id, lease)
        previous = signal.signal(signal.SIGTERM, terminate)
        stack.callback(signal.signal, signal.SIGTERM, signal.SIG_DFL if previous is None else previous)
        split = AcceptedSplit()
        tally = Tally(accepted_hook=split.add)
        restore_tally(release.tally, tally, split)
        comparison = release.comparison
        if action in ("new", "resume"):
            # The full comparison of every row read with the catalog (read-only, before each batch is staged), and
            # the write it drives: only what the merge would change is staged (stage_market). An incremental
            # release's comparison is not complete: it predicts no retirement.
            comparer = Comparer(conn, key.provider, key.market, scope == COMPLETE, args.max_retire_share)
            try:
                stage_market(conn, release, lease, off_rows(off_db, projection, None, args.batch_size,
                                                            [market_tag(args.market)]), version, tally, split,
                             report=progress, comparer=comparer)
            except BatchInvalid as invalid:
                fail_release(conn, release.id, lease, str(invalid))
                raise
            comparison = comparer.finish().summary()
            save_comparison(compare_out, comparer)
            reason, _ = validate_release(conn, release, lease, args.max_review_share, comparison)
            if reason is not None:
                fail_release(conn, release.id, lease, reason)
                raise ReleaseRefused(f"release {release.id} failed validation, nothing promoted: {reason}")
        sizes["staged"] = database_size(conn)
        progress(phase="disk", when="staged", db_bytes=sizes["staged"], release_id=str(release.id))
        result = tally.result("off", version, split.summary)
        result.update(line, review_share=review_share(tally_state(tally)),
                      resumed_at_row=release.rows_read if action == "resume" else 0, db_bytes=sizes,
                      comparison=comparison, written=written_counts(conn, release.id))
        if args.stage_only:
            result.update(state="validated", outcome="staged",
                          retirement={"skipped": NO_RETIREMENT if scope == INCREMENTAL
                                      else "--stage-only: promote after approval"})
            print(json.dumps(result, sort_keys=True, default=str), flush=True)
            return
        promoted = promote(conn, release.id, lease, args.max_retire_share, backup_ref=args.first_release_backup,
                           progress=promote_progress(release.id))
        sizes["promoted"] = database_size(conn)
        progress(phase="disk", when="promoted", db_bytes=sizes["promoted"], release_id=str(release.id))
        result["counts"].update(promoted.get("merge", {}))
        result.update(state="active", outcome=promoted["outcome"], retirement=promoted.get("retirement", {}),
                      restored=promoted.get("restored", 0), rejected_recorded=promoted.get("rejected_recorded", 0),
                      first_release_backup=promoted.get("first_release_backup"),
                      reviews_written=promoted.get("reviews", 0),
                      reviews_purged=promoted.get("reviews_purged", 0), superseded=promoted.get("superseded"),
                      purged_releases=promoted.get("purged_releases", 0))
        print(json.dumps(result, sort_keys=True, default=str), flush=True)


def promote_progress(release_id: uuid.UUID | str):
    """The promote's step lines: each step of its one transaction as it finishes, with the elapsed seconds."""
    started = time.monotonic()

    def step(name: str) -> None:
        progress(phase="promote", step=name, release_id=str(release_id),
                 elapsed_s=round(time.monotonic() - started, 1))
    return step


def run_action(args: argparse.Namespace) -> None:
    """--status, --promote, --rollback: the database only, nothing read upstream. --promote refuses above
    --max-db-bytes; --rollback does not (it is the way back, and re-merges rows the database already holds)."""
    with connect() as conn:
        if args.status:
            for row in status(conn, args.provider, args.market):
                print(json.dumps({"mode": "status", "market": args.market, **row}, sort_keys=True, default=str),
                      flush=True)
            return
        sizes = {"before": database_size(conn)}
        progress(phase="disk", when="before", db_bytes=sizes["before"], max_db_bytes=args.max_db_bytes)
        if args.rollback:
            result = rollback(conn, args.provider, args.market, args.max_retire_share,
                              progress=promote_progress("rollback"))
            sizes["after"] = database_size(conn)
            print(json.dumps({"mode": "rollback", "release": args.provider, "market": args.market, **result,
                              "db_bytes": sizes}, sort_keys=True, default=str), flush=True)
            return
        check_database_size(sizes["before"], args.max_db_bytes)
        key = ReleaseKey(args.provider, args.market, args.off_revision, args.input_sha256,
                         off_version(PIPELINE_VERSION, args.off_revision), INCREMENTAL if args.incremental else COMPLETE)
        release_id = find_validated(conn, key).id
        result = promote(conn, release_id, None, args.max_retire_share, backup_ref=args.first_release_backup,
                         progress=promote_progress(release_id))
        sizes["promoted"] = database_size(conn)
        progress(phase="disk", when="promoted", db_bytes=sizes["promoted"], release_id=str(release_id))
        print(json.dumps({"mode": "promote", "release": args.provider, "market": args.market,
                          "revision": args.off_revision, "input_sha256": args.input_sha256, **result,
                          "db_bytes": sizes}, sort_keys=True, default=str), flush=True)


def run(args: argparse.Namespace) -> None:
    if release_action(args):
        check_release_arguments(args)
        run_action(args)
        return
    if market_write(args):
        check_off_arguments(args)
        check_release_arguments(args)
        write_release(args)
        return
    limit = None if args.full else args.limit
    kinds = KINDS_BY_SOURCE.get(args.source, ())
    check_off_arguments(args)  # first: an OFF write without a market is refused whatever digests it carries
    check_release_arguments(args)
    pins = pinned_digests(args)
    if args.compare_out is not None and not (args.write or database_configured()):
        raise ValueError("--compare-out compares with the catalog: set DATABASE_URL (a dry run only reads)")
    scope = Scope(uuid.uuid4(), args.market, limit is None)
    local = dict(zip(USDA_KINDS, (args.foundation_zip, args.sr_legacy_zip), strict=True))
    mode = "write" if args.write else "dry-run"
    with ExitStack() as stack:
        conn = stack.enter_context(connect()) if args.write else None
        # The import comparison reads the catalog (read-only) before anything is written: a dry run with a database,
        # and every write. --compare-out gets one line per food, after each source's report line.
        reader = comparison_reader(stack, conn)
        compare_out = stack.enter_context(args.compare_out.open("w", encoding="utf-8")) if args.compare_out else None
        bls_csv = args.bls_csv or (None if args.no_bls_csv or not BLS_CSV_PATH.is_file() else BLS_CSV_PATH)
        # Staging phase: every selected source is checked, staged and read (normalised and counted, in memory) before
        # the first batch is written, so a failure here leaves the catalog as it was (no mix of old and new releases).
        # In order: the digest pins, the OFF revision, the BLS extract's hash, each USDA archive, the OFF Parquet
        # schema, then every USDA row (its CSV columns with it) and every BLS row.
        if args.source in ("all", "bls") and bls_csv is None:
            refuse_staples_over_full_bls(conn)  # before any source runs, so a refused run writes nothing
        client = stack.enter_context(httpx.Client(headers=CLIENT_HEADERS, timeout=45, follow_redirects=True, max_redirects=4))
        off_release = off_input = None
        if args.source in ("all", "off"):
            # A pinned revision is read as given; a dry run without one resolves the latest once and prints it, so
            # the write can pin what the dry run checked. A market run also prints the input digest the write pins.
            off_input = resolve_off_source(args, client, stack)
            off_release = off_input.release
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
            if args.publish_extract:
                off_input, off_source = publish_extract(args, off_input, off_db, off_source, off_directory)
                off_release = off_input.release
        # USDA and BLS are local and small (a few thousand rows each): all their rows are read here, and the accepted
        # foods are held in memory until the write phase.
        usda_prepared = [prepare_usda(usda, limit, args.batch_size, args.memory_mb) for usda in staged]
        bls_prepared = prepare_bls(bls_csv, limit, args.batch_size, conn) if args.source in ("all", "bls") else None
        # Write phase: the USDA kinds, then BLS; OFF is counted here and written only through a catalog release
        # (write_release: check_off_arguments refuses an OFF write here, so `conn` is None whenever OFF runs). The
        # residual risk is what no check can see before writing: a database error after an earlier source
        # committed. Batches are idempotent: the rerun finds them `unchanged` and completes the rest.
        for usda, prepared in zip(staged, usda_prepared, strict=True):
            comparer = comparer_for(reader, "usda", scope, args.max_retire_share,
                                    "foundation" if usda.kind == "foundation_food" else "sr-legacy")
            result = write(prepared, conn, scope, comparer)
            print(json.dumps({"mode": mode, "sha256": usda.digest,
                              "has_category_table": "food_category.csv" in usda.files,
                              **({"source_release": usda.source_release} if usda.source_release else {}), **result},
                             sort_keys=True), flush=True)
            save_comparison(compare_out, comparer)
        if bls_prepared is not None:
            comparer = comparer_for(reader, "bls", scope, args.max_retire_share)
            print(json.dumps({"mode": mode, **write(bls_prepared, conn, scope, comparer)}, sort_keys=True), flush=True)
            save_comparison(compare_out, comparer)
        if off_release is not None:
            countries = [market_tag(args.market)] if args.market else None
            split = AcceptedSplit()
            comparer = comparer_for(reader, "off", scope, args.max_retire_share, market=args.market)
            result = process(off_rows(off_db, off_source, limit, args.batch_size, countries), off_food,
                             off_version(PIPELINE_VERSION, off_release.version), conn, "off", split.summary,
                             scope=scope, accepted_hook=split.add, comparer=comparer)
            result.update(revision=off_release.version, market=args.market,
                          scope="complete" if scope.complete else "partial",
                          retirement=retirement(conn, scope, result, args.max_retire_share))
            if args.market is not None:
                # What the write pins (--input-sha256) and how its release would fare in validation (complete runs).
                result["input_sha256"] = off_input.input_sha256
                state = {"outcomes": result["counts"], "review_queue": result["review_queue"]}
                result["review_share"] = review_share(state)
                if scope.complete:
                    result["release_check"] = (check_release(state, result["counts"]["accepted"],
                                                             args.max_review_share) or "ok")
            if off_input.storage is not None:
                result["storage"] = off_input.storage
            if conn is not None:
                result["run_id"] = str(scope.run)
            print(json.dumps({"mode": mode, **result}, sort_keys=True), flush=True)
            save_comparison(compare_out, comparer)
            if "refused" in result["retirement"]:
                raise ValueError(f"retirement refused, nothing retired: {result['retirement']['refused']}")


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
        print(f"ETL failed: {describe_duckdb_error(error)}. Check the artifact schema, HTTP range access or temporary memory limits.", file=sys.stderr)
    except ValueError as error:
        print(f"ETL failed: {error}", file=sys.stderr)
    except (OSError, zipfile.BadZipFile):
        print("ETL failed: could not read or stage an artifact", file=sys.stderr)
    else:
        return 0
    return 1


if __name__ == "__main__":
    sys.exit(main())
