"""Catalog releases (D474, migration 0130): stage a complete OFF market run, validate it, promote it in one
transaction, roll it back to the previous release.

A release is one (provider, market, revision, input SHA-256, dataset version). Its life:

    staging --(every batch staged, checks pass)--> validated --(promote)--> active --(next promote)--> superseded
       |                                              |                       +--(rollback)--> rolled_back
       +--(a batch or the release fails a check)------+--> failed

- Staging writes only nutrition.catalog_release_rows / catalog_release_reviews / catalog_release_rejected (the codes
  read but rejected), one transaction per batch, and the release row's progress (rows read, the digest of their
  codes, the tally) in the same transaction. The catalog is not touched, so a failed or aborted run leaves it as it
  was.
- The promotion is ONE transaction: the merge of every staged row (merge_catalog.sql, as a batch is merged), the
  market's seen and rejected rows and the retirement of the unseen ones (0129's etl_mark_seen, etl_mark_rejected and
  etl_retire_unseen, with the share guard, rejected and not sold together), the review rows, the review retention,
  the state swap and the purge of old releases' rows.
- The first promotion of a (provider, market) has no release to roll back to: it needs the reference of a database
  backup (or PITR point) taken just before (`backup_ref`, recorded in the release's counts; OPERATIONS.md).
- The lock: one open (staging or validated) release per (provider, market) by a partial unique index, held by a
  lease (lease_id, lease_until) that each batch renews. No session-level advisory lock (check_session_state.sh);
  the promotion takes the import's transaction lock (pg_advisory_xact_lock), as every catalog write does. The lease
  records its holder (run_holder: the Cloud Run execution and task); a retried attempt of the same task takes its
  own live lease over (lease_blocks), so Cloud Run's retry resumes at once instead of failing on "held".
- Why a renewal per batch suffices (no timer): stage_batch matches the lease by its id, not by lease_until, so a lease
  that expired during a slow read (a long gap between two batches) still belongs to this run as long as no other run
  took it. If one did (only possible after the expiry), this run's next batch finds another lease_id and stops with
  ReleaseLocked; the batches_done guard keeps the two from staging the same batch. A timer would need a second
  connection and thread for no gain in safety.
- Resume: a rerun with the same identity skips the rows already staged (ReadCursor checks their digest) and goes on.
- Rollback: the previous active release keeps its staged rows; `rollback` promotes it again (merge in rollback mode:
  its older source dates are no conflict), and the current one becomes rolled_back.

The pure parts (ReadCursor, the tally snapshot, check_release) need only the standard library; psycopg and import_pg
are imported by the functions that talk to the database, so the pure parts are tested without them.
"""

from __future__ import annotations

import hashlib
import os
import re
import uuid
from collections.abc import Mapping
from dataclasses import dataclass, field, replace
from typing import Any

from transform import source_revision

PROVIDERS = ("off",)
OPEN_STATES = ("staging", "validated")
# A lease outlives a batch by far (a batch takes seconds); a run renews it with every batch and, while it skips the
# rows a predecessor staged, every LEASE_RENEW_SECONDS. A run killed without its finally (SIGKILL, OOM) blocks the
# release for at most LEASE_SECONDS.
LEASE_SECONDS = 600
LEASE_RENEW_SECONDS = 60
# The review share of a release (rows queued for review / rows processed) above which it fails validation. OFF DE at
# revision 027bc8b2 (report.md): 259,597 of 435,010 rows (59.7 %) had a review reason, 258,070 of them
# unverified_100g_basis. 0.7 passes that and stops a source whose basis or units broke wholesale.
MAX_REVIEW_SHARE = 0.7
# Review rows not seen by any promotion for this long are purged at each promotion (W4): three monthly revisions.
REVIEW_RETENTION_DAYS = 90
# 0129's etl_retire_unseen refuses a share above this; the CLI (run_etl.share) and promote() refuse it first.
RETIRE_SHARE_CAP = 0.5
# What the first promotion of a market records as its way back: a Supabase backup ID, a PITR timestamp, or the
# catalog-only dump of the public catalog rows (scripts/etl/catalog_dump.sql) as dump-sha256:<SHA-256 of its SHA256SUMS>.
BACKUP_REF = re.compile(r"[A-Za-z0-9][A-Za-z0-9:._+/-]{0,199}")
DUMP_REF_PREFIX = "dump-sha256:"
DUMP_REF = re.compile(r"dump-sha256:[0-9a-f]{64}")
# The database size above which a market write or a promote refuses to start (--max-db-bytes). The Pro plan's disk is
# 8 GB; a DE release needs about 1.4 GB at its peak with the catalog (OPERATIONS.md, Limits), so 5 GiB leaves that
# peak, the WAL and the autovacuum's slack below the disk. On a plan with less (Free: 500 MB) the import does not run.
MAX_DB_BYTES = 5 * 1024**3
# A Cloud Run job's execution name (CLOUD_RUN_EXECUTION) and task index (CLOUD_RUN_TASK_INDEX), as 0130 checks them.
EXECUTION = re.compile(r"[a-z0-9][a-z0-9-]{0,62}")
TASK_INDEX = re.compile(r"[0-9]{1,5}")
# The staged columns after (release_id, batch_no): import_pg.staging_row's tuple, in etl_batch's order.
ROW_COLUMNS = ("ordinal", "provider", "external_id", "stable_id", "version", "source_url", "license", "checksum",
               "source_updated_at", "name", "brand", "food_type", "quality", "normalized_brand", "completeness",
               "markets", "gtin", "names", "nutrients", "category", "confidence", "score_profile", "portions",
               "is_canonical_staple", "canonical_group_key", "food_form", "subtitles", "attribution", "density_g_ml",
               "revision", "modifications", "package_quantity", "package_unit", "variant")
RELEASE_SELECT = """SELECT id, provider, market, revision, input_sha256, dataset_version, state, rows_read,
    batches_done, staged_rows, read_digest, tally, lease_id, coalesce(lease_until > now(), false), lease_until, reason,
    lease_holder
    FROM nutrition.catalog_releases"""


class ReleaseError(ValueError):
    """A release refused or failed; run_etl.main prints the message (no row data, no secret) and exits 1."""


class ReleaseLocked(ReleaseError):
    """Another run holds the (provider, market) release."""


class ReleaseRefused(ReleaseError):
    """The request does not fit the releases' state (a different input open, a failed identity, nothing to roll back)."""


class BatchInvalid(ReleaseError):
    """A staged batch broke a check: the release fails."""


@dataclass(frozen=True)
class ReleaseKey:
    provider: str
    market: str
    revision: str
    input_sha256: str
    dataset_version: str

    def matches(self, release: Release) -> bool:
        return (release.key.revision, release.key.input_sha256, release.key.dataset_version) == (
            self.revision, self.input_sha256, self.dataset_version)


@dataclass(frozen=True)
class Release:
    id: uuid.UUID
    key: ReleaseKey
    state: str
    rows_read: int = 0
    batches_done: int = 0
    staged_rows: int = 0
    read_digest: str = ""
    tally: dict = field(default_factory=dict)
    lease: uuid.UUID | None = None
    lease_live: bool = False
    lease_until: Any = None
    reason: str | None = None
    lease_holder: str | None = None


def release_from(row: tuple) -> Release:
    (release_id, provider, market, revision, input_sha256, version, state, rows_read, batches_done, staged_rows,
     read_digest, tally, lease, lease_live, lease_until, reason, holder) = row
    return Release(release_id, ReleaseKey(provider, market, revision, input_sha256, version), state, rows_read,
                   batches_done, staged_rows, read_digest, tally or {}, lease, bool(lease_live), lease_until, reason,
                   holder)


def run_holder(env: Mapping[str, str] = os.environ) -> str | None:
    """Who this run is, for the lease: `<execution>/<task index>` on Cloud Run (the same for every retried attempt of
    a task, different for every other execution or task), None elsewhere (a local run takes over no live lease)."""
    execution, index = env.get("CLOUD_RUN_EXECUTION", ""), env.get("CLOUD_RUN_TASK_INDEX", "0")
    if not EXECUTION.fullmatch(execution) or not TASK_INDEX.fullmatch(index):
        return None
    return f"{execution}/{index}"


def lease_blocks(current: Release, lease: uuid.UUID, holder: str | None) -> bool:
    """Whether the open release's lease keeps this run out. An expired lease never does, nor this run's own. A live
    lease of another holder does; a live lease of this holder (an earlier attempt of the same Cloud Run task, which
    Cloud Run retries only after that attempt ended) does not: the retry takes it over and resumes."""
    if not current.lease_live or current.lease == lease:
        return False
    return holder is None or current.lease_holder != holder


def check_database_size(size: int, max_bytes: int) -> None:
    """Refuse a write or a promote while the database is above the threshold (--max-db-bytes). No row data."""
    if size > max_bytes:
        raise ReleaseRefused(f"the database is {size} bytes, above --max-db-bytes {max_bytes}: a release needs about "
                             "1.4 GB at its peak and the disk is 8 GB (Supabase Pro); free space or raise the disk "
                             "first (OPERATIONS.md, Nutrition catalog, Limits); nothing staged or promoted")


def database_size(conn) -> int:
    """pg_database_size of the current database, in bytes (read-only)."""
    with conn.transaction(), conn.cursor() as cursor:
        cursor.execute("SELECT pg_database_size(current_database())")
        return int(cursor.fetchone()[0])


class ReadCursor:
    """Where a run is in its source: the raw rows read and a SHA-256 over their codes, in order. A resumed run skips
    the `skip` rows its predecessor staged; at that point the digest must equal the stored one, else the source is
    not the one that was staged (another file, another order) and the run stops before staging anything."""

    def __init__(self, skip: int = 0, expected: str = "") -> None:
        if skip < 0 or (skip > 0) != bool(expected):
            raise ValueError("a resume point needs both the rows read and their digest")
        self._hash = hashlib.sha256()
        self.rows = 0
        self.skip = skip
        self.expected = expected

    def digest(self) -> str:
        return self._hash.hexdigest() if self.rows else ""

    def _add(self, rows: list[dict]) -> None:
        for row in rows:
            self._hash.update(str(row.get("code")).encode() + b"\n")
        self.rows += len(rows)

    def take(self, batch: list[dict]) -> list[dict]:
        """The part of a raw batch this run has not staged yet. The skipped part only counts toward the digest."""
        start = 0
        if self.rows < self.skip:
            start = min(self.skip - self.rows, len(batch))
            self._add(batch[:start])
            if self.rows == self.skip and self.digest() != self.expected:
                raise ReleaseRefused(f"the source differs from the staged one after {self.skip} rows (another file "
                                     "or order); refusing to resume: pass --new-release to start over")
        rest = batch[start:]
        self._add(rest)
        return rest

    def finish(self) -> None:
        if self.rows < self.skip:
            raise ReleaseRefused(f"the source ended after {self.rows} rows, the staged release had read {self.skip}; "
                                 "refusing to resume: pass --new-release to start over")

    @property
    def skipping(self) -> bool:
        return self.rows < self.skip


def tally_state(tally, split=None) -> dict:
    """A run's counters as JSON, stored with every staged batch so a resumed run continues the counts."""
    state = {"outcomes": dict(tally.outcomes), "categories": dict(tally.categories), "rejects": dict(tally.rejects),
             "warnings": dict(tally.warnings), "review_queue": tally.review_queue}
    if split is not None:
        state["split"] = dict(split.counts)
        state["by_private_label"] = dict(split.by_private_label)
    return state


def restore_tally(state: dict, tally, split=None) -> None:
    """The inverse of tally_state, into fresh counters."""
    tally.outcomes.update(state.get("outcomes", {}))
    tally.categories.update(state.get("categories", {}))
    tally.rejects.update(state.get("rejects", {}))
    tally.warnings.update(state.get("warnings", {}))
    tally.review_queue = int(state.get("review_queue", 0))
    if split is not None:
        split.counts.update(state.get("split", {}))
        split.by_private_label.update(state.get("by_private_label", {}))


def review_share(state: dict) -> float:
    processed = state.get("outcomes", {}).get("processed", 0)
    return round(state.get("review_queue", 0) / processed, 6) if processed else 0.0


def check_release(state: dict, staged_rows: int, max_review_share: float) -> str | None:
    """Why a completely staged release is not valid, or None. Every accepted row must be staged, at least one row
    must be accepted, and the review share must stay at or below the threshold."""
    accepted = state.get("outcomes", {}).get("accepted", 0)
    if accepted == 0:
        return "no accepted row"
    if staged_rows != accepted:
        return f"{staged_rows} rows staged for {accepted} accepted"
    share = review_share(state)
    if share > max_review_share:
        return f"review share {share:.3f} is above {max_review_share}"
    return None


# --- The database. Each function is one transaction, unless it says otherwise. ---

def _lease_sql() -> str:
    return f"now() + make_interval(secs => {LEASE_SECONDS})"


def _fetch(cursor, where: str, params: tuple) -> Release | None:
    cursor.execute(f"{RELEASE_SELECT} WHERE {where}", params)
    row = cursor.fetchone()
    return release_from(row) if row else None


def open_release(conn, key: ReleaseKey, lease: uuid.UUID, *, new_release: bool = False,
                 holder: str | None = None) -> tuple[str, Release]:
    """Find or start the release for `key` and hold it under `lease` for `holder` (run_holder). Returns the action and
    the release: `unchanged` (the active release is this identity: nothing to do), `resume` (an open staging release
    of this identity), `validated` (staged and checked, waiting for the promotion) or `new`. A live lease of another
    holder is refused (ReleaseLocked); one of the same holder is taken over (lease_blocks)."""
    import psycopg

    if key.provider not in PROVIDERS:
        raise ReleaseRefused(f"releases are for {', '.join(PROVIDERS)} only")
    scope = f"{key.provider}/{key.market}"
    try:
        with conn.transaction(), conn.cursor() as cursor:
            active = _fetch(cursor, "provider=%s AND market=%s AND state='active'", (key.provider, key.market))
            if active is not None and key.matches(active):
                return "unchanged", active
            current = _fetch(cursor, "provider=%s AND market=%s AND state IN ('staging','validated') FOR UPDATE",
                             (key.provider, key.market))
            if current is not None:
                if lease_blocks(current, lease, holder):
                    raise ReleaseLocked(f"release {current.id} for {scope} is held by another run until "
                                        f"{current.lease_until.isoformat(timespec='seconds')} (the release lock); "
                                        f"wait for it (at most {LEASE_SECONDS} s after a run that died) and rerun")
                if key.matches(current):
                    cursor.execute(f"UPDATE nutrition.catalog_releases SET lease_id=%s, lease_until={_lease_sql()}, "
                                   "lease_holder=%s, updated_at=now() WHERE id=%s", (lease, holder, current.id))
                    action = "resume" if current.state == "staging" else "validated"
                    return action, replace(current, lease=lease, lease_live=True, lease_holder=holder)
                if not new_release:
                    raise ReleaseRefused(
                        f"release {current.id} ({current.state}, revision {current.key.revision}, input "
                        f"{current.key.input_sha256[:12]}, {current.rows_read} rows read) is open for {scope} with "
                        "another input: rerun with that revision and input to resume, or pass --new-release to "
                        "abandon it")
                _abandon(cursor, current.id, "abandoned for a new release")
            last = _fetch(cursor, "provider=%s AND market=%s AND revision=%s AND input_sha256=%s AND dataset_version=%s "
                                  "ORDER BY created_at DESC LIMIT 1",
                          (key.provider, key.market, key.revision, key.input_sha256, key.dataset_version))
            if last is not None and last.state == "superseded" and not new_release:
                # Staged again and promoted, its older rows would meet the newer active ones as conflicts (the
                # merge keeps the newer source) and leave a mix of both revisions. The way back is the rollback.
                raise ReleaseRefused(f"release {last.id} of this revision and input is superseded by a newer release: "
                                     "to go back to it use --rollback (one step: the previous release, with its "
                                     "staged rows); pass --new-release only to stage it again as a new release")
            if last is not None and last.state in ("failed", "rolled_back") and not new_release:
                raise ReleaseRefused(f"release {last.id} of this revision and input is {last.state} "
                                     f"({last.reason or 'no reason recorded'}): fix the cause, then pass --new-release "
                                     "to stage it again")
            release_id = uuid.uuid4()
            cursor.execute(
                "INSERT INTO nutrition.catalog_releases (id, provider, market, revision, input_sha256, dataset_version, "
                f"lease_id, lease_until, lease_holder) VALUES (%s, %s, %s, %s, %s, %s, %s, {_lease_sql()}, %s)",
                (release_id, key.provider, key.market, key.revision, key.input_sha256, key.dataset_version, lease,
                 holder))
            return "new", Release(release_id, key, "staging", tally={}, lease=lease, lease_live=True,
                                  lease_holder=holder)
    except psycopg.errors.UniqueViolation:
        raise ReleaseLocked(f"another run opened a release for {scope} at the same time (the release lock)") from None


def _abandon(cursor, release_id: uuid.UUID, reason: str) -> None:
    cursor.execute("""UPDATE nutrition.catalog_releases SET state='failed', reason=left(%s, 500), lease_id=NULL,
        lease_until=NULL, lease_holder=NULL, rows_purged_at=now(), updated_at=now() WHERE id=%s""", (reason, release_id))
    for table in RELEASE_CHILD_TABLES:
        cursor.execute(f"DELETE FROM nutrition.{table} WHERE release_id=%s", (release_id,))


# The staged children of a release, purged together (constants: no table name ever comes from input).
RELEASE_CHILD_TABLES = ("catalog_release_rows", "catalog_release_reviews", "catalog_release_rejected")
VALIDATE_BATCH_SQL = """
SELECT count(*) FROM nutrition.catalog_release_rows
WHERE release_id=%(id)s AND batch_no=%(batch)s
  AND (provider <> %(provider)s OR NOT (%(market)s = ANY(markets)) OR version <> %(version)s)
"""
# PostgreSQL refuses COPY FROM into a table with row-level security (0A000) for a role the policies apply to, as the
# ETL role (ryft_nutrition_etl) is: a batch is copied into a transaction-local table (as import_pg.load_batch does for
# etl_batch; dropped at the commit or the rollback, so nothing outlives the batch's transaction) and inserted from
# there, under the policy's WITH CHECK and every CHECK of 0130.
STAGE_ROWS_TABLE_SQL = "CREATE TEMP TABLE etl_release_batch (LIKE nutrition.catalog_release_rows) ON COMMIT DROP"
_STAGED_COLUMNS = ", ".join(("release_id", "batch_no") + ROW_COLUMNS)
STAGE_ROWS_COPY_SQL = f"COPY etl_release_batch ({_STAGED_COLUMNS}) FROM STDIN"
STAGE_ROWS_SQL = (f"INSERT INTO nutrition.catalog_release_rows ({_STAGED_COLUMNS}) "
                  f"SELECT {_STAGED_COLUMNS} FROM etl_release_batch")
STAGE_REVIEWS_SQL = """
INSERT INTO nutrition.catalog_release_reviews (release_id, external_id, reason, fields)
SELECT %(id)s, r.external_id, r.reason, r.fields
FROM jsonb_to_recordset(%(items)s) r(external_id text, reason text, fields jsonb)
ON CONFLICT DO NOTHING
"""
STAGE_REJECTED_SQL = """
INSERT INTO nutrition.catalog_release_rejected (release_id, external_id)
SELECT %(id)s, u.code FROM unnest(%(codes)s::text[]) AS u(code)
ON CONFLICT DO NOTHING
"""


def stage_batch(conn, release: Release, lease: uuid.UUID, batch_no: int, foods: list, reviews: list,
                cursor_state: ReadCursor, tally: dict, rejected: list[str] = ()) -> None:
    """One batch into the release, checked as it lands, with the run's progress, in one transaction: the accepted
    foods, the review rows and the codes read but rejected. A check that fails (a CHECK of 0130, a value the column
    type refuses, or a row outside the release's provider, market or dataset version) raises BatchInvalid and
    nothing of the batch stays; the caller fails the release."""
    import psycopg
    from psycopg.types.json import Jsonb

    from import_pg import staging_row

    key = release.key
    try:
        with conn.transaction(), conn.cursor() as cursor:
            cursor.execute(
                f"""UPDATE nutrition.catalog_releases SET batches_done=batches_done+1, rows_read=%s, read_digest=%s,
                    staged_rows=staged_rows+%s, tally=%s, lease_until={_lease_sql()}, updated_at=now()
                    WHERE id=%s AND state='staging' AND lease_id=%s AND batches_done=%s""",
                (cursor_state.rows, cursor_state.digest(), len(foods), Jsonb(tally), release.id, lease, batch_no))
            if cursor.rowcount != 1:
                raise ReleaseLocked(f"release {release.id} is no longer this run's (lease lost or state changed); "
                                    "stopping")
            if foods:
                cursor.execute(STAGE_ROWS_TABLE_SQL)
                with cursor.copy(STAGE_ROWS_COPY_SQL) as copy:
                    for ordinal, food in enumerate(foods):
                        copy.write_row((release.id, batch_no, *staging_row(food, ordinal)))
                cursor.execute(STAGE_ROWS_SQL)
                cursor.execute(VALIDATE_BATCH_SQL, {"id": release.id, "batch": batch_no, "provider": key.provider,
                                                    "market": key.market, "version": key.dataset_version})
                outside = cursor.fetchone()[0]
                if outside:
                    raise BatchInvalid(f"batch {batch_no}: {outside} rows outside the release's provider, market or "
                                       "dataset version")
            if reviews:
                payload = [{"external_id": external_id, "reason": reason, "fields": fields}
                           for external_id, reason, fields in reviews]
                cursor.execute(STAGE_REVIEWS_SQL, {"id": release.id, "items": Jsonb(payload)})
            if rejected:
                cursor.execute(STAGE_REJECTED_SQL, {"id": release.id, "codes": list(rejected)})
    except (psycopg.errors.IntegrityError, psycopg.errors.DataError) as error:
        # A CHECK or NOT NULL (IntegrityError) or a value its type refuses (DataError: too long, out of range, bad
        # JSON). Either is the batch's fault: retrying the same rows fails the same way, so the release fails.
        raise BatchInvalid(f"batch {batch_no} failed a check ({error.diag.constraint_name or error.sqlstate})") from None


def renew(conn, release: Release, lease: uuid.UUID) -> None:
    with conn.transaction(), conn.cursor() as cursor:
        cursor.execute(f"UPDATE nutrition.catalog_releases SET lease_until={_lease_sql()}, updated_at=now() "
                       "WHERE id=%s AND lease_id=%s AND state IN ('staging','validated')", (release.id, lease))
        if cursor.rowcount != 1:
            raise ReleaseLocked(f"release {release.id} is no longer this run's (lease lost); stopping")


def release_lease(conn, release_id: uuid.UUID, lease: uuid.UUID) -> None:
    """Give the lease back (a run's finally), so a rerun resumes at once. Best effort: a broken connection leaves the
    lease to expire."""
    import psycopg

    try:
        with conn.transaction(), conn.cursor() as cursor:
            cursor.execute("UPDATE nutrition.catalog_releases SET lease_id=NULL, lease_until=NULL, lease_holder=NULL, "
                           "updated_at=now() WHERE id=%s AND lease_id=%s", (release_id, lease))
    except psycopg.Error:
        pass


def fail_release(conn, release_id: uuid.UUID, lease: uuid.UUID, reason: str) -> None:
    """An open release that failed a check: failed, its staged rows purged. The catalog never saw them."""
    with conn.transaction(), conn.cursor() as cursor:
        cursor.execute("""SELECT 1 FROM nutrition.catalog_releases WHERE id=%s AND state IN ('staging','validated')
            AND (lease_id IS NULL OR lease_id=%s OR lease_until < now()) FOR UPDATE""", (release_id, lease))
        if cursor.fetchone():
            _abandon(cursor, release_id, reason)


def validate_release(conn, release: Release, lease: uuid.UUID, max_review_share: float) -> tuple[str | None, dict]:
    """After the last batch: count the staged rows and check the release (check_release). Valid: `validated`.
    Returns the reason it is not valid (the caller fails it) and the stored tally."""
    with conn.transaction(), conn.cursor() as cursor:
        cursor.execute("""SELECT r.tally, (SELECT count(*) FROM nutrition.catalog_release_rows x WHERE x.release_id=r.id)
            FROM nutrition.catalog_releases r WHERE r.id=%s AND r.state='staging' AND r.lease_id=%s FOR UPDATE""",
                       (release.id, lease))
        row = cursor.fetchone()
        if row is None:
            raise ReleaseLocked(f"release {release.id} is no longer this run's (lease lost or state changed); stopping")
        tally, staged = row
        reason = check_release(tally, staged, max_review_share)
        if reason is None:
            cursor.execute("""UPDATE nutrition.catalog_releases SET state='validated', validated_at=now(),
                updated_at=now() WHERE id=%s""", (release.id,))
        return reason, tally


PROMOTE_ROWS_SQL = f"""
INSERT INTO etl_batch
SELECT (row_number() OVER (ORDER BY batch_no, ordinal) - 1)::integer, {", ".join(ROW_COLUMNS[1:])}
FROM nutrition.catalog_release_rows WHERE release_id=%s
"""
MARK_SEEN_SQL = """
SELECT nutrition.etl_mark_seen(%(run)s, %(provider)s, %(market)s, ARRAY(
    SELECT external_id FROM nutrition.catalog_release_rows WHERE release_id=%(run)s AND %(market)s = ANY(markets)))
"""
# After the seen rows: a code both accepted and rejected (a duplicate in the input) stays accepted (0129).
MARK_REJECTED_SQL = """
SELECT nutrition.etl_mark_rejected(%(run)s, %(provider)s, %(market)s, ARRAY(
    SELECT external_id FROM nutrition.catalog_release_rejected WHERE release_id=%(run)s))
"""
FIRST_PROMOTION_SQL = """
SELECT NOT EXISTS (SELECT FROM nutrition.catalog_releases
                   WHERE provider=%(provider)s AND market=%(market)s AND id IS DISTINCT FROM %(run)s
                     AND promoted_at IS NOT NULL)
"""
PROMOTE_REVIEWS_SQL = """
INSERT INTO nutrition.import_review (provider, external_id, revision, reason, fields, run_id)
SELECT %(provider)s, r.external_id, %(revision)s, r.reason, r.fields, %(run)s
FROM nutrition.catalog_release_reviews r WHERE r.release_id=%(run)s
ON CONFLICT (provider, external_id, reason)
DO UPDATE SET revision=excluded.revision, fields=excluded.fields, run_id=excluded.run_id, last_seen_at=now()
"""
# Kept: the active release and the newest superseded one that still has its rows (the rollback target). Open
# releases are never purged here. Everything else of the (provider, market) loses its staged rows.
PURGE_SELECT_SQL = """
SELECT id FROM nutrition.catalog_releases
WHERE provider=%(provider)s AND market=%(market)s AND rows_purged_at IS NULL
  AND state NOT IN ('staging', 'validated', 'active')
  AND id IS DISTINCT FROM (SELECT k.id FROM nutrition.catalog_releases k
                           WHERE k.provider=%(provider)s AND k.market=%(market)s AND k.state='superseded'
                             AND k.rows_purged_at IS NULL
                           ORDER BY k.superseded_at DESC, k.created_at DESC LIMIT 1)
"""


def check_backup_ref(value: str | None) -> str | None:
    if value is not None and not BACKUP_REF.fullmatch(value):
        raise ReleaseRefused("a backup reference is 1 to 200 letters, digits or :._+/- (a Supabase backup ID, a "
                             "PITR timestamp such as 2026-12-28T21:00:00Z, or dump-sha256:<64 hex>)")
    if value is not None and value.startswith(DUMP_REF_PREFIX) and not DUMP_REF.fullmatch(value):
        raise ReleaseRefused("a catalog dump reference is dump-sha256:<the 64 lowercase hex SHA-256 of the dump's "
                             "SHA256SUMS file> (OPERATIONS.md, Nutrition catalog, The first release)")
    return value


def first_release_refusal(scope: str) -> ReleaseRefused:
    return ReleaseRefused(f"the first release of {scope} has no release to roll back to: take the catalog dump (and "
                          "a Supabase backup or PITR timestamp) just before, then pass --first-release-backup "
                          "dump-sha256:<sha256> or <backup ID or timestamp> (OPERATIONS.md, Nutrition catalog); "
                          "nothing promoted")


def is_first_promotion(conn, provider: str, market: str) -> bool:
    """No release of (provider, market) was ever promoted: the next promotion has nothing to roll back to."""
    with conn.transaction(), conn.cursor() as cursor:
        cursor.execute(FIRST_PROMOTION_SQL, {"provider": provider, "market": market, "run": None})
        return bool(cursor.fetchone()[0])


def promote(conn, release_id: uuid.UUID, lease: uuid.UUID | None, max_retire_share: float, *,
            rollback: bool = False, backup_ref: str | None = None, progress=None) -> dict:
    """Make a release the catalog, in ONE transaction (see the module doc). A promotion of the release that is
    already active changes nothing and says so (`unchanged`): a repeated promote, or a replay, promotes once. A
    refusal of the retirement (the share guard) rolls everything back and leaves the release as it was. The first
    promotion of a (provider, market) needs `backup_ref`, the way back that no earlier release offers. `progress`,
    when given, is called with each step's name as the step finishes (counts and timing only, never row data)."""
    step = progress or (lambda _name: None)
    if max_retire_share is None or not 0 <= max_retire_share <= RETIRE_SHARE_CAP:
        raise ReleaseRefused(f"the retire share is from 0 to {RETIRE_SHARE_CAP} (the database caps it there too)")
    check_backup_ref(backup_ref)

    import psycopg
    from psycopg.types.json import Jsonb

    from import_pg import IMPORT_LOCK, MERGE_SQL, STAGING_SQL

    expected = "superseded" if rollback else "validated"
    try:
        with conn.transaction(), conn.cursor() as cursor:
            cursor.execute("SELECT pg_advisory_xact_lock(%s::bigint)", (IMPORT_LOCK,))
            cursor.execute("""SELECT provider, market, state, dataset_version, rows_purged_at IS NOT NULL, lease_id,
                coalesce(lease_until > now(), false) FROM nutrition.catalog_releases WHERE id=%s FOR UPDATE""",
                           (release_id,))
            row = cursor.fetchone()
            if row is None:
                raise ReleaseRefused(f"no release {release_id}")
            provider, market, state, version, purged, lease_owner, held = row
            if state == "active":
                return {"outcome": "unchanged", "release_id": str(release_id), "state": "active"}
            if state != expected:
                raise ReleaseRefused(f"release {release_id} is {state}, not {expected}: nothing promoted")
            if purged:
                raise ReleaseRefused(f"release {release_id} no longer has its staged rows: nothing promoted")
            if held and lease_owner != lease:
                raise ReleaseLocked(f"release {release_id} is held by another run (the release lock)")
            params = {"run": release_id, "provider": provider, "market": market}
            first = False
            if not rollback:  # a rollback target was promoted before
                cursor.execute(FIRST_PROMOTION_SQL, params)
                first = bool(cursor.fetchone()[0])
                if first and backup_ref is None:
                    raise first_release_refusal(f"{provider}/{market}")
            if rollback:
                cursor.execute("SELECT set_config('ryft.etl_rollback', 'on', true)")
            cursor.execute(STAGING_SQL)
            cursor.execute(PROMOTE_ROWS_SQL, (release_id,))
            cursor.execute(MERGE_SQL.read_text(), prepare=False)
            while cursor.nextset():
                pass
            merged = dict(cursor.fetchall())
            step("merge")
            cursor.execute(MARK_SEEN_SQL, params)
            restored = int(cursor.fetchone()[0])
            cursor.execute(MARK_REJECTED_SQL, params)
            rejected = int(cursor.fetchone()[0])
            step("mark_seen_rejected")
            cursor.execute("SELECT * FROM nutrition.etl_retire_unseen(%s, %s, %s, %s)",
                           (release_id, provider, market, max_retire_share))
            names = [column.name for column in cursor.description]
            # active_foods, unseen_foods = rejected_foods + not_sold_foods, markets_removed, barcodes_removed,
            # foods_inactivated (0129), with the guard it ran under.
            retirement = {"max_share": max_retire_share, "share_of": "rejected + not_sold",
                          **dict(zip(names, cursor.fetchone(), strict=True))}
            step("retire")
            reviews = 0
            if not rollback:  # a rollback restores the catalog; the queue keeps what the newer revision reported
                cursor.execute(PROMOTE_REVIEWS_SQL, {**params, "revision": source_revision(version)})
                reviews = cursor.rowcount
            # Read once, here: a later rollback to this release does not write reviews (CB9).
            cursor.execute("DELETE FROM nutrition.catalog_release_reviews WHERE release_id=%s", (release_id,))
            cursor.execute("SELECT nutrition.etl_purge_reviews(%s, %s)", (provider, REVIEW_RETENTION_DAYS))
            reviews_purged = int(cursor.fetchone()[0])
            step("reviews")
            cursor.execute("""UPDATE nutrition.catalog_releases SET state=%s, superseded_at=now(), updated_at=now()
                WHERE provider=%s AND market=%s AND state='active' RETURNING id""",
                           ("rolled_back" if rollback else "superseded", provider, market))
            previous = cursor.fetchone()
            counts = {"merge": merged, "restored": restored, "rejected_recorded": rejected, "retirement": retirement,
                      "reviews": reviews, "reviews_purged": reviews_purged,
                      **({"first_release_backup": backup_ref} if first else {})}
            cursor.execute("""UPDATE nutrition.catalog_releases SET state='active', promoted_at=now(), superseded_at=NULL,
                counts=%s, reason=NULL, lease_id=NULL, lease_until=NULL, lease_holder=NULL, updated_at=now()
                WHERE id=%s""",
                           (Jsonb(counts), release_id))
            cursor.execute(PURGE_SELECT_SQL, params)
            purged_ids = [purged_id for (purged_id,) in cursor.fetchall()]
            if purged_ids:
                for table in RELEASE_CHILD_TABLES:
                    cursor.execute(f"DELETE FROM nutrition.{table} WHERE release_id = ANY(%s)", (purged_ids,))
                cursor.execute("UPDATE nutrition.catalog_releases SET rows_purged_at=now(), updated_at=now() "
                               "WHERE id = ANY(%s)", (purged_ids,))
        step("committed")
    except psycopg.errors.InvalidParameterValue as refused:
        raise ReleaseRefused(f"retirement refused, nothing promoted: {refused.diag.message_primary or 'refused'}") from None
    return {"outcome": "rolled_back_to" if rollback else "promoted", "release_id": str(release_id), "state": "active",
            "superseded": str(previous[0]) if previous else None, "purged_releases": len(purged_ids), **counts}


def rollback(conn, provider: str, market: str, max_retire_share: float, progress=None) -> dict:
    """Promote the newest superseded release that still has its rows again; the active one becomes rolled_back.
    Refused while a run holds an open release of the market (its promotion would undo the rollback). The kept
    release's rejected codes are recorded again, so its retirement reasons are its own. Before the first release has
    been superseded there is nothing to roll back to: the way back is the backup its promotion recorded."""
    with conn.transaction(), conn.cursor() as cursor:
        busy = _fetch(cursor, "provider=%s AND market=%s AND state IN ('staging','validated') AND lease_until > now()",
                      (provider, market))
        if busy is not None:
            raise ReleaseLocked(f"release {busy.id} is held by a run (the release lock): roll back after it ends")
        active = _fetch(cursor, "provider=%s AND market=%s AND state='active'", (provider, market))
        if active is None:
            raise ReleaseRefused(f"no active release for {provider}/{market}: nothing to roll back")
        target = _fetch(cursor, "provider=%s AND market=%s AND state='superseded' AND rows_purged_at IS NULL "
                                "ORDER BY superseded_at DESC, created_at DESC LIMIT 1", (provider, market))
        if target is None:
            raise ReleaseRefused(f"no previous release of {provider}/{market} with its staged rows: nothing to roll "
                                 "back to (before the first release: the dump or backup its promotion recorded, "
                                 "counts.first_release_backup in --status; OPERATIONS.md, The first release)")
    result = promote(conn, target.id, None, max_retire_share, rollback=True, progress=progress)
    return {**result, "revision": target.key.revision, "input_sha256": target.key.input_sha256,
            "from_release": str(active.id), "from_revision": active.key.revision}


def find_validated(conn, key: ReleaseKey) -> Release:
    """The validated release of exactly this identity (what the owner approves for `--promote`)."""
    with conn.transaction(), conn.cursor() as cursor:
        found = _fetch(cursor, "provider=%s AND market=%s AND state IN ('validated','active') AND revision=%s "
                               "AND input_sha256=%s AND dataset_version=%s ORDER BY created_at DESC LIMIT 1",
                       (key.provider, key.market, key.revision, key.input_sha256, key.dataset_version))
    if found is None:
        raise ReleaseRefused(f"no validated release of {key.provider}/{key.market} at revision {key.revision} with "
                             f"input {key.input_sha256[:12]}: stage it first (--write --stage-only)")
    return found


def status(conn, provider: str, market: str, limit: int = 10) -> list[dict]:
    """The newest releases of a (provider, market), newest first. Catalog metadata only."""
    with conn.transaction(), conn.cursor() as cursor:
        cursor.execute("""SELECT id, state, revision, input_sha256, dataset_version, rows_read, batches_done,
            staged_rows, coalesce(lease_until > now(), false), reason, created_at, validated_at, promoted_at,
            superseded_at, rows_purged_at IS NOT NULL, counts
            FROM nutrition.catalog_releases WHERE provider=%s AND market=%s ORDER BY created_at DESC LIMIT %s""",
                       (provider, market, limit))
        keys = ("release_id", "state", "revision", "input_sha256", "dataset_version", "rows_read", "batches_done",
                "staged_rows", "lease_held", "reason", "created_at", "validated_at", "promoted_at", "superseded_at",
                "rows_purged", "counts")
        return [{key: (str(value) if key == "release_id" or key.endswith("_at") and value is not None else value)
                 for key, value in zip(keys, row, strict=True)} for row in cursor.fetchall()]
