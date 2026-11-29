"""Staging before writing: the digest pin, the release folder check, and "nothing is written until everything is
staged" (needs httpx and duckdb like test_etl.py; no network, no database)."""

import hashlib
import io
import json
import sys
import unittest
import zipfile
from contextlib import redirect_stderr, redirect_stdout
from pathlib import Path
from tempfile import TemporaryDirectory
from unittest import mock

import httpx

import run_etl
from download import FDC, MissingUSDATables, Release, stage_usda
from superseded import Supersession
from test_etl import write_fixture

REAL_CLIENT = httpx.Client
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

    def all_sources(self, *extra, foundation=None, sr_legacy=None):
        return self.run_cli("--source", "all", "--no-bls-csv", "--off-parquet", str(self.parquet), "--write",
                            "--foundation-sha256", foundation or self.digest, "--sr-legacy-sha256", sr_legacy or self.digest,
                            *extra)

    # Ticket 1: a write binds to the archive the dry run checked.

    def test_a_dry_run_needs_no_digest_and_prints_it(self):
        [line] = self.run_cli("--source", "foundation")
        self.assertEqual((line["mode"], line["sha256"], line["source_release"]), ("dry-run", self.digest, "2026-10-29"))
        self.load_batch.assert_not_called()

    def test_a_write_without_the_digest_is_refused_before_anything_happens(self):
        for argv, flag in ((("--source", "foundation"), "--foundation-sha256"),
                           (("--source", "sr-legacy"), "--sr-legacy-sha256"),
                           (("--source", "usda", "--foundation-sha256", self.digest), "--sr-legacy-sha256"),
                           (("--source", "all", "--sr-legacy-sha256", self.digest), "--foundation-sha256")):
            with self.subTest(argv=argv):
                with self.assertRaisesRegex(ValueError, f"pass {flag} <sha256 from the dry run>"):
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

    def test_a_local_archive_needs_no_digest_to_be_written(self):
        local = self.directory / "foundation.zip"
        local.write_bytes(self.good)
        [line] = self.run_cli("--source", "foundation", "--foundation-zip", str(local), "--write")
        self.assertNotIn("source_release", line)
        self.load_batch.assert_called()
        self.assertEqual(self.requests, [])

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
        """Codex's request: a Foundation staging failure must leave OFF, SR Legacy and BLS unwritten."""
        stale_digest = hashlib.sha256(STALE).hexdigest()  # the pin of the failing kind matches what is served: this is retry exhaustion
        for failing, pins in (("/foundation.zip", {"foundation": stale_digest}), ("/sr.zip", {"sr_legacy": stale_digest})):
            with self.subTest(failing=failing):
                self.served = {"/foundation.zip": self.good, "/sr.zip": self.good, failing: STALE}
                self.requests.clear()
                off_rows = self.patch("run_etl.off_rows")
                with self.assertRaisesRegex(MissingUSDATables,
                                            "missing USDA CSV tables: food.csv, food_nutrient.csv; still incomplete after 3 attempts"):
                    self.all_sources(**pins)
                self.load_batch.assert_not_called()
                off_rows.assert_not_called()
                self.assertEqual([request.url.path for request in self.requests].count(failing), 3)

    def test_a_digest_mismatch_of_the_second_kind_commits_no_batch(self):
        off_rows = self.patch("run_etl.off_rows")
        with self.assertRaisesRegex(ValueError, f"sr_legacy_food: the staged archive has sha256 {self.digest}.*rerun the dry run") as caught:
            self.all_sources(sr_legacy="1" * 64)
        self.assertNotIsInstance(caught.exception, MissingUSDATables)
        self.assertEqual([request.url.path for request in self.requests], ["/foundation.zip", "/sr.zip"])  # no retry
        self.load_batch.assert_not_called()
        off_rows.assert_not_called()

    def test_every_kind_is_staged_before_the_first_write_and_the_archive_is_dropped(self):
        events = []
        real_stage = run_etl.stage_kind

        def stage(*args, **kwargs):
            staged = real_stage(*args, **kwargs)
            self.assertFalse((staged.directory / "release.zip").exists())  # /tmp is memory on Cloud Run
            events.append("stage")
            return staged

        self.patch("run_etl.stage_kind", side_effect=stage)
        self.load_batch.side_effect = lambda conn, foods: events.append("write") or {}
        lines = self.all_sources()
        self.assertEqual(events[:2], ["stage", "stage"])
        self.assertIn("write", events[2:])
        self.assertNotIn("stage", events[2:])
        self.assertEqual([line["release"] for line in lines], ["foundation_food", "sr_legacy_food", "bls", "off"])

    def test_a_usda_processing_error_in_an_all_source_write_never_reads_off(self):
        """USDA and BLS are processed before OFF, so a failure there happens before OFF writes anything."""
        off_rows = self.patch("run_etl.off_rows")
        self.patch("run_etl.usda_rows", side_effect=ValueError("malformed CSV"))
        with self.assertRaisesRegex(ValueError, "malformed CSV"):
            self.all_sources()
        off_rows.assert_not_called()
        self.load_batch.assert_not_called()

    # Ticket 3: superseded Foundation foods.

    def test_the_foundation_line_reports_the_superseded_list(self):
        entries = (Supersession("999", "12345", "2026-10-29", "9003", "applies"),
                   Supersession("12345", "998", "2026-10-29", "9004", "predecessor is in the release"),
                   Supersession("997", "12345", "2026-04-30", "9005", "another release"),
                   Supersession("996", "995", "2026-10-29", "9006", "successor is not in the release"))
        self.patch("run_etl.load_superseded", return_value=entries)
        [line] = self.run_cli("--source", "foundation", "--full")
        self.assertEqual(line["superseded"], {"listed": 4, "applicable": 1, "skipped": {
            "other_release": 1, "predecessor_in_release": 1, "successor_missing": 1}})
        # A limited run cannot prove a predecessor's absence.
        [line] = self.run_cli("--source", "foundation")
        self.assertEqual(line["superseded"]["skipped"]["limited_run"], 3)
        self.assertEqual(line["superseded"]["applicable"], 0)

    def test_a_write_retires_only_the_applicable_entries_and_reports_the_count(self):
        entries = (Supersession("999", "12345", "2026-10-29", "9003", "applies"),
                   Supersession("996", "995", "2026-10-29", "9006", "successor is not in the release"))
        self.patch("run_etl.load_superseded", return_value=entries)
        retire = self.patch("run_etl.retire_superseded", return_value=1)
        [line] = self.run_cli("--source", "foundation", "--full", "--write", "--foundation-sha256", self.digest)
        # The "no other source" exemption names the applicable predecessors only: 996 is listed but skipped, so a
        # food that also carries source 996 is not retired.
        retire.assert_called_once_with(mock.ANY, [("999", "12345")], ["999"])
        self.assertEqual(line["superseded"], {"listed": 2, "applicable": 1, "retired": 1,
                                              "skipped": {"successor_missing": 1}})

    def test_a_local_archive_applies_no_entry_and_sr_legacy_has_no_report(self):
        local = self.directory / "foundation.zip"
        local.write_bytes(self.good)
        self.patch("run_etl.load_superseded",
                   return_value=(Supersession("999", "12345", "2026-10-29", "9003", "applies"),))
        retire = self.patch("run_etl.retire_superseded")
        [line] = self.run_cli("--source", "foundation", "--foundation-zip", str(local), "--full", "--write")
        self.assertEqual(line["superseded"], {"listed": 1, "applicable": 0, "retired": 0,
                                              "skipped": {"not_an_official_release": 1}})
        retire.assert_not_called()
        [line] = self.run_cli("--source", "sr-legacy")
        self.assertNotIn("superseded", line)

    def test_an_invalid_list_fails_in_the_staging_phase(self):
        self.patch("run_etl.load_superseded", side_effect=ValueError("foundation_superseded.v1.json: broken"))
        with self.assertRaisesRegex(ValueError, "broken"):
            self.run_cli("--source", "foundation", "--write", "--foundation-sha256", self.digest)
        self.load_batch.assert_not_called()
        self.assertEqual(self.requests, [])


if __name__ == "__main__":
    unittest.main()
