"""Catalog releases (D474, migration 0130): stage a complete OFF market run, validate it, promote it in one
transaction, roll it back to the previous release.

A release is one (provider, market, revision, input SHA-256, dataset version, scope). Its life:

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
- The comparison and the incremental write (run_etl.write_release): every batch is compared with the catalog
  (comparison.Comparer, read-only) before it is staged. Only what the merge would change is staged (`added`,
  `updated`, an unchanged row whose provenance the merge backfills), with its class (`compared`) and its changed
  parts (`changes`, for nutrition.food_changes). Everything else the run accepted is *carried*: its code goes to
  catalog_release_seen with the catalog's checksum and `from_release`, the release whose staged row holds that
  content (resolved through the active release, so never a chain). The promote marks staged and carried codes seen,
  merges only the staged rows, and refuses when the catalog no longer matches the stored comparison (prediction
  checks below). A rollback merges the target's staged rows plus the rows its carried codes refer to, so it restores
  the target's complete content. The purge keeps a staged row as long as a kept release refers to it. An unchanged
  row with no staged content anywhere (the first release of a market, rows written before releases) is staged.
- The prediction checks at the promote (never at a rollback, the way back): every staged row's class still holds
  against the live catalog (`added`: no source row; `unchanged`: the same checksum; `updated`: another one), no
  carried code's checksum moved, the market has the active foods the comparison counted; then the merge's outcomes
  are the predicted ones and the retirement takes no more foods than the comparison showed. Any difference refuses
  the promote, which rolls back as one transaction and leaves the release `validated`. A release without a stored
  comparison has nothing to check against and is refused the same way (restage it).
- The rollback's checks, in its own transaction: the target is chosen and the market checked for a running release
  under the promote's import lock, and after the merge no row of the target may be a conflict and the catalog must
  hold the target's content for every code (VERIFY_SQL); either failing rolls the rollback back with an error.
- Scope (part of the identity): a `complete` release retires what it did not read; an `incremental` one stages and
  promotes the same way (only new and changed products reach the catalog) but never retires: its promote records no
  seen run and calls no retirement. At its validation it keeps the market's active codes it did not read as carried
  codes too, so its seen set is the market as its promote leaves it, and a rollback to it (which retires against
  that set) restores exactly that market.

The pure parts (ReadCursor, the tally snapshot, check_release, plan_batch, split_carried, the prediction checks)
need only the standard library; psycopg and import_pg are imported by the functions that talk to the database, so the
pure parts are tested without them.
"""

from __future__ import annotations

import hashlib
import os
import re
import uuid
from collections.abc import Mapping
from dataclasses import dataclass, field, replace
from typing import Any

from comparison import MARKET_SQL, merge_order, unique_reviews, withheld
from transform import source_revision

PROVIDERS = ("off",)
OPEN_STATES = ("staging", "validated")
# A release's scope (0130 catalog_releases.scope): only a complete release retires.
COMPLETE, INCREMENTAL = "complete", "incremental"
SCOPES = (COMPLETE, INCREMENTAL)
NO_RETIREMENT = "incremental: only a complete release retires"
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
               "revision", "modifications", "package_quantity", "package_unit", "variant", "changes", "change_market")
# The comparison's classes a staged row can have (0130 catalog_release_rows.compared) and the merge outcome each one
# predicts. A held-back row is never staged: it is carried (seen, not merged).
STAGED_CLASSES = {"added": "inserted", "updated": "updated", "unchanged": "unchanged"}
# The tally key of the accepted rows a release run neither staged nor carried (the same code twice: the first wins).
RELEASE_DUPLICATES = "release_duplicates"
# The stored comparison keeps at most this many new private-label keys (the count stays exact).
STORED_LABEL_KEYS = 200
RELEASE_SELECT = """SELECT id, provider, market, revision, input_sha256, dataset_version, state, rows_read,
    batches_done, staged_rows, read_digest, tally, lease_id, coalesce(lease_until > now(), false), lease_until, reason,
    lease_holder, comparison, scope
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
    scope: str = COMPLETE

    def matches(self, release: Release) -> bool:
        return (release.key.revision, release.key.input_sha256, release.key.dataset_version, release.key.scope) == (
            self.revision, self.input_sha256, self.dataset_version, self.scope)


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
    comparison: dict | None = None


def release_from(row: tuple) -> Release:
    (release_id, provider, market, revision, input_sha256, version, state, rows_read, batches_done, staged_rows,
     read_digest, tally, lease, lease_live, lease_until, reason, holder, comparison, scope) = row
    return Release(release_id, ReleaseKey(provider, market, revision, input_sha256, version, scope), state, rows_read,
                   batches_done, staged_rows, read_digest, tally or {}, lease, bool(lease_live), lease_until, reason,
                   holder, comparison)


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
        return self.split(batch)[1]

    def split(self, batch: list[dict]) -> tuple[list[dict], list[dict]]:
        """(the part a predecessor staged, the part this run stages). A resumed run still compares the skipped part
        (the catalog has not changed: staging never touches it), so its comparison covers every row."""
        start = 0
        if self.rows < self.skip:
            start = min(self.skip - self.rows, len(batch))
            self._add(batch[:start])
            if self.rows == self.skip and self.digest() != self.expected:
                raise ReleaseRefused(f"the source differs from the staged one after {self.skip} rows (another file "
                                     "or order); refusing to resume: pass --new-release to start over")
        rest = batch[start:]
        self._add(rest)
        return batch[:start], rest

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


def check_release(state: dict, staged_rows: int, max_review_share: float, carried_rows: int = 0) -> str | None:
    """Why a completely staged release is not valid, or None. Every accepted row must be staged (a release run with
    the comparison: staged or carried, but for the codes it read twice), at least one row must be accepted, and the
    review share must stay at or below the threshold."""
    outcomes = state.get("outcomes", {})
    accepted = outcomes.get("accepted", 0)
    if accepted == 0:
        return "no accepted row"
    if RELEASE_DUPLICATES in outcomes:
        expected = accepted - outcomes[RELEASE_DUPLICATES]
        if staged_rows + carried_rows != expected:
            return (f"{staged_rows} rows staged and {carried_rows} carried for {accepted} accepted "
                    f"({outcomes[RELEASE_DUPLICATES]} read twice)")
    elif staged_rows + carried_rows != accepted:
        return f"{staged_rows} rows staged for {accepted} accepted"
    share = review_share(state)
    if share > max_review_share:
        return f"review share {share:.3f} is above {max_review_share}"
    return None


@dataclass
class BatchPlan:
    """What a release run does with one batch after the comparison: `staged` (food, class, changed parts) goes into
    catalog_release_rows, `carried` (food, class) only into catalog_release_seen, `duplicates` codes read before."""

    staged: list = field(default_factory=list)
    carried: list = field(default_factory=list)
    duplicates: int = 0


def plan_batch(foods: list, known: set[str], items: Mapping) -> BatchPlan:
    """Split one batch by its comparison (`items`: comparison.Comparer.items after `add`; `known`: the codes compared
    before this batch). The candidate per code is the merge's (comparison.merge_order); a code compared in an earlier
    batch is a duplicate (the comparer keeps the first). Staged: `added` and `updated` that the comparison lets
    through, and `unchanged` with a provenance backfill (the merge writes its revision, attribution and
    modifications). Carried: every other `unchanged`, and what the comparison holds back (a change waiting for
    review, a released reject, a stale revision, an occupied ID): seen, so the retirement keeps it, never merged."""
    plan = BatchPlan()
    fresh = [food for food in merge_order(foods) if food.external_id not in known]
    plan.duplicates = len(foods) - len(fresh)
    for food in fresh:
        item = items[food.external_id]
        if not withheld(item) and item.klass in ("added", "updated"):
            plan.staged.append((food, item.klass, tuple(item.parts) if item.klass == "updated" else ()))
        elif item.klass == "unchanged" and "provenance_backfill" in item.reasons:
            plan.staged.append((food, "unchanged", ()))
        else:
            plan.carried.append((food, item.klass))
    return plan


def split_carried(carried: list, resolved: Mapping) -> tuple[list, list]:
    """The carried foods against the catalog: `resolved[code]` is (the catalog's checksum or None, the release whose
    staged row holds that content or None). An `unchanged` food with no staged content anywhere is staged instead
    (its content is the catalog's, so a later rollback to this release can restore it). Returns (staged as
    (food, class, parts), seen as (code, checksum, from_release))."""
    staged, seen = [], []
    for food, klass in carried:
        checksum, source = resolved.get(food.external_id, (None, None))
        if klass == "unchanged" and source is None:
            staged.append((food, "unchanged", ()))
        else:
            seen.append((food.external_id, checksum, source))
    return staged, seen


def stored_comparison(summary: dict) -> dict:
    """The comparison summary as the release keeps it (0130 caps it at 64 KB): the private-label keys capped."""
    keys = summary.get("new_private_label_keys", [])
    return {**summary, "new_private_label_keys": keys[:STORED_LABEL_KEYS]} if len(keys) > STORED_LABEL_KEYS else summary


def pre_promote_drift(comparison: dict, active_foods: int, carried_changed: int, unclassified: int,
                      staged_drift: Mapping[str, int] | None = None) -> str | None:
    """Before the merge: every staged row has its class and that class still holds against the live catalog
    (`staged_drift`: predicted class -> rows whose class is another one now), the market's active foods are the ones
    the comparison counted, and no carried code's catalog checksum moved since staging. Else why not."""
    if unclassified:
        return f"{unclassified} staged rows have no comparison class"
    drifted = {klass: count for klass, count in sorted((staged_drift or {}).items()) if count}
    if drifted:
        listed = ", ".join(f"{count} {klass}" for klass, count in drifted.items())
        return f"staged rows no longer have the class the comparison gave them ({listed})"
    predicted = (comparison.get("retirement") or {}).get("active_foods")
    if predicted is not None and predicted != active_foods:
        return f"the market has {active_foods} active foods, the comparison counted {predicted}"
    if carried_changed:
        return f"{carried_changed} foods the release carries unchanged changed in the catalog since staging"
    return None


def merge_drift(compared: Mapping[str, int], merged: Mapping[str, int]) -> str | None:
    """After the merge (same transaction): its outcomes are exactly what the staged rows' classes predicted."""
    expected = {outcome: compared.get(klass, 0) for klass, outcome in STAGED_CLASSES.items()}
    expected["conflict"] = 0
    actual = {outcome: merged.get(outcome, 0) for outcome in expected}
    if actual != expected:
        return f"the merge gave {actual}, the comparison predicted {expected}"
    return None


def retire_drift(comparison: dict, unseen_foods: int) -> str | None:
    """After the retirement: it took no more foods out of the market than the comparison showed."""
    predicted = (comparison.get("retirement") or {}).get("unseen_foods")
    if predicted is not None and unseen_foods > predicted:
        return f"the retirement takes {unseen_foods} foods out of the market, the comparison showed {predicted}"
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
    if key.scope not in SCOPES:
        raise ReleaseRefused(f"a release is {' or '.join(SCOPES)}, not {key.scope!r}")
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
                # The same identity resumes (or waits, validated, for its promote); --new-release on a validated one
                # stages it again from scratch (a refused promote's way forward: a fresh comparison, refuse_drift).
                if key.matches(current) and not (new_release and current.state == "validated"):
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
                                  "AND scope=%s ORDER BY created_at DESC LIMIT 1",
                          (key.provider, key.market, key.revision, key.input_sha256, key.dataset_version, key.scope))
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
                f"scope, lease_id, lease_until, lease_holder) VALUES (%s, %s, %s, %s, %s, %s, %s, %s, {_lease_sql()}, %s)",
                (release_id, key.provider, key.market, key.revision, key.input_sha256, key.dataset_version, key.scope,
                 lease, holder))
            return "new", Release(release_id, key, "staging", tally={}, lease=lease, lease_live=True,
                                  lease_holder=holder)
    except psycopg.errors.UniqueViolation:
        raise ReleaseLocked(f"another run opened a release for {scope} at the same time (the release lock)") from None


def open_release_of(conn, provider: str, market: str) -> Release | None:
    """The open (staging or validated) release of a (provider, market), or None. Read-only."""
    with conn.transaction(), conn.cursor() as cursor:
        return _fetch(cursor, "provider=%s AND market=%s AND state IN ('staging','validated')", (provider, market))


def written_counts(conn, release_id: uuid.UUID) -> dict:
    """What a release holds: staged rows by their comparison class, and its carried codes. Counts only."""
    with conn.transaction(), conn.cursor() as cursor:
        cursor.execute("SELECT coalesce(compared, 'none'), count(*) FROM nutrition.catalog_release_rows "
                       "WHERE release_id=%s GROUP BY 1", (release_id,))
        staged = {klass: int(count) for klass, count in cursor.fetchall()}
        cursor.execute("SELECT count(*) FROM nutrition.catalog_release_seen WHERE release_id=%s", (release_id,))
        carried = int(cursor.fetchone()[0])
    return {"staged": sum(staged.values()), "staged_by_class": dict(sorted(staged.items())), "carried": carried}


def _abandon(cursor, release_id: uuid.UUID, reason: str) -> None:
    cursor.execute("""UPDATE nutrition.catalog_releases SET state='failed', reason=left(%s, 500), lease_id=NULL,
        lease_until=NULL, lease_holder=NULL, rows_purged_at=now(), updated_at=now() WHERE id=%s""", (reason, release_id))
    for table in RELEASE_CHILD_TABLES:
        cursor.execute(f"DELETE FROM nutrition.{table} WHERE release_id=%s", (release_id,))


# The staged children of a release, purged together (constants: no table name ever comes from input).
RELEASE_CHILD_TABLES = ("catalog_release_rows", "catalog_release_reviews", "catalog_release_rejected",
                        "catalog_release_seen")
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
_STAGED_COLUMNS = ", ".join(("release_id", "batch_no") + ROW_COLUMNS + ("compared",))
STAGE_ROWS_COPY_SQL = f"COPY etl_release_batch ({_STAGED_COLUMNS}) FROM STDIN"
STAGE_ROWS_SQL = (f"INSERT INTO nutrition.catalog_release_rows ({_STAGED_COLUMNS}) "
                  f"SELECT {_STAGED_COLUMNS} FROM etl_release_batch")
# One row per (release, product, reason), the newest fields winning as in the review queue: a batch is deduplicated
# first (comparison.unique_reviews: one upsert cannot touch a row twice), a later batch's row replaces an earlier one.
STAGE_REVIEWS_SQL = """
INSERT INTO nutrition.catalog_release_reviews (release_id, external_id, reason, fields)
SELECT %(id)s, r.external_id, r.reason, r.fields
FROM jsonb_to_recordset(%(items)s) r(external_id text, reason text, fields jsonb)
ON CONFLICT (release_id, external_id, reason) DO UPDATE SET fields = excluded.fields
"""
STAGE_REJECTED_SQL = """
INSERT INTO nutrition.catalog_release_rejected (release_id, external_id)
SELECT %(id)s, u.code FROM unnest(%(codes)s::text[]) AS u(code)
ON CONFLICT DO NOTHING
"""
# The carried codes of a batch: the catalog's checksum and the release whose staged row holds that content, looked
# up through the active release (its own staged row, or the row its carried code refers to: never a chain).
ACTIVE_RELEASE_SQL = "SELECT id FROM nutrition.catalog_releases WHERE provider=%s AND market=%s AND state='active'"


def _content_ref(code: str, checksum: str) -> str:
    """The release (`ref.release_id`) whose staged row holds this code with this checksum, through the active release
    %(base)s: its own staged row, or the row its carried code refers to. Column expressions only, never input."""
    return f"""LEFT JOIN LATERAL (
    (SELECT r.release_id FROM nutrition.catalog_release_rows r
     WHERE r.release_id = %(base)s::uuid AND r.external_id = {code} AND r.checksum = {checksum} LIMIT 1)
    UNION ALL
    (SELECT x.from_release FROM nutrition.catalog_release_seen x
     WHERE x.release_id = %(base)s::uuid AND x.external_id = {code} AND x.checksum = {checksum}
       AND x.from_release IS NOT NULL)
    LIMIT 1
) ref(release_id) ON true"""


RESOLVE_SQL = f"""
SELECT u.external_id, s.checksum, ref.release_id
FROM unnest(%(ids)s::text[]) AS u(external_id)
LEFT JOIN nutrition.food_sources s ON s.provider = %(provider)s AND s.external_id = u.external_id
{_content_ref("u.external_id", "s.checksum")}
"""
# An incremental release, at its validation: the market's active OFF codes it did not read, carried with the
# catalog's checksum and content reference (the retirement scope, as comparison.MARKET_SQL reads it). Its seen set is
# then the market as its promote leaves it: a rollback to it retires exactly what a later release added.
KEEP_UNREAD_SQL = f"""
INSERT INTO nutrition.catalog_release_seen (release_id, external_id, checksum, from_release)
SELECT %(run)s, m.external_id, s.checksum, ref.release_id
FROM ({MARKET_SQL}) AS m(external_id, food_id)
JOIN nutrition.food_sources s ON s.provider = 'off' AND s.external_id = m.external_id
{_content_ref("m.external_id", "s.checksum")}
WHERE NOT EXISTS (SELECT FROM nutrition.catalog_release_rows r
                  WHERE r.release_id = %(run)s AND r.external_id = m.external_id)
ON CONFLICT DO NOTHING
"""
# Text arrays (hex checksums, release IDs as text): an array of only NULLs has no type to infer otherwise.
STAGE_SEEN_SQL = """
INSERT INTO nutrition.catalog_release_seen (release_id, external_id, checksum, from_release)
SELECT %(id)s, u.external_id, decode(u.checksum, 'hex'), u.from_release::uuid
FROM unnest(%(ids)s::text[], %(sums)s::text[], %(refs)s::text[]) AS u(external_id, checksum, from_release)
ON CONFLICT DO NOTHING
"""


def resolve_carried(cursor, key: ReleaseKey, codes: list[str]) -> dict[str, tuple[bytes | None, uuid.UUID | None]]:
    """code -> (the catalog's checksum, the release holding that content), in the batch's transaction."""
    if not codes:
        return {}
    cursor.execute(ACTIVE_RELEASE_SQL, (key.provider, key.market))
    active = cursor.fetchone()
    cursor.execute(RESOLVE_SQL, {"ids": codes, "provider": key.provider, "base": active[0] if active else None})
    return {code: (bytes(checksum) if checksum is not None else None, source)
            for code, checksum, source in cursor.fetchall()}


def stage_batch(conn, release: Release, lease: uuid.UUID, batch_no: int, foods: list, reviews: list,
                cursor_state: ReadCursor, tally: dict, rejected: list[str] = (), *,
                plan: BatchPlan | None = None) -> tuple[int, int]:
    """One batch into the release, checked as it lands, with the run's progress, in one transaction: the accepted
    foods, the review rows and the codes read but rejected. With a `plan` (a release run with the comparison) the
    foods are the plan's: its staged ones with their class and parts, and its carried ones as seen codes (an
    unchanged one without staged content anywhere is staged after all, split_carried); `foods` is then ignored.
    A check that fails (a CHECK of 0130, a value the column type refuses, or a row outside the release's provider,
    market or dataset version) raises BatchInvalid and nothing of the batch stays; the caller fails the release.
    Returns (rows staged, codes carried)."""
    import psycopg
    from psycopg.types.json import Jsonb

    from import_pg import staging_row

    key = release.key
    try:
        with conn.transaction(), conn.cursor() as cursor:
            if plan is None:
                rows, seen = [(food, None, None) for food in foods], []
            else:
                outside = sum(1 for food, _ in plan.carried if key.market not in food.markets)
                if outside:  # as VALIDATE_BATCH_SQL for the staged rows
                    raise BatchInvalid(f"batch {batch_no}: {outside} carried rows outside the release's market")
                resolved = resolve_carried(cursor, key, [food.external_id for food, _ in plan.carried])
                restaged, seen = split_carried(plan.carried, resolved)
                rows = [(food, klass, list(parts) or None) for food, klass, parts in plan.staged + restaged]
            cursor.execute(
                f"""UPDATE nutrition.catalog_releases SET batches_done=batches_done+1, rows_read=%s, read_digest=%s,
                    staged_rows=staged_rows+%s, tally=%s, lease_until={_lease_sql()}, updated_at=now()
                    WHERE id=%s AND state='staging' AND lease_id=%s AND batches_done=%s""",
                (cursor_state.rows, cursor_state.digest(), len(rows), Jsonb(tally), release.id, lease, batch_no))
            if cursor.rowcount != 1:
                raise ReleaseLocked(f"release {release.id} is no longer this run's (lease lost or state changed); "
                                    "stopping")
            if rows:
                cursor.execute(STAGE_ROWS_TABLE_SQL)
                with cursor.copy(STAGE_ROWS_COPY_SQL) as copy:
                    for ordinal, (food, klass, parts) in enumerate(rows):
                        copy.write_row((release.id, batch_no, *staging_row(food, ordinal, parts, key.market), klass))
                cursor.execute(STAGE_ROWS_SQL)
                cursor.execute(VALIDATE_BATCH_SQL, {"id": release.id, "batch": batch_no, "provider": key.provider,
                                                    "market": key.market, "version": key.dataset_version})
                outside = cursor.fetchone()[0]
                if outside:
                    raise BatchInvalid(f"batch {batch_no}: {outside} rows outside the release's provider, market or "
                                       "dataset version")
            if reviews:
                payload = [{"external_id": external_id, "reason": reason, "fields": fields}
                           for external_id, reason, fields in unique_reviews(reviews)]
                cursor.execute(STAGE_REVIEWS_SQL, {"id": release.id, "items": Jsonb(payload)})
            if rejected:
                cursor.execute(STAGE_REJECTED_SQL, {"id": release.id, "codes": list(rejected)})
            if seen:
                cursor.execute(STAGE_SEEN_SQL, {
                    "id": release.id, "ids": [code for code, _, _ in seen],
                    "sums": [checksum.hex() if checksum is not None else None for _, checksum, _ in seen],
                    "refs": [str(source) if source is not None else None for _, _, source in seen]})
    except (psycopg.errors.IntegrityError, psycopg.errors.DataError) as error:
        # A CHECK or NOT NULL (IntegrityError) or a value its type refuses (DataError: too long, out of range, bad
        # JSON). Either is the batch's fault: retrying the same rows fails the same way, so the release fails.
        raise BatchInvalid(f"batch {batch_no} failed a check ({error.diag.constraint_name or error.sqlstate})") from None
    return len(rows), len(seen)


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


def validate_release(conn, release: Release, lease: uuid.UUID, max_review_share: float,
                     comparison: dict | None = None) -> tuple[str | None, dict]:
    """After the last batch: count the staged rows and the carried codes and check the release (check_release).
    Valid: `validated`, with the comparison's summary (when given) stored for the owner and for the promote's checks.
    An incremental release then keeps the market's active codes it did not read (KEEP_UNREAD_SQL), and its stored
    comparison records the market's active foods (the promote checks them) and that nothing is retired.
    Returns the reason it is not valid (the caller fails it) and the stored tally."""
    from psycopg.types.json import Jsonb

    key = release.key
    with conn.transaction(), conn.cursor() as cursor:
        cursor.execute("""SELECT r.tally, (SELECT count(*) FROM nutrition.catalog_release_rows x WHERE x.release_id=r.id),
            (SELECT count(*) FROM nutrition.catalog_release_seen x WHERE x.release_id=r.id)
            FROM nutrition.catalog_releases r WHERE r.id=%s AND r.state='staging' AND r.lease_id=%s FOR UPDATE""",
                       (release.id, lease))
        row = cursor.fetchone()
        if row is None:
            raise ReleaseLocked(f"release {release.id} is no longer this run's (lease lost or state changed); stopping")
        tally, staged, carried = row
        reason = check_release(tally, staged, max_review_share, carried)
        if reason is None:
            stored = stored_comparison(comparison) if comparison is not None else None
            if key.scope == INCREMENTAL:
                params = {"run": release.id, "provider": key.provider, "market": key.market}
                cursor.execute(ACTIVE_RELEASE_SQL, (key.provider, key.market))
                active = cursor.fetchone()
                cursor.execute(KEEP_UNREAD_SQL, {**params, "base": active[0] if active else None})
                kept = cursor.rowcount
                cursor.execute(ACTIVE_FOODS_SQL, params)
                active_foods = int(cursor.fetchone()[0])
                if stored is not None:
                    stored = {**stored, "retirement": {"skipped": NO_RETIREMENT, "active_foods": active_foods,
                                                       "kept_unread": kept}}
            cursor.execute("""UPDATE nutrition.catalog_releases SET state='validated', validated_at=now(),
                comparison=%s, updated_at=now() WHERE id=%s""",
                           (Jsonb(stored) if stored is not None else None, release.id))
        return reason, tally


# A promote merges the release's staged rows only (what the comparison found changed). A rollback merges the target's
# complete content: its staged rows plus the rows its carried codes refer to (their older dates are no conflict in
# rollback mode), without the change parts (food_changes records a rollback's update as `other`).
PROMOTE_ROWS_SQL = f"""
INSERT INTO etl_batch
SELECT (row_number() OVER (ORDER BY batch_no, ordinal) - 1)::integer, {", ".join(ROW_COLUMNS[1:])}
FROM nutrition.catalog_release_rows WHERE release_id=%(run)s
"""
_ROLLBACK_COLUMNS = ", ".join("NULL::text[]" if column == "changes" else f"x.{column}" for column in ROW_COLUMNS[1:])
ROLLBACK_ROWS_SQL = f"""
INSERT INTO etl_batch
SELECT (row_number() OVER (ORDER BY x.part, x.batch_no, x.ordinal, x.release_id) - 1)::integer, {_ROLLBACK_COLUMNS}
FROM (
    SELECT 0 AS part, r.* FROM nutrition.catalog_release_rows r WHERE r.release_id=%(run)s
    UNION ALL
    SELECT 1 AS part, r.* FROM nutrition.catalog_release_seen s
    JOIN nutrition.catalog_release_rows r
      ON r.release_id = s.from_release AND r.external_id = s.external_id AND r.checksum = s.checksum
    WHERE s.release_id=%(run)s
) x
"""
# Seen: the staged rows in the market and every carried code (unchanged or held back: on sale, never rewritten).
# `seen_run` is the release when the promote retires (a complete release, every rollback), NULL otherwise (an
# incremental promote: the codes get a market an earlier retirement took back, and no seen rows are recorded).
MARK_SEEN_SQL = """
SELECT nutrition.etl_mark_seen(%(seen_run)s::uuid, %(provider)s, %(market)s, ARRAY(
    SELECT external_id FROM nutrition.catalog_release_rows WHERE release_id=%(run)s AND %(market)s = ANY(markets)
    UNION
    SELECT external_id FROM nutrition.catalog_release_seen WHERE release_id=%(run)s))
"""
# The prediction checks' reads (in the promote's transaction, under the import lock).
ACTIVE_FOODS_SQL = f"SELECT count(DISTINCT m.food_id) FROM ({MARKET_SQL}) AS m(external_id, food_id)"
CARRIED_CHANGED_SQL = """
SELECT count(*) FROM nutrition.catalog_release_seen x
LEFT JOIN nutrition.food_sources s ON s.provider = %(provider)s AND s.external_id = x.external_id
WHERE x.release_id = %(run)s AND s.checksum IS DISTINCT FROM x.checksum
"""
COMPARED_SQL = "SELECT compared, count(*) FROM nutrition.catalog_release_rows WHERE release_id=%(run)s GROUP BY compared"
# The staged rows whose class the live catalog no longer gives (per predicted class): `added` needs no source row,
# `unchanged` the staged checksum, `updated` another checksum. (provider, external_id) is unique in food_sources.
STAGED_DRIFT_SQL = """
SELECT r.compared, count(*) FROM nutrition.catalog_release_rows r
LEFT JOIN nutrition.food_sources s ON s.provider = r.provider AND s.external_id = r.external_id
WHERE r.release_id = %(run)s AND r.compared IS NOT NULL
  AND r.compared <> CASE WHEN s.id IS NULL THEN 'added' WHEN s.checksum = r.checksum THEN 'unchanged'
                         ELSE 'updated' END
GROUP BY r.compared
"""
# After a promote or rollback: the release's codes whose content (a staged row, or the row a carried code refers to)
# is not what the catalog holds now. 0 after a rollback: the target's content is back.
VERIFY_SQL = """
WITH content AS (
    SELECT r.external_id, r.checksum FROM nutrition.catalog_release_rows r WHERE r.release_id = %(run)s
    UNION ALL
    SELECT s.external_id, s.checksum FROM nutrition.catalog_release_seen s
    WHERE s.release_id = %(run)s AND s.from_release IS NOT NULL
)
SELECT count(*), count(*) FILTER (WHERE NOT matched) FROM (
    SELECT c.external_id, coalesce(bool_or(f.checksum = c.checksum), false) AS matched
    FROM content c LEFT JOIN nutrition.food_sources f ON f.provider = %(provider)s AND f.external_id = c.external_id
    GROUP BY c.external_id) codes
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
# The staged rows of purged releases (now, or earlier and kept until here), except a row a kept release's carried
# code still refers to: the content of a release that carried it unchanged.
PURGE_ROWS_SQL = """
DELETE FROM nutrition.catalog_release_rows r
USING nutrition.catalog_releases c
WHERE c.id = r.release_id AND c.provider = %(provider)s AND c.market = %(market)s
  AND (c.rows_purged_at IS NOT NULL OR c.id = ANY(%(purged)s::uuid[]))
  AND NOT EXISTS (SELECT FROM nutrition.catalog_release_seen s JOIN nutrition.catalog_releases k ON k.id = s.release_id
                  WHERE s.from_release = r.release_id AND s.external_id = r.external_id
                    AND k.rows_purged_at IS NULL AND NOT (k.id = ANY(%(purged)s::uuid[])))
"""


RESTAGE = "stage it again (--write --stage-only --new-release with the same revision and input)"


def refuse_drift(release_id: uuid.UUID, reason: str | None) -> None:
    if reason is not None:
        raise ReleaseRefused(f"the catalog changed since release {release_id} was staged in a way its comparison did "
                             f"not predict: {reason}; nothing promoted. Read --status and the comparison, then "
                             f"{RESTAGE}")


def require_comparison(release_id: uuid.UUID, comparison: dict | None) -> None:
    """A promote checks the catalog against the release's stored comparison; a release without one (staged before
    the comparison was stored, or by hand) has nothing to check against, so it is never promoted as it is."""
    if comparison is None:
        raise ReleaseRefused(f"release {release_id} has no stored comparison, so its promote cannot check that the "
                             f"catalog is still the one it was staged against; nothing promoted. Restage: {RESTAGE}, "
                             "read the new comparison, then promote that one")


def rollback_drift(merged: Mapping[str, int], verify: Mapping[str, int]) -> str | None:
    """A rollback, before its commit: the merge took every row of the target (no conflict), and the catalog holds the
    target's content for every code it has (VERIFY_SQL's `differ` is 0). Else why not."""
    if conflicts := merged.get("conflict", 0):
        return f"the merge left {conflicts} rows as conflicts"
    if differ := verify.get("differ", 0):
        return f"{differ} of the target's {verify.get('codes', 0)} codes hold other content after the merge"
    return None


def refuse_rollback(release_id: uuid.UUID, reason: str | None) -> None:
    if reason is not None:
        raise ReleaseRefused(f"the rollback to release {release_id} would not restore its content: {reason}; nothing "
                             "rolled back. Read --status and the target's counts before anything else (OPERATIONS.md, "
                             "Nutrition catalog, Rollback)")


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
            backup_ref: str | None = None, progress=None) -> dict:
    """Make a validated release the catalog, in ONE transaction (see the module doc). A promotion of the release that
    is already active changes nothing and says so (`unchanged`): a repeated promote, or a replay, promotes once. A
    release without a stored comparison is refused (require_comparison). A refusal of the retirement (the share
    guard) or of a prediction check rolls everything back and leaves the release as it was. The first promotion of a
    (provider, market) needs `backup_ref`, the way back that no earlier release offers. `progress`, when given, is
    called with each step's name as the step finishes (counts and timing only, never row data)."""
    return _promote(conn, release_id, lease, max_retire_share, backup_ref=backup_ref, progress=progress)


def _rollback_target(cursor, provider: str, market: str) -> tuple[Release, Release]:
    """(the active release, the one a rollback promotes again), read under the promote's import lock: refused while a
    run holds an open release of the market (its promotion would undo the rollback) and when there is nothing to go
    back to."""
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
    return active, target


def _promote(conn, release_id: uuid.UUID | None, lease: uuid.UUID | None, max_retire_share: float, *,
             rollback_of: tuple[str, str] | None = None, backup_ref: str | None = None, progress=None) -> dict:
    """promote(), or with `rollback_of` (provider, market) the rollback: its target is chosen (and the market checked
    for a running release) in the same transaction, under the same lock, as the promotion that makes it active."""
    step = progress or (lambda _name: None)
    if max_retire_share is None or not 0 <= max_retire_share <= RETIRE_SHARE_CAP:
        raise ReleaseRefused(f"the retire share is from 0 to {RETIRE_SHARE_CAP} (the database caps it there too)")
    check_backup_ref(backup_ref)

    import psycopg
    from psycopg.types.json import Jsonb

    from import_pg import IMPORT_LOCK, MERGE_SQL, STAGING_SQL

    rollback = rollback_of is not None
    expected = "superseded" if rollback else "validated"
    back = {}
    try:
        with conn.transaction(), conn.cursor() as cursor:
            cursor.execute("SELECT pg_advisory_xact_lock(%s::bigint)", (IMPORT_LOCK,))
            if rollback:
                active, target = _rollback_target(cursor, *rollback_of)
                release_id = target.id
                back = {"revision": target.key.revision, "input_sha256": target.key.input_sha256,
                        "from_release": str(active.id), "from_revision": active.key.revision}
            cursor.execute("""SELECT provider, market, state, dataset_version, rows_purged_at IS NOT NULL, lease_id,
                coalesce(lease_until > now(), false), comparison, scope
                FROM nutrition.catalog_releases WHERE id=%s FOR UPDATE""", (release_id,))
            row = cursor.fetchone()
            if row is None:
                raise ReleaseRefused(f"no release {release_id}")
            provider, market, state, version, purged, lease_owner, held, comparison, scope = row
            # A complete release retires what it did not read; so does every rollback (against the target's seen
            # set, which an incremental target completes at its validation). An incremental promote never does.
            retires = rollback or scope == COMPLETE
            if state == "active":
                return {"outcome": "unchanged", "release_id": str(release_id), "state": "active"}
            if state != expected:
                raise ReleaseRefused(f"release {release_id} is {state}, not {expected}: nothing promoted")
            if purged:
                raise ReleaseRefused(f"release {release_id} no longer has its staged rows: nothing promoted")
            if held and lease_owner != lease:
                raise ReleaseLocked(f"release {release_id} is held by another run (the release lock)")
            params = {"run": release_id, "provider": provider, "market": market,
                      "seen_run": release_id if retires else None}
            first = False
            if not rollback:  # a rollback target was promoted before
                cursor.execute(FIRST_PROMOTION_SQL, params)
                first = bool(cursor.fetchone()[0])
                if first and backup_ref is None:
                    raise first_release_refusal(f"{provider}/{market}")
            # The prediction checks (every promote; never a rollback, the way back, which checks its own outcome
            # below): before the merge the catalog is the one the comparison read (each staged row's class, the
            # carried checksums, the market's active foods), after it the merge did what it predicted, after the
            # retirement no more foods left the market than it showed. A refusal rolls the whole promote back.
            check = not rollback
            if check:
                require_comparison(release_id, comparison)
            compared = {}
            if check:
                cursor.execute(COMPARED_SQL, params)
                compared = {klass: int(count) for klass, count in cursor.fetchall()}
                cursor.execute(STAGED_DRIFT_SQL, params)
                staged_drift = {klass: int(count) for klass, count in cursor.fetchall()}
                cursor.execute(ACTIVE_FOODS_SQL, params)
                active_foods = int(cursor.fetchone()[0])
                cursor.execute(CARRIED_CHANGED_SQL, params)
                carried_changed = int(cursor.fetchone()[0])
                refuse_drift(release_id, pre_promote_drift(comparison, active_foods, carried_changed,
                                                           compared.pop(None, 0), staged_drift))
            if rollback:
                cursor.execute("SELECT set_config('ryft.etl_rollback', 'on', true)")
            cursor.execute(STAGING_SQL)
            cursor.execute(ROLLBACK_ROWS_SQL if rollback else PROMOTE_ROWS_SQL, params)
            cursor.execute(MERGE_SQL.read_text(), prepare=False)
            while cursor.nextset():
                pass
            merged = dict(cursor.fetchall())
            if check:
                refuse_drift(release_id, merge_drift(compared, merged))
            if rollback:
                # The rollback's own check, before anything else of it is written and long before its commit: no
                # row of the target stayed a conflict, and the catalog now holds the target's content.
                cursor.execute(VERIFY_SQL, params)
                codes, differ = cursor.fetchone()
                back["verify"] = {"codes": int(codes), "differ": int(differ)}
                refuse_rollback(release_id, rollback_drift(merged, back["verify"]))
            step("merge")
            cursor.execute(MARK_SEEN_SQL, params)
            restored = int(cursor.fetchone()[0])
            rejected = 0
            if retires:  # the rejected codes matter only to a retirement (their reason: `rejected`)
                cursor.execute(MARK_REJECTED_SQL, params)
                rejected = int(cursor.fetchone()[0])
            step("mark_seen_rejected")
            if retires:
                cursor.execute("SELECT * FROM nutrition.etl_retire_unseen(%s, %s, %s, %s)",
                               (release_id, provider, market, max_retire_share))
                names = [column.name for column in cursor.description]
                # active_foods, unseen_foods = rejected_foods + not_sold_foods, markets_removed, barcodes_removed,
                # foods_inactivated (0129), with the guard it ran under.
                retirement = {"max_share": max_retire_share, "share_of": "rejected + not_sold",
                              **dict(zip(names, cursor.fetchone(), strict=True))}
                if check:
                    refuse_drift(release_id, retire_drift(comparison, int(retirement.get("unseen_foods") or 0)))
            else:
                retirement = {"skipped": NO_RETIREMENT}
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
            for table in RELEASE_CHILD_TABLES:
                if table != "catalog_release_rows" and purged_ids:
                    cursor.execute(f"DELETE FROM nutrition.{table} WHERE release_id = ANY(%s)", (purged_ids,))
            cursor.execute(PURGE_ROWS_SQL, {**params, "purged": purged_ids})
            if purged_ids:
                cursor.execute("UPDATE nutrition.catalog_releases SET rows_purged_at=now(), updated_at=now() "
                               "WHERE id = ANY(%s)", (purged_ids,))
        step("committed")
    except psycopg.errors.InvalidParameterValue as refused:
        raise ReleaseRefused(f"retirement refused, nothing promoted: {refused.diag.message_primary or 'refused'}") from None
    return {"outcome": "rolled_back_to" if rollback else "promoted", "release_id": str(release_id), "state": "active",
            "superseded": str(previous[0]) if previous else None, "purged_releases": len(purged_ids), **counts, **back}


def rollback(conn, provider: str, market: str, max_retire_share: float, progress=None) -> dict:
    """Promote the newest superseded release that still has its rows again; the active one becomes rolled_back. One
    transaction under the import lock: the choice of the target, the refusal while a run holds an open release of
    the market (its promotion would undo the rollback), the merge, and its check (rollback_drift: no conflict, and
    `verify.differ` 0, else everything rolls back with an error). The kept release's rejected codes are recorded
    again, so its retirement reasons are its own. Before the first release has been superseded there is nothing to
    roll back to: the way back is the backup its promotion recorded."""
    return _promote(conn, None, None, max_retire_share, rollback_of=(provider, market), progress=progress)


def find_validated(conn, key: ReleaseKey) -> Release:
    """The validated release of exactly this identity (what the owner approves for `--promote`)."""
    with conn.transaction(), conn.cursor() as cursor:
        found = _fetch(cursor, "provider=%s AND market=%s AND state IN ('validated','active') AND revision=%s "
                               "AND input_sha256=%s AND dataset_version=%s AND scope=%s "
                               "ORDER BY created_at DESC LIMIT 1",
                       (key.provider, key.market, key.revision, key.input_sha256, key.dataset_version, key.scope))
    if found is None:
        raise ReleaseRefused(f"no validated {key.scope} release of {key.provider}/{key.market} at revision "
                             f"{key.revision} with input {key.input_sha256[:12]}: stage it first (--write --stage-only"
                             f"{', --incremental' if key.scope == INCREMENTAL else ''})")
    return found


def status(conn, provider: str, market: str, limit: int = 10) -> list[dict]:
    """The newest releases of a (provider, market), newest first. Catalog metadata only."""
    with conn.transaction(), conn.cursor() as cursor:
        cursor.execute("""SELECT id, state, revision, input_sha256, dataset_version, rows_read, batches_done,
            staged_rows, coalesce(lease_until > now(), false), reason, created_at, validated_at, promoted_at,
            superseded_at, rows_purged_at IS NOT NULL, counts, comparison,
            (SELECT count(*) FROM nutrition.catalog_release_seen s WHERE s.release_id = c.id), scope
            FROM nutrition.catalog_releases c WHERE provider=%s AND market=%s ORDER BY created_at DESC LIMIT %s""",
                       (provider, market, limit))
        keys = ("release_id", "state", "revision", "input_sha256", "dataset_version", "rows_read", "batches_done",
                "staged_rows", "lease_held", "reason", "created_at", "validated_at", "promoted_at", "superseded_at",
                "rows_purged", "counts", "comparison", "carried", "scope")
        return [{key: (str(value) if key == "release_id" or key.endswith("_at") and value is not None else value)
                 for key, value in zip(keys, row, strict=True)} for row in cursor.fetchall()]
