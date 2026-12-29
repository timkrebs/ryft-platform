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
from contextlib import ExitStack
from pathlib import Path
from tempfile import TemporaryDirectory
from unittest import mock

import duckdb
import psycopg

from extract import OFF_OPTIONAL, OFF_REQUIRED, connection, off_projection, off_rows, off_select
from identity import food_uuid
from import_pg import mark_seen, retire_unseen, unique_reviews, write_reviews
from off_de_report import BARCODE_SQL
from off_market import fold
from run_etl import Scope, check_off_arguments, comparison_reader, process, retirement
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


def guard(max_share, *, rejected):
    """The share guard every market run prints (run_etl.retirement)."""
    return {"max_share": max_share, "share_of": "rejected + not_sold", "rejected_in_input": rejected}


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
        # The share guard as the write applies it, before any write: rejected rows and foods not sold together.
        self.assertEqual(off["retirement"], {"skipped": "partial run (--limit)", **guard(0.2, rejected=2)})
        self.assertEqual(off["rejected_present"], 2)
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
        self.assertEqual((off["scope"], off["retirement"]), ("complete", {"skipped": "dry run", **guard(0.2, rejected=2)}))
        code, (off,), stderr = run_cli("--source", "off", "--market", "DE", "--off-parquet", str(self.parquet),
                                       "--full", "--max-retire-share", "0.5", "--memory-mb", "128", env=offline_env())
        self.assertEqual((code, off["retirement"]["max_share"]), (0, 0.5), stderr)

    def test_refusals_before_anything_runs(self):
        for args, message in (
                (("--source", "off", "--market", "DE", "--full", "--write"), "without a pinned revision"),
                (("--source", "off", "--off-revision", "a" * 40, "--full", "--write"), "without --market"),
                (("--source", "off", "--off-parquet", str(self.parquet), "--write"), "without --market"),
                (("--source", "all", "--write", "--foundation-sha256", "a" * 64, "--sr-legacy-sha256", "b" * 64),
                 "never with --source all"),
                (("--source", "all", "--market", "DE"), "use it with --source off"),
                (("--source", "off", "--off-revision", "a" * 40, "--off-parquet", str(self.parquet)), "exclusive")):
            with self.subTest(args=args):
                code, lines, stderr = run_cli(*args, env=offline_env())
                self.assertEqual((code, lines), (1, []))
                self.assertIn(message, stderr)
        code, _, stderr = run_cli("--source", "off", "--off-revision", "main", env=offline_env())
        self.assertEqual(code, 2, stderr)  # argparse: a revision is 40 hex, never a branch
        for value in ("0.6", "1", "-0.1"):
            with self.subTest(max_retire_share=value):
                code, _, stderr = run_cli("--source", "off", "--market", "DE", "--max-retire-share", value,
                                          env=offline_env())
                self.assertEqual(code, 2, stderr)  # argparse: at most 0.5 (the database caps it as well)
                self.assertIn("from 0 to 0.5", stderr)

    def test_check_off_arguments(self):
        def args(**values):
            return Namespace(**{"source": "off", "market": None, "off_revision": None, "off_parquet": None,
                                "write": False, **values})
        check_off_arguments(args())  # a dry run may resolve the latest revision
        check_off_arguments(args(write=True, off_revision="a" * 40, market="DE"))
        check_off_arguments(args(write=True, off_parquet=Path("x.parquet"), market="DE"))
        check_off_arguments(args(source="usda", write=True))
        check_off_arguments(args(source="bls", write=True))
        check_off_arguments(args(source="all"))  # the job's default: a dry run of every source
        for bad in (args(write=True), args(source="all", write=True), args(source="bls", market="DE"),
                    args(off_revision="a" * 40, off_parquet=Path("x.parquet"))):
            with self.subTest(args=bad), self.assertRaises(ValueError):
                check_off_arguments(bad)
        # CB1: an OFF write without a market (pinned or not, --source off or all) would bypass the catalog release.
        for bad in (args(write=True, off_revision="a" * 40), args(write=True, off_parquet=Path("x.parquet")),
                    args(source="all", write=True, off_revision="a" * 40)):
            with self.subTest(args=bad), self.assertRaisesRegex(ValueError, "refusing to write OFF without --market"):
                check_off_arguments(bad)

    def test_retirement_skips(self):
        result = {"counts": {"accepted": 1}, "rejected_present": 3}
        self.assertEqual(retirement(None, Scope(uuid.uuid4()), result, .2), {"skipped": "no --market"})
        self.assertEqual(retirement(None, Scope(uuid.uuid4(), "DE", False), result, .2),
                         {"skipped": "partial run (--limit)", **guard(.2, rejected=3)})
        self.assertEqual(retirement(None, Scope(uuid.uuid4(), "DE", True), result, .2),
                         {"skipped": "dry run", **guard(.2, rejected=3)})
        self.assertEqual(retirement(object(), Scope(uuid.uuid4(), "DE", True), {"counts": {"accepted": 0}}, .2),
                         {"skipped": "no accepted row", **guard(.2, rejected=0)})


def random_ean() -> str:
    return ean("29" + "".join(random.choices("0123456789", k=10)))  # 2x: restricted circulation, no real product


class ComparisonReaderTests(unittest.TestCase):
    def test_the_dry_run_reader_sets_nothing_for_the_session(self):
        """Over the session pooler a session setting can outlive this client on a backend handed on without a reset.
        The reader's connection gets none: every comparison read is its own read-only transaction
        (comparison.read_only, tests/test_review.py)."""
        fake = mock.MagicMock()
        fake.__enter__.return_value = fake
        with ExitStack() as stack, mock.patch.dict(os.environ, {"DATABASE_URL": "postgresql://fixture"}), \
                mock.patch("run_etl.connect", return_value=fake):
            self.assertIs(comparison_reader(stack, None), fake)
        fake.execute.assert_not_called()


def random_upc() -> str:
    body = "0" + "".join(random.choices("0123456789", k=10))
    return body + check_digit(body)


class ReviewDedupeTests(unittest.TestCase):
    """The review rows of one batch reach the upsert once per (external ID, reason): PostgreSQL refuses an
    ON CONFLICT DO UPDATE that touches one row twice in a statement."""

    def test_one_item_per_product_and_reason_the_last_fields_win(self):
        items = [("1", "atwater_deviation", {"n": 1}), ("2", "atwater_deviation", {"n": 2}),
                 ("1", "atwater_deviation", {"n": 3}), ("1", "energy_exceeds_950_kcal", {"n": 4})]
        self.assertEqual(unique_reviews(items), [("1", "atwater_deviation", {"n": 3}), ("2", "atwater_deviation", {"n": 2}),
                                                 ("1", "energy_exceeds_950_kcal", {"n": 4})])
        self.assertEqual(unique_reviews([]), [])

    def test_write_reviews_sends_the_deduplicated_payload(self):
        executed = []

        class Cursor:
            rowcount = 0

            def __enter__(self):
                return self

            def __exit__(self, *exc):
                return None

            def execute(self, statement, params=None):
                executed.append(params)

        class Connection:
            def transaction(self):
                return Cursor()

            def cursor(self):
                return Cursor()

        write_reviews(Connection(), "off", "rev", uuid.uuid4(), [("1", "atwater_deviation", {})] * 3)
        (payload,) = [params["items"].obj for params in executed if isinstance(params, dict)]
        self.assertEqual(payload, [{"external_id": "1", "reason": "atwater_deviation", "fields": {}}])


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

    def as_owner(self, statement, params=()):
        """One statement outside the ETL role (the tables only the SECURITY DEFINER functions may touch)."""
        self.db.execute("RESET ROLE")
        try:
            cursor = self.db.execute(statement, params)
            return cursor.fetchall() if cursor.description else None
        finally:
            self.db.execute("SET ROLE ryft_nutrition_etl")

    def retirements(self, code):
        return self.as_owner("""SELECT r.market, r.reason, r.inactivated FROM nutrition.market_retirements r
            JOIN nutrition.food_sources s ON s.id = r.source_id WHERE s.provider='off' AND s.external_id=%s
            ORDER BY r.market""", (code,))

    def complete_run(self, market, rows, max_share=0.5):
        """A complete market run that read `rows` (and saw every other active OFF food of the market here)."""
        scope = Scope(uuid.uuid4(), market, complete=True)
        mark_seen(self.db, scope.run, "off", market, self.others_in(market))
        result = self.run_off(rows, scope)
        return result, retirement(self.db, scope, result, max_share)

    def test_partial_then_complete_de_run(self):
        de, de_at, at = (self.row("Retire Testprodukt", ("en:germany",)),
                         self.row("Beide Testprodukt", ("en:germany", "en:austria")),
                         self.row("Oesterreich Testprodukt", ("en:austria",)))
        # Three that every DE run reads: two of five active DE fixture foods leave, within the 0.5 cap.
        keeps = [self.row(f"Bleibt Testprodukt {n}", ("en:germany",)) for n in range(3)]
        keep = keeps[0]
        self.assertEqual(self.run_off([de, de_at, at, *keeps])["counts"]["inserted"], 6)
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
        result = self.run_off(keeps, partial)
        self.assertEqual(retirement(self.db, partial, result, 0.5)["skipped"], "partial run (--limit)")
        with self.assertRaisesRegex(psycopg.errors.InvalidParameterValue, "accepted no row"):  # a partial run records nothing
            retire_unseen(self.db, partial.run, "off", "DE", 0.5)
        self.assertEqual({row["code"]: self.state(row["code"]) for row in (de, de_at, at, keep)}, before)

        # A complete DE run that saw the keeps (and every other DE food already here), not `de` nor `de_at`.
        complete = Scope(uuid.uuid4(), "DE", complete=True)
        mark_seen(self.db, complete.run, "off", "DE", self.others_in("DE"))
        result = self.run_off(keeps, complete)
        refused = retirement(self.db, complete, result, 0.0)  # the share guard: nothing changes
        self.assertIn("over the share", refused["refused"])
        self.assertIn("(0 rejected by this run, 2 not sold)", refused["refused"])
        self.assertEqual({row["code"]: self.state(row["code"]) for row in (de, de_at, at, keep)}, before)
        retired = retirement(self.db, complete, result, 0.5)
        self.assertEqual({key: retired[key] for key in ("unseen_foods", "rejected_foods", "not_sold_foods",
                                                         "markets_removed", "barcodes_removed", "foods_inactivated",
                                                         "max_share")},
                         {"unseen_foods": 2, "rejected_foods": 0, "not_sold_foods": 2, "markets_removed": 2,
                          "barcodes_removed": 2, "foods_inactivated": 1, "max_share": 0.5})
        self.assertEqual(self.retirements(de["code"]), [("DE", "not_sold", True)])
        self.assertEqual(self.retirements(de_at["code"]), [("DE", "not_sold", False)])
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

    def test_a_rejected_product_leaves_the_market_as_rejected_not_as_not_sold(self):
        sold, contradictory, gone = (self.row("Gut Testprodukt", ("en:germany",)),
                                     self.row("Widerspruch Testprodukt", ("en:germany",)),
                                     self.row("Weg Testprodukt", ("en:germany",)))
        keeps = [self.row(f"Bleibt Testprodukt {n}", ("en:germany",)) for n in range(3)]
        self.assertEqual(self.run_off([sold, contradictory, gone, *keeps])["counts"]["inserted"], 6)
        # The next release has the product with a contradictory label: read in DE, rejected, never in the catalog.
        bad = off_row("Widerspruch Testprodukt", code=contradictory["code"], countries=("en:germany",),
                      nutriments={"energy-kcal": 900, "proteins": 10, "carbohydrates": 10, "fat": 10})
        result, refused = self.complete_run("DE", [sold, bad, *keeps], max_share=0.0)
        self.assertEqual((result["counts"]["rejected"], result["rejected_present"]), (1, 1))
        # Rejected and not sold are both in the guard, and the refusal names both.
        self.assertIn("retiring 2 of", refused["refused"])
        self.assertIn("(1 rejected by this run, 1 not sold)", refused["refused"])
        self.assertEqual(refused["rejected_in_input"], 1)
        self.assertEqual(self.state(contradictory["code"])[:2], (["DE"], "active"))  # refused: nothing changed
        _, retired = self.complete_run("DE", [sold, bad, *keeps])
        self.assertEqual({key: retired[key] for key in ("unseen_foods", "rejected_foods", "not_sold_foods")},
                         {"unseen_foods": 2, "rejected_foods": 1, "not_sold_foods": 1})
        self.assertEqual(self.state(contradictory["code"]), ([], "inactive", [], 1))  # contradictory data leaves DE
        self.assertEqual(self.retirements(contradictory["code"]), [("DE", "rejected", True)])
        self.assertEqual(self.retirements(gone["code"]), [("DE", "not_sold", True)])
        self.assertEqual(self.state(sold["code"])[:2], (["DE"], "active"))
        # A row both rejected and accepted in one run (a duplicate in the input): accepted wins, nothing retires.
        result, retired = self.complete_run("DE", [sold, *keeps, bad, contradictory])
        self.assertEqual((retired["unseen_foods"], result["restored"]), (0, 1))
        self.assertEqual(self.state(contradictory["code"])[:2], (["DE"], "active"))

    def test_de_at_de_reactivates_and_a_deactivation_by_hand_is_never_undone(self):
        both = self.row("Zwei Maerkte Testprodukt", ("en:germany", "en:austria"))
        fills = [self.row(f"Fuellung Testprodukt {n}", ("en:germany", "en:austria")) for n in range(2)]
        self.run_off([both, *fills])
        _, retired = self.complete_run("DE", fills)  # DE: `both` keeps AT, stays active
        self.assertEqual(retired["foods_inactivated"], 0)
        self.assertEqual(self.state(both["code"]), (["AT"], "active", [("AT", "valid")], 1))
        _, retired = self.complete_run("AT", fills)  # AT: no market left, inactive
        self.assertEqual(retired["foods_inactivated"], 1)
        self.assertEqual(self.state(both["code"]), ([], "inactive", [], 1))
        self.assertEqual(self.retirements(both["code"]), [("AT", "not_sold", True), ("DE", "not_sold", False)])
        # Back in DE: the market, its barcode row and the active status return (the AT retirement made it inactive).
        result = self.run_off([both], Scope(uuid.uuid4(), "DE", complete=False))
        self.assertEqual(result["restored"], 1)
        self.assertEqual(self.state(both["code"]), (["DE"], "active", [("DE", "valid")], 1))
        self.assertEqual(self.retirements(both["code"]), [("AT", "not_sold", False)])  # no longer why it is inactive
        # An operator takes it down by hand. AT coming back restores the market and barcode, never the status.
        self.as_owner("UPDATE nutrition.foods SET status='inactive' WHERE id=%s", (food_uuid("off", both["code"]),))
        self.assertEqual(self.run_off([both], Scope(uuid.uuid4(), "AT", complete=False))["restored"], 1)
        self.assertEqual(self.state(both["code"])[:2], (["AT", "DE"], "inactive"))

    def test_a_de_run_never_writes_back_a_market_another_run_retired(self):
        countries = ("en:germany", "en:austria")
        both = self.row("Zwei Maerkte Update Testprodukt", countries)
        fills = [self.row(f"Fuellung Update Testprodukt {n}", countries) for n in range(2)]
        self.run_off([both, *fills])
        _, retired = self.complete_run("AT", fills)  # AT no longer sells `both`: it keeps DE
        self.assertEqual(retired["markets_removed"], 1)
        self.assertEqual(self.state(both["code"]), (["DE"], "active", [("DE", "valid")], 1))
        # New releases still list AT, with new content: a DE run and a run without a market write the update, and
        # AT, its barcode row and its retirement stay as the AT run left them.
        for scope in (Scope(uuid.uuid4(), "DE", complete=False), None):
            with self.subTest(scope=scope):
                self.version = off_version("py-etl-test", uuid.uuid4().hex + "2" * 8)
                renamed = off_row(f"Zwei Maerkte {uuid.uuid4().hex[:8]}", code=both["code"], countries=countries)
                result = self.run_off([renamed], scope)
                self.assertEqual((result["counts"]["updated"], result.get("restored", 0)), (1, 0))
                self.assertEqual(self.state(both["code"]), (["DE"], "active", [("DE", "valid")], 1))
                self.assertEqual(self.retirements(both["code"]), [("AT", "not_sold", False)])
        # DE retires it too (no market left: inactive). Back in DE with new content: DE returns, AT does not.
        _, retired = self.complete_run("DE", fills)
        self.assertEqual(retired["foods_inactivated"], 1)
        self.version = off_version("py-etl-test", uuid.uuid4().hex + "3" * 8)
        back = off_row("Zwei Maerkte zurueck", code=both["code"], countries=countries)
        result = self.run_off([back], Scope(uuid.uuid4(), "DE", complete=False))
        self.assertEqual((result["counts"]["updated"], result["restored"]), (1, 1))
        self.assertEqual(self.state(both["code"]), (["DE"], "active", [("DE", "valid")], 1))
        self.assertEqual(self.retirements(both["code"]), [("AT", "not_sold", False)])
        # Only an AT run gives AT back.
        self.assertEqual(self.run_off([back], Scope(uuid.uuid4(), "AT", complete=False))["restored"], 1)
        self.assertEqual(self.state(both["code"]), (["AT", "DE"], "active", [("AT", "valid"), ("DE", "valid")], 1))
        self.assertEqual(self.retirements(both["code"]), [])

    def test_the_share_is_capped_in_the_database(self):
        run = uuid.uuid4()
        for share in (0.51, 1.0, -0.1, float("nan")):
            with self.subTest(share=share), self.assertRaisesRegex(psycopg.errors.InvalidParameterValue, "0 to 0.5"):
                retire_unseen(self.db, run, "off", "DE", share)

    def test_same_gtin_in_two_markets_is_no_conflict(self):
        upc = random_upc()
        de = self.row("Markt Eins", ("en:germany",), code=upc)
        at = self.row("Markt Zwei", ("en:austria",), code="0" + upc)  # the same GTIN, sold in another market
        self.run_off([de, at])
        rows = self.db.execute("SELECT market, validation_status FROM nutrition.barcodes WHERE gtin=%s ORDER BY market",
                               ("00" + upc,)).fetchall()
        self.assertEqual(rows, [("AT", "valid"), ("DE", "valid")])
        both = self.row("Markt Drei", ("en:germany", "en:austria"), code="00" + upc)  # GTIN-14 form: a third product
        self.run_off([both])
        rows = self.db.execute("SELECT market, validation_status FROM nutrition.barcodes WHERE gtin=%s ORDER BY market",
                               ("00" + upc,)).fetchall()
        self.assertEqual(rows, [("AT", "conflict"), ("AT", "conflict"), ("DE", "conflict"), ("DE", "conflict")])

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

    def test_a_product_twice_in_one_batch_is_one_review_row_also_on_a_rerun(self):
        bad = self.row("Doppelt Testprodukt", ("en:germany",),
                       nutriments={"energy-kcal": 900, "proteins": 10, "carbohydrates": 10, "fat": 10})
        query = "SELECT external_id, reason, revision FROM nutrition.import_review WHERE external_id=%s"
        result = self.run_off([bad, bad])  # one batch: the same code and reason twice
        self.assertEqual(result["counts"]["rejected"], 2)
        revision = self.version.rsplit(":", 1)[-1]
        self.assertEqual(self.db.execute(query, (bad["code"],)).fetchall(), [(bad["code"], "atwater_deviation", revision)])
        self.run_off([bad, bad])  # the rerun updates that row
        self.assertEqual(self.db.execute(query, (bad["code"],)).fetchall(), [(bad["code"], "atwater_deviation", revision)])
        # Directly, with other fields for the duplicate: one row, the last fields.
        write_reviews(self.db, "off", revision, uuid.uuid4(), [(bad["code"], "atwater_deviation", {"n": 1}),
                                                                (bad["code"], "atwater_deviation", {"n": 2})])
        self.assertEqual(self.db.execute("SELECT fields FROM nutrition.import_review WHERE external_id=%s",
                                         (bad["code"],)).fetchall(), [({"n": 2},)])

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
        self.db.execute("SET ROLE ryft_nutrition_etl")

    def test_export_leaves_out_mixed_sources_and_rows_without_attribution(self):
        exported, mixed, unattributed = (self.row("Export Testprodukt", ("en:germany",)),
                                         self.row("Gemischt Testprodukt", ("en:germany",)),
                                         self.row("Ohne Zitat Testprodukt", ("en:germany",)))
        self.run_off([exported, mixed, unattributed])
        ids = {row["code"]: food_uuid("off", row["code"]) for row in (exported, mixed, unattributed)}
        # An operator source on a public food (hidden from the ETL role by its row-level security), and an OFF row
        # whose attribution was never set (rows written before 0055).
        self.as_owner("""INSERT INTO nutrition.food_sources (id, food_id, provider, external_id, dataset_version,
            license_identifier) VALUES (gen_random_uuid(), %s, 'ryft', %s, 'manual', 'proprietary')""",
                      (ids[mixed["code"]], f"export-test-{uuid.uuid4()}"))
        self.as_owner("UPDATE nutrition.food_sources SET attribution=NULL WHERE food_id=%s", (ids[unattributed["code"]],))
        # As the ETL role (security_invoker: its own row-level security applies) only the clean public food is there.
        query = "SELECT food_id, provider FROM nutrition.public_catalog_export WHERE food_id = ANY(%s)"
        self.assertEqual(self.db.execute(query, (list(ids.values()),)).fetchall(), [(ids[exported["code"]], "off")])
        # The same as the owner, who bypasses row-level security: the view's own predicates leave both out.
        self.assertEqual(self.as_owner(query, (list(ids.values()),)), [(ids[exported["code"]], "off")])
        self.assertEqual(self.as_owner("""SELECT c.reloptions FROM pg_class c
            WHERE c.oid = 'nutrition.public_catalog_export'::regclass""")[0][0],
                         ["security_invoker=true", "security_barrier=true"])


if __name__ == "__main__":
    unittest.main()
