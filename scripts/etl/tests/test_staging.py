"""Staging before writing: the digest pin, the release folder check, and "nothing is written until everything is
staged" (needs httpx and duckdb like test_etl.py; no network, no database)."""

import hashlib
import io
import json
import shutil
import sys
import unittest
import uuid
import zipfile
from contextlib import redirect_stderr, redirect_stdout
from pathlib import Path
from tempfile import TemporaryDirectory
from unittest import mock

import duckdb
import httpx

import comparison
import run_etl
from download import FDC, MissingUSDATables, Release, stage_usda
from release import Release as CatalogRelease
from test_bls import csv_row, write_csv
from test_etl import write_fixture

REAL_CLIENT = httpx.Client
ORDER = ("foundation", "sr-legacy", "bls_4_0", "off")  # the write order; each tag is in its source's dataset version
FOUNDATION_FOLDER = "FoodData_Central_foundation_food_csv_{}"
LATEST = Release(f"{FDC}/current.zip", "2026-10-29")


def archive_bytes(folder=None, base=None) -> bytes:
    """The two required tables, optionally inside a folder; `base` re-packs the members of an existing archive."""
    prefix = f"{folder}/" if folder else ""
    out = io.BytesIO()
    with zipfile.ZipFile(out, "w") as archive:
        if base is None:
            archive.writestr(prefix + "food.csv", "fdc_id,description,food_category_id,publication_date\n"
                             '12345,"Apples, raw",9,2026-01-01\n')
            archive.writestr(prefix + "food_nutrient.csv", "fdc_id,nutrient_id,amount\n12345,1008,48\n")
        else:
            with zipfile.ZipFile(io.BytesIO(base)) as source:
                for info in source.infolist():
                    archive.writestr(prefix + Path(info.filename).name, source.read(info))
    return out.getvalue()


def stale_bytes() -> bytes:
    """What USDA's caches serve for a replaced release: a ZIP without the required tables (D313)."""
    out = io.BytesIO()
    with zipfile.ZipFile(out, "w") as archive:
        archive.writestr("release/foundation_food.csv", "fdc_id\n12345\n")
    return out.getvalue()


STALE = stale_bytes()


class ReleaseFolderTests(unittest.TestCase):
    def stage(self, *responses, release=LATEST):
        """Stage `release` while the mocked site answers with `responses` in order (the last one repeats)."""
        requests = []

        def handler(request):
            requests.append(request)
            return httpx.Response(200, content=responses[min(len(requests), len(responses)) - 1])

        with TemporaryDirectory(dir="/tmp") as directory, redirect_stderr(io.StringIO()):
            with REAL_CLIENT(transport=httpx.MockTransport(handler)) as client:
                try:
                    result = stage_usda(client, [release], Path(directory))
                except MissingUSDATables as error:
                    return error, requests
                return result[2], requests

    def test_a_folder_of_another_release_is_retried_then_fails_naming_both_dates(self):
        old = archive_bytes(FOUNDATION_FOLDER.format("2026-04-30"))
        error, requests = self.stage(old)
        self.assertIsInstance(error, MissingUSDATables)
        self.assertRegex(str(error), r"2026-10-29: stale \(folder names 2026-04-30\) after 3 attempts")
        self.assertNotIn("still incomplete", str(error))
        self.assertEqual([request.url.path for request in requests], ["/current.zip"] * 3)

    def test_a_stale_folder_is_retried_until_the_matching_one_arrives(self):
        old = archive_bytes(FOUNDATION_FOLDER.format("2026-04-30"))
        new = archive_bytes(FOUNDATION_FOLDER.format("2026-10-29"))
        selected, requests = self.stage(old, new)
        self.assertEqual(selected, LATEST)
        self.assertEqual(len(requests), 2)

    def test_a_matching_folder_passes(self):
        selected, requests = self.stage(archive_bytes(FOUNDATION_FOLDER.format("2026-10-29")))
        self.assertEqual((selected, len(requests)), (LATEST, 1))

    def test_only_a_folder_strictly_older_than_the_release_is_stale(self):
        month = Release(f"{FDC}/legacy.zip", "2018-04")
        for folder, stale in (("2018-04", False), ("2018-04-02", False),  # a prefix of the other is the same release
                              ("2018-05", False), ("2019-01-15", False),  # a later (re-published) folder passes
                              ("2018-03", True), ("2017-12-31", True)):
            with self.subTest(folder=folder):
                selected, requests = self.stage(archive_bytes(f"FoodData_Central_sr_legacy_food_csv_{folder}"),
                                                release=month)
                if stale:
                    self.assertIsInstance(selected, MissingUSDATables)
                    self.assertRegex(str(selected), rf"stale \(folder names {folder}\) after 3 attempts")
                    self.assertEqual(len(requests), 3)
                else:
                    self.assertEqual((selected, len(requests)), (month, 1))
        # A day release against a folder with only the month (and the reverse) is a prefix match too.
        selected, _ = self.stage(archive_bytes(FOUNDATION_FOLDER.format("2026-10")))
        self.assertEqual(selected, LATEST)

    def test_a_folder_later_than_the_release_passes(self):
        selected, requests = self.stage(archive_bytes(FOUNDATION_FOLDER.format("2026-11-02")))
        self.assertEqual((selected, len(requests)), (LATEST, 1))

    def test_no_release_folder_is_no_evidence_either_way(self):
        for folder in (None, "release", "FoodData_Central_csv", "FoodData_Central_foundation_food_csv"):
            with self.subTest(folder=folder):
                selected, requests = self.stage(archive_bytes(folder))
                self.assertEqual((selected, len(requests)), (LATEST, 1))


class FakeConnection:
    def __enter__(self):
        return self

    def __exit__(self, *exc):
        return None


class RunTests(unittest.TestCase):
    """run_etl.run() with the USDA site, the database and the catalog merge replaced."""

    def setUp(self):
        self.directory = Path(self.enterContext(TemporaryDirectory(dir="/tmp")))
        self.parquet, archive = write_fixture(self.directory)
        self.good = archive.read_bytes()
        self.digest = hashlib.sha256(self.good).hexdigest()
        self.served = {"/foundation.zip": self.good, "/sr.zip": self.good}
        self.requests = []
        self.load_batch = self.patch("run_etl.load_batch", return_value={})
        self.connect = self.patch("run_etl.connect", side_effect=FakeConnection)
        # The import comparison reads the catalog: an empty one here (tests/test_conditions.py reads a real one), and
        # a dry run never connects, whatever the environment says.
        self.patch("comparison.read_batch", return_value=comparison.CatalogRead())
        self.patch("comparison.read_scope", return_value={})
        self.patch("comparison.read_brands", return_value=set())
        self.patch("run_etl.database_configured", return_value=False)
        self.patch("run_etl.refuse_staples_over_full_bls")
        self.patch("run_etl.resolve_usda", return_value={
            "foundation_food": [Release(f"{FDC}/foundation.zip", "2026-10-29")],
            "sr_legacy_food": [Release(f"{FDC}/sr.zip", "2026-10-29")]})

        def handler(request):
            self.requests.append(request)
            return httpx.Response(200, content=self.served[request.url.path])

        self.patch("httpx.Client", side_effect=lambda **kwargs: REAL_CLIENT(transport=httpx.MockTransport(handler),
                                                                           **kwargs))

    def patch(self, target, **kwargs):
        patcher = mock.patch(target, **kwargs)
        self.addCleanup(patcher.stop)
        return patcher.start()

    def run_cli(self, *argv):
        with mock.patch.object(sys, "argv", ["run_etl.py", "--memory-mb", "128", *argv]), \
                redirect_stdout(io.StringIO()) as out, redirect_stderr(io.StringIO()):
            run_etl.run(run_etl.arguments())
        return [json.loads(line) for line in out.getvalue().splitlines()]

    def usda_sources(self, *extra, foundation=None, sr_legacy=None):
        """A write of both USDA kinds: the widest write left. `--source all` never writes since CB1 (D474): OFF is
        written only as a catalog release, so OFF, BLS and USDA no longer share a write."""
        return self.run_cli("--source", "usda", "--write", "--foundation-sha256", foundation or self.digest,
                            "--sr-legacy-sha256", sr_legacy or self.digest, *extra)

    # Ticket 1: a write binds to the archive the dry run checked.

    def test_a_dry_run_needs_no_digest_and_prints_it(self):
        [line] = self.run_cli("--source", "foundation")
        self.assertEqual((line["mode"], line["sha256"], line["source_release"]), ("dry-run", self.digest, "2026-10-29"))
        self.load_batch.assert_not_called()

    def test_a_write_without_the_digest_is_refused_before_anything_happens(self):
        for argv, flag in ((("--source", "foundation"), "--foundation-sha256"),
                           (("--source", "sr-legacy"), "--sr-legacy-sha256"),
                           (("--source", "usda", "--foundation-sha256", self.digest), "--sr-legacy-sha256")):
            with self.subTest(argv=argv):
                with self.assertRaisesRegex(ValueError, f"pass {flag} <sha256 from the dry run>"):
                    self.run_cli(*argv, "--write")
        self.connect.assert_not_called()
        self.load_batch.assert_not_called()
        self.assertEqual(self.requests, [])

    def test_an_all_source_write_is_refused_before_anything_happens(self):
        """CB1: `--source all` includes OFF, and OFF is written only as a catalog release of one market."""
        for argv in (("--source", "all", "--foundation-sha256", self.digest, "--sr-legacy-sha256", self.digest),
                     ("--source", "all"),  # the market refusal comes before the digest one
                     ("--source", "all", "--no-bls-csv", "--off-parquet", str(self.parquet), "--foundation-sha256",
                      self.digest, "--sr-legacy-sha256", self.digest)):
            with self.subTest(argv=argv), self.assertRaisesRegex(ValueError, "never with --source all"):
                self.run_cli(*argv, "--write")
        self.connect.assert_not_called()
        self.load_batch.assert_not_called()
        self.assertEqual(self.requests, [])

    def test_a_write_with_the_matching_digest_goes_through(self):
        [line] = self.run_cli("--source", "foundation", "--write", "--foundation-sha256", self.digest)
        self.assertEqual((line["mode"], line["sha256"]), ("write", self.digest))
        self.load_batch.assert_called()

    def test_a_digest_mismatch_fails_before_any_row_is_read_or_written_and_is_not_retried(self):
        wrong = "0" * 64
        usda_rows = self.patch("run_etl.usda_rows")
        extract = self.patch("download.extract_usda")
        with self.assertRaises(ValueError) as caught:
            self.run_cli("--source", "foundation", "--write", "--foundation-sha256", wrong)
        self.assertNotIsInstance(caught.exception, MissingUSDATables)
        for part in ("foundation_food", self.digest, wrong, "rerun the dry run"):
            self.assertIn(part, str(caught.exception))
        extract.assert_not_called()  # the digest is checked before the archive is opened
        usda_rows.assert_not_called()
        self.load_batch.assert_not_called()
        self.assertEqual(len(self.requests), 1)

    def test_a_local_archive_is_checked_against_the_digest_too(self):
        local = self.directory / "foundation.zip"
        local.write_bytes(self.good)
        with mock.patch("run_etl.extract_usda") as extract:
            with self.assertRaisesRegex(ValueError, "foundation_food.*rerun the dry run"):
                self.run_cli("--source", "foundation", "--foundation-zip", str(local), "--write",
                             "--foundation-sha256", "f" * 64)
            extract.assert_not_called()  # the archive is not even opened
        self.load_batch.assert_not_called()
        [line] = self.run_cli("--source", "foundation", "--foundation-zip", str(local), "--write",
                              "--foundation-sha256", self.digest)
        self.assertEqual(line["sha256"], self.digest)

    def test_a_digest_flag_is_exactly_64_lowercase_hex(self):
        for bad in ("abc", "A" * 64, "g" * 64, "a" * 63, "a" * 65):
            with self.subTest(bad=bad):
                err = io.StringIO()
                with redirect_stderr(err), self.assertRaises(SystemExit):
                    with mock.patch.object(sys, "argv", ["run_etl.py", "--foundation-sha256", bad]):
                        run_etl.arguments()
                self.assertIn("expected exactly 64 lowercase hex characters", err.getvalue())

    def test_an_older_complete_archive_under_the_newest_url_is_not_imported(self):
        older = archive_bytes(FOUNDATION_FOLDER.format("2026-04-30"), base=self.good)
        self.assertNotEqual(hashlib.sha256(older).hexdigest(), self.digest)  # repacking changes the bytes: pin the served ones
        self.served["/foundation.zip"] = older
        with self.assertRaisesRegex(MissingUSDATables, r"2026-10-29: stale \(folder names 2026-04-30\) after 3 attempts"):
            self.run_cli("--source", "foundation", "--write", "--foundation-sha256", hashlib.sha256(older).hexdigest())
        self.assertEqual(len(self.requests), 3)  # retried, so the digest passed and the folder check is what refused
        self.load_batch.assert_not_called()

    # Ticket 2: everything is staged before the first write.

    def test_a_staging_failure_commits_no_batch(self):
        """Codex's request: a staging failure of one USDA kind must leave the other unwritten."""
        stale_digest = hashlib.sha256(STALE).hexdigest()  # the pin of the failing kind matches what is served: this is retry exhaustion
        for failing, pins in (("/foundation.zip", {"foundation": stale_digest}), ("/sr.zip", {"sr_legacy": stale_digest})):
            with self.subTest(failing=failing):
                self.served = {"/foundation.zip": self.good, "/sr.zip": self.good, failing: STALE}
                self.requests.clear()
                with self.assertRaisesRegex(MissingUSDATables,
                                            "missing USDA CSV tables: food.csv, food_nutrient.csv; still incomplete after 3 attempts"):
                    self.usda_sources(**pins)
                self.load_batch.assert_not_called()
                self.assertEqual([request.url.path for request in self.requests].count(failing), 3)

    def test_a_digest_mismatch_of_the_second_kind_commits_no_batch(self):
        with self.assertRaisesRegex(ValueError, f"sr_legacy_food: the staged archive has sha256 {self.digest}.*rerun the dry run") as caught:
            self.usda_sources(sr_legacy="1" * 64)
        self.assertNotIsInstance(caught.exception, MissingUSDATables)
        self.assertEqual([request.url.path for request in self.requests], ["/foundation.zip", "/sr.zip"])  # no retry
        self.load_batch.assert_not_called()

    def test_every_kind_is_staged_before_the_first_write_and_the_archive_is_dropped(self):
        events = []
        real_stage = run_etl.stage_kind

        def stage(*args, **kwargs):
            staged = real_stage(*args, **kwargs)
            self.assertFalse((staged.directory / "release.zip").exists())  # /tmp is memory on Cloud Run
            events.append("stage")
            return staged

        self.patch("run_etl.stage_kind", side_effect=stage)
        self.load_batch.side_effect = lambda conn, foods, *market: events.append("write") or {}
        lines = self.usda_sources()
        self.assertEqual(events[:2], ["stage", "stage"])
        self.assertIn("write", events[2:])
        self.assertNotIn("stage", events[2:])
        self.assertEqual([line["release"] for line in lines], ["foundation_food", "sr_legacy_food"])

    def test_a_usda_processing_error_writes_nothing(self):
        """USDA rows are read in the staging phase, so a failure there happens before anything is written."""
        self.patch("run_etl.usda_rows", side_effect=ValueError("malformed CSV"))
        with self.assertRaisesRegex(ValueError, "malformed CSV"):
            self.usda_sources()
        self.load_batch.assert_not_called()

    # Ticket B: every selected source is validated in full before the first write.

    def sr_legacy_archive(self, food_csv: str) -> bytes:
        out = io.BytesIO()
        with zipfile.ZipFile(out, "w") as archive:
            archive.writestr("release/food.csv", food_csv)
            archive.writestr("release/food_nutrient.csv", "fdc_id,nutrient_id,amount\n12345,1008,48\n")
        return out.getvalue()

    def test_an_off_parquet_missing_a_required_column_fails_the_dry_run_before_any_usda_row_is_read(self):
        broken = self.directory / "broken.parquet"
        with duckdb.connect() as db:
            db.execute("CREATE TABLE products AS SELECT '012345678905' AS code, ['en:germany'] AS countries_tags, "
                       "['en:non-alcoholic-foods'] AS categories_tags, "
                       "[{'lang':'en', 'text':'Oats'}] AS product_name, '100g' AS nutrition_data_per")  # no nutriments
            db.execute("COPY products TO ? (FORMAT PARQUET)", [str(broken)])
        usda_rows = self.patch("run_etl.usda_rows")
        with self.assertRaisesRegex(ValueError, "OFF Parquet projection missing fields: nutriments"):
            self.run_cli("--source", "all", "--no-bls-csv", "--off-parquet", str(broken))
        usda_rows.assert_not_called()  # the schema is checked before any USDA row is read
        self.connect.assert_not_called()  # a dry run never connects
        self.load_batch.assert_not_called()

    def test_an_sr_legacy_csv_that_cannot_be_read_fails_before_foundation_is_written(self):
        broken = self.sr_legacy_archive("fdc_id,food_category_id\n12345,9\n")  # no description column
        self.served["/sr.zip"] = broken
        with self.assertRaises(duckdb.Error):
            self.usda_sources(sr_legacy=hashlib.sha256(broken).hexdigest())
        self.assertEqual([request.url.path for request in self.requests], ["/foundation.zip", "/sr.zip"])  # both staged
        self.load_batch.assert_not_called()  # Foundation was fine, and still is not written

    def test_a_malformed_bls_extract_row_fails_before_any_write(self):
        path = self.directory / "bls.csv"
        write_csv(path, [csv_row("B100000", "Brot"), csv_row("B100001", "Brot zwei", fat="x")])  # the digest fits
        with self.assertRaisesRegex(ValueError, "is not a number"):
            self.run_cli("--source", "bls", "--bls-csv", str(path), "--write")
        self.load_batch.assert_not_called()

    def record_loads(self) -> list[tuple[str, str | None]]:
        """load_batch replaced by a double of its signature (conn, foods, market=None): (source tag, market) per
        non-empty batch."""
        written = []

        def load(conn, foods, market=None):
            if foods:
                written.append((next(tag for tag in ORDER if f":{tag}" in foods[0].version), market))
            return {}

        self.load_batch.side_effect = load
        return written

    def test_a_clean_usda_write_goes_foundation_then_sr_legacy(self):
        # Pins the write order, which the old code had too; the failure tests above are what prove D323's change.
        loads = self.record_loads()
        lines = self.usda_sources()
        written = [tag for tag, _ in loads]
        self.assertEqual(list(dict.fromkeys(written)), list(ORDER[:2]))  # each kind once, in this order
        self.assertEqual(written, sorted(written, key=ORDER.index))  # and never interleaved
        self.assertEqual({market for _, market in loads}, {None})  # --market is OFF-only
        self.assertEqual([line["release"] for line in lines], ["foundation_food", "sr_legacy_food"])

    def test_an_off_market_run_hands_the_market_to_every_batch_it_writes(self):
        """`--source off --market DE --write` (PR B: a catalog release, never batch by batch): a partial run is
        refused; a complete one opens a release of DE (its scope in the identity), compares each batch before it is
        staged and stages the plan for DE (release.stage_batch writes the release's market into every row, the change
        history's market). load_batch and the market steps (seen, rejected, retirement) wait for the promote."""
        loads = self.record_loads()
        doubles = [self.patch(f"run_etl.{name}") for name in ("mark_seen", "mark_rejected", "retire_unseen")]
        with self.assertRaisesRegex(ValueError, "pass --full"):
            self.run_cli("--source", "off", "--market", "DE", "--limit", "100", "--off-parquet", str(self.parquet),
                         "--write")
        sha = hashlib.sha256(self.parquet.read_bytes()).hexdigest()
        staged = []

        def stage(conn, release, lease, batch_no, foods, reviews, cursor, tally, rejected=(), *, plan=None):
            staged.append((release.key.market, [food.external_id for food, *_ in plan.staged], len(plan.carried)))
            return len(plan.staged), len(plan.carried)

        self.patch("run_etl.database_size", return_value=0)
        self.patch("run_etl.open_release_of", return_value=None)
        opened = self.patch("run_etl.open_release", side_effect=lambda conn, key, lease, **_: (
            "new", CatalogRelease(uuid.uuid4(), key, "staging", tally={})))
        self.patch("run_etl.stage_batch", side_effect=stage)
        validate = self.patch("run_etl.validate_release", return_value=(None, {}))
        self.patch("run_etl.release_lease")
        self.patch("run_etl.written_counts", return_value={"staged": 1, "carried": 0})
        for flags, scope in (((), "complete"), (("--incremental",), "incremental")):
            with self.subTest(scope=scope):
                staged.clear()
                [line] = self.run_cli("--source", "off", "--market", "DE", "--full", "--off-parquet", str(self.parquet),
                                      "--write", "--stage-only", "--input-sha256", sha, *flags)
                self.assertEqual((opened.call_args.args[1].market, opened.call_args.args[1].scope), ("DE", scope))
                self.assertEqual(staged, [("DE", ["012345678905"], 0)])  # the fixture's one DE row: added, staged
                comparison = validate.call_args.args[4]
                self.assertEqual((comparison["market"], comparison["complete"], comparison["counts"]["added"]),
                                 ("DE", scope == "complete", 1))
                self.assertEqual((line["market"], line["release_scope"], line["outcome"]), ("DE", scope, "staged"))
        self.assertEqual(loads, [])
        for double in doubles:
            double.assert_not_called()

    # Ticket C: a digest for every USDA write, and one staged copy is hashed and extracted.

    def local_zip(self) -> Path:
        local = self.directory / "local.zip"
        local.write_bytes(self.good)
        return local

    def test_a_local_archive_write_without_a_digest_is_refused_before_connecting(self):
        local = self.local_zip()
        stage = self.patch("run_etl.stage_kind")
        for argv, flag in ((("--source", "foundation", "--foundation-zip", str(local)), "--foundation-sha256"),
                           (("--source", "sr-legacy", "--sr-legacy-zip", str(local)), "--sr-legacy-sha256"),
                           (("--source", "usda", "--foundation-zip", str(local), "--sr-legacy-zip", str(local),
                             "--foundation-sha256", self.digest), "--sr-legacy-sha256")):
            with self.subTest(argv=argv):
                with self.assertRaisesRegex(ValueError, f"pass {flag} <sha256 from the dry run>"):
                    self.run_cli(*argv, "--write")
        self.connect.assert_not_called()
        stage.assert_not_called()
        self.load_batch.assert_not_called()
        self.assertEqual(self.requests, [])

    def test_a_local_archive_dry_run_needs_no_digest(self):
        [line] = self.run_cli("--source", "foundation", "--foundation-zip", str(self.local_zip()))
        self.assertEqual((line["mode"], line["sha256"]), ("dry-run", self.digest))
        self.assertNotIn("source_release", line)
        self.assertEqual(self.requests, [])
        self.load_batch.assert_not_called()

    def test_a_local_archive_is_hashed_and_extracted_from_one_staged_copy(self):
        local = self.local_zip()
        real_copy, real_hash, real_extract = shutil.copyfile, run_etl.file_sha256, run_etl.extract_usda
        seen = {}

        def copy_then_replace(source, destination):
            seen["copy"] = Path(destination)
            result = real_copy(source, destination)
            Path(source).write_bytes(b"replaced after the copy, not a zip")
            return result

        def hash_it(path):
            seen["hash"] = Path(path)
            return real_hash(path)

        def extract_it(archive, directory, *args, **kwargs):
            seen["extract"] = Path(archive)
            return real_extract(archive, directory, *args, **kwargs)

        def stage(*args, **kwargs):
            staged = real_stage(*args, **kwargs)
            seen["left_behind"] = (staged.directory / "release.zip").exists()
            return staged

        real_stage = run_etl.stage_kind
        self.patch("shutil.copyfile", side_effect=copy_then_replace)
        self.patch("run_etl.file_sha256", side_effect=hash_it)
        self.patch("run_etl.extract_usda", side_effect=extract_it)
        self.patch("run_etl.stage_kind", side_effect=stage)
        [line] = self.run_cli("--source", "foundation", "--foundation-zip", str(local), "--write",
                              "--foundation-sha256", self.digest)
        self.assertEqual(line["sha256"], self.digest)  # the bytes that were copied, not the replacement
        self.assertEqual(line["counts"]["accepted"], 1)
        self.load_batch.assert_called()
        self.assertEqual({seen["hash"], seen["extract"]}, {seen["copy"]})
        self.assertNotEqual(seen["copy"], local)
        self.assertEqual(seen["copy"].name, "release.zip")
        self.assertFalse(seen["left_behind"])  # dropped once extracted: /tmp is memory on Cloud Run


if __name__ == "__main__":
    unittest.main()
