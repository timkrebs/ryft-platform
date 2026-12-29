"""The pure parts of catalog_metrics.py over a fake row source: percentages and their formatting, optional objects
(release history, review queue, the catalog gap function) tolerated when absent, refused queries, growth, latency
and the Markdown; and that every nutrition object the module names is created by a migration. Standard library only,
no database: the report itself runs in nutrition-de-report.yml."""

import io
import json
import re
import sys
import tempfile
import unittest
from contextlib import redirect_stderr
from datetime import datetime, timedelta, timezone
from pathlib import Path

ETL_DIR = Path(__file__).resolve().parent.parent
if str(ETL_DIR) not in sys.path:  # also runnable from outside scripts/etl
    sys.path.insert(0, str(ETL_DIR))

import catalog_metrics as metrics  # noqa: E402

NOW = datetime(2026, 12, 29, 10, 0, tzinfo=timezone.utc)
RELEASE = {"merge": {"inserted": 44010, "updated": 12, "unchanged": 3}, "retirement": {"foods_inactivated": 0}}


def rows(**overrides) -> dict:
    base = {
        "clock": [(NOW, "17.2")],
        "active_total": [(51114,)],
        "active_by_provider": [("off", 44010), ("bls", 7104)],
        "market_products": [(44500,)],
        "barcodes": [(44000, 220, 230, 43900, 200)],
        "core_nutrients": [(51114, 48000, 51000, 50500, 50000, 49800, 44500, 42000)],
        "last_release": [("6f1c0d1e-0000-4000-8000-000000000001", "027bc8b2", NOW - timedelta(days=1), RELEASE)],
        "release_history": [(datetime(2026, 12, 28, 3, 0, tzinfo=timezone.utc), RELEASE)],
        # (provider, kind, reason, rows, open)
        "review": [("bls", "contradictory", "atwater_deviation", 12, 10),
                   ("off", "contradictory", "atwater_deviation", 40, 40),
                   ("off", "reference_amount", "unverified_100g_basis", 252280, 252240)],
        "gaps": [("10-19", 2), ("5-9", 7), ("500+", 1)],
        "tables": [("foods", 14 * 1024**2), ("barcodes", 11 * 1024**2)],
        "database": [(700 * 1024**2,)],
    }
    base.update(overrides)
    return base


class FakeSource:
    """fetch/exists/function_exists as catalog_metrics.Database has them, from fixed rows."""

    def __init__(self, data: dict, relations=(metrics.RELEASES_TABLE, metrics.REVIEW_TABLE, metrics.DECISIONS_TABLE),
                 functions=(metrics.GAP_SIGNATURE, metrics.REVIEW_KIND_SIGNATURE), refused=()):
        self.data, self.relations, self.refused = data, set(relations), set(refused)
        self.functions = set(functions)
        self.calls: list[tuple] = []

    def fetch(self, name, params=None):
        self.calls.append((name, params))
        if name in self.refused:
            raise metrics.Unavailable("42501")
        return self.data[name]

    def exists(self, relation):
        return relation in self.relations

    def function_exists(self, signature):
        return signature in self.functions


def report_of(source, latency=None, previous=None) -> dict:
    facts = metrics.gather(source, "DE")
    return metrics.build(facts, "DE", latency or {"status": "not_measured", "note": "run with --with-latency"},
                         previous)


class ShareTests(unittest.TestCase):
    def test_share_rounds_to_two_decimals(self):
        self.assertEqual(metrics.share(1, 3), 33.33)
        self.assertEqual(metrics.share(2, 3), 66.67)
        self.assertEqual(metrics.share(0, 5), 0.0)
        self.assertEqual(metrics.share(5, 5), 100.0)

    def test_nothing_to_divide_by_is_not_zero(self):
        self.assertIsNone(metrics.share(0, 0))
        self.assertIsNone(metrics.share(None, 10))
        self.assertIsNone(metrics.share(3, None))

    def test_formatting(self):
        self.assertEqual(metrics.share_text(48000, 51114), "93.91 % (48,000 of 51,114)")
        self.assertEqual(metrics.share_text(0, 0), "n/a (0 of 0)")
        self.assertEqual(metrics.share_text(None, None), "n/a (n/a of n/a)")
        self.assertEqual(metrics.count_text(1234567), "1,234,567")
        self.assertEqual(metrics.count_text(None), "n/a")


class GatherTests(unittest.TestCase):
    def test_every_metric_from_the_rows(self):
        source = FakeSource(rows())
        report = report_of(source)
        m = report["metrics"]
        self.assertEqual((report["schema"], report["market"], report["generated_at"], report["postgres"]),
                         (metrics.SCHEMA, "DE", "2026-12-29T10:00:00+00:00", "17.2"))
        self.assertEqual(m["active_foods"], {"total": 51114, "by_provider": {"bls": 7104, "off": 44010}})
        self.assertEqual(list(m["active_foods"]["by_provider"]), ["bls", "off"])  # sorted: deterministic
        self.assertEqual(m["unique_barcodes"], {"all_markets": 44000, "market": 43900})
        self.assertEqual(m["market_products"], 44500)
        self.assertEqual(m["ambiguous_barcodes"], {"gtins": 220, "of": 44000, "pct": 0.5,
                                                   "market": {"gtins": 200, "of": 43900, "pct": 0.46}})
        self.assertEqual(m["open_conflicts"], {"gtin_markets": 230})
        self.assertEqual(m["core_nutrients"], {
            "foods": 51114, "complete": 48000, "pct": 93.91,
            "present": {"energy_kcal": 51000, "protein": 50500, "fat": 50000, "carbohydrate": 49800},
            "market": {"foods": 44500, "complete": 42000, "pct": 94.38}})
        self.assertEqual(m["last_release"], {"status": "measured", "release_id": "6f1c0d1e-0000-4000-8000-000000000001",
                                             "revision": "027bc8b2", "promoted_at": "2026-12-28T10:00:00+00:00",
                                             "new": 44010, "updated": 12, "unchanged": 3, "retired": 0})
        self.assertEqual(m["review"]["open"], 252290)
        self.assertEqual(m["review"]["by_reason"][0], {"provider": "bls", "kind": "contradictory",
                                                       "reason": "atwater_deviation", "rows": 12, "open": 10})
        self.assertEqual(m["storage"], {"tables": {"barcodes": 11 * 1024**2, "foods": 14 * 1024**2},
                                        "nutrition_bytes": 25 * 1024**2, "database_bytes": 700 * 1024**2})
        self.assertEqual(m["unknown_barcodes"]["status"], "not_measured")
        self.assertIn("no total lookup count", m["unknown_barcodes"]["note"])
        self.assertEqual(m["catalog_gaps"]["gtins"], 10)
        # The market is passed as a parameter, never formatted into the SQL.
        self.assertIn(("market_products", {"market": "DE"}), source.calls)

    def test_unknown_nutrients_are_never_counted_as_present(self):
        query = metrics.QUERIES["core_nutrients"]
        self.assertIn("LEFT JOIN known", query)  # a food without value rows stays in the denominator
        self.assertNotIn("coalesce", query.lower())  # and its NULL is never turned into "present" or 0
        # A release without a number stays None, never 0.
        self.assertEqual(metrics.release_numbers({"merge": {"inserted": 5}}),
                         {"new": 5, "updated": None, "unchanged": None, "retired": None})
        self.assertEqual(metrics.release_numbers(None),
                         {"new": None, "updated": None, "unchanged": None, "retired": None})
        self.assertEqual(metrics.release_numbers({"merge": {"inserted": True, "updated": "7"}})["new"], None)

    def test_tables_before_their_migration_are_tolerated(self):
        source = FakeSource(rows(), relations=(), functions=())
        m = report_of(source)["metrics"]
        self.assertEqual(m["last_release"]["status"], "n/a")
        self.assertIn("0130", m["last_release"]["note"])
        self.assertEqual(m["review"]["status"], "n/a")
        self.assertEqual(m["catalog_gaps"], {"status": "n/a",
                                             "note": "no nutrition.etl_catalog_gaps (before migration 0131)"})
        self.assertEqual(m["growth"]["months"], [])
        names = {name for name, _ in source.calls}
        self.assertFalse(names & {"last_release", "release_history", "review", "gaps"})

    def test_no_active_release(self):
        m = report_of(FakeSource(rows(last_release=[], release_history=[])))["metrics"]
        self.assertEqual(m["last_release"], {"status": "n/a", "note": "no active OFF release for DE"})

    def test_open_review_rows_per_provider_kind_and_reason(self):
        source = FakeSource(rows())
        review = report_of(source)["metrics"]["review"]
        self.assertEqual(review["status"], "measured")
        self.assertEqual((review["open"], review["rows"], review["resolved"]), (252290, 252332, 42))
        self.assertEqual(review["by_provider"], {"bls": 10, "off": 252280})
        self.assertEqual(review["by_kind"], {"contradictory": 50, "reference_amount": 252240})
        self.assertEqual([(e["provider"], e["kind"], e["reason"]) for e in review["by_reason"]],
                         [("bls", "contradictory", "atwater_deviation"), ("off", "contradictory", "atwater_deviation"),
                          ("off", "reference_amount", "unverified_100g_basis")])
        self.assertIn(("review", None), source.calls)
        # Aggregates only: no external ID in the output.
        self.assertNotIn("external_id", json.dumps(review))

    def test_the_review_query_shape(self):
        query = " ".join(metrics.QUERIES["review"].split())
        # Five columns: provider, kind (0129's function, not a copy of its table), reason, every row, the open ones.
        self.assertTrue(query.startswith("SELECT r.provider, nutrition.etl_review_kind(r.reason), r.reason, count(*), "
                                         "count(*) FILTER (WHERE NOT EXISTS (SELECT FROM nutrition.review_decisions d "
                                         f"WHERE {metrics.REVIEW_RESOLVED}))"), query)
        self.assertTrue(query.endswith("FROM nutrition.import_review r GROUP BY 1, 2, 3 ORDER BY 1, 2, 3"), query)
        # Grouped in the statement: the external ID is only compared, never selected or grouped by.
        select = query.split(" FILTER ")[0]
        self.assertNotIn("external_id", select)
        self.assertNotIn("external_id", query.split("GROUP BY")[1])
        # Resolved only by a released accept or reject of the row's revision; hold and unreleased stay open.
        self.assertIn("d.released_at IS NOT NULL", metrics.REVIEW_RESOLVED)
        self.assertIn("d.decision IN ('accept', 'reject')", metrics.REVIEW_RESOLVED)
        self.assertIn("d.revision IS NOT DISTINCT FROM r.revision", metrics.REVIEW_RESOLVED)
        self.assertNotIn("hold", metrics.REVIEW_RESOLVED)

    def test_review_before_0129_or_without_decisions_is_na(self):
        for relations, functions, missing in (
                ((metrics.REVIEW_TABLE,), (metrics.REVIEW_KIND_SIGNATURE,), metrics.DECISIONS_TABLE),
                ((metrics.REVIEW_TABLE, metrics.DECISIONS_TABLE), (), metrics.REVIEW_KIND_SIGNATURE)):
            source = FakeSource(rows(), relations=relations, functions=functions)
            with self.subTest(missing=missing):
                self.assertEqual(report_of(source)["metrics"]["review"],
                                 {"status": "n/a", "note": f"no {missing} (before migration 0129)"})
                self.assertNotIn("review", {name for name, _ in source.calls})

    def test_no_review_rows_is_zero(self):
        review = report_of(FakeSource(rows(review=[])))["metrics"]["review"]
        self.assertEqual((review["status"], review["open"], review["rows"], review["by_kind"]), ("measured", 0, 0, {}))

    def test_refused_optional_queries_are_named_not_zero(self):
        source = FakeSource(rows(), refused={"database", "review", "release_history"})
        m = report_of(source)["metrics"]
        self.assertNotIn("database_bytes", m["storage"])
        self.assertEqual(m["storage"]["database_note"], "not readable (42501)")
        self.assertEqual(m["review"], {"status": "n/a", "note": "not readable (42501)"})
        self.assertEqual(m["last_release"]["status"], "n/a")
        self.assertIn("Database | –", metrics.render(report_of(source)))


class GapTests(unittest.TestCase):
    def test_buckets_from_the_k_anonymous_function(self):
        source = FakeSource(rows())
        result = report_of(source)["metrics"]["catalog_gaps"]
        self.assertEqual(result, {"status": "measured", "k": 5, "gtins": 10, "by_accounts": {
            "5-9": 7, "10-19": 2, "20-49": 0, "50-99": 0, "100-249": 0, "250-499": 0, "500+": 1}})
        self.assertEqual(list(result["by_accounts"]), list(metrics.GAP_BUCKETS))  # 0131's order, not the rows'
        self.assertIn(("gaps", {"k": 5}), source.calls)

    def test_only_the_function_and_only_aggregates(self):
        query = metrics.QUERIES["gaps"]
        self.assertIn("nutrition.etl_catalog_gaps(%(k)s)", query)
        self.assertNotIn("nutrition.catalog_gaps", query)  # never the table itself
        self.assertNotIn("gtin", query.lower())  # the GTIN the function returns stays in the database
        self.assertGreaterEqual(metrics.GAP_K, 5)  # 0131 refuses less

    def test_nothing_listed_is_zero_not_an_error(self):
        result = report_of(FakeSource(rows(gaps=[])))["metrics"]["catalog_gaps"]
        self.assertEqual((result["status"], result["gtins"]), ("measured", 0))
        self.assertEqual(set(result["by_accounts"].values()), {0})

    def test_refused_is_named(self):
        result = report_of(FakeSource(rows(), refused={"gaps"}))["metrics"]["catalog_gaps"]
        self.assertEqual(result, {"status": "n/a", "note": "not readable (42501)"})

    def test_the_unknown_share_is_never_measured(self):
        m = report_of(FakeSource(rows()))["metrics"]
        self.assertEqual(m["unknown_barcodes"]["status"], "not_measured")
        self.assertNotIn("pct", m["unknown_barcodes"])


MIGRATIONS = ETL_DIR.parent.parent / "backend" / "internal" / "db" / "migrations"
CREATED = re.compile(r"CREATE\s+(?:OR\s+REPLACE\s+)?(TABLE|VIEW|FUNCTION)\s+(?:IF\s+NOT\s+EXISTS\s+)?"
                     r"nutrition\.([a-z_][a-z0-9_]*)", re.IGNORECASE)
NAMED = re.compile(r"\bnutrition\.([a-z_][a-z0-9_]*)")


class SchemaDriftTests(unittest.TestCase):
    """Every nutrition table, view and function the module names is created by a migration (the report once read a
    gap table that never existed)."""

    @classmethod
    def setUpClass(cls):
        cls.created: dict[str, set[str]] = {}
        for path in sorted(MIGRATIONS.glob("*.sql")):
            for kind, name in CREATED.findall(path.read_text(encoding="utf-8")):
                cls.created.setdefault(kind.upper(), set()).add(name)
        cls.module = Path(metrics.__file__).read_text(encoding="utf-8")

    def test_the_migrations_are_found(self):
        self.assertTrue(MIGRATIONS.is_dir(), MIGRATIONS)
        self.assertIn("foods", self.created.get("TABLE", set()))

    def test_every_named_object_exists(self):
        named = set(NAMED.findall(self.module))
        self.assertTrue({"foods", "import_review", "review_decisions", "etl_review_kind", "etl_catalog_gaps"} <= named)
        everything = set().union(*self.created.values())
        self.assertEqual(sorted(named - everything), [])

    def test_open_review_rows_mirror_food_open_issues(self):
        """The report's 'resolved' is 0129's: the predicate of food_open_issues on (d, r), word for word, and the
        ETL role may read both objects it uses."""
        source = (MIGRATIONS / "0129_catalog_identity_review_retirement.sql").read_text(encoding="utf-8")
        body = re.search(r"FUNCTION nutrition\.food_open_issues\(p_food uuid\).*?\$\$(.*?)\$\$", source, re.DOTALL)
        self.assertIsNotNone(body)
        flat = " ".join(body.group(1).split())
        self.assertIn(f"NOT EXISTS (SELECT FROM nutrition.review_decisions d WHERE {metrics.REVIEW_RESOLVED})", flat)
        self.assertIn("GRANT SELECT ON nutrition.review_decisions TO ryft_nutrition_etl", source)
        self.assertIn("GRANT EXECUTE ON FUNCTION nutrition.etl_review_kind(text) TO ryft_nutrition_etl", source)
        self.assertEqual(metrics.REVIEW_KIND_SIGNATURE, "nutrition.etl_review_kind(text)")

    def test_the_gap_function_returns_what_the_report_reads(self):
        self.assertIn("etl_catalog_gaps", self.created["FUNCTION"])
        source = (MIGRATIONS / "0131_catalog_gaps.sql").read_text(encoding="utf-8")
        signature = re.search(r"FUNCTION nutrition\.etl_catalog_gaps\(p_k integer\)\s+RETURNS TABLE \(([^)]*)\)",
                              source)
        self.assertIsNotNone(signature)
        self.assertIn("accounts text", signature.group(1))
        self.assertIn("GRANT EXECUTE ON FUNCTION nutrition.etl_catalog_gaps(integer) TO ryft_nutrition_etl", source)
        self.assertEqual(metrics.GAP_SIGNATURE, "nutrition.etl_catalog_gaps(integer)")
        for bucket in metrics.GAP_BUCKETS:
            self.assertIn(f"'{bucket}'", source)

    def test_an_invented_name_is_caught(self):
        everything = set().union(*self.created.values())
        self.assertNotIn("barcode_lookup_gaps", everything)
        self.assertEqual(NAMED.findall("FROM nutrition.barcode_lookup_gaps"), ["barcode_lookup_gaps"])


class GrowthTests(unittest.TestCase):
    def test_months_from_the_release_history(self):
        history = [
            (datetime(2026, 12, 28, 3, 0, tzinfo=timezone.utc), RELEASE),
            (datetime(2027, 1, 28, 3, 0, tzinfo=timezone.utc),
             {"merge": {"inserted": 500, "updated": 1200}, "retirement": {"foods_inactivated": 30}}),
            (datetime(2027, 1, 30, 3, 0, tzinfo=timezone.utc), {"reason": "a rollback without merge counts"}),
        ]
        self.assertEqual(metrics.monthly(history), [
            {"month": "2026-12", "releases": 1, "new": 44010, "updated": 12, "retired": 0, "complete": True,
             "net": 44010},
            {"month": "2027-01", "releases": 2, "new": 500, "updated": 1200, "retired": 30, "complete": False,
             "net": 470},
        ])

    def test_per_30_days_against_a_previous_report(self):
        current = report_of(FakeSource(rows()))
        previous = json.loads(json.dumps(current))
        previous["generated_at"] = (NOW - timedelta(days=15)).isoformat()
        previous["metrics"]["active_foods"]["total"] = 50814
        previous["metrics"]["storage"]["database_bytes"] = 650 * 1024**2
        previous["metrics"]["storage"].pop("nutrition_bytes")
        result = report_of(FakeSource(rows()), previous=previous)["metrics"]["growth"]["previous"]
        self.assertEqual(result["days"], 15.0)
        self.assertEqual(result["per_30_days"], {"active_foods": 600.0, "market_products": 0.0,
                                                 "database_bytes": 100 * 1024**2, "nutrition_bytes": None})

    def test_less_than_a_day_apart_gives_no_rate(self):
        current = report_of(FakeSource(rows()))
        previous = dict(current, generated_at=(NOW - timedelta(hours=2)).isoformat())
        result = metrics.growth(current, previous)
        self.assertNotIn("per_30_days", result)
        self.assertIn("less than a day", result["note"])

    def test_previous_report_is_checked(self):
        with tempfile.TemporaryDirectory() as folder:
            path = Path(folder) / "previous.json"
            good = report_of(FakeSource(rows()))
            path.write_text(json.dumps(good))
            self.assertEqual(metrics.load_previous(path, "DE")["schema"], metrics.SCHEMA)
            for broken, message in (({**good, "schema": "ryft.other.v1"}, "is not a"),
                                    ({**good, "market": "AT"}, "another market"),
                                    ({**good, "generated_at": None}, "no generated_at")):
                path.write_text(json.dumps(broken))
                with self.subTest(message=message), self.assertRaisesRegex(ValueError, message):
                    metrics.load_previous(path, "DE")
            path.write_text("not json")
            with self.assertRaisesRegex(ValueError, "is not JSON"):
                metrics.load_previous(path, "DE")


class LatencyTests(unittest.TestCase):
    def test_mean_and_p95_over_every_run(self):
        summary = metrics.latency_summary({"haferflocken": [1.0, 2.0, 3.0], "magerquark": [4.0, 5.0]})
        self.assertEqual((summary["runs"], summary["mean_ms"], summary["p95_ms"]), (5, 3.0, 5.0))
        self.assertEqual(summary["terms"][0], {"query": "haferflocken", "p50_ms": 2.0, "p95_ms": 3.0, "max_ms": 3.0,
                                               "n": 3})
        with self.assertRaises(ValueError):
            metrics.latency_summary({})

    def test_the_terms_are_fixed_and_few(self):
        self.assertLessEqual(len(metrics.LATENCY_TERMS), 6)
        self.assertTrue(set(metrics.LATENCY_TERMS) <= set(metrics.probe.TERMS))


class RenderTests(unittest.TestCase):
    def test_summary(self):
        latency = {"status": "measured", **metrics.latency_summary({"Magerquark": [10.0, 12.0], "joghurt": [20.0]})}
        text = metrics.render(report_of(FakeSource(rows()), latency=latency))
        for expected in ("## Catalog quality metrics, market DE",
                         "| Active public foods | 51,114 |",
                         "| … source off | 44,010 |",
                         "| Complete core nutrients (energy, protein, fat, carbohydrate) | 93.91 % (48,000 of 51,114) |",
                         "| Ambiguous barcodes (GTIN with a conflict) | 0.50 % (220 of 44,000) |",
                         "| Unknown barcode lookups (share) | not_measured: no total lookup count is stored "
                         "(0131 keeps misses only) |",
                         "| Unknown barcodes with at least 5 accounts (GTINs, last 3 months) | 10 |",
                         "| 5-9 | 7 |",
                         "| Open review rows (no released decision for their revision) | 252,290 of 252,332 |",
                         "| … open, source bls | 10 |",
                         "| … open, kind reference_amount | 252,240 |",
                         "| off | reference_amount | unverified_100g_basis | 252,240 | 252,280 |",
                         "| Search, warm: mean / p95 | 14.0 / 20.0 ms (3 runs) |",
                         "| Nutrition tables | 25.0 MiB |",
                         "| 2026-12 | 1 | 44,010 | 12 | 0 | +44,010 |",
                         "No previous report (`--previous`): no rate per 30 days."):
            with self.subTest(expected=expected):
                self.assertIn(expected, text)

    def test_not_measured_and_missing_history(self):
        text = metrics.render(report_of(FakeSource(rows(), relations=())))
        self.assertIn("| Last release: new / updated | n/a: no nutrition.catalog_releases (before migration 0130) |",
                      text)
        self.assertIn("| Search, warm: mean / p95 | not_measured: run with --with-latency |", text)
        self.assertIn("Release history: no release history.", text)


class CliTests(unittest.TestCase):
    def test_arguments(self):
        args = metrics.arguments(["report", "--json", "m.json", "--markdown", "m.md", "--dsn", "postgres://x"])
        self.assertEqual((args.market, args.role, args.with_latency), ("DE", "ryft_nutrition_etl", False))
        for bad in (["--market", "de"], ["--market", "DEU"], ["--min-lookups", "100"]):
            with self.subTest(bad=bad), self.assertRaises(SystemExit), redirect_stderr(io.StringIO()):
                metrics.arguments(["report", "--json", "m.json", "--markdown", "m.md", *bad])

    def test_no_dsn_is_an_input_error(self):
        with tempfile.TemporaryDirectory() as folder, redirect_stderr(io.StringIO()) as stderr:
            code = metrics.main(["report", "--dsn", "", "--json", f"{folder}/m.json", "--markdown", f"{folder}/m.md"])
        self.assertEqual(code, 2)
        self.assertIn("RYFT_CATALOG_METRICS_DSN", stderr.getvalue())


if __name__ == "__main__":
    unittest.main()
