"""off_de_report.py: the German country-of-sale report on a Parquet fixture built at run time, its pure helpers, and,
with RYFT_DE_REPORT_TEST_DSN (a throwaway migrated database; only nutrition-de-report.yml sets it), the measurement."""

import contextlib
import io
import json
import os
import re
import subprocess
import sys
import unittest
import uuid
from pathlib import Path
from tempfile import TemporaryDirectory
from unittest import mock

import duckdb

import off_de_report
from extract import connection, off_rows
from import_pg import IMPORT_NAMESPACE
from off_de_report import (BARCODE_SQL, COUNTRY, check_digit, german_prefix, main, nearest_rank, pack_size,
                           prefilter_reason, private_label, project, variant_signature)
from transform import gtin

ETL_DIR = Path(__file__).resolve().parents[1]
REPO = Path(__file__).resolve().parents[3]


def ean(body: str) -> str:
    code = body + check_digit(body)
    assert gtin(code) is not None, code
    return code


A = ean("400638133393")  # 4006381333931, German prefix
B = ean("400000000001")
C = "012345678905"  # UPC-A with a leading zero
D = "0012345678905"  # the same GTIN as C, another code
F = ean("400000000002")  # German prefix, sold in France only
K = ean("400000000003")  # obsolete
M = ean("500000000001")  # nutrition per 100 ml
N = ean("401234567890")
O = ean("590000000001")
P = ean("900000000001")  # Austria only
G = A[:-1] + str((int(A[-1]) + 1) % 10)  # A with a wrong check digit
DE = ["en:germany"]

# code, countries_tags, name, nutrition_data_per, obsolete, brands, product_quantity, product_quantity_unit, quantity
ROWS = [
    (A, DE, "Vollmilch 3,5 % Fett", "100g", False, "ja!", "1000", "g", None),
    (B, ["en:austria", "en:germany"], "Vollmilch 1,5 % Fett", "100g", False, "JA!, Rewe", "1000", "g", None),
    (C, DE, "Joghurt zuckerfrei", "100g", False, "Milbona", "500", "g", None),
    (D, DE, "Joghurt", "100g", False, "MILBONA", None, "g", "500 g"),
    (A, DE, "Vollmilch 3,5 % Fett", "100g", False, "ja!", "1000", "g", None),  # the same code twice
    (G, DE, "Brot", "100g", False, "Bäckerei", None, "g", None),  # invalid_barcode_checksum (check digit)
    ("123", DE, "Kurz", "100g", False, None, None, "g", None),  # prefilter: bad length
    (None, DE, "Ohne Code", "100g", False, None, None, "g", None),  # prefilter: no code
    ("40063813339ab", DE, "Buchstaben", "100g", False, None, None, "g", None),  # prefilter: non-digit
    (K, DE, "Alt", "100g", True, None, None, "g", None),  # prefilter: obsolete
    ("1234567890", DE, "Zehn Ziffern", "100g", False, None, None, "g", None),  # not a GTIN length
    (M, DE, "Saft", "100ml", False, None, None, "g", None),  # unverified_100g_basis
    (N, DE, "Haferflocken", "100g", False, "Alnatura", "500", "g", None),  # not a private label
    (O, DE, "Joghurt", "100g", False, "Milbona", "1000", "g", None),  # pack size variant of D
    (F, ["en:france"], "Käse", "100g", False, None, None, "g", None),
    (P, ["en:austria"], "Topfen", "100g", False, None, None, "g", None),
]
NUTRIMENTS = ("[{'name':'energy-kcal','100g':170.0},{'name':'proteins','100g':10.0},"
              "{'name':'carbohydrates','100g':10.0},{'name':'fat','100g':10.0}]")


def write_fixture(path: Path) -> Path:
    """The OFF columns the import checks (code VARCHAR, the tags VARCHAR[], product_name and nutriments as lists of
    structs), plus obsolete, brands and the pack size columns. Row order is file order."""
    with duckdb.connect() as db:
        db.execute("""CREATE TABLE fixture_rows (n INTEGER, code VARCHAR, countries VARCHAR[], name VARCHAR,
            per VARCHAR, obsolete BOOLEAN, brands VARCHAR, pq VARCHAR, pqu VARCHAR, qty VARCHAR)""")
        db.executemany("INSERT INTO fixture_rows VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
                       [[n, *row] for n, row in enumerate(ROWS)])
        db.execute(f"""
            CREATE TABLE products AS SELECT code, countries AS countries_tags,
                ['en:non-alcoholic-foods'] AS categories_tags, [{{'lang':'de', 'text':name}}] AS product_name,
                {NUTRIMENTS} AS nutriments, per AS nutrition_data_per, obsolete, brands,
                pq AS product_quantity, pqu AS product_quantity_unit, qty AS quantity
            FROM fixture_rows ORDER BY n
        """)
        db.execute("COPY products TO ? (FORMAT PARQUET)", [str(path)])
    return path


def run_cli(*args: str) -> tuple[int, dict | None, str]:
    """main() in process: its exit code, the JSON it printed, and stderr."""
    out, err = io.StringIO(), io.StringIO()
    with contextlib.redirect_stdout(out), contextlib.redirect_stderr(err):
        code = main(list(args))
    return code, (json.loads(out.getvalue()) if code == 0 else None), err.getvalue()


def no_network(test: unittest.TestCase) -> None:
    """Any socket connection or HTTP client fails the test."""
    def refuse(*_args, **_kwargs):
        raise AssertionError("the report touched the network")
    for target in ("socket.socket.connect", "socket.create_connection", "off_de_report.httpx.Client",
                   "download.httpx.Client"):
        test.enterContext(mock.patch(target, side_effect=refuse))


class ReportTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.directory = Path(cls.enterClassContext(TemporaryDirectory(dir="/tmp")))
        cls.parquet = write_fixture(cls.directory / "off.parquet")
        # Every test runs against the same output: assert all of it, so one CI run names every failure.
        with mock.patch("socket.socket.connect", side_effect=AssertionError("network")), \
                mock.patch("off_de_report.httpx.Client", side_effect=AssertionError("network")):
            cls.code, cls.report, cls.stderr = run_cli("report", "--off-parquet", str(cls.parquet), "--full",
                                                       "--memory-mb", "128")

    def test_runs_offline(self):
        self.assertEqual(self.code, 0, self.stderr)
        self.assertEqual((self.report["kind"], self.report["source"], self.report["scan"], self.report["country"]),
                         ("off_de_report", "local", "full", COUNTRY))
        self.assertRegex(self.report["revision"], r"^local-[0-9a-f]{64}$")

    def test_no_network_with_local_parquet(self):
        no_network(self)
        code, report, stderr = run_cli("report", "--off-parquet", str(self.parquet), "--limit", "5", "--memory-mb", "128")
        self.assertEqual(code, 0, stderr)
        self.assertEqual((report["rows_in"], report["scan"]), (5, "limit 5"))

    def test_country_of_sale_not_prefix(self):
        report = self.report
        self.assertEqual(report["rows_in"], 14)  # every row with en:germany, also B (Austria and Germany)
        self.assertEqual(report["german_prefix_400_440"], 6)  # A twice, B, G, K, N among them
        self.assertEqual(report["whole_file"], {
            "rows": 16, "sold_in_germany": 14, "german_prefix_400_440": 7,
            "german_prefix_not_sold_in_germany": 1, "sold_in_germany_without_german_prefix": 8,
        })

    def test_accepted_and_reasons(self):
        report = self.report
        self.assertEqual((report["accepted"], report["rejected"]), (7, 7))
        self.assertEqual(report["accepted"] + report["rejected"], report["rows_in"])
        self.assertEqual(report["reject_reasons"], {
            "invalid_barcode_checksum": 2, "prefilter_bad_length": 1, "prefilter_no_code": 1,
            "prefilter_non_digit": 1, "prefilter_obsolete": 1, "unverified_100g_basis": 1,
        })
        self.assertEqual(report["invalid_barcode_checksum_detail"], {"check_digit": 1, "not_a_gtin_length": 1})

    def test_duplicate_gtins(self):
        duplicates = self.report["duplicate_gtins"]
        self.assertEqual((duplicates["gtins_with_several_rows"], duplicates["rows_in_them"],
                          duplicates["gtins_with_several_codes"], duplicates["gtins_with_several_accepted"]), (2, 4, 1, 2))
        self.assertEqual(duplicates["top"], [
            {"gtin": "00012345678905", "rows": 2, "codes": 2, "accepted": 2},
            {"gtin": A.zfill(14), "rows": 2, "codes": 1, "accepted": 2},
        ])

    def test_private_labels(self):
        private = self.report["private_label"]
        self.assertEqual((private["count"], private["share_of_accepted"], private["heuristic"]), (6, 0.8571, True))
        self.assertEqual(private["by_brand"], {"ja": 3, "milbona": 3})

    def test_variants(self):
        variants = self.report["variants"]
        self.assertEqual(variants, {
            "heuristic": True, "accepted_without_brand": 0, "groups": 3, "groups_with_variants": 2,
            "distinct_variants_in_them": 5, "by_dimension": {"fat": 1, "sugar_free": 1, "pack_size": 1},
        })

    def test_leading_zeros(self):
        self.assertEqual(self.report["leading_zeros"], {
            "code_parquet_type": "VARCHAR", "code_kept_as_text": True, "codes_starting_with_0": 2,
            "int_would_lose_digits": 2, "gtin_violations": 0, "gtin_keeps_leading_zeros": True,
        })

    def test_no_product_names_in_output(self):
        text = json.dumps(self.report)
        for row in ROWS:
            self.assertNotIn(row[2], text)

    def test_prefilter_matches_the_import(self):
        """The rows the report lets through are the rows extract.off_rows reads, restricted to Germany."""
        with connection(self.directory, 128) as db:
            imported = sorted(row["code"] for batch in off_rows(db, str(self.parquet), None, 100) for row in batch
                              if COUNTRY in row["countries_tags"])
            _, rows = off_de_report.german_rows(db, str(self.parquet), None, 100)
            passed = sorted(row["code"] for batch in rows for row in batch if prefilter_reason(row) is None)
        self.assertEqual(passed, imported)
        self.assertEqual(len(passed), 10)

    def test_cli_subprocess(self):
        result = subprocess.run([sys.executable, "off_de_report.py", "report", "--off-parquet", str(self.parquet),
                                 "--limit", "3", "--memory-mb", "128", "--out", str(self.directory / "out.json")],
                                cwd=ETL_DIR, capture_output=True, text=True, timeout=120)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(json.loads(result.stdout), json.loads((self.directory / "out.json").read_text()))

    def test_revision_and_local_are_exclusive(self):
        with contextlib.redirect_stderr(io.StringIO()), self.assertRaises(SystemExit):
            main(["report", "--off-parquet", str(self.parquet), "--revision", "a" * 40])
        with contextlib.redirect_stderr(io.StringIO()), self.assertRaises(SystemExit):
            main(["report", "--revision", "not-a-sha"])

    def test_pinned_revision_url(self):
        args = off_de_report.arguments(["report", "--revision", "b" * 40])
        no_network(self)
        pinned = off_de_report.release(args)
        self.assertEqual((pinned.location, pinned.version),
                         (f"https://huggingface.co/datasets/openfoodfacts/product-database/resolve/{'b' * 40}/food.parquet",
                          "b" * 40))


class HelperTests(unittest.TestCase):
    def test_german_prefix(self):
        cases = {"4006381333931": True, "04006381333931": True, "4401234567890": True, "4411234567890": False,
                 "3991234567890": False, "40012345": True, "012345678905": False, "14006381333931": False,
                 "400638133393a": False, None: False}
        for code, expected in cases.items():
            with self.subTest(code=code):
                self.assertIs(german_prefix(code), expected)

    def test_prefilter_reason_order(self):
        cases = [({"code": None}, "no_code"), ({"code": "1234567"}, "bad_length"), ({"code": "123456789012345"}, "bad_length"),
                 ({"code": "1234567x"}, "non_digit"), ({"code": A, "_ryft_obsolete": True}, "obsolete"),
                 ({"code": A, "_ryft_obsolete": False}, None)]
        for row, expected in cases:
            with self.subTest(row=row):
                self.assertEqual(prefilter_reason(row), expected)

    def test_gtin_keeps_leading_zeros(self):
        for code in (C, D, ean("00000000001"), ean("000000000001"), ean("0000000000001")):
            with self.subTest(code=code):
                self.assertTrue(gtin(code).endswith(code))
                self.assertEqual(len(gtin(code)), 14)
                self.assertNotEqual(str(int(code)), code)  # an integer column would lose them

    def test_check_digit(self):
        self.assertEqual(check_digit("400638133393"), "1")
        self.assertEqual(check_digit("01234567890"), "5")

    def test_private_label(self):
        self.assertEqual(private_label("Gut & Günstig, Edeka"), "gutgunstig")
        self.assertEqual(private_label("Hersteller, GUT&GÜNSTIG"), "gutgunstig")
        self.assertEqual(private_label("K-Classic"), "kclassic")
        self.assertEqual(private_label("REWE Beste Wahl"), "rewebestewahl")
        self.assertEqual(private_label("dm Bio"), "dmbio")
        self.assertIsNone(private_label("Alnatura"))
        self.assertIsNone(private_label(None))
        self.assertIsNone(private_label(""))

    def test_variant_signature(self):
        self.assertEqual(variant_signature("Vollmilch 3,5 % Fett", "1000", "g"), ("vollmilch", (("3.5",), False, "1000g")))
        self.assertEqual(variant_signature("Vollmilch 1,5% Fett"), ("vollmilch", (("1.5",), False, None)))
        self.assertEqual(variant_signature("Frischkäse light"), ("frischkase", (("light",), False, None)))
        self.assertEqual(variant_signature("Cola Zero 1,5 l"), ("cola", ((), True, "1.5l")))
        self.assertEqual(variant_signature("Ketchup ohne Zucker", 500.0, "G"), ("ketchup", ((), True, "500g")))
        self.assertEqual(variant_signature("Joghurt", None, None, "500 g"), ("joghurt", ((), False, "500g")))

    def test_pack_size(self):
        self.assertEqual(pack_size("1,5", "l", None), "1.5l")
        self.assertEqual(pack_size(None, None, None), None)
        self.assertEqual(pack_size("abc", "g", "6 x 0,33 l"), "6x033l")

    def test_nearest_rank(self):
        samples = [float(n) for n in range(40, 0, -1)]
        self.assertEqual((nearest_rank(samples, 0.5), nearest_rank(samples, 0.95)), (20.0, 38.0))
        self.assertEqual(nearest_rank([3.0], 0.95), 3.0)
        with self.assertRaises(ValueError):
            nearest_rank([], 0.5)

    def test_projection_arithmetic(self):
        result = project(growth_bytes=1_000_000, wal_bytes=2_000_000, temp_bytes=300_000, batches_written=3,
                         written=1_000, de_accepted=100_000, batch_foods=400)
        self.assertEqual({key: value for key, value in result.items() if key != "arithmetic"}, {
            "bytes_per_food": 1000.0, "wal_bytes_per_food": 2000.0, "temp_bytes_per_batch": 100000.0,
            "staging_table_bytes_estimate": 400_000,
            "projected_catalog_bytes": 100_000_000, "projected_wal_bytes": 200_000_000, "import_peak_bytes": 200_500_000,
            "catalog_plus_peak_bytes": 300_500_000, "disk_bytes": 8 * 1024**3, "share_of_disk": 0.035,
        })
        self.assertEqual(len(result["arithmetic"]), 7)
        self.assertEqual(result["arithmetic"][0], "bytes per food = 1000000 B growth / 1000 foods written = 1,000.0 B")
        self.assertIn("not the COPY staging TEMP table", result["arithmetic"][3])
        self.assertIn("1,000.0 B x 400 foods in the largest batch = 400,000 B", result["arithmetic"][4])
        self.assertTrue(result["arithmetic"][-1].endswith("of 8 GiB (3.5 %)"), result["arithmetic"][-1])
        with self.assertRaises(ValueError):
            project(growth_bytes=1, wal_bytes=1, temp_bytes=0, batches_written=0, written=0, de_accepted=1)

    def test_measure_refuses_remote_databases(self):
        for dsn in ("postgres://u:p@db.example.com:5432/postgres", "host=10.0.0.5 dbname=x",
                    "host=localhost hostaddr=10.0.0.5 dbname=x"):
            with self.subTest(dsn=dsn), self.assertRaisesRegex(ValueError, "localhost"):
                off_de_report.local_dsn(dsn)
        self.assertEqual(off_de_report.local_dsn("postgres://u:p@localhost:5432/x"), "postgres://u:p@localhost:5432/x")
        with mock.patch.dict(os.environ, {"CLOUD_RUN_JOB": "nutrition-etl-job"}), self.assertRaisesRegex(ValueError, "Cloud Run"):
            off_de_report.local_dsn("postgres://u:p@localhost:5432/x")

    def test_measure_judges_the_libpq_environment(self):
        for env in ({"PGHOST": "db.example.com"}, {"PGHOSTADDR": "10.0.0.5"}, {"PGSERVICE": "prod"},
                    {"PGSERVICEFILE": "/tmp/pg_service.conf"}):
            with self.subTest(env=env), mock.patch.dict(os.environ, env), self.assertRaises(ValueError):
                off_de_report.local_dsn("dbname=x user=u")
        with self.assertRaisesRegex(ValueError, "service"):
            off_de_report.local_dsn("service=prod")
        with mock.patch.dict(os.environ, {"PGHOST": "db.example.com"}):
            # an explicit local host in the string wins over the environment
            self.assertEqual(off_de_report.local_dsn("host=localhost dbname=x"), "host=localhost dbname=x")
        with mock.patch.dict(os.environ, {"PGHOST": "/var/run/postgresql"}):
            self.assertEqual(off_de_report.local_dsn("dbname=x"), "dbname=x")

    def test_measure_checks_the_reached_target_before_writing(self):
        def conn(host, hostaddr=""):
            return mock.Mock(info=mock.Mock(host=host, hostaddr=hostaddr, port=5432, dbname="x"))
        err = io.StringIO()
        with contextlib.redirect_stderr(err):
            off_de_report.check_target(conn("localhost", "127.0.0.1"), "admin")
            off_de_report.check_target(conn("/tmp"), "writer")
            for remote in (conn("db.example.com"), conn("localhost", "10.0.0.5")):
                with self.subTest(host=remote.info.host, hostaddr=remote.info.hostaddr), \
                        self.assertRaisesRegex(ValueError, "not a database on localhost"):
                    off_de_report.check_target(remote, "admin")
        self.assertIn("admin target: host=localhost hostaddr=127.0.0.1 port=5432 dbname=x", err.getvalue())
        self.assertIn("admin target: host=db.example.com", err.getvalue())

    def test_measure_requires_the_throwaway_flag(self):
        with TemporaryDirectory(dir="/tmp") as directory:
            path = Path(directory) / "report.json"
            path.write_text("{}")
            code, _, stderr = run_cli("measure", "--report", str(path), "--dsn", "postgres://u:p@localhost/x")
        self.assertEqual(code, 1)
        self.assertIn("--throwaway-db", stderr)

    def test_barcode_sql_matches_the_store(self):
        source = (REPO / "backend/internal/store/nutrition_catalog.go").read_text()
        found = re.search(r"const nutritionBarcodeSQL = `([^`]*)`", source)
        self.assertIsNotNone(found, "nutritionBarcodeSQL not found in nutrition_catalog.go")
        self.assertEqual(BARCODE_SQL, found.group(1), "update BARCODE_SQL in off_de_report.py to the store's query")


@unittest.skipUnless(os.getenv("RYFT_DE_REPORT_TEST_DSN"), "requires RYFT_DE_REPORT_TEST_DSN, a throwaway migrated database")
class MeasureTests(unittest.TestCase):
    def setUp(self):
        import psycopg

        self.dsn = os.environ["RYFT_DE_REPORT_TEST_DSN"]
        self.directory = Path(self.enterContext(TemporaryDirectory(dir="/tmp")))
        self.parquet = write_fixture(self.directory / "off.parquet")
        ids = [uuid.uuid5(IMPORT_NAMESPACE, f"off:{row[0]}") for row in ROWS if row[0]]

        def wipe():  # a rerun on the same database starts from the same catalog
            with psycopg.connect(self.dsn, autocommit=True) as db:
                db.execute("DELETE FROM nutrition.foods WHERE id = ANY(%s)", (ids,))
        wipe()
        self.addCleanup(wipe)

    def test_measure_writes_the_batch_and_probes(self):
        code, report, stderr = run_cli("report", "--off-parquet", str(self.parquet), "--full", "--memory-mb", "128",
                                       "--out", str(self.directory / "report.json"))
        self.assertEqual(code, 0, stderr)
        code, measured, stderr = run_cli("measure", "--report", str(self.directory / "report.json"),
                                         "--off-parquet", str(self.parquet), "--dsn", self.dsn, "--throwaway-db",
                                         "--rows", "100", "--memory-mb", "128")
        self.assertEqual(code, 0, stderr)
        print(json.dumps(measured, indent=2, sort_keys=True))  # the CI log shows the numbers on the fixture
        self.assertEqual((measured["kind"], measured["revision"]), ("off_de_measure", report["revision"]))
        self.assertEqual((measured["batch"]["rows_in"], measured["batch"]["accepted"]), (14, 7))
        self.assertEqual(measured["batch"]["outcomes"].get("inserted"), 6)  # A twice is one food
        self.assertEqual(measured["batch"]["outcomes"].get("duplicates"), 1)
        self.assertGreater(measured["growth_bytes"], 0)
        self.assertGreater(measured["wal_bytes"], 0)
        self.assertGreaterEqual(measured["temp_bytes"], 0)
        self.assertEqual(measured["de_accepted_from_report"], 7)
        self.assertIn("foods", measured["tables"])
        self.assertGreater(measured["projection"]["bytes_per_food"], 0)
        self.assertEqual(len(measured["projection"]["arithmetic"]), 7)
        self.assertGreater(measured["projection"]["staging_table_bytes_estimate"], 0)  # 7 foods in the one batch
        self.assertEqual(measured["probe_terms"]["broad"], "joghurt")
        self.assertGreaterEqual(measured["probe_terms"]["known_gtin_matches"], 1)
        latency = measured["latency"]
        self.assertEqual(set(latency), {"barcode_known", "barcode_unknown", "search_selective", "search_broad",
                                        "search_selective_inner", "search_broad_inner"})
        for name, probe in latency.items():
            with self.subTest(probe=name):
                self.assertEqual(probe["samples"], 40)
                self.assertLessEqual(probe["p50_ms"], probe["p95_ms"])
        self.assertGreaterEqual(latency["barcode_known"]["rows"], 1)
        self.assertEqual(latency["barcode_unknown"]["rows"], 0)
        # nutrition.account() resolved: the scoped search returns the catalog rows, as the API role and as the owner.
        self.assertGreaterEqual(latency["search_broad"]["rows"], 1)
        self.assertGreaterEqual(latency["search_broad_inner"]["rows"], 1)

    def test_measure_refuses_a_revision_mismatch(self):
        report = self.directory / "report.json"
        report.write_text(json.dumps({"kind": "off_de_report", "accepted": 1, "scan": "full", "revision": "c" * 40}))
        code, _, stderr = run_cli("measure", "--report", str(report), "--off-parquet", str(self.parquet),
                                  "--dsn", self.dsn, "--throwaway-db")
        self.assertEqual(code, 1)
        self.assertIn("this run would read local-", stderr)


if __name__ == "__main__":
    unittest.main()
