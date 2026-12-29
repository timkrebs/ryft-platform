"""The pure parts of catalog_metrics.py over a fake row source: percentages and their formatting, optional tables
(release history, review queue, gap counter) tolerated when absent, refused queries, growth, latency and the
Markdown. Standard library only, no database: the report itself runs in nutrition-de-report.yml."""

import io
import json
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
        "review": [("bls", "atwater_deviation", 12), ("off", "unverified_100g_basis", 252280)],
        "review_unresolved": [("off", "unverified_100g_basis", 100)],
        "gap": [(1000, 37)],
        "gap_market": [(400, 10)],
        "tables": [("foods", 14 * 1024**2), ("barcodes", 11 * 1024**2)],
        "database": [(700 * 1024**2,)],
    }
    base.update(overrides)
    return base


class FakeSource:
    """fetch/exists/columns as catalog_metrics.Database has them, from fixed rows."""

    def __init__(self, data: dict, relations=(metrics.RELEASES_TABLE, metrics.REVIEW_TABLE), columns=None,
                 refused=()):
        self.data, self.relations, self.refused = data, set(relations), set(refused)
        self.table_columns = columns or {}
        self.calls: list[tuple] = []

    def fetch(self, name, params=None):
        self.calls.append((name, params))
        if name in self.refused:
            raise metrics.Unavailable("42501")
        return self.data[name]

    def exists(self, relation):
        return relation in self.relations

    def columns(self, relation):
        return set(self.table_columns.get(relation, ()))


def report_of(source, latency=None, previous=None, min_lookups=metrics.MIN_LOOKUPS) -> dict:
    facts = metrics.gather(source, "DE", min_lookups)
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
        self.assertEqual(m["review"]["open"], 252292)
        self.assertEqual(m["review"]["by_reason"][0], {"provider": "bls", "reason": "atwater_deviation", "rows": 12})
        self.assertEqual(m["storage"], {"tables": {"barcodes": 11 * 1024**2, "foods": 14 * 1024**2},
                                        "nutrition_bytes": 25 * 1024**2, "database_bytes": 700 * 1024**2})
        self.assertEqual(m["unknown_barcodes"], {"status": "not_measured", "note": "gap counter off"})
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
        source = FakeSource(rows(), relations=())
        m = report_of(source)["metrics"]
        self.assertEqual(m["last_release"]["status"], "n/a")
        self.assertIn("0130", m["last_release"]["note"])
        self.assertEqual(m["review"]["status"], "n/a")
        self.assertEqual(m["growth"]["months"], [])
        names = {name for name, _ in source.calls}
        self.assertFalse(names & {"last_release", "release_history", "review", "review_unresolved", "gap"})

    def test_no_active_release(self):
        m = report_of(FakeSource(rows(last_release=[], release_history=[])))["metrics"]
        self.assertEqual(m["last_release"], {"status": "n/a", "note": "no active OFF release for DE"})

    def test_a_resolution_column_is_honoured(self):
        source = FakeSource(rows(), columns={metrics.REVIEW_TABLE: {"provider", "reason", "resolved_at"}})
        m = report_of(source)["metrics"]
        self.assertEqual(m["review"]["open"], 100)
        self.assertIn(("review_unresolved", None), source.calls)

    def test_refused_optional_queries_are_named_not_zero(self):
        source = FakeSource(rows(), refused={"database", "review", "release_history"})
        m = report_of(source)["metrics"]
        self.assertNotIn("database_bytes", m["storage"])
        self.assertEqual(m["storage"]["database_note"], "not readable (42501)")
        self.assertEqual(m["review"], {"status": "n/a", "note": "not readable (42501)"})
        self.assertEqual(m["last_release"]["status"], "n/a")
        self.assertIn("Database | –", metrics.render(report_of(source)))


class GapTests(unittest.TestCase):
    def gaps(self, columns, data=None, min_lookups=metrics.MIN_LOOKUPS):
        relations = (metrics.RELEASES_TABLE, metrics.REVIEW_TABLE, metrics.GAP_TABLE)
        source = FakeSource(rows(**(data or {})), relations=relations, columns={metrics.GAP_TABLE: columns})
        return report_of(source, min_lookups=min_lookups)["metrics"]["unknown_barcodes"], source

    def test_measured_with_enough_lookups(self):
        result, source = self.gaps({"day", "lookups", "unknown"})
        self.assertEqual(result, {"status": "measured", "lookups": 1000, "unknown": 37, "pct": 3.7})
        self.assertIn(("gap", {"market": "DE"}), source.calls)

    def test_per_market_when_the_table_has_a_market(self):
        result, source = self.gaps({"day", "market", "lookups", "unknown"})
        self.assertEqual(result["pct"], 2.5)
        self.assertIn(("gap_market", {"market": "DE"}), source.calls)

    def test_fewer_lookups_than_k_is_not_a_measurement(self):
        result, _ = self.gaps({"lookups", "unknown"}, {"gap": [(99, 3)]})
        self.assertEqual(result["status"], "not_measured")
        self.assertEqual(result["note"], "gap counter has 99 lookups, fewer than 100")
        result, _ = self.gaps({"lookups", "unknown"}, {"gap": [(99, 3)]}, min_lookups=50)
        self.assertEqual(result["status"], "measured")

    def test_another_shape_is_not_read(self):
        result, source = self.gaps({"day", "count"})
        self.assertEqual(result["status"], "not_measured")
        self.assertIn("has no lookups, unknown", result["note"])
        self.assertNotIn("gap", {name for name, _ in source.calls})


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
                         "| Unknown barcode lookups | not_measured: gap counter off |",
                         "| Open review rows | 252,292 |",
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
        self.assertEqual((args.market, args.role, args.min_lookups, args.with_latency),
                         ("DE", "ryft_nutrition_etl", 100, False))
        for bad in (["--market", "de"], ["--market", "DEU"], ["--min-lookups", "0"]):
            with self.subTest(bad=bad), self.assertRaises(SystemExit), redirect_stderr(io.StringIO()):
                metrics.arguments(["report", "--json", "m.json", "--markdown", "m.md", *bad])

    def test_no_dsn_is_an_input_error(self):
        with tempfile.TemporaryDirectory() as folder, redirect_stderr(io.StringIO()) as stderr:
            code = metrics.main(["report", "--dsn", "", "--json", f"{folder}/m.json", "--markdown", f"{folder}/m.md"])
        self.assertEqual(code, 2)
        self.assertIn("RYFT_CATALOG_METRICS_DSN", stderr.getvalue())


if __name__ == "__main__":
    unittest.main()
