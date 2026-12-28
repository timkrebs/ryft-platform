"""The pure parts of catalog_probe.py: percentiles, the summary's formatting and arithmetic, the plan summary, and the
copy of the store's search alias (pinned to backend/internal/nutrition/search.go). Standard library only, no
database: the probe itself runs in nutrition-de-report.yml's catalog-at-size job."""

import json
import re
import sys
import tempfile
import unittest
from pathlib import Path

ETL_DIR = Path(__file__).resolve().parent.parent
if str(ETL_DIR) not in sys.path:  # also runnable from outside scripts/etl
    sys.path.insert(0, str(ETL_DIR))

import catalog_probe as probe  # noqa: E402
from categorizer import normalize  # noqa: E402

SEARCH_GO = ETL_DIR.parent.parent / "backend" / "internal" / "nutrition" / "search.go"


def snap(t, database, lsn, temp_bytes=0, temp_files=0, tables=None, indexes=None):
    return {"t": t, "database_bytes": database, "lsn": lsn, "temp_bytes": temp_bytes, "temp_files": temp_files,
            "wal_dir_bytes": 0, "tmp_dir_bytes": 0, "tables": tables or {}, "indexes": indexes or {}}


class PercentileTests(unittest.TestCase):
    def test_nearest_rank_of_fifty_warm_runs(self):
        samples = [float(n) for n in range(50, 0, -1)]  # unordered on purpose
        self.assertEqual(probe.percentile(samples, 0.50), 25.0)
        self.assertEqual(probe.percentile(samples, 0.95), 48.0)
        self.assertEqual(probe.percentile(samples, 1.0), 50.0)

    def test_nearest_rank_of_five_cold_runs(self):
        samples = [9.0, 1.0, 5.0, 3.0, 7.0]
        self.assertEqual(probe.percentile(samples, 0.50), 5.0)  # the 3rd of 5
        self.assertEqual(probe.percentile(samples, 0.95), 9.0)  # the 5th: p95 of five is the largest

    def test_one_sample_and_the_guards(self):
        self.assertEqual(probe.percentile([4.2], 0.5), 4.2)
        with self.assertRaises(ValueError):
            probe.percentile([], 0.5)
        for fraction in (0, -0.1, 1.5):
            with self.assertRaises(ValueError):
                probe.percentile([1.0], fraction)

    def test_latency_rounds_and_counts(self):
        self.assertEqual(probe.latency([1.23456, 2.0, 3.0]),
                         {"p50_ms": 2.0, "p95_ms": 3.0, "max_ms": 3.0, "n": 3})


class FormattingTests(unittest.TestCase):
    def test_human_bytes(self):
        self.assertEqual(probe.human_bytes(None), "–")
        self.assertEqual(probe.human_bytes(0), "0 B")
        self.assertEqual(probe.human_bytes(1023), "1023 B")
        self.assertEqual(probe.human_bytes(1024), "1.0 KiB")
        self.assertEqual(probe.human_bytes(int(1.5 * 1024**2)), "1.5 MiB")
        self.assertEqual(probe.human_bytes(2 * 1024**3), "2.00 GiB")
        self.assertEqual(probe.human_bytes(-2048), "-2.0 KiB")

    def test_duration(self):
        self.assertEqual(probe.duration(None), "–")
        self.assertEqual(probe.duration(12.34), "12.3 s")
        self.assertEqual(probe.duration(125), "2 min 05.0 s")
        self.assertEqual(probe.duration(2400.04), "40 min 00.0 s")

    def test_table_cells_cannot_break_the_table(self):
        text = probe.table(["Query", "ms"], [["a | b", 1.5], [None, "x\ny"]])
        self.assertEqual(text.splitlines(), ["| Query | ms |", "| --- | --- |", "| a \\| b | 1.50 |", "| – | x y |"])

    def test_lsn_bytes(self):
        self.assertEqual(probe.lsn_bytes("0/0"), 0)
        self.assertEqual(probe.lsn_bytes("1/0"), 1 << 32)
        self.assertEqual(probe.lsn_bytes("16/B374D848"), (0x16 << 32) | 0xB374D848)
        self.assertEqual(probe.lsn_bytes("0/2000") - probe.lsn_bytes("0/1000"), 0x1000)
        for bad in ("", "12", "x/y", "1/2/3", None):
            with self.assertRaises(ValueError):
                probe.lsn_bytes(bad)

    def test_parse_line_keeps_counts_and_drops_the_rest(self):
        line = json.dumps({"mode": "dry-run", "counts": {"accepted": 3}, "categories": {"dairy": 3},
                           "input_sha256": "a" * 64, "warnings": {"w": 1}})
        self.assertEqual(probe.parse_line(line + "\n"), {"mode": "dry-run", "counts": {"accepted": 3},
                                                         "input_sha256": "a" * 64})
        for other in ("", "progress 10%", "[1, 2]", "{not json", "  "):
            self.assertIsNone(probe.parse_line(other))

    def test_load_jsonl_skips_a_torn_line_and_a_missing_file(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "samples.jsonl"
            self.assertEqual(probe.load_jsonl(path), [])
            path.write_text('{"t": 1}\n[1]\n{"t": 2}\n{"t": 3, "databa')
            self.assertEqual(probe.load_jsonl(path), [{"t": 1}, {"t": 2}])


PLAN = [{"Planning Time": 1.25, "Execution Time": 12.5, "Plan": {
    "Node Type": "Limit", "Actual Rows": 21, "Shared Hit Blocks": 900, "Shared Read Blocks": 4,
    "Temp Written Blocks": 0, "Plans": [
        {"Node Type": "Bitmap Heap Scan", "Relation Name": "food_names", "Plans": [
            {"Node Type": "Bitmap Index Scan", "Index Name": "nutrition_names_trgm"}]},
        {"Node Type": "Seq Scan", "Relation Name": "food_sources"},
        {"Node Type": "Index Scan", "Index Name": "foods_pkey", "Relation Name": "foods"}]}}]


class PlanTests(unittest.TestCase):
    def test_summary_names_the_indexes_and_the_sequential_scans(self):
        for raw in (PLAN, json.dumps(PLAN)):
            summary = probe.plan_summary(raw)
            self.assertEqual(summary["indexes"], ["foods_pkey", "nutrition_names_trgm"])
            self.assertEqual(summary["seq_scans"], ["food_sources"])
            self.assertTrue(summary["names_index"])
            self.assertEqual((summary["execution_ms"], summary["planning_ms"], summary["rows"]), (12.5, 1.25, 21))
            self.assertEqual((summary["shared_hit_blocks"], summary["shared_read_blocks"]), (900, 4))

    def test_no_names_index(self):
        plan = [{"Execution Time": 1, "Plan": {"Node Type": "Seq Scan", "Relation Name": "food_names"}}]
        summary = probe.plan_summary(plan)
        self.assertFalse(summary["names_index"])
        self.assertEqual((summary["indexes"], summary["seq_scans"]), ([], ["food_names"]))


class ArithmeticTests(unittest.TestCase):
    def test_phase_row_deltas(self):
        record = {"phase": "bls", "seconds": 61.0, "exit": 0, "before": snap(10, 1000, "0/1000", 5, 1),
                  "after": snap(20, 4000, "0/3000", 105, 3)}
        self.assertEqual(probe.phase_row(record), {
            "phase": "bls", "seconds": 61.0, "exit": 0, "database_bytes_after": 4000, "growth_bytes": 3000,
            "wal_bytes": 0x2000, "temp_bytes": 100, "temp_files": 2})
        bare = probe.phase_row({"phase": "validate_checks", "seconds": 0.4, "exit": 0, "detail": {}})
        self.assertIsNone(bare["growth_bytes"])

    def test_peak_and_its_phase(self):
        samples = [{"t": 1, "database_bytes": 100, "wal_dir_bytes": 10, "tmp_dir_bytes": 0},
                   {"t": 2, "error": "OperationalError"},
                   {"t": 3, "database_bytes": 150, "wal_dir_bytes": 90, "tmp_dir_bytes": 5},
                   {"t": 4, "database_bytes": 200, "wal_dir_bytes": 20, "tmp_dir_bytes": None}]
        top = probe.peak(samples)
        self.assertEqual((top["samples"], top["peak_bytes"], top["peak_t"], top["baseline_bytes"]), (3, 245, 3, 110))
        self.assertEqual((top["growth_bytes"], top["peak_database_bytes"], top["peak_wal_dir_bytes"]), (135, 200, 90))
        self.assertIsNone(probe.peak([{"t": 1, "error": "x"}]))
        phases = [{"phase": "bls", "before": {"t": 0}, "after": {"t": 2}},
                  {"phase": "scan", "before": {"t": 2.5}, "after": {"t": 9}}]
        self.assertEqual(probe.phase_at(phases, 3), "scan")
        self.assertIsNone(probe.phase_at(phases, 2.2))
        self.assertIsNone(probe.phase_at(phases, None))


def records():
    tables = {"foods": {"total": 9000, "heap": 6000, "indexes": 2500},
              "catalog_release_rows": {"total": 4000, "heap": 3000, "indexes": 1000}}
    indexes = {"nutrition_names_trgm": {"table": "food_names", "bytes": 2048}}
    lines_scan = [{"mode": "dry-run", "release": "off", "revision": "0" * 40, "input_sha256": "b" * 64,
                   "counts": {"processed": 10, "accepted": 4, "rejected": 6}, "review_queue": 5, "review_share": 0.5,
                   "release_check": "ok", "reject_reasons": {"unverified_100g_basis": 5, "invalid_name": 1},
                   "storage": {"rows": 10, "bytes": 4096}}]
    return [
        {"phase": "bls", "seconds": 30.0, "exit": 0, "before": snap(0, 1000, "0/0"), "after": snap(30, 2000, "0/800"),
         "lines": [{"mode": "write", "counts": {"processed": 3, "accepted": 2, "rejected": 1, "inserted": 2},
                    "reject_reasons": {"atwater_deviation": 1}, "review_queue": 0}]},
        {"phase": "scan", "seconds": 2400.0, "exit": 0, "before": snap(31, 2000, "0/800"),
         "after": snap(2431, 2000, "0/800"), "lines": lines_scan},
        {"phase": "stage", "seconds": 120.0, "exit": 0, "before": snap(2432, 2000, "0/800"),
         "after": snap(2552, 6000, "0/9000", tables=tables), "lines": [{**lines_scan[0], "mode": "write"}]},
        {"phase": "validate_checks", "seconds": 0.3, "exit": 0,
         "detail": {"batches": 2, "batch_checks_seconds": 0.2, "count_seconds": 0.1, "staged_rows": 4, "outside": 0}},
        {"phase": "promote", "seconds": 90.0, "exit": 0, "before": snap(2560, 6000, "0/9000"),
         "after": snap(2650, 9000, "0/F000", tables=tables, indexes=indexes),
         "lines": [{"mode": "promote", "outcome": "promoted", "merge": {"inserted": 4}, "restored": 0,
                    "retirement": {"rejected_foods": 0}, "reviews": 5, "reviews_purged": 0}]},
    ]


PROBE = {"search": {variant: [{"query": "selective (24 chars)", "language": "de",
                               "cold": {"p50_ms": 3.0, "p95_ms": 4.0}, "warm": {"p50_ms": 1.0, "p95_ms": 2.0},
                               "rows": 1, "plan": probe.plan_summary(PLAN)}] for variant in probe.VARIANTS},
         "planner": {"cases": 1, "shipped_names_index": 1, "reset_names_index": 0}, "function_restored": True,
         "barcode": [{"query": "known GTIN", "cold": {"p50_ms": 0.5, "p95_ms": 0.6},
                      "warm": {"p50_ms": 0.1, "p95_ms": 0.2}, "rows": 1,
                      "plan": {"indexes": ["nutrition_barcodes_gtin"]}}],
         "catalog": {"active_public_foods": 54000}}


class ReportTests(unittest.TestCase):
    def test_build_takes_counts_storage_and_the_peak(self):
        samples = [{"t": 1, "database_bytes": 1000}, {"t": 2600, "database_bytes": 9500, "wal_dir_bytes": 100}]
        report = probe.build(records(), samples, None)
        self.assertEqual(report["revision"], "0" * 40)
        self.assertEqual([row["phase"] for row in report["phases"]],
                         ["bls", "scan", "stage", "validate_checks", "promote"])
        storage = report["storage"]
        self.assertEqual(storage["database_bytes"], {"before_import": 1000, "after_bls": 2000, "after_scan": 2000,
                                                     "after_stage": 6000, "after_promote": 9000})
        self.assertEqual(storage["wal_bytes_import"], 0xF000)
        self.assertEqual(storage["staging_before_promote"], {"catalog_release_rows": {"total": 4000, "heap": 3000,
                                                                                      "indexes": 1000}})
        self.assertEqual((storage["peak"]["peak_bytes"], storage["peak"]["phase"]), (9600, "promote"))
        self.assertEqual(storage["extract"], {"rows": 10, "bytes": 4096})
        self.assertEqual(report["counts"]["promote"]["outcome"], "promoted")
        self.assertEqual(report["counts"]["validate_checks"]["batches"], 2)

    def test_render_without_a_probe_says_so(self):
        text = probe.render(probe.build(records(), [], None))
        self.assertIn("### Phases", text)
        self.assertIn("| scan | 40 min 00.0 s | 0 |", text)
        self.assertIn("unverified_100g_basis 5, invalid_name 1", text)
        self.assertIn("catalog_release_rows 3.9 KiB (indexes 1000 B)", text)
        self.assertIn("No probe (the step failed or did not run).", text)

    def test_render_with_a_probe(self):
        text = probe.render(probe.build(records(), [], PROBE))
        self.assertIn("| selective (24 chars) | de | off | 3.00 | 4.00 | 1.00 | 2.00 | 1 | 12.50 | yes | food_sources |",
                      text)
        self.assertIn("| selective (24 chars) | de | default |", text)
        self.assertIn("names index on its own for 0 of 1 cases (as shipped: 1)", text)
        self.assertIn("| known GTIN | 0.50 | 0.60 | 0.10 | 0.20 | 1 | nutrition_barcodes_gtin |", text)
        self.assertIn("a runner cannot drop the OS cache", text)

    def test_render_of_nothing(self):
        text = probe.render(probe.build([], [], None))
        self.assertIn("No phase ran", text)
        self.assertIn("revision `unknown`", text)

    def test_report_and_input_sha256_through_the_cli(self):
        with tempfile.TemporaryDirectory() as directory:
            state = Path(directory)
            with (state / "phases.jsonl").open("w") as stream:
                for record in records():
                    stream.write(json.dumps(record) + "\n")
            self.assertEqual(probe.main(["report", "--state", str(state), "--json", str(state / "r.json"),
                                         "--markdown", str(state / "r.md")]), 0)
            self.assertEqual(json.loads((state / "r.json").read_text())["kind"], "catalog_at_size")
            self.assertIn("### Latency", (state / "r.md").read_text())
            self.assertEqual(probe.main(["input-sha256", "--state", str(state), "--phase", "bls"]), 1)

    def test_phase_takes_the_command_after_the_separator(self):
        args = probe.arguments(["phase", "--state", "s", "--name", "bls", "--dsn", "postgres://localhost/x", "--",
                                "python", "run_etl.py", "--source", "bls", "--write"])
        self.assertEqual([part for part in args.command if part != "--"],
                         ["python", "run_etl.py", "--source", "bls", "--write"])
        self.assertEqual(args.name, "bls")


class AliasTests(unittest.TestCase):
    """The cases of backend/internal/nutrition/search_test.go, through the copy."""

    def check(self, cases):
        for query, language, market, want in cases:
            with self.subTest(query=query, language=language, market=market):
                self.assertEqual(probe.catalog_search_alias(normalize(query), language, market), want)

    def test_catalog_search_alias(self):
        self.check([("Apfe", "de-DE", "", "apple"), ("Apfels", "de", "", "apple juice"), ("Apfel", "de", "", "apple"),
                    ("Apfelsaft", "de", "", "apple juice"), ("Appl", "en-US", "", "apfel"),
                    ("Apple Juice", "en", "", "apfelsaft"), ("Hähn", "fr", "CH", "chicken breast"),
                    ("Apfe", "fr", "FR", ""), ("Apf", "de", "DE", ""), ("Sweet", "en", "", ""),
                    ("Quinoa", "en", "", ""), ("Ei", "de", "", "egg"), ("Karotte", "de", "DE", "carrot"),
                    ("Haferflocken", "de", "DE", "oats"), ("Joghurt", "de", "DE", "yogurt"),
                    ("Broccoli", "de", "DE", ""), ("Blueberry", "en", "", "heidelbeere"),
                    ("Blue", "en", "", "heidelbeere"), ("Apfel roh", "de", "DE", "apple roh")])

    def test_spelling_variants(self):
        self.check([(query, "de", "DE", want) for query, want in (
            ("Brokkoli", "broccoli"), ("Jogurt", "joghurt"), ("Yoghurt", "joghurt"), ("Spagetti", "spaghetti"),
            ("Majonase", "mayonnaise"), ("Ketschup", "ketchup"), ("Kuskus", "couscous"), ("Humus", "hummus"),
            ("Zuchini", "zucchini"), ("Mozarella", "mozzarella"), ("Hüttenkäse", "korniger frischkase"),
            ("Huettenkaese", "korniger frischkase"), ("Brokkoli gekocht", "broccoli gekocht"),
            ("Jogurt 1,5 %", "joghurt 1 5"), ("Brok", "broccoli"), ("Brokko", "broccoli"), ("Zuch", "zucchini"),
            ("Bro", ""))])

    def test_digraph_fold(self):
        self.check([("Moehre", "de", "DE", "mohre"), ("Muesli", "de", "DE", "musli"), ("Kaese", "de", "DE", "kase"),
                    ("Kaese Gouda", "de", "DE", "kase gouda"), ("Suesskartoffel", "de", "DE", "susskartoffel"),
                    ("Möhre", "de", "DE", ""), ("Müsli", "de", "DE", ""), ("oe", "de", "DE", ""),
                    ("Mue", "de", "DE", ""), ("Aloe", "de", "DE", "alo"), ("Moeh", "de", "DE", "moh"),
                    ("Moehre", "fr", "FR", ""), ("Moehre", "fr", "AT", "mohre")])

    def test_the_probe_terms(self):
        # What the job sends as the sixth argument for the brief's terms (market DE: both languages alike).
        want = {"Brokkoli": "broccoli", "Broccoli": "", "Möhre": "", "Karotte": "carrot", "Müsli": "", "Muesli": "musli",
                "Haferflocken": "oats", "Magerquark": "", "Skyr natur": "", "Milch 1,5 %": "milk 1 5",
                "Haferdrink ungesüßt": "", "joghurt": "yogurt"}
        self.assertEqual(set(want), set(probe.TERMS))
        for term, alias in want.items():
            for language in probe.LANGUAGES:
                with self.subTest(term=term, language=language):
                    self.assertEqual(probe.catalog_search_alias(normalize(term), language, probe.MARKET), alias)

    def test_the_tables_match_the_go_source(self):
        source = SEARCH_GO.read_text()

        def pairs(name):
            block = re.search(rf"var {name} = \[\]\[2\]string\{{(.*?)\n\}}", source, re.S)
            self.assertIsNotNone(block, f"{name} not found in {SEARCH_GO}")
            return tuple(re.findall(r'\{"([^"]*)", "([^"]*)"\}', block.group(1)))

        self.assertEqual(pairs("commonGermanEnglish"), probe.COMMON_GERMAN_ENGLISH)
        self.assertEqual(pairs("spellingVariants"), probe.SPELLING_VARIANTS)
        self.assertIn(f"const minimumCatalogAliasPrefix = {probe.MINIMUM_ALIAS_PREFIX}", source)
        self.assertIn('strings.NewReplacer("ae", "a", "oe", "o", "ue", "u")', source)


if __name__ == "__main__":
    unittest.main()
