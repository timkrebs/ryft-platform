"""Catalog releases (D474, migration 0130), the ticket's simulations: a broken file is refused before any write, an
aborted import leaves the catalog unchanged and resumes to one promotion, the same release played in again is a
no-op, a failed check fails the release, a refused retirement promotes nothing, the way back (rollback), the lock,
the retention of staged rows and of the review queue, and the storage path through the CLI. Needs the requirements
(DuckDB, psycopg, httpx): CI's ETL step runs it, the PostgreSQL part with RYFT_ETL_TEST_DATABASE_URL (a disposable
migrated database). The market is CH (en:switzerland), which no other test populates."""

import hashlib
import io
import json
import os
import sys
import unittest
import uuid
from contextlib import redirect_stderr
from pathlib import Path
from tempfile import TemporaryDirectory
from unittest import mock

import duckdb
import httpx
import psycopg

import catalog_storage
import run_etl
from comparison import Comparer
from download import off_parquet_sha256
from identity import food_uuid
from import_pg import mark_seen
from off_market import AcceptedSplit
from release import (COMPLETE, INCREMENTAL, NO_RETIREMENT, BatchInvalid, ReadCursor, Release, ReleaseError,
                     ReleaseKey, ReleaseLocked, ReleaseRefused, fail_release, is_first_promotion, open_release, promote,
                     release_lease, restore_tally, rollback, stage_batch, status, validate_release, written_counts)
from run_etl import Tally, check_release_arguments, stage_market
from test_market import offline_env, random_ean, run_cli
from test_quality import off_row
from transform import off_food, off_version

MARKET = "CH"
TAG = "en:switzerland"
BAD = {"energy-kcal": 900, "proteins": 10, "carbohydrates": 10, "fat": 10}  # atwater_deviation: a review row


class Killed(Exception):
    """The run is killed between two batches."""


def killed(batches, after):
    for index, batch in enumerate(batches):
        if index == after:
            raise Killed
        yield batch


def key_for(pipeline="py-etl-test", scope=COMPLETE):
    revision = uuid.uuid4().hex + "0" * 8
    return ReleaseKey("off", MARKET, revision, hashlib.sha256(revision.encode()).hexdigest(),
                      off_version(pipeline, revision), scope)


def write_parquet(path: Path, products) -> Path:
    with duckdb.connect() as db:
        db.execute("""CREATE TABLE products (code VARCHAR, countries_tags VARCHAR[], categories_tags VARCHAR[],
            product_name STRUCT(lang VARCHAR, "text" VARCHAR)[], nutriments STRUCT(name VARCHAR, "100g" DOUBLE)[],
            nutrition_data_per VARCHAR, brands VARCHAR, lang VARCHAR, product_quantity_unit VARCHAR)""")
        for product in products:
            db.execute("INSERT INTO products VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
                       [product[name] for name in ("code", "countries_tags", "categories_tags", "product_name",
                                                   "nutriments", "nutrition_data_per", "brands", "lang",
                                                   "product_quantity_unit")])
        db.execute("COPY products TO ? (FORMAT PARQUET)", [str(path)])
    return path


class ArgumentTests(unittest.TestCase):
    def args(self, *argv):
        with mock.patch.object(sys, "argv", ["run_etl.py", *argv]):
            return run_etl.arguments()

    def test_refusals_before_anything_runs(self):
        revision = "a" * 40
        for argv, message in (
                (("--source", "off", "--market", "DE", "--off-revision", revision, "--write"), "pass --full"),
                (("--source", "off", "--market", "DE", "--off-revision", revision, "--full", "--write"),
                 "--input-sha256"),
                (("--status",), "need --market"),
                (("--promote", "--market", "DE"), "names the release it approves"),
                (("--rollback", "--market", "DE", "--write"), "run on their own"),
                (("--stage-only",), "belong to an OFF market write"),
                (("--source", "off", "--market", "DE", "--from-storage"), "reads one extract"),
                (("--source", "off", "--market", "DE", "--publish-extract"), "complete OFF market dry run"),
                (("--source", "off", "--market", "DE", "--full", "--publish-extract"), "storage is off"),
                (("--rollback", "--market", "DE", "--first-release-backup", "b1"), "belongs to a promotion"),
                (("--source", "off", "--market", "DE", "--off-revision", revision, "--full", "--write", "--stage-only",
                  "--input-sha256", "b" * 64, "--first-release-backup", "b1"), "belongs to a promotion"),
                (("--source", "off", "--market", "DE", "--full", "--first-release-backup", "b1"),
                 "belongs to a promotion"),
                (("--rollback", "--market", "DE", "--incremental"), "names an incremental release"),
                (("--status", "--market", "DE", "--incremental"), "names an incremental release"),
                (("--source", "off", "--market", "DE", "--full", "--incremental"), "belongs to an OFF market write")):
            with self.subTest(argv=argv), mock.patch.dict(os.environ, {"RYFT_ETL_STORAGE": "off"}), \
                    self.assertRaisesRegex(ValueError, message):
                check_release_arguments(self.args(*argv))
        check_release_arguments(self.args("--source", "off", "--market", "DE", "--off-revision", revision, "--full",
                                          "--write", "--input-sha256", "b" * 64))
        check_release_arguments(self.args("--source", "off", "--market", "DE", "--off-revision", revision, "--full",
                                          "--write", "--input-sha256", "b" * 64, "--first-release-backup", "b1"))
        check_release_arguments(self.args("--promote", "--market", "DE", "--off-revision", revision,
                                          "--input-sha256", "b" * 64, "--first-release-backup", "2026-12-28T21:00:00Z"))
        check_release_arguments(self.args("--rollback", "--market", "DE"))
        check_release_arguments(self.args("--source", "off", "--market", "DE", "--off-revision", revision, "--full",
                                          "--write", "--stage-only", "--incremental", "--input-sha256", "b" * 64))
        check_release_arguments(self.args("--promote", "--market", "DE", "--off-revision", revision,
                                          "--input-sha256", "b" * 64, "--incremental"))

    def test_the_share_flags(self):
        """The retire share stops at 0129's cap (0.5); the review share is a fraction of the rows (its default 0.7)."""
        self.assertEqual(self.args("--max-review-share", "0.7").max_review_share, 0.7)
        self.assertEqual(self.args().max_review_share, 0.7)
        self.assertEqual(self.args("--max-retire-share", "0.5").max_retire_share, 0.5)
        for argv in (("--max-review-share", "1.5"), ("--max-retire-share", "0.6"),
                     ("--first-release-backup", "has space")):
            with self.subTest(argv=argv), redirect_stderr(io.StringIO()), self.assertRaises(SystemExit):
                self.args(*argv)

    def test_storage_is_off_by_default_on_the_cli(self):
        env = {key: value for key, value in offline_env().items() if not key.startswith("RYFT_ETL_STORAGE")}
        code, lines, stderr = run_cli("--source", "off", "--market", "DE", "--from-storage", "--off-revision", "a" * 40,
                                      "--input-sha256", "b" * 64, env=env)
        self.assertEqual((code, lines), (1, []))
        self.assertIn("storage is off", stderr)


class BatchErrorTests(unittest.TestCase):
    """CB7: a batch the database refuses for a check or for a value its type does not take fails the release (it
    would fail the same way on every resume); no database needed for the mapping."""

    def test_a_check_or_a_data_error_is_batch_invalid(self):
        for error, code in ((psycopg.errors.NumericValueOutOfRange("numeric field overflow"), "22003"),
                            (psycopg.errors.StringDataRightTruncation("value too long"), "22001"),
                            (psycopg.errors.CheckViolation("check"), "23514")):
            with self.subTest(code=code):
                conn = mock.MagicMock()
                conn.cursor.return_value.__enter__.return_value.execute.side_effect = error
                release = Release(uuid.uuid4(), key_for(), "staging")
                with self.assertRaisesRegex(BatchInvalid, rf"batch 3 failed a check \({code}\)"):
                    stage_batch(conn, release, uuid.uuid4(), 3, [], [], ReadCursor(), {})

    def test_another_database_error_is_not_batch_invalid(self):
        conn = mock.MagicMock()
        conn.cursor.return_value.__enter__.return_value.execute.side_effect = psycopg.errors.QueryCanceled("timeout")
        with self.assertRaises(psycopg.errors.QueryCanceled):  # transient: the rerun resumes, the release stays
            stage_batch(conn, Release(uuid.uuid4(), key_for(), "staging"), uuid.uuid4(), 0, [], [], ReadCursor(), {})

    def test_a_batch_stages_one_review_per_product_and_reason_the_last_fields_win(self):
        """CR11: as the batch path (import_pg.write_reviews), never the first one read."""
        conn = mock.MagicMock()
        cursor = conn.cursor.return_value.__enter__.return_value
        cursor.rowcount = 1
        reviews = [("1", "atwater_deviation", {"name": "erste"}), ("2", "atwater_deviation", {"name": "andere"}),
                   ("1", "atwater_deviation", {"name": "letzte"})]
        stage_batch(conn, Release(uuid.uuid4(), key_for(), "staging"), uuid.uuid4(), 0, [], reviews, ReadCursor(), {})
        (params,) = [call.args[1] for call in cursor.execute.call_args_list
                     if "catalog_release_reviews" in call.args[0]]
        self.assertEqual(params["items"].obj, [{"external_id": "1", "reason": "atwater_deviation",
                                                "fields": {"name": "letzte"}},
                                               {"external_id": "2", "reason": "atwater_deviation",
                                                "fields": {"name": "andere"}}])


def release_row(state: str, *, lease_live: bool = False) -> tuple:
    """A catalog_releases row as RELEASE_SELECT reads it."""
    revision = uuid.uuid4().hex + "0" * 8
    return (uuid.uuid4(), "off", MARKET, revision, "a" * 64, off_version("py-etl-test", revision), state, 0, 0, 0, "",
            {}, uuid.uuid4() if lease_live else None, lease_live, None, None, None, {"counts": {}}, COMPLETE)


class RollbackTransactionTests(unittest.TestCase):
    """CR4, CR7: a rollback's choice of target, its busy check, its merge and the merge's checks are one transaction
    under the import lock; a conflict or content it did not restore rolls it back before anything else is written.
    No database: the statements are recorded (the PostgreSQL proof is in ReleasePostgresTests)."""

    def refused_rollback(self, fetched, merged=()):
        """rollback() on a recording connection, which must refuse: (the error, the statements, transactions)."""
        conn = mock.MagicMock()
        cursor = conn.cursor.return_value.__enter__.return_value
        executed = []
        cursor.execute.side_effect = lambda statement, *args, **kwargs: executed.append(statement)
        cursor.fetchone.side_effect = fetched
        cursor.fetchall.return_value = list(merged)
        cursor.nextset.return_value = False
        with self.assertRaises(ReleaseError) as raised:
            rollback(conn, "off", MARKET, 0.5)
        return raised.exception, executed, conn.transaction.call_count

    def test_the_busy_check_runs_under_the_promote_lock(self):
        error, executed, transactions = self.refused_rollback([release_row("staging", lease_live=True)])
        self.assertIsInstance(error, ReleaseLocked)
        self.assertIn("roll back after it ends", str(error))
        self.assertEqual(transactions, 1)  # no transaction of its own between the check and the promote
        self.assertEqual(len(executed), 2)
        self.assertIn("pg_advisory_xact_lock", executed[0])  # the lock first, then the check
        self.assertIn("state IN ('staging','validated') AND lease_until > now()", executed[1])

    def test_a_conflict_or_unrestored_content_rolls_the_rollback_back(self):
        target = ("off", MARKET, "superseded", "v", False, None, False, {"counts": {}}, COMPLETE)
        for merged, verify, expected in (
                ([("updated", 1), ("conflict", 1), ("duplicates", 0)], (3, 0), "the merge left 1 rows as conflicts"),
                ([("updated", 1), ("unchanged", 2), ("duplicates", 0)], (3, 1),
                 "1 of the target's 3 codes hold other content")):
            with self.subTest(expected=expected):
                error, executed, transactions = self.refused_rollback(
                    [None, release_row("active"), release_row("superseded"), target, verify], merged)
                self.assertIsInstance(error, ReleaseRefused)
                self.assertRegex(str(error), f"would not restore its content: {expected}.*nothing rolled back")
                self.assertEqual(transactions, 1)
                self.assertIn("pg_advisory_xact_lock", executed[0])
                self.assertTrue(any("INSERT INTO etl_batch" in statement for statement in executed))  # merged here
                self.assertIn("count(*) FILTER (WHERE NOT matched)", executed[-1])  # VERIFY_SQL, then the refusal
                # The calls themselves: merge_catalog.sql names etl_retire_unseen in a comment.
                self.assertFalse([statement for statement in executed
                                  if "nutrition.etl_retire_unseen(" in statement
                                  or "UPDATE nutrition.catalog_releases SET state=" in statement])


class ProgressTests(unittest.TestCase):
    """RB4: a staging run reports every PROGRESS_BATCHES batches and once at the end, counts and elapsed only."""

    def test_a_line_every_n_batches_and_at_the_end(self):
        lines = []
        release = Release(uuid.uuid4(), key_for(), "staging")
        batches = [[{"code": str(index)}] for index in range(run_etl.PROGRESS_BATCHES * 2 + 3)]
        with mock.patch.object(run_etl, "stage_batch", return_value=(0, 0)) as staged, \
                mock.patch.object(run_etl, "off_food", side_effect=run_etl.Skip):
            written = stage_market(None, release, uuid.uuid4(), iter(batches), "v", Tally(),
                                   report=lambda **f: lines.append(f))
        self.assertEqual(staged.call_count, len(batches))
        self.assertEqual(written, {"staged": 0, "carried": 0})
        self.assertEqual([(line["phase"], line["batches_done"], line["rows_read"]) for line in lines],
                         [("stage", 25, 25), ("stage", 50, 50), ("staged", 53, 53)])
        for line in lines:
            self.assertEqual(set(line), {"phase", "release_id", "batches_done", "rows_read", "accepted", "rejected",
                                         "elapsed_s", "staged", "carried"})  # no code, name or value of a product


class HuggingFaceDigestTests(unittest.TestCase):
    def client(self, payload, status=200):
        def handler(request):
            self.assertEqual(request.url.path, f"/api/datasets/openfoodfacts/product-database/tree/{'c' * 40}")
            return httpx.Response(status, json=payload)
        return httpx.Client(transport=httpx.MockTransport(handler))

    def test_the_lfs_sha256_of_food_parquet_at_the_revision(self):
        tree = [{"type": "file", "path": "README.md", "oid": "1" * 40},
                {"type": "file", "path": "food.parquet", "oid": "2" * 40, "lfs": {"oid": "d" * 64, "size": 7}}]
        self.assertEqual(off_parquet_sha256(self.client(tree), "c" * 40), "d" * 64)
        for payload in ([{"path": "food.parquet"}], [{"path": "food.parquet", "lfs": {"oid": "short"}}], {}):
            with self.subTest(payload=payload), self.assertRaisesRegex(ValueError, "did not report"):
                off_parquet_sha256(self.client(payload), "c" * 40)
        with self.assertRaises(ValueError):
            off_parquet_sha256(self.client(tree), "main")


@unittest.skipUnless(os.getenv("RYFT_ETL_TEST_DATABASE_URL"), "requires a disposable migrated PostgreSQL database")
class ReleasePostgresTests(unittest.TestCase):
    """Own fixture foods only (random codes) in CH. Other CH foods, if any, are marked seen before a promotion."""

    def setUp(self):
        self.db = self.enterContext(psycopg.connect(os.environ["RYFT_ETL_TEST_DATABASE_URL"], autocommit=True))
        self.codes = []
        self.addCleanup(self.wipe)
        self.wipe_releases()
        self.db.execute("SET ROLE ryft_nutrition_etl")

    def wipe_releases(self):
        self.db.execute("RESET ROLE")
        self.db.execute("DELETE FROM nutrition.catalog_releases WHERE provider='off' AND market=%s", (MARKET,))

    def wipe(self):
        self.wipe_releases()
        self.db.execute("DELETE FROM nutrition.import_review WHERE provider='off' AND external_id = ANY(%s)", (self.codes,))
        self.db.execute("DELETE FROM nutrition.foods WHERE id = ANY(%s)", ([food_uuid("off", c) for c in self.codes],))

    def row(self, name, *, countries=(TAG,), code=None, **extra):
        code = code or random_ean()
        if code not in self.codes:
            self.codes.append(code)
        return off_row(name, code=code, countries=countries, **extra)

    def comparer(self, key, max_share=0.5):
        return Comparer(self.db, "off", MARKET, key.scope == COMPLETE, max_share)

    def stage(self, release, lease, batches, key, comparer=None):
        split = AcceptedSplit()
        tally = Tally(accepted_hook=split.add)
        restore_tally(release.tally, tally, split)
        stage_market(self.db, release, lease, iter(batches), key.dataset_version, tally, split, comparer=comparer)
        return tally

    def uncompared(self, key, batches):
        """A release staged and validated without the comparison (as no run does any more): nothing stored."""
        lease = uuid.uuid4()
        action, release = open_release(self.db, key, lease)
        self.assertEqual(action, "new")
        self.stage(release, lease, batches, key)
        self.assertIsNone(validate_release(self.db, release, lease, 0.7)[0])
        release_lease(self.db, release.id, lease)
        return release

    def staged(self, key, batches):
        """A release staged and validated in one go as write_release does it (compared, its comparison stored),
        under a lease of its own (given back)."""
        return self.compared(key, batches)[0]

    def others(self):
        """The other active OFF foods of CH in this database (none, unless another suite left some)."""
        return [external_id for (external_id,) in self.db.execute(
            """SELECT s.external_id FROM nutrition.food_sources s JOIN nutrition.foods f ON f.id=s.food_id
               WHERE s.provider='off' AND f.status='active' AND %s = ANY(f.markets) AND NOT (s.external_id = ANY(%s))""",
            (MARKET, self.codes)).fetchall()]

    def see_others(self, release_id):
        """Every other active OFF food of CH in this database counts as seen by the release (never ours to retire)."""
        mark_seen(self.db, release_id, "off", MARKET, self.others())

    def compared(self, key, batches, *, max_share=0.5):
        """A release staged and validated as write_release does it: every batch compared with the catalog before it
        is staged, only the changes staged, the comparison's summary stored. Returns the release and the summary."""
        lease = uuid.uuid4()
        action, release = open_release(self.db, key, lease)
        self.assertEqual(action, "new")
        comparer = self.comparer(key, max_share)
        split = AcceptedSplit()
        stage_market(self.db, release, lease, iter(batches), key.dataset_version, Tally(accepted_hook=split.add),
                     split, comparer=comparer)
        summary = comparer.finish().summary()
        reason, _ = validate_release(self.db, release, lease, 0.7, summary)
        self.assertIsNone(reason)
        release_lease(self.db, release.id, lease)
        return release, summary

    def fresh(self, key, batches):
        """A fresh comparison of the same input with the catalog as it is now (read-only)."""
        tally = Tally()
        comparer = Comparer(self.db, "off", MARKET, key.scope == COMPLETE, 0.5)
        comparer.add([food for batch in batches for food in tally.normalize(batch, off_food, key.dataset_version)])
        comparer.add_rejected(tally.take_rejected_items())
        return comparer.finish().summary()

    def stored(self, release_id):
        return self.db.execute("SELECT comparison FROM nutrition.catalog_releases WHERE id=%s",
                               (release_id,)).fetchone()[0]

    def checksum(self, code, checksum=None):
        """The catalog's checksum of one of our sources; with `checksum`, set it (as another writer would)."""
        self.db.execute("RESET ROLE")
        try:
            if checksum is not None:
                self.db.execute("UPDATE nutrition.food_sources SET checksum=%s WHERE provider='off' AND external_id=%s",
                                (checksum, code))
            return bytes(self.db.execute("SELECT checksum FROM nutrition.food_sources WHERE provider='off' "
                                         "AND external_id=%s", (code,)).fetchone()[0])
        finally:
            self.db.execute("SET ROLE ryft_nutrition_etl")

    def promote(self, release, share=0.5):
        """Promote as the owner would; the reference is only needed (and recorded) by a market's first promotion."""
        self.see_others(release.id)
        return promote(self.db, release.id, None, share, backup_ref="test-backup")

    def catalog(self):
        """Our foods in the catalog: id -> (name, status, markets)."""
        rows = self.db.execute("SELECT id, canonical_name, status, markets FROM nutrition.foods WHERE id = ANY(%s)",
                               ([food_uuid("off", code) for code in self.codes],)).fetchall()
        return {food_id: (name, state, sorted(markets)) for food_id, name, state, markets in rows}

    def progress(self, release_id):
        return self.db.execute("""SELECT state, batches_done, rows_read, staged_rows,
            (SELECT count(*) FROM nutrition.catalog_release_rows r WHERE r.release_id=c.id)
            FROM nutrition.catalog_releases c WHERE id=%s""", (release_id,)).fetchone()

    def test_an_aborted_import_changes_nothing_then_resumes_and_promotes_once(self):
        good = [self.row(f"Abbruch Testprodukt {index}") for index in range(6)]
        bad = self.row("Kekse Testprodukt", nutriments=BAD)
        batches = [good[0:2], good[2:4] + [bad], good[4:6]]
        key = key_for()
        lease = uuid.uuid4()
        action, release = open_release(self.db, key, lease)
        self.assertEqual(action, "new")
        with self.assertRaises(Killed):  # compared as write_release does it, batch by batch
            self.stage(release, lease, killed(batches, after=2), key, self.comparer(key))
        self.assertEqual(self.catalog(), {})  # two batches staged, the catalog unchanged
        self.assertEqual(self.progress(release.id), ("staging", 2, 5, 4, 4))
        self.assertEqual(self.db.execute("SELECT count(*) FROM nutrition.import_review WHERE external_id=%s",
                                         (bad["code"],)).fetchone(), (0,))  # reviews wait for the promotion
        with self.assertRaisesRegex(ReleaseLocked, "held by another run"):  # the killed run's lease is still live
            open_release(self.db, key, uuid.uuid4())
        release_lease(self.db, release.id, lease)  # what the run's finally does (SIGTERM ends it through it)

        lease = uuid.uuid4()
        action, resumed = open_release(self.db, key, lease)
        self.assertEqual((action, resumed.id, resumed.rows_read, resumed.batches_done), ("resume", release.id, 5, 2))
        # The whole source again: 5 rows skipped (still compared: the comparison covers every row), 2 staged.
        comparer = self.comparer(key)
        tally = self.stage(resumed, lease, batches, key, comparer)
        self.assertEqual((tally.outcomes["processed"], tally.outcomes["accepted"], tally.review_queue), (7, 6, 1))
        self.assertEqual(self.progress(release.id), ("staging", 3, 7, 6, 6))
        summary = comparer.finish().summary()
        self.assertEqual(summary["counts"]["added"], 6)
        self.assertEqual(validate_release(self.db, resumed, lease, 0.7, summary)[0], None)
        self.assertEqual(self.catalog(), {})  # validated is not promoted

        self.see_others(release.id)
        result = promote(self.db, release.id, lease, 0.5, backup_ref="test-backup")
        self.assertEqual((result["outcome"], result["merge"].get("inserted"), result["reviews"]), ("promoted", 6, 1))
        self.assertEqual(len(self.catalog()), 6)
        self.assertEqual(self.db.execute("SELECT run_id FROM nutrition.import_review WHERE external_id=%s",
                                         (bad["code"],)).fetchone(), (release.id,))
        before = self.db.execute("SELECT max(imported_at) FROM nutrition.food_sources WHERE food_id = ANY(%s)",
                                 ([food_uuid("off", c) for c in self.codes],)).fetchone()

        # Promote once: a repeated promote and a replay of the same identity change nothing.
        self.assertEqual(promote(self.db, release.id, None, 0.5)["outcome"], "unchanged")
        action, same = open_release(self.db, key, uuid.uuid4())
        self.assertEqual((action, same.id, same.state), ("unchanged", release.id, "active"))
        self.assertEqual(self.db.execute("SELECT count(*) FROM nutrition.catalog_releases WHERE market=%s",
                                         (MARKET,)).fetchone(), (1,))
        self.assertEqual(self.db.execute("SELECT max(imported_at) FROM nutrition.food_sources WHERE food_id = ANY(%s)",
                                         ([food_uuid("off", c) for c in self.codes],)).fetchone(), before)

    def test_a_retry_of_the_same_task_takes_its_live_lease_over(self):
        """RB1: Cloud Run retries a dead attempt (OOM, SIGKILL: no finally gave the lease back) as the same execution
        and task. The retry resumes at once; another execution, another task or a local run still waits."""
        rows = [self.row(f"Wiederholung Testprodukt {index}") for index in range(4)]
        key = key_for()
        attempt = "nutrition-etl-job-x7k2p/0"
        lease = uuid.uuid4()
        action, release = open_release(self.db, key, lease, holder=attempt)
        self.assertEqual((action, release.lease_holder), ("new", attempt))
        with self.assertRaises(Killed):  # the attempt dies; its lease stays live (no release_lease)
            self.stage(release, lease, killed([rows[0:2], rows[2:4]], after=1), key)
        for holder in ("nutrition-etl-job-other/0", "nutrition-etl-job-x7k2p/1", None):
            with self.subTest(holder=holder), self.assertRaisesRegex(ReleaseLocked, "held by another run.*rerun"):
                open_release(self.db, key, uuid.uuid4(), holder=holder)
        retry = uuid.uuid4()
        action, resumed = open_release(self.db, key, retry, holder=attempt)
        self.assertEqual((action, resumed.id, resumed.rows_read, resumed.lease, resumed.lease_holder),
                         ("resume", release.id, 2, retry, attempt))
        with self.assertRaisesRegex(ReleaseLocked, "no longer this run's"):  # the dead attempt's lease is gone
            stage_batch(self.db, release, lease, 1, [], [], ReadCursor(), {})
        self.stage(resumed, retry, [rows[0:2], rows[2:4]], key)
        self.assertEqual(self.progress(release.id), ("staging", 2, 4, 4, 4))
        release_lease(self.db, release.id, retry)
        self.assertEqual(self.db.execute("SELECT lease_id, lease_holder FROM nutrition.catalog_releases WHERE id=%s",
                                         (release.id,)).fetchone(), (None, None))

    def test_a_resume_over_another_order_is_refused(self):
        rows = [self.row(f"Reihenfolge Testprodukt {index}") for index in range(4)]
        key = key_for()
        lease = uuid.uuid4()
        _, release = open_release(self.db, key, lease)
        with self.assertRaises(Killed):
            self.stage(release, lease, killed([rows[0:2], rows[2:4]], after=1), key)
        release_lease(self.db, release.id, lease)
        lease = uuid.uuid4()
        _, resumed = open_release(self.db, key, lease)
        with self.assertRaisesRegex(ReleaseRefused, "differs from the staged one"):
            self.stage(resumed, lease, [[rows[1], rows[0]], rows[2:4]], key)
        self.assertEqual(self.progress(release.id), ("staging", 1, 2, 2, 2))
        self.assertEqual(self.catalog(), {})

    def test_another_input_is_refused_until_new_release_abandons_the_open_one(self):
        rows = [self.row("Erste Eingabe Testprodukt"), self.row("Zweite Eingabe Testprodukt")]
        first = key_for()
        lease = uuid.uuid4()
        _, open_one = open_release(self.db, first, lease)
        with self.assertRaises(Killed):
            self.stage(open_one, lease, killed([rows[:1], rows[1:]], after=1), first)
        release_lease(self.db, open_one.id, lease)
        second = key_for()
        with self.assertRaisesRegex(ReleaseRefused, "open for off/CH with another input"):
            open_release(self.db, second, uuid.uuid4())
        action, fresh = open_release(self.db, second, uuid.uuid4(), new_release=True)
        self.assertEqual(action, "new")
        self.assertEqual(self.progress(open_one.id)[0], "failed")
        self.assertEqual(self.progress(open_one.id)[4], 0)  # the abandoned rows are gone
        self.assertEqual(self.progress(fresh.id)[0], "staging")

    def test_a_batch_that_fails_its_check_fails_the_release(self):
        key = key_for()
        lease = uuid.uuid4()
        _, release = open_release(self.db, key, lease)
        outside = self.row("Oesterreich Testprodukt", countries=("en:austria",))  # accepted, but not CH
        with self.assertRaisesRegex(BatchInvalid, "outside the release"):
            self.stage(release, lease, [[self.row("Schweiz Testprodukt")], [outside]], key)
        fail_release(self.db, release.id, lease, "batch failed")  # as write_release does
        self.assertEqual(self.progress(release.id), ("failed", 1, 1, 1, 0))
        self.assertEqual(self.catalog(), {})
        with self.assertRaisesRegex(ReleaseRefused, "is failed"):
            open_release(self.db, key, uuid.uuid4())
        self.assertEqual(open_release(self.db, key, uuid.uuid4(), new_release=True)[0], "new")

    def test_a_review_share_above_the_threshold_fails_validation(self):
        key = key_for()
        lease = uuid.uuid4()
        _, release = open_release(self.db, key, lease)
        self.stage(release, lease, [[self.row("Gut Testprodukt")] + [self.row(f"Kekse {i}", nutriments=BAD)
                                                                    for i in range(3)]], key)
        reason, _ = validate_release(self.db, release, lease, 0.7)
        self.assertEqual(reason, "review share 0.750 is above 0.7")
        fail_release(self.db, release.id, lease, reason)
        self.assertEqual(self.progress(release.id)[0], "failed")
        self.assertEqual(self.catalog(), {})

    def test_a_refused_retirement_promotes_nothing_and_keeps_the_release_validated(self):
        rows = [self.row(f"Bestand Testprodukt {index}") for index in range(4)]
        first = self.staged(key_for(), [rows])
        self.promote(first)
        second = self.staged(key_for(), [rows[:2], [self.row("Neu Testprodukt")]])
        before = self.catalog()
        with self.assertRaisesRegex(ReleaseRefused, "retirement refused, nothing promoted"):
            self.promote(second, share=0.2)  # 2 of 5 would go
        self.assertEqual(self.catalog(), before)  # the new food is not there either: one transaction
        self.assertEqual(self.progress(second.id)[0], "validated")
        self.assertEqual(self.progress(first.id)[0], "active")
        self.assertEqual(self.promote(second, share=0.5)["outcome"], "promoted")  # the owner raises the guard
        with self.assertRaisesRegex(ReleaseRefused, "from 0 to 0.5"):  # never above the database's cap
            promote(self.db, second.id, None, 0.6)

    def test_rollback_restores_the_previous_release(self):
        kept, changed, gone = (self.row("Bleibt Testprodukt", last_modified_t=1_700_000_000),
                               self.row("Alt Testprodukt", last_modified_t=1_700_000_000),
                               self.row("Geht Testprodukt", last_modified_t=1_700_000_000))
        previous = self.staged(key_for(), [[kept, changed, gone]])
        self.promote(previous)
        renamed = self.row("Neu Benannt Testprodukt", code=changed["code"], last_modified_t=1_750_000_000)
        added = self.row("Dazu Testprodukt", last_modified_t=1_750_000_000)
        current = self.staged(key_for(), [[kept, renamed, added]])
        result = self.promote(current)
        # `kept` is carried (its content in `previous`), so the merge sees only the new and the changed one.
        self.assertEqual({outcome: result["merge"].get(outcome, 0) for outcome in ("inserted", "updated", "unchanged")},
                         {"inserted": 1, "updated": 1, "unchanged": 0})
        self.assertEqual(result["retirement"]["unseen_foods"], 1)
        ids = {name: food_uuid("off", row["code"]) for name, row in
               (("kept", kept), ("changed", changed), ("gone", gone), ("added", added))}
        self.assertEqual(self.catalog()[ids["gone"]], ("Geht Testprodukt", "inactive", []))
        self.assertEqual(self.catalog()[ids["changed"]][0], "Neu Benannt Testprodukt")

        self.see_others(previous.id)
        back = rollback(self.db, "off", MARKET, 0.5)
        self.assertEqual((back["outcome"], back["release_id"], back["from_release"], back["verify"]),
                         ("rolled_back_to", str(previous.id), str(current.id), {"codes": 3, "differ": 0}))
        # Older source dates are no conflict in a rollback: the earlier name is back.
        self.assertEqual(back["merge"], {"updated": 1, "unchanged": 2, "duplicates": 0})
        self.assertEqual((back["restored"], back["retirement"]["unseen_foods"]), (1, 1))
        catalog = self.catalog()
        self.assertEqual(catalog[ids["changed"]], ("Alt Testprodukt", "active", [MARKET]))
        self.assertEqual(catalog[ids["gone"]], ("Geht Testprodukt", "active", [MARKET]))
        self.assertEqual(catalog[ids["added"]], ("Dazu Testprodukt", "inactive", []))
        self.assertEqual(catalog[ids["kept"]], ("Bleibt Testprodukt", "active", [MARKET]))
        self.assertEqual(self.progress(previous.id)[0], "active")
        self.assertEqual(self.progress(current.id)[0::4], ("rolled_back", 0))  # its rows purged
        self.assertEqual(self.progress(previous.id)[4], 3)  # the active release keeps its rows
        with self.assertRaisesRegex(ReleaseRefused, "nothing to roll back to"):
            rollback(self.db, "off", MARKET, 0.5)
        with self.assertRaisesRegex(ReleaseRefused, "is rolled_back"):  # a rolled-back identity needs the flag
            open_release(self.db, current.key, uuid.uuid4())

    def test_a_superseded_identity_is_refused_and_points_to_the_rollback(self):
        """CB5: staging a superseded revision again would mix it into the newer catalog."""
        rows = [self.row("Ersetzt Testprodukt")]
        first_key = key_for()
        first = self.staged(first_key, [rows])
        self.promote(first)
        self.promote(self.staged(key_for(), [rows]))
        self.assertEqual(self.progress(first.id)[0], "superseded")
        with self.assertRaisesRegex(ReleaseRefused, "superseded by a newer release: to go back to it use --rollback"):
            open_release(self.db, first_key, uuid.uuid4())
        action, again = open_release(self.db, first_key, uuid.uuid4(), new_release=True)
        self.assertEqual(action, "new")
        self.assertNotEqual(again.id, first.id)
        self.assertEqual(self.progress(first.id)[0], "superseded")  # the kept release stays the rollback target

    def test_the_first_promotion_of_a_market_needs_a_backup_reference(self):
        """CB2: before the first release there is no release to roll back to, so the way back is a backup."""
        rows = [self.row("Erstes Testprodukt")]
        release = self.staged(key_for(), [rows])
        self.see_others(release.id)
        self.assertTrue(is_first_promotion(self.db, "off", MARKET))
        with self.assertRaisesRegex(ReleaseRefused, "first release of off/CH has no release to roll back to.*"
                                                    "--first-release-backup"):
            promote(self.db, release.id, None, 0.5)
        self.assertEqual((self.progress(release.id)[0], self.catalog()), ("validated", {}))  # nothing promoted
        result = promote(self.db, release.id, None, 0.5, backup_ref="2026-12-28T21:00:00Z")
        self.assertEqual((result["outcome"], result["first_release_backup"]), ("promoted", "2026-12-28T21:00:00Z"))
        self.assertEqual(status(self.db, "off", MARKET)[0]["counts"]["first_release_backup"], "2026-12-28T21:00:00Z")
        self.assertFalse(is_first_promotion(self.db, "off", MARKET))
        second = self.staged(key_for(), [rows])
        self.see_others(second.id)
        later = promote(self.db, second.id, None, 0.5)  # a later promotion has the kept release to roll back to
        self.assertEqual(later["outcome"], "promoted")
        self.assertNotIn("first_release_backup", later)

    def test_a_rejected_row_leaves_the_market_as_rejected_through_the_release(self):
        """PR A's etl_mark_rejected through a release: the rejected codes are staged with their batch and recorded at
        the promotion, so the retirement tells them apart from foods no longer sold. A release's review rows are
        read once, by its own promotion."""
        sold, contradictory, gone = (self.row("Gut Testprodukt"), self.row("Widerspruch Testprodukt"),
                                     self.row("Weg Testprodukt"))
        keeps = [self.row(f"Bleibt Testprodukt {index}") for index in range(3)]
        self.promote(self.staged(key_for(), [[sold, contradictory, gone, *keeps]]))
        bad = self.row("Widerspruch Testprodukt", code=contradictory["code"], nutriments=BAD)
        second = self.staged(key_for(), [[sold, bad], keeps])
        self.assertEqual(self.db.execute("SELECT external_id FROM nutrition.catalog_release_rejected WHERE release_id=%s",
                                         (second.id,)).fetchall(), [(contradictory["code"],)])
        result = self.promote(second)
        self.assertEqual(result["rejected_recorded"], 1)
        self.assertEqual({key: result["retirement"][key] for key in ("unseen_foods", "rejected_foods", "not_sold_foods",
                                                                      "max_share", "share_of")},
                         {"unseen_foods": 2, "rejected_foods": 1, "not_sold_foods": 1, "max_share": 0.5,
                          "share_of": "rejected + not_sold"})
        self.db.execute("RESET ROLE")
        reasons = dict(self.db.execute("""SELECT s.external_id, r.reason FROM nutrition.market_retirements r
            JOIN nutrition.food_sources s ON s.id = r.source_id
            WHERE s.provider='off' AND s.external_id = ANY(%s) AND r.market=%s""",
                                       ([contradictory["code"], gone["code"]], MARKET)).fetchall())
        self.db.execute("SET ROLE ryft_nutrition_etl")
        self.assertEqual(reasons, {contradictory["code"]: "rejected", gone["code"]: "not_sold"})
        self.assertEqual(result["reviews"], 1)
        self.assertEqual(self.db.execute("SELECT count(*) FROM nutrition.catalog_release_reviews WHERE release_id=%s",
                                         (second.id,)).fetchone(), (0,))  # moved to the queue, not kept twice
        self.assertEqual(self.db.execute("SELECT count(*) FROM nutrition.catalog_release_rejected WHERE release_id=%s",
                                         (second.id,)).fetchone(), (1,))  # kept with the rows: a rollback needs it

    def test_a_rollback_waits_for_a_running_release(self):
        rows = [self.row("Laeuft Testprodukt")]
        self.promote(self.staged(key_for(), [rows]))
        self.promote(self.staged(key_for(), [rows]))
        _, running = open_release(self.db, key_for(), uuid.uuid4())
        with self.assertRaisesRegex(ReleaseLocked, "roll back after it ends"):
            rollback(self.db, "off", MARKET, 0.5)
        self.assertEqual(self.progress(running.id)[0], "staging")

    def test_a_rollback_whose_merge_conflicts_rolls_back_with_an_error(self):
        """CR4: the rollback checks its merge in its own transaction. Here the catalog holds `changed` at the target's
        dataset version with another checksum (a conflict for the merge): nothing is rolled back."""
        kept, changed, gone = self.three()
        previous = self.staged(key_for(), [[kept, changed, gone]])
        self.promote(previous)
        renamed, added = self.newer(changed)
        current = self.staged(key_for(), [[kept, renamed, added]])
        self.promote(current)
        before = self.catalog()
        self.db.execute("RESET ROLE")
        try:
            self.db.execute("UPDATE nutrition.food_sources SET dataset_version=%s WHERE provider='off' "
                            "AND external_id=%s", (previous.key.dataset_version, changed["code"]))
        finally:
            self.db.execute("SET ROLE ryft_nutrition_etl")
        self.see_others(previous.id)
        with self.assertRaisesRegex(ReleaseRefused, "would not restore its content: the merge left 1 rows as "
                                                    "conflicts.*nothing rolled back"):
            rollback(self.db, "off", MARKET, 0.5)
        self.assertEqual(self.catalog(), before)
        self.assertEqual((self.progress(current.id)[0], self.progress(previous.id)[0]), ("active", "superseded"))

    def test_a_release_without_a_stored_comparison_is_refused_until_staged_again(self):
        """CR3: its promote has nothing to check the catalog against. --new-release stages the same identity again."""
        rows = [self.row("Ohne Vergleich Testprodukt")]
        key = key_for()
        release = self.uncompared(key, [rows])
        self.see_others(release.id)
        with self.assertRaisesRegex(ReleaseRefused, f"release {release.id} has no stored comparison.*nothing "
                                                    "promoted.*--new-release with the same revision and input"):
            promote(self.db, release.id, None, 0.5, backup_ref="test-backup")
        self.assertEqual((self.progress(release.id)[0], self.catalog()), ("validated", {}))
        lease = uuid.uuid4()
        self.assertEqual(open_release(self.db, key, lease)[0], "validated")  # without the flag: it waits as it is
        release_lease(self.db, release.id, lease)
        lease = uuid.uuid4()
        action, again = open_release(self.db, key, lease, new_release=True)
        self.assertEqual(action, "new")
        self.assertNotEqual(again.id, release.id)
        self.assertEqual(self.progress(release.id)[0::4], ("failed", 0))  # abandoned, its rows purged
        comparer = self.comparer(key)
        self.stage(again, lease, [rows], key, comparer)
        self.assertIsNone(validate_release(self.db, again, lease, 0.7, comparer.finish().summary())[0])
        release_lease(self.db, again.id, lease)
        self.assertEqual(self.promote(again)["outcome"], "promoted")
        self.assertEqual(len(self.catalog()), 1)

    def test_a_product_reviewed_in_two_batches_keeps_the_last_fields(self):
        """CR11: the staged review row, and the queue row its promote writes, hold the fields read last."""
        goods = [self.row(f"Gelesen Testprodukt {index}") for index in range(2)]
        first = self.row("Erste Lesung Kekse", nutriments=BAD)
        last = self.row("Letzte Lesung Kekse", code=first["code"], nutriments=BAD)
        release = self.staged(key_for(), [[*goods, first], [last]])
        self.assertEqual(self.db.execute("SELECT reason, fields->>'name' FROM nutrition.catalog_release_reviews "
                                         "WHERE release_id=%s AND external_id=%s",
                                         (release.id, first["code"])).fetchall(),
                         [("atwater_deviation", "Letzte Lesung Kekse")])
        self.promote(release)
        self.assertEqual(self.db.execute("SELECT fields->>'name' FROM nutrition.import_review WHERE provider='off' "
                                         "AND external_id=%s", (first["code"],)).fetchall(),
                         [("Letzte Lesung Kekse",)])

    def test_only_the_active_and_the_previous_release_keep_their_rows(self):
        code = random_ean()
        releases = []
        for index in range(3):
            # A newer version each time, so every release stages its own row (an unchanged one would be carried,
            # its content kept with the release that staged it: test_a_release_stores_its_comparison...).
            rows = [self.row(f"Aufbewahrt Testprodukt {index}", code=code, last_modified_t=1_700_000_000 + index)]
            release = self.staged(key_for(), [rows])
            self.promote(release)
            releases.append(release)
        listed = {row["release_id"]: row for row in status(self.db, "off", MARKET)}
        self.assertEqual([(listed[str(r.id)]["state"], listed[str(r.id)]["rows_purged"]) for r in releases],
                         [("superseded", True), ("superseded", False), ("active", False)])
        self.assertEqual([self.progress(r.id)[4] for r in releases], [0, 1, 1])

    def test_review_rows_not_seen_for_the_window_are_purged(self):
        old, recent = random_ean(), random_ean()
        self.codes += [old, recent]
        self.db.execute("RESET ROLE")
        for code, days in ((old, 100), (recent, 10)):
            self.db.execute("""INSERT INTO nutrition.import_review (provider, external_id, revision, reason, fields,
                run_id, first_seen_at, last_seen_at) VALUES ('off', %s, 'r', 'atwater_deviation', '{}',
                gen_random_uuid(), now() - make_interval(days => %s), now() - make_interval(days => %s))""",
                            (code, days, days))
        self.db.execute("SET ROLE ryft_nutrition_etl")
        result = self.promote(self.staged(key_for(), [[self.row("Fenster Testprodukt")]]))
        self.assertGreaterEqual(result["reviews_purged"], 1)
        remaining = {code for (code,) in self.db.execute(
            "SELECT external_id FROM nutrition.import_review WHERE external_id = ANY(%s)", ([old, recent],))}
        self.assertEqual(remaining, {recent})
        with self.assertRaises(psycopg.errors.InvalidParameterValue):  # the floor: never under 30 days
            self.db.execute("SELECT nutrition.etl_purge_reviews('off', 29)")

    # The comparison before every write (D474, Operations and storage): stored with the release, re-checked at the
    # promote, and the yardstick of a rollback.

    def three(self):
        return (self.row("Bleibt Testprodukt", last_modified_t=1_700_000_000),
                self.row("Alt Testprodukt", last_modified_t=1_700_000_000),
                self.row("Geht Testprodukt", last_modified_t=1_700_000_000))

    def newer(self, changed):
        return (self.row("Neu Benannt Testprodukt", code=changed["code"], last_modified_t=1_750_000_000),
                self.row("Dazu Testprodukt", last_modified_t=1_750_000_000))

    def test_a_release_stores_its_comparison_stages_only_the_changes_and_promotes_what_it_predicted(self):
        kept, changed, gone = self.three()
        first, summary = self.compared(key_for(), [[kept, changed, gone]])
        self.assertEqual(self.stored(first.id), summary)
        self.assertEqual(summary["counts"]["added"], 3)
        self.assertEqual(written_counts(self.db, first.id), {"staged": 3, "staged_by_class": {"added": 3}, "carried": 0})
        self.promote(first)

        renamed, added = self.newer(changed)
        second, summary = self.compared(key_for(), [[kept, renamed, added]])
        stored = self.stored(second.id)
        self.assertEqual(stored, summary)
        self.assertEqual((stored["provider"], stored["market"], stored["complete"]), ("off", MARKET, True))
        self.assertEqual({klass: stored["counts"][klass] for klass in ("added", "updated", "unchanged", "held_back")},
                         {"added": 1, "updated": 1, "unchanged": 1, "held_back": 0})
        self.assertEqual(stored["counts"]["deactivated"], 1 + len(self.others()))  # `gone`: not read
        self.assertEqual(stored["parts"].get("name"), 1)
        # Only what the merge changes is staged; the unchanged one is carried by its code, its content in `first`.
        self.assertEqual(written_counts(self.db, second.id),
                         {"staged": 2, "staged_by_class": {"added": 1, "updated": 1}, "carried": 1})
        self.assertEqual(self.db.execute("SELECT external_id, from_release FROM nutrition.catalog_release_seen "
                                         "WHERE release_id=%s", (second.id,)).fetchall(), [(kept["code"], first.id)])
        self.assertEqual(status(self.db, "off", MARKET)[0]["comparison"]["counts"], stored["counts"])

        result = self.promote(second)
        self.assertEqual((result["merge"].get("inserted"), result["merge"].get("updated"),
                          result["merge"].get("unchanged", 0)), (1, 1, 0))
        self.assertEqual(result["retirement"]["unseen_foods"], 1)
        self.assertEqual(self.catalog()[food_uuid("off", gone["code"])], ("Geht Testprodukt", "inactive", []))

    def test_a_promote_refuses_a_catalog_that_drifted_from_the_stored_comparison(self):
        kept, changed, gone = self.three()
        first, _ = self.compared(key_for(), [[kept, changed, gone]])
        self.promote(first)
        renamed, added = self.newer(changed)
        second, _ = self.compared(key_for(), [[kept, renamed, added]])
        before = self.catalog()
        original = self.checksum(changed["code"])
        staged = bytes(self.db.execute("SELECT checksum FROM nutrition.catalog_release_rows WHERE release_id=%s "
                                       "AND external_id=%s", (second.id, changed["code"])).fetchone()[0])
        for code, checksum, why in ((changed["code"], staged, r"staged rows no longer have the class.*\(1 updated\)"),
                                    (kept["code"], b"\x01" * 32, "1 foods the release carries unchanged changed")):
            with self.subTest(code=code):
                saved = self.checksum(code)
                self.checksum(code, checksum)  # another writer got there first, after the comparison
                with self.assertRaisesRegex(ReleaseRefused, f"its comparison did not predict: {why}"):
                    self.promote(second)
                self.checksum(code, saved)
                self.assertEqual(self.progress(second.id)[0], "validated")  # nothing promoted, still promotable
                self.assertEqual(self.catalog(), before)
        self.assertEqual(self.checksum(changed["code"]), original)
        self.assertEqual(self.promote(second)["outcome"], "promoted")

    def test_after_a_rollback_a_fresh_comparison_matches_the_previous_release(self):
        kept, changed, gone = self.three()
        first_key, first_rows = key_for(), [[kept, changed, gone]]
        first, _ = self.compared(first_key, first_rows)
        self.promote(first)
        while_first = self.fresh(first_key, first_rows)  # the catalog with the previous release active
        self.assertEqual(while_first["counts"], {"added": 0, "updated": 0, "unchanged": 3, "held_back": 0,
                                                 "deactivated": 0})
        renamed, added = self.newer(changed)
        second_key, second_rows = key_for(), [[kept, renamed, added]]
        second, _ = self.compared(second_key, second_rows)
        self.promote(second)
        self.assertNotEqual(self.fresh(first_key, first_rows), while_first)

        self.see_others(first.id)
        back = rollback(self.db, "off", MARKET, 0.5)
        self.assertEqual((back["outcome"], back["release_id"], back["verify"]),
                         ("rolled_back_to", str(first.id), {"codes": 3, "differ": 0}))
        self.assertEqual(self.fresh(first_key, first_rows), while_first)
        # The newer input compares as it did at its staging, but for the product it added: that row stays (meal items
        # may name it), retired, so it is `unchanged` and gets its market back with `restore_market`.
        again, stored = self.fresh(second_key, second_rows), self.stored(second.id)
        self.assertEqual({**again["counts"], "added": again["counts"]["added"] + 1,
                          "unchanged": again["counts"]["unchanged"] - 1}, stored["counts"])
        self.assertEqual(again["reasons"]["unchanged"], {"restore_market": 1})

    def test_an_incremental_release_writes_only_new_and_changed_products_and_retires_nothing(self):
        kept, changed, gone = self.three()
        first_key, first_rows = key_for(), [[kept, changed, gone]]
        first, _ = self.compared(first_key, first_rows)
        self.promote(first)
        while_first = self.fresh(first_key, first_rows)
        renamed, added = self.newer(changed)
        others = len(self.others())
        increment, summary = self.compared(key_for(scope=INCREMENTAL), [[kept, renamed, added]])
        stored = self.stored(increment.id)
        self.assertFalse(stored["complete"])
        self.assertEqual(stored["counts"], {"added": 1, "updated": 1, "unchanged": 1, "held_back": 0, "deactivated": 0})
        self.assertEqual({key: stored["retirement"][key] for key in ("skipped", "kept_unread")},
                         {"skipped": NO_RETIREMENT, "kept_unread": 1 + others})  # `gone`, not read, kept
        self.assertEqual(written_counts(self.db, increment.id),
                         {"staged": 2, "staged_by_class": {"added": 1, "updated": 1}, "carried": 2 + others})
        self.assertEqual(status(self.db, "off", MARKET)[0]["scope"], INCREMENTAL)

        result = self.promote(increment)
        self.assertEqual((result["outcome"], result["retirement"], result["rejected_recorded"]),
                         ("promoted", {"skipped": NO_RETIREMENT}, 0))
        self.assertEqual((result["merge"].get("inserted"), result["merge"].get("updated")), (1, 1))
        catalog = self.catalog()
        self.assertEqual(catalog[food_uuid("off", gone["code"])], ("Geht Testprodukt", "active", [MARKET]))
        self.assertEqual(catalog[food_uuid("off", changed["code"])][0], "Neu Benannt Testprodukt")
        self.assertEqual(catalog[food_uuid("off", added["code"])], ("Dazu Testprodukt", "active", [MARKET]))
        self.assertEqual(open_release(self.db, increment.key, uuid.uuid4())[0], "unchanged")  # a replay: a no-op

        self.see_others(first.id)
        back = rollback(self.db, "off", MARKET, 0.5)
        self.assertEqual((back["release_id"], back["verify"]["differ"]), (str(first.id), 0))
        self.assertEqual(self.fresh(first_key, first_rows), while_first)
        self.assertEqual(self.catalog()[food_uuid("off", added["code"])], ("Dazu Testprodukt", "inactive", []))

    def test_a_rollback_to_an_incremental_release_restores_the_market_it_left(self):
        kept, changed, gone = self.three()
        first, _ = self.compared(key_for(), [[kept, changed, gone]])
        self.promote(first)
        renamed, added = self.newer(changed)
        increment_key, increment_rows = key_for(scope=INCREMENTAL), [[kept, renamed, added]]
        increment, _ = self.compared(increment_key, increment_rows)
        self.promote(increment)
        while_increment = self.fresh(increment_key, increment_rows)
        market = self.catalog()

        third, _ = self.compared(key_for(), [[kept, renamed]])  # complete: `gone` and `added` leave
        self.assertEqual(self.promote(third)["retirement"]["unseen_foods"], 2)
        self.assertEqual(self.catalog()[food_uuid("off", gone["code"])][1], "inactive")

        self.see_others(increment.id)
        back = rollback(self.db, "off", MARKET, 0.5)
        self.assertEqual((back["release_id"], back["verify"]["differ"], back["retirement"]["unseen_foods"]),
                         (str(increment.id), 0, 0))
        self.assertEqual(self.catalog(), market)  # the market as the incremental promote left it
        self.assertEqual(self.fresh(increment_key, increment_rows), while_increment)

    def test_the_lock_is_in_the_database_and_the_api_has_no_access(self):
        insert = """INSERT INTO nutrition.catalog_releases (id, provider, market, revision, input_sha256, dataset_version)
            VALUES (gen_random_uuid(), 'off', %s, %s, %s, 'v')"""
        self.db.execute(insert, (MARKET, "r1", "a" * 64))
        with self.assertRaises(psycopg.errors.UniqueViolation):  # one open release per (provider, market)
            self.db.execute(insert, (MARKET, "r2", "b" * 64))
        # A live lease on the open release: even --new-release waits for it (the release lock).
        self.db.execute("UPDATE nutrition.catalog_releases SET lease_id=gen_random_uuid(), "
                        "lease_until=now() + interval '5 minutes' WHERE market=%s", (MARKET,))
        with self.assertRaisesRegex(ReleaseLocked, "held by another run"):
            open_release(self.db, key_for(), uuid.uuid4(), new_release=True)
        self.db.execute("SET ROLE ryft_api")
        for statement in ("SELECT count(*) FROM nutrition.catalog_releases",
                          "SELECT count(*) FROM nutrition.catalog_release_rows",
                          "SELECT count(*) FROM nutrition.catalog_release_reviews",
                          "SELECT count(*) FROM nutrition.catalog_release_rejected",
                          "SELECT count(*) FROM nutrition.catalog_release_seen",
                          "SELECT nutrition.etl_purge_reviews('off', 90)"):
            with self.subTest(statement=statement), self.assertRaises(psycopg.errors.InsufficientPrivilege):
                self.db.execute(statement)


@unittest.skipUnless(os.getenv("RYFT_ETL_TEST_DATABASE_URL"), "requires a disposable migrated PostgreSQL database")
class ReleaseCliTests(unittest.TestCase):
    """run_etl.py end to end on a local Parquet (and the local storage backend): what an operator types."""

    def setUp(self):
        self.url = os.environ["RYFT_ETL_TEST_DATABASE_URL"]
        self.db = self.enterContext(psycopg.connect(self.url, autocommit=True))
        self.directory = Path(self.enterContext(TemporaryDirectory(dir="/tmp")))
        self.codes = [random_ean() for _ in range(4)]
        self.addCleanup(self.wipe)
        self.wipe()
        products = [off_row(f"CLI Testprodukt {index}", code=code, countries=(TAG,))
                    for index, code in enumerate(self.codes[:3])]
        products.append(off_row("CLI Kekse", code=self.codes[3], countries=(TAG,), nutriments=BAD))
        self.parquet = write_parquet(self.directory / "ch.parquet", products)
        self.sha = hashlib.sha256(self.parquet.read_bytes()).hexdigest()
        self.env = {**offline_env(), "DATABASE_URL": self.url, "RYFT_ETL_STORAGE": "off"}

    def wipe(self):
        self.db.execute("DELETE FROM nutrition.catalog_releases WHERE provider='off' AND market=%s", (MARKET,))
        self.db.execute("DELETE FROM nutrition.import_review WHERE provider='off' AND external_id = ANY(%s)", (self.codes,))
        self.db.execute("DELETE FROM nutrition.foods WHERE id = ANY(%s)", ([food_uuid("off", c) for c in self.codes],))

    def releases(self):
        return self.db.execute("SELECT count(*) FROM nutrition.catalog_releases WHERE market=%s", (MARKET,)).fetchone()[0]

    def foods(self):
        return self.db.execute("SELECT count(*) FROM nutrition.foods WHERE id = ANY(%s)",
                               ([food_uuid("off", c) for c in self.codes],)).fetchone()[0]

    def market(self, *argv, env=None):
        return run_cli("--source", "off", "--market", MARKET, "--memory-mb", "128", *argv, env=env or self.env)

    def test_a_broken_file_is_refused_before_any_write(self):
        truncated = self.directory / "truncated.parquet"
        truncated.write_bytes(self.parquet.read_bytes()[: self.parquet.stat().st_size // 2])
        digest = hashlib.sha256(truncated.read_bytes()).hexdigest()
        for argv, message in (
                (("--off-parquet", str(truncated), "--input-sha256", digest), "DuckDB"),
                (("--off-parquet", str(self.parquet), "--input-sha256", "0" * 64), "pinned digest")):
            with self.subTest(message=message):
                code, lines, stderr = self.market("--full", "--write", *argv)
                self.assertEqual((code, lines), (1, []), stderr)
                self.assertIn(message, stderr)
                self.assertEqual((self.releases(), self.foods()), (0, 0))

    def test_a_full_database_is_refused_before_a_release_opens(self):
        """RB2: the size is read and printed before staging; above --max-db-bytes nothing opens, stages or promotes."""
        code, lines, stderr = self.market("--off-parquet", str(self.parquet), "--full", "--write", "--input-sha256",
                                          self.sha, "--max-db-bytes", "1")
        self.assertEqual((code, lines), (1, []), stderr)
        self.assertIn("above --max-db-bytes 1", stderr)
        self.assertIn('"phase": "disk"', stderr)
        self.assertEqual((self.releases(), self.foods()), (0, 0))
        code, lines, stderr = run_cli("--promote", "--market", MARKET, "--off-revision", "e" * 40, "--input-sha256",
                                      self.sha, "--max-db-bytes", "1", env=self.env)
        self.assertEqual((code, lines), (1, []))
        self.assertIn("above --max-db-bytes 1", stderr)

    def test_dry_run_write_replay_status_and_rollback(self):
        code, (dry,), stderr = self.market("--off-parquet", str(self.parquet), "--full")
        self.assertEqual(code, 0, stderr)
        self.assertEqual((dry["mode"], dry["input_sha256"], dry["release_check"], dry["review_share"]),
                         ("dry-run", self.sha, "ok", 0.25))
        self.assertEqual((self.releases(), self.foods()), (0, 0))

        compare = self.directory / "compare.jsonl"
        code, (staged,), stderr = self.market("--off-parquet", str(self.parquet), "--full", "--write", "--stage-only",
                                              "--input-sha256", self.sha, "--compare-out", str(compare))
        self.assertEqual(code, 0, stderr)
        self.assertEqual((staged["state"], staged["outcome"], self.foods()), ("validated", "staged", 0))
        # The comparison ran before the write: stored with the release, one line per product in --compare-out.
        self.assertEqual((staged["comparison"]["counts"]["added"], staged["written"]["staged"]), (3, 3))
        lines = [json.loads(line) for line in compare.read_text().splitlines()]
        self.assertEqual(sorted((line["external_id"], line["class"]) for line in lines if line["external_id"] in self.codes),
                         sorted([(code, "added") for code in self.codes[:3]] + [(self.codes[3], "held_back")]))
        self.assertEqual(self.db.execute("SELECT comparison->'counts'->>'added' FROM nutrition.catalog_releases "
                                         "WHERE id=%s", (staged["release_id"],)).fetchone(), ("3",))

        # The market's first promotion: refused without the backup reference, before anything is read or written.
        code, lines, stderr = self.market("--off-parquet", str(self.parquet), "--full", "--write",
                                          "--input-sha256", self.sha)
        self.assertEqual((code, lines), (1, []), stderr)
        self.assertIn("--first-release-backup", stderr)
        self.assertEqual(self.foods(), 0)

        code, (written,), stderr = self.market("--off-parquet", str(self.parquet), "--full", "--write",
                                               "--input-sha256", self.sha, "--first-release-backup", "cli-backup")
        self.assertEqual(code, 0, stderr)
        self.assertEqual((written["state"], written["outcome"], written["release_id"], written["counts"]["inserted"],
                          written["reviews_written"], written["first_release_backup"]),
                         ("active", "promoted", staged["release_id"], 3, 1, "cli-backup"))
        self.assertEqual(written["rejected_recorded"], 0)  # the rejected row was never in the catalog
        self.assertEqual(self.foods(), 3)

        code, (again,), stderr = self.market("--off-parquet", str(self.parquet), "--full", "--write",
                                             "--input-sha256", self.sha)
        self.assertEqual(code, 0, stderr)
        self.assertEqual((again["outcome"], again["release_id"], self.releases()), ("unchanged", staged["release_id"], 1))

        code, lines, stderr = run_cli("--status", "--market", MARKET, env=self.env)
        self.assertEqual(code, 0, stderr)
        self.assertEqual([(line["state"], line["revision"]) for line in lines], [("active", f"local-{self.sha}")])
        code, lines, stderr = run_cli("--rollback", "--market", MARKET, env=self.env)
        self.assertEqual((code, lines), (1, []))
        self.assertIn("nothing to roll back to", stderr)

    def test_the_storage_path_reads_the_same_bytes_in_dry_run_and_write(self):
        bucket = self.directory / "bucket"
        env = {**self.env, "RYFT_ETL_STORAGE": "local", "RYFT_ETL_STORAGE_DIR": str(bucket)}
        code, (published,), stderr = self.market("--off-parquet", str(self.parquet), "--full", "--publish-extract",
                                                 env=env)
        self.assertEqual(code, 0, stderr)
        extract_sha = published["input_sha256"]
        self.assertEqual(published["storage"]["object"], f"off/ch/local-{self.sha}/{extract_sha}.parquet")
        self.assertTrue((bucket / published["storage"]["object"]).is_file())
        self.assertEqual(published["counts"]["accepted"], 3)  # counted from the published bytes
        self.assertEqual(self.releases(), 0)

        # An extract under an OFF revision (the production shape), published by the module the CLI uses.
        revision = "e" * 40
        with duckdb.connect() as db:
            schema = {name: str(kind) for name, kind, *_ in
                      db.execute("DESCRIBE SELECT * FROM read_parquet(?)", [str(self.parquet)]).fetchall()}
        manifest = catalog_storage.build_manifest(self.parquet, provider="off", market=MARKET, revision=revision,
                                                  source="test", source_sha256=None, rows=4, schema=schema,
                                                  tool_version="test")
        catalog_storage.publish(catalog_storage.LocalStorage(bucket), self.parquet, manifest)
        pins = ("--from-storage", "--off-revision", revision, "--input-sha256", self.sha)
        code, (dry,), stderr = self.market("--full", *pins, env=env)
        self.assertEqual(code, 0, stderr)
        code, (staged,), stderr = self.market("--full", "--write", "--stage-only", *pins, env=env)
        self.assertEqual(code, 0, stderr)
        self.assertEqual((dry["input_sha256"], staged["input_sha256"]), (self.sha, self.sha))
        self.assertEqual(dry["storage"]["manifest_sha256"], staged["storage"]["manifest_sha256"])
        self.assertEqual(dry["counts"]["accepted"], staged["counts"]["accepted"])
        code, (promoted,), stderr = run_cli("--promote", "--market", MARKET, "--off-revision", revision,
                                            "--input-sha256", self.sha, "--first-release-backup", "cli-backup", env=env)
        self.assertEqual(code, 0, stderr)
        self.assertEqual((promoted["outcome"], promoted["release_id"], self.foods()),
                         ("promoted", staged["release_id"], 3))

        # A tampered object is refused before anything is read or written.
        (bucket / manifest["object"]).write_bytes(b"x" * manifest["bytes"])
        code, lines, stderr = self.market("--full", "--write", *pins, env=env)
        self.assertEqual((code, lines), (1, []))
        self.assertIn("do not match its sha256", stderr)


if __name__ == "__main__":
    unittest.main()
