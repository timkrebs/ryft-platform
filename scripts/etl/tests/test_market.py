"""The OFF market run (D474): selection by countries_tags over the projected columns, the bounded dry run's summary,
the refused unpinned write and, on PostgreSQL, the market-scoped retirement, the barcode conflicts, the review queue
and the export view. Needs the requirements (DuckDB, psycopg): CI's ETL step runs it, the PostgreSQL part with
RYFT_ETL_TEST_DATABASE_URL (a disposable migrated database)."""

import json
import os
import random
import subprocess
import sys
import unittest
import uuid
from argparse import Namespace
from pathlib import Path
from tempfile import TemporaryDirectory

import duckdb
import psycopg

from extract import OFF_OPTIONAL, OFF_REQUIRED, connection, off_projection, off_rows, off_select
from identity import food_uuid
from import_pg import mark_seen, retire_unseen
from off_de_report import BARCODE_SQL
from off_market import fold
from run_etl import Scope, check_off_arguments, process, retirement
from test_quality import REVIEW_FIELDS, check_digit, ean, off_row
from transform import off_food, off_version

ETL_DIR = Path(__file__).resolve().parents[1]
BASE = (170.0, 10.0, 10.0, 10.0)
MILK = (64.0, 3.3, 4.8, 3.5)
# code, countries, categories, name, (kcal, protein, carbohydrates, fat or None), per, brands, unit, quantity, obsolete
ROWS = (
    (ean("400000000201"), "en:germany", "en:cereals", "Haferflocken", BASE, "100g", "Milbona", "g", "500", False),
    (ean("400000000202"), "en:germany en:austria", "en:dairies en:milks", "Vollmilch 3,5 % Fett", MILK, "100ml",
     "Müller", "l", "1", False),
    (ean("400000000203"), "en:germany", "en:legumes", "Linsen", BASE, "100g", None, "g", "500", False),
    (ean("400000000204"), "en:germany", "en:biscuits", "Kekse", (900.0, 10.0, 10.0, 10.0), "100g", "Marke", "g", "200",
     False),  # atwater_deviation: to the review queue
    (ean("400000000205"), "en:germany", "en:pastas", "Nudeln", (170.0, 10.0, 10.0, None), "100g", "Marke", "g", "500",
     False),  # missing_or_invalid_macro: counted, not queued
    (ean("400000000206"), "en:austria", "en:compotes", "Apfelmus", BASE, "100g", "Marke", "g", "700", False),
    (ean("400000000207"), "en:france", "en:breads", "Baguette", BASE, "100g", "Marke", "g", "250", False),
    (ean("400000000208"), "en:germany", "en:rices", "Reis", BASE, "100g", "Marke", "g", "1000", True),
)
DE_CODES = {row[0] for row in ROWS[:5]}


def write_parquet(path: Path) -> Path:
    """An OFF-shaped Parquet with one column no run reads (image_url)."""
    with duckdb.connect() as db:
        db.execute("""CREATE TABLE products (code VARCHAR, countries_tags VARCHAR[], categories_tags VARCHAR[],
            product_name STRUCT(lang VARCHAR, "text" VARCHAR)[], nutriments STRUCT(name VARCHAR, "100g" DOUBLE)[],
            nutrition_data_per VARCHAR, obsolete BOOLEAN, brands VARCHAR, lang VARCHAR, product_quantity_unit VARCHAR,
            product_quantity VARCHAR, quantity VARCHAR, image_url VARCHAR)""")
        for code, countries, categories, name, values, per, brands, unit, quantity, obsolete in ROWS:
            nutriments = [{"name": key, "100g": value}
                          for key, value in zip(("energy-kcal", "proteins", "carbohydrates", "fat"), values, strict=True)
                          if value is not None]
            db.execute("INSERT INTO products VALUES (?, ?, ?, ?, ?, ?, ?, ?, 'de', ?, ?, NULL, 'https://img.example/x.jpg')",
                       [code, countries.split(), categories.split(), [{"lang": "de", "text": name}], nutriments, per,
                        obsolete, brands, unit, quantity])
        db.execute("COPY products TO ? (FORMAT PARQUET)", [str(path)])
    return path


def run_cli(*args, env=None):
    result = subprocess.run([sys.executable, "run_etl.py", *args], cwd=ETL_DIR, capture_output=True, text=True,
                            env=env, timeout=300)
    return result.returncode, [json.loads(line) for line in result.stdout.splitlines() if line.startswith("{")], result.stderr


def offline_env():
    return {key: value for key, value in os.environ.items()
            if key not in ("DATABASE_URL", "INSTANCE_CONNECTION_NAME", "PGUSER", "PGDATABASE")}


class SelectionTests(unittest.TestCase):
    def setUp(self):
        self.directory = Path(self.enterContext(TemporaryDirectory(dir="/tmp")))
        self.parquet = write_parquet(self.directory / "off.parquet")

    def codes(self, countries):
        with connection(self.directory, 128) as db:
            return {row["code"] for batch in off_rows(db, str(self.parquet), None, 3, countries) for row in batch}

    def test_de_is_countries_tags_en_germany(self):
        self.assertEqual(self.codes(["en:germany"]), DE_CODES)  # not AT, not FR, not the obsolete row
        self.assertEqual(self.codes(["en:austria"]), {ROWS[1][0], ROWS[5][0]})
        self.assertEqual(self.codes(None), DE_CODES | {ROWS[5][0]})  # every OFF market, still not FR

    def test_only_the_projected_columns_are_read(self):
        with connection(self.directory, 128) as db:
            projection = off_projection(db, str(self.parquet))
            # The fixture lacks some optional columns: they are selected as NULL, never read from the file.
            self.assertEqual([column.split(" AS ")[-1] for column in projection.columns],
                             list(OFF_REQUIRED + OFF_OPTIONAL))
            sql, params = off_select(projection, ["en:germany"], 2)
            self.assertNotIn("*", sql)
            self.assertEqual(params, [str(self.parquet), ["en:germany"], 2])
            plan = "\n".join(str(cell) for row in db.execute("EXPLAIN " + sql, params).fetchall() for cell in row)
            self.assertNotIn("image_url", plan)
            rows = [row for batch in off_rows(db, projection, 2, 10, ["en:germany"]) for row in batch]
        self.assertEqual(len(rows), 2)
        self.assertEqual({key for row in rows for key in row}, set(OFF_REQUIRED + OFF_OPTIONAL))


class DryRunTests(unittest.TestCase):
    def setUp(self):
        self.directory = Path(self.enterContext(TemporaryDirectory(dir="/tmp")))
        self.parquet = write_parquet(self.directory / "off.parquet")

    def test_bounded_market_dry_run_summary(self):
        code, lines, stderr = run_cli("--source", "off", "--market", "DE", "--off-parquet", str(self.parquet),
                                      "--limit", "50", "--memory-mb", "128", env=offline_env())
        self.assertEqual(code, 0, stderr)
        (off,) = lines
        self.assertEqual((off["mode"], off["release"], off["market"], off["scope"]), ("dry-run", "off", "DE", "partial"))
        self.assertEqual(off["retirement"], {"skipped": "partial run (--limit)"})
        self.assertNotIn("run_id", off)
        self.assertTrue(off["revision"].startswith("local-"))
        self.assertEqual(off["version"], off_version("py-etl4", off["revision"]))
        self.assertEqual({key: off["counts"][key] for key in ("processed", "accepted", "rejected", "inserted")},
                         {"processed": 5, "accepted": 3, "rejected": 2, "inserted": 0})
        self.assertEqual(off["reject_reasons"], {"atwater_deviation": 1, "missing_or_invalid_macro": 1})
        self.assertEqual(off["review_queue"], 1)
        self.assertEqual(off["accepted_split"], {"heuristic": True, "private_label": 1, "brand": 1, "no_brand": 1,
                                                 "drinks": 1, "by_private_label": {fold("Milbona"): 1}})

    def test_a_complete_dry_run_retires_nothing(self):
        code, (off,), stderr = run_cli("--source", "off", "--market", "DE", "--off-parquet", str(self.parquet),
                                       "--full", "--memory-mb", "128", env=offline_env())
        self.assertEqual(code, 0, stderr)
        self.assertEqual((off["scope"], off["retirement"]), ("complete", {"skipped": "dry run"}))

    def test_refusals_before_anything_runs(self):
        for args, message in (
                (("--source", "off", "--market", "DE", "--full", "--write"), "without a pinned revision"),
                (("--source", "all", "--market", "DE"), "use it with --source off"),
                (("--source", "off", "--off-revision", "a" * 40, "--off-parquet", str(self.parquet)), "exclusive")):
            with self.subTest(args=args):
                code, lines, stderr = run_cli(*args, env=offline_env())
                self.assertEqual((code, lines), (1, []))
                self.assertIn(message, stderr)
        code, _, stderr = run_cli("--source", "off", "--off-revision", "main", env=offline_env())
        self.assertEqual(code, 2, stderr)  # argparse: a revision is 40 hex, never a branch

    def test_check_off_arguments(self):
        def args(**values):
            return Namespace(**{"source": "off", "market": None, "off_revision": None, "off_parquet": None,
                                "write": False, **values})
        check_off_arguments(args())  # a dry run may resolve the latest revision
        check_off_arguments(args(write=True, off_revision="a" * 40, market="DE"))
        check_off_arguments(args(write=True, off_parquet=Path("x.parquet")))
        check_off_arguments(args(source="usda", write=True))
        for bad in (args(write=True), args(source="all", write=True), args(source="bls", market="DE"),
                    args(off_revision="a" * 40, off_parquet=Path("x.parquet"))):
            with self.subTest(args=bad), self.assertRaises(ValueError):
                check_off_arguments(bad)

    def test_retirement_skips(self):
        result = {"counts": {"accepted": 1}}
        self.assertEqual(retirement(None, Scope(uuid.uuid4()), result, .2), {"skipped": "no --market"})
        self.assertEqual(retirement(None, Scope(uuid.uuid4(), "DE", False), result, .2),
                         {"skipped": "partial run (--limit)"})
        self.assertEqual(retirement(None, Scope(uuid.uuid4(), "DE", True), result, .2), {"skipped": "dry run"})
        self.assertEqual(retirement(object(), Scope(uuid.uuid4(), "DE", True), {"counts": {"accepted": 0}}, .2),
                         {"skipped": "no accepted row"})


def random_ean() -> str:
    return ean("29" + "".join(random.choices("0123456789", k=10)))  # 2x: restricted circulation, no real product


def random_upc() -> str:
    body = "0" + "".join(random.choices("0123456789", k=10))
    return body + check_digit(body)


@unittest.skipUnless(os.getenv("RYFT_ETL_TEST_DATABASE_URL"), "requires a disposable migrated PostgreSQL database")
class MarketPostgresTests(unittest.TestCase):
    """Own fixture foods only (random codes): the other tests' catalog rows are counted as seen, never retired."""

    def setUp(self):
        self.db = self.enterContext(psycopg.connect(os.environ["RYFT_ETL_TEST_DATABASE_URL"], autocommit=True))
        self.version = off_version("py-etl-test", uuid.uuid4().hex + "0" * 8)
        self.codes = []
        self.users = []
        self.addCleanup(self.wipe)
        self.db.execute("SET ROLE ryft_nutrition_etl")

    def wipe(self):
        self.db.execute("RESET ROLE")
        ids = [food_uuid("off", code) for code in self.codes]
        self.db.execute("DELETE FROM nutrition.import_review WHERE provider='off' AND external_id = ANY(%s)", (self.codes,))
        self.db.execute("DELETE FROM nutrition.meal_items WHERE food_id = ANY(%s)", (ids,))
        self.db.execute("DELETE FROM nutrition.foods WHERE id = ANY(%s) OR owner_user_id = ANY(%s)", (ids, self.users))
        self.db.execute("DELETE FROM public.users WHERE id = ANY(%s)", (self.users,))

    def row(self, name, countries, code=None, **extra):
        code = code or random_ean()
        self.codes.append(code)
        return off_row(name, code=code, countries=countries, **extra)

    def run_off(self, rows, scope=None):
        return process([rows], off_food, self.version, self.db, "off", scope=scope)

    def state(self, code):
        food_id = food_uuid("off", code)
        markets, status = self.db.execute("SELECT markets, status FROM nutrition.foods WHERE id=%s", (food_id,)).fetchone()
        barcodes = self.db.execute("SELECT market, validation_status FROM nutrition.barcodes WHERE food_id=%s ORDER BY market",
                                   (food_id,)).fetchall()
        sources = self.db.execute("SELECT count(*) FROM nutrition.food_sources WHERE food_id=%s", (food_id,)).fetchone()[0]
        return sorted(markets), status, barcodes, sources

    def others_in(self, market):
        """Every other active OFF food of the market in this database: the complete run below 'sees' them."""
        return [external_id for (external_id,) in self.db.execute(
            """SELECT s.external_id FROM nutrition.food_sources s JOIN nutrition.foods f ON f.id=s.food_id
               WHERE s.provider='off' AND f.status='active' AND %s = ANY(f.markets) AND NOT (s.external_id = ANY(%s))""",
            (market, self.codes)).fetchall()]

    def test_partial_then_complete_de_run(self):
        de, de_at, at, keep = (self.row("Retire Testprodukt", ("en:germany",)),
                               self.row("Beide Testprodukt", ("en:germany", "en:austria")),
                               self.row("Oesterreich Testprodukt", ("en:austria",)),
                               self.row("Bleibt Testprodukt", ("en:germany",)))
        self.assertEqual(self.run_off([de, de_at, at, keep])["counts"]["inserted"], 4)
        before = {row["code"]: self.state(row["code"]) for row in (de, de_at, at, keep)}
        self.assertEqual(before[de["code"]], (["DE"], "active", [("DE", "valid")], 1))
        self.assertEqual(before[de_at["code"]], (["AT", "DE"], "active", [("AT", "valid"), ("DE", "valid")], 1))
        # A meal logged with the food that will be retired: it keeps the food and its copies.
        self.db.execute("RESET ROLE")
        user, request, meal, item = (uuid.uuid4() for _ in range(4))
        self.users.append(user)
        self.db.execute("INSERT INTO public.users (id,name) VALUES (%s, 'ETL market fixture')", (user,))
        self.db.execute("INSERT INTO nutrition.meal_requests (user_id,request_id) VALUES (%s,%s)", (user, request))
        self.db.execute("""INSERT INTO nutrition.meals (id,user_id,client_request_id,request_hash,consumed_at,
            timezone,local_date,meal_type,input_method,name,notes)
            VALUES (%s,%s,%s,sha256('market'::bytea),now(),'UTC',current_date,'snack','manual_search','','')""",
                        (meal, user, request))
        self.db.execute("""INSERT INTO nutrition.meal_items (id,meal_id,user_id,position,food_id,food_name,brand,
            quantity,unit,weight_g,nutrients,sources,calculation_version,created_at)
            VALUES (%s,%s,%s,0,%s,'Retire Testprodukt','Marke',100,'g',100,'{"energy_kcal":170}','[]',1,now())""",
                        (item, meal, user, food_uuid("off", de["code"])))
        self.db.execute("SET ROLE ryft_nutrition_etl")

        # A partial (--limit) DE run that did not see `de`: nothing is retired, and the database agrees.
        partial = Scope(uuid.uuid4(), "DE", complete=False)
        result = self.run_off([keep], partial)
        self.assertEqual(retirement(self.db, partial, result, 1.0), {"skipped": "partial run (--limit)"})
        with self.assertRaises(psycopg.errors.InvalidParameterValue):  # a partial run records nothing as seen
            retire_unseen(self.db, partial.run, "off", "DE", 1.0)
        self.assertEqual({row["code"]: self.state(row["code"]) for row in (de, de_at, at, keep)}, before)

        # A complete DE run that saw `keep` (and every other DE food already here), not `de` nor `de_at`.
        complete = Scope(uuid.uuid4(), "DE", complete=True)
        mark_seen(self.db, complete.run, "off", "DE", self.others_in("DE"))
        result = self.run_off([keep], complete)
        refused = retirement(self.db, complete, result, 0.0)  # the share guard: nothing changes
        self.assertIn("over the share", refused["refused"])
        self.assertEqual({row["code"]: self.state(row["code"]) for row in (de, de_at, at, keep)}, before)
        retired = retirement(self.db, complete, result, 1.0)
        self.assertEqual({key: retired[key] for key in ("unseen_foods", "markets_removed", "barcodes_removed",
                                                         "foods_inactivated")},
                         {"unseen_foods": 2, "markets_removed": 2, "barcodes_removed": 2, "foods_inactivated": 1})
        self.assertEqual(self.state(de["code"]), ([], "inactive", [], 1))  # inactive, not deleted
        self.assertEqual(self.state(de_at["code"]), (["AT"], "active", [("AT", "valid")], 1))
        self.assertEqual(self.state(at["code"]), before[at["code"]])  # AT untouched
        self.assertEqual(self.state(keep["code"]), before[keep["code"]])
        self.db.execute("RESET ROLE")
        self.assertEqual(self.db.execute("SELECT food_id, food_name, nutrients FROM nutrition.meal_items WHERE id=%s",
                                         (item,)).fetchone(),
                         (food_uuid("off", de["code"]), "Retire Testprodukt", {"energy_kcal": 170}))
        self.db.execute("SET ROLE ryft_nutrition_etl")

        # `de` is on sale again: any DE run restores what the retirement took.
        result = self.run_off([de], Scope(uuid.uuid4(), "DE", complete=False))
        self.assertEqual(result["restored"], 1)
        self.assertEqual(self.state(de["code"]), before[de["code"]])

    def test_same_gtin_two_products_both_kept_and_conflicted(self):
        upc = random_upc()
        first = self.row("Konflikt Eins", ("en:germany",), code=upc)
        second = self.row("Konflikt Zwei", ("en:germany",), code="0" + upc)  # EAN-13 of the same GTIN
        self.assertEqual(self.run_off([first, second])["counts"]["inserted"], 2)
        self.assertEqual(self.run_off([first, second])["counts"]["unchanged"], 2)  # stable IDs: the rerun is a no-op
        ids = [food_uuid("off", upc), food_uuid("off", "0" + upc)]
        self.assertNotEqual(*ids)
        rows = self.db.execute("""SELECT food_id, original_barcode, gtin, validation_status FROM nutrition.barcodes
            WHERE food_id = ANY(%s)""", (ids,)).fetchall()
        self.assertEqual(set(rows), {(ids[0], upc, "00" + upc, "conflict"), (ids[1], "0" + upc, "00" + upc, "conflict")})
        self.db.execute("SET ROLE ryft_api")
        lookup = BARCODE_SQL.replace("$1", "%(gtin)s").replace("$2", "%(market)s").replace("$3", "%(user)s::uuid")
        matches = self.db.execute(lookup, {"gtin": "00" + upc, "market": "DE", "user": None}).fetchall()
        self.assertEqual(sorted(match[0] for match in matches), sorted(ids))  # several matches: conflicted=true

    def test_review_queue_once_per_product_and_reason_and_closed_to_the_api(self):
        bad = self.row("Kekse Testprodukt", ("en:germany",),
                       nutriments={"energy-kcal": 900, "proteins": 10, "carbohydrates": 10, "fat": 10})
        missing = self.row("Nudeln Testprodukt", ("en:germany",),
                           nutriments={"energy-kcal": 170, "proteins": 10, "carbohydrates": 10})
        result = self.run_off([bad, missing])
        self.assertEqual((result["review_queue"], result["reject_reasons"]),
                         (1, {"atwater_deviation": 1, "missing_or_invalid_macro": 1}))
        query = "SELECT external_id, reason, revision, fields, first_seen_at FROM nutrition.import_review WHERE external_id = ANY(%s)"
        (first,) = self.db.execute(query, (self.codes,)).fetchall()
        self.assertEqual(first[:3], (bad["code"], "atwater_deviation", self.version.rsplit(":", 1)[-1]))
        self.assertEqual(set(first[3]), REVIEW_FIELDS)
        self.version = off_version("py-etl-test", uuid.uuid4().hex + "1" * 8)
        self.run_off([bad, missing])  # a new revision with the same reason updates the one row
        (second,) = self.db.execute(query, (self.codes,)).fetchall()
        self.assertEqual((second[0], second[1], second[2], second[4]),
                         (bad["code"], "atwater_deviation", self.version.rsplit(":", 1)[-1], first[4]))
        self.db.execute("SET ROLE ryft_api")
        for statement in ("SELECT count(*) FROM nutrition.import_review",
                          "SELECT count(*) FROM nutrition.public_catalog_export",
                          "SELECT nutrition.etl_retire_unseen(gen_random_uuid(), 'off', 'DE', 1.0::float8)",
                          "SELECT nutrition.etl_mark_seen(NULL, 'off', 'DE', '{}')"):
            with self.subTest(statement=statement), self.assertRaises(psycopg.errors.InsufficientPrivilege):
                self.db.execute(statement)

    def test_export_has_provenance_and_never_a_custom_food(self):
        public = self.row("Export Testprodukt", ("en:germany",))
        self.run_off([public])
        self.db.execute("RESET ROLE")
        user, food, source = uuid.uuid4(), uuid.uuid4(), uuid.uuid4()
        self.users.append(user)
        self.db.execute("INSERT INTO public.users (id,name) VALUES (%s, 'ETL export fixture')", (user,))
        self.db.execute("""INSERT INTO nutrition.foods (id, owner_user_id, canonical_name, food_type, quality, markets)
            VALUES (%s, %s, 'Mein Müsli', 'custom', 'user_reported', '{DE}')""", (food, user))
        self.db.execute("""INSERT INTO nutrition.food_sources (id, food_id, provider, external_id, dataset_version,
            license_identifier) VALUES (%s, %s, 'off', %s, 'custom', 'ODbL-1.0')""", (source, food, f"custom-{source}"))
        self.db.execute("SET ROLE ryft_nutrition_etl")
        rows = self.db.execute("""SELECT food_id, provider, external_id, revision, license_identifier, attribution,
            modifications, gtins FROM nutrition.public_catalog_export WHERE food_id = ANY(%s)""",
                               ([food_uuid("off", public["code"]), food],)).fetchall()
        self.assertEqual(len(rows), 1)  # the custom food is not exported, even with an OFF-licensed source
        food_id, provider, external_id, revision, licence, attribution, modifications, gtins = rows[0]
        self.assertEqual((food_id, provider, external_id), (food_uuid("off", public["code"]), "off", public["code"]))
        self.assertEqual((revision, licence), (self.version.rsplit(":", 1)[-1], "ODbL-1.0"))
        self.assertTrue(attribution)
        self.assertIsInstance(modifications, list)
        self.assertEqual(gtins, [public["code"].zfill(14)])
        self.db.execute("RESET ROLE")
        self.assertEqual(self.db.execute("SELECT count(*) FROM nutrition.public_catalog_export WHERE food_id=%s",
                                         (food,)).fetchone(), (0,))


if __name__ == "__main__":
    unittest.main()
