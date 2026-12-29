"""The offline survey check (sample_check.py) against a local HTTP mock of the three catalog routes.

All GTINs, names and values here are invented. The `20` prefix is GS1's in-store range, never a national product.
"""

from __future__ import annotations

import csv
import hashlib
import io
import json
import re
import sys
import threading
import traceback
import unittest
from contextlib import redirect_stderr, redirect_stdout
from datetime import date
from decimal import Decimal
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from tempfile import TemporaryDirectory
from unittest.mock import patch
from urllib.parse import urlsplit

ETL_DIR = Path(__file__).resolve().parent.parent
if str(ETL_DIR) not in sys.path:  # also runnable from outside scripts/etl
    sys.path.insert(0, str(ETL_DIR))

import sample_check  # noqa: E402
import transform  # noqa: E402
from sample_check import (PRODUCT_TYPES, RETAILERS, Api, ApiError, Result, SurveyError, coverage,  # noqa: E402
                          coverage_lines, dedupe, duplicates, energy_check, normalize_gtin, read_survey, targets,
                          validate_api_url, within_tolerance)

TODAY = date(2026, 12, 28)
# Built at runtime from harmless words so no secret scanner reads it as a credential.
TOKEN = "-".join(("tok", "fixture", "do", "not", "print"))
HEADER = "date,retailer,gtin,product_type,brand,product_name,variant,kcal,reference_amount,reference_unit"


def with_check(body: str) -> str:
    """Appends the GS1 check digit (weights 3, 1, 3, ... from the right of the body)."""
    total = sum(int(d) * (3 if i % 2 == 0 else 1) for i, d in enumerate(reversed(body)))
    return body + str((10 - total % 10) % 10)


def row(gtin: str, retailer: str = "REWE", kind: str = "brand", brand: str = "Musterhof", name: str = "X",
        variant: str = "", kcal: str = "68", amount: str = "100", unit: str = "g", day: str = "2026-12-20") -> str:
    """One CSV data line in the header's order (fields with a comma are quoted)."""
    buf = io.StringIO()
    csv.writer(buf, lineterminator="").writerow([day, retailer, gtin, kind, brand, name, variant, kcal, amount, unit])
    return buf.getvalue()


def plan_rows(drop: tuple[str, str] | None = None, extra: tuple[str, str] | None = None) -> list[str]:
    """The full plan, 25 unique GTINs per retailer x product type; `drop` removes one row, `extra` adds one."""
    out, n = [], 0
    for retailer in RETAILERS:
        for kind in PRODUCT_TYPES:
            count = 25 - (drop == (retailer, kind)) + (extra == (retailer, kind))
            for _ in range(count):
                n += 1
                out.append(row(with_check(f"2{n:011d}"), retailer, kind))
    return out


def fid(n: int) -> str:
    return f"00000000-0000-4000-8000-{n:012x}"


def summary(food_id: str, food_type: str = "branded") -> dict:
    return {"id": food_id, "name": "Katalogname", "brand": "", "type": food_type, "quality": "source_reported"}


def detail(food_id: str, kcal, unit: str = "g", amount=100, food_type: str = "branded") -> dict:
    out = summary(food_id, food_type)
    out.update({"names": [], "sources": [], "portions": [], "favorited": False, "nutrients": [
        {"code": "energy_kcal", "amount": kcal, "unit": "kcal", "reference_amount": amount, "reference_unit": unit,
         "source_id": fid(999), "method": "test", "quality": "source_reported"},
        {"code": "protein", "amount": 3, "unit": "g", "reference_amount": amount, "reference_unit": unit,
         "source_id": fid(999), "method": "test", "quality": "source_reported"},
    ]})
    return out


class CatalogMock:
    """POST /v1/nutrition/foods/barcode, POST /v1/nutrition/foods/search and GET /v1/nutrition/foods/{id}."""

    def __init__(self, token: str = TOKEN):
        self.token = token
        self.barcodes: dict[str, dict] = {}
        self.searches: dict[str, list[dict]] = {}
        self.details: dict[str, dict] = {}
        self.script: dict[str, list[tuple[int, dict]]] = {}
        self.requests: list[tuple[str, str, dict | None]] = []
        mock = self

        class Handler(BaseHTTPRequestHandler):
            def log_message(self, *args):  # keep the test output clean
                pass

            def _send(self, status: int, body: dict | None, headers: dict | None = None):
                raw = b"" if body is None else json.dumps(body).encode()
                self.send_response(status)
                for key, value in (headers or {}).items():
                    self.send_header(key, value)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(raw)))
                self.end_headers()
                self.wfile.write(raw)

            def _handle(self, method: str):
                length = int(self.headers.get("Content-Length") or 0)
                body = json.loads(self.rfile.read(length)) if length else None
                path = urlsplit(self.path).path
                mock.requests.append((method, self.path, body))
                if self.headers.get("Authorization") != f"Bearer {mock.token}":
                    return self._send(401, {"error": "unauthorized", "code": "unauthorized", "request_id": "req-1"})
                queue = mock.script.get(path)
                if queue:
                    status, headers = queue.pop(0)
                    return self._send(status, {"error": "scripted", "request_id": "req-2"}, headers)
                if method == "POST" and path == "/v1/nutrition/foods/barcode":
                    gtin = body["barcode"].rjust(14, "0")
                    return self._send(200, mock.barcodes.get(gtin, {"gtin": gtin, "matches": [], "conflicted": False,
                                                                    "truncated": False}))
                if method == "POST" and path == "/v1/nutrition/foods/search":
                    return self._send(200, {"foods": mock.searches.get(body["query"], []), "next_offset": None})
                if method == "GET" and path.startswith("/v1/nutrition/foods/"):
                    food = mock.details.get(path.rsplit("/", 1)[1])
                    return self._send(200, food) if food else self._send(404, {"error": "not found",
                                                                              "request_id": "req-3"})
                return self._send(404, {"error": "no route"})

            def do_GET(self):
                self._handle("GET")

            def do_POST(self):
                self._handle("POST")

        self.server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        self.thread = threading.Thread(target=self.server.serve_forever, daemon=True)
        self.thread.start()
        self.url = f"http://127.0.0.1:{self.server.server_address[1]}"

    def close(self):
        self.server.shutdown()
        self.server.server_close()
        self.thread.join()

    def match(self, gtin: str, *ids: str, conflicted: bool | None = None, truncated: bool = False):
        g14 = gtin.rjust(14, "0")
        self.barcodes[g14] = {"gtin": g14, "matches": [summary(i) for i in ids],
                              "conflicted": len(ids) > 1 if conflicted is None else conflicted,
                              "truncated": truncated}

    def posted(self, path: str) -> list[dict]:
        return [body for method, p, body in self.requests if method == "POST" and p == path]


class Base(unittest.TestCase):
    def setUp(self):
        self.tmp = TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.dir = Path(self.tmp.name)

    def mock(self, token: str = TOKEN) -> CatalogMock:
        mock = CatalogMock(token)
        self.addCleanup(mock.close)
        return mock

    def csv(self, *rows: str, name: str = "survey.local.csv") -> Path:
        path = self.dir / name
        path.write_text("\n".join((HEADER,) + rows) + "\n", encoding="utf-8")
        return path

    def run_main(self, *argv: str, env: dict | None = None, sleep=None) -> tuple[int, str, str]:
        out, err = io.StringIO(), io.StringIO()
        with redirect_stdout(out), redirect_stderr(err):
            code = sample_check.main(list(argv), env={"RYFT_SAMPLE_TOKEN": TOKEN} if env is None else env,
                                     sleep=sleep or (lambda s: None), min_interval=0, today=TODAY)
        return code, out.getvalue(), err.getvalue()


G_CORRECT = "2000000000015"
G_LEADING_ZERO = "0012345678905"  # UPC-A 012345678905 in an EAN-13 field: the zeros are part of it


class GTINTest(unittest.TestCase):
    def test_helper_matches_pinned_codes(self):
        self.assertEqual(with_check("200000000001"), G_CORRECT)
        self.assertEqual(with_check("001234567890"), G_LEADING_ZERO)
        self.assertEqual(with_check("2000000"), "20000004")

    def test_invalid_gtin(self):
        cases = {
            G_CORRECT: ("02000000000015", None),
            G_LEADING_ZERO: ("00012345678905", None),
            "012345678905": ("00012345678905", None),
            "20000004": ("00000020000004", None),
            "2000000000016": (None, "gtin_check_digit"),
            "12345678905": (None, "gtin_length"),  # a spreadsheet dropped the leading zeros: rejected, not padded
            "00000000": (None, "gtin_all_zero"),
            "20000000000l5": (None, "gtin_not_digits"),
            "٢٠٠٠٠٠٠٤": (None, "gtin_not_digits"),
            "": (None, "gtin_missing"),
        }
        for raw, want in cases.items():
            with self.subTest(raw=raw):
                self.assertEqual(normalize_gtin(raw), want)
                # The verdict is the importer's: whatever transform.gtin accepts, and only that, is valid here.
                self.assertEqual(normalize_gtin(raw)[0], transform.gtin(raw))

    def test_the_check_digit_comes_from_transform(self):
        with patch.object(sample_check, "transform_gtin", return_value=None) as rule:
            self.assertEqual(normalize_gtin(G_CORRECT), (None, "gtin_check_digit"))
        rule.assert_called_once_with(G_CORRECT)


class SurveyTest(Base):
    def test_rows_are_rejected_with_a_reason(self):
        path = self.csv(
            row(G_LEADING_ZERO, retailer="rewe", name="Testmilch", variant="1,5 % Fett, 1 l", kcal="47",
                unit="ml"),  # line 2: valid
            row("2000000000016"),  # bad check digit
            row("12345678905"),
            row(G_CORRECT, kcal="abc"),
            row(G_CORRECT, kcal=""),
            row(G_CORRECT, amount=""),
            row(G_CORRECT, amount="250"),
            row(G_CORRECT, unit=""),
            row(G_CORRECT, unit="l"),
            row(G_CORRECT, day="20.12.2026"),
            row(G_CORRECT, day="2026-12-29"),  # after today
            row(G_CORRECT, day=""),
            row(G_CORRECT, name=""),
            row(G_CORRECT, brand=""),
            row(G_CORRECT, kind=""),
            row(G_CORRECT, kind="Eigenmarke"),
            row(G_CORRECT, name="N" * 95),  # "Musterhof " + 95 chars: the search text would pass 100 chars
            row(G_CORRECT, kcal="901"),
            f"2026-12-20,REWE,{G_CORRECT},brand,Y,X,68,100,g",  # a column short
            "",
            "# a comment line",
            row(G_CORRECT, kcal="52,5"),  # line 23: valid, decimal comma
        )
        survey = read_survey(path, today=TODAY)
        self.assertEqual(survey.rejected, [
            {"line": 3, "reason": "gtin_check_digit"},
            {"line": 4, "reason": "gtin_length"},
            {"line": 5, "reason": "kcal_invalid"},
            {"line": 6, "reason": "kcal_missing"},
            {"line": 7, "reason": "reference_amount_missing"},
            {"line": 8, "reason": "reference_amount_not_100"},
            {"line": 9, "reason": "reference_unit_missing"},
            {"line": 10, "reason": "reference_unit_invalid"},
            {"line": 11, "reason": "date_invalid"},
            {"line": 12, "reason": "date_invalid"},
            {"line": 13, "reason": "date_missing"},
            {"line": 14, "reason": "product_name_missing"},
            {"line": 15, "reason": "brand_missing"},
            {"line": 16, "reason": "product_type_missing"},
            {"line": 17, "reason": "product_type_invalid"},
            {"line": 18, "reason": "search_text_too_long"},
            {"line": 19, "reason": "kcal_invalid"},
            {"line": 20, "reason": "column_count"},
        ])
        self.assertEqual(len(survey.rows), 2)
        first, last = survey.rows
        self.assertEqual((first.gtin, first.gtin14, first.retailer, first.product_type),
                         (G_LEADING_ZERO, "00012345678905", "REWE", "brand"))
        self.assertEqual((first.survey_date, first.variant, first.kcal, first.reference_unit),
                         ("2026-12-20", "1,5 % Fett, 1 l", Decimal(47), "ml"))
        self.assertEqual((last.line, last.kcal), (23, Decimal("52.5")))

    def test_unknown_retailer_is_rejected(self):
        written = ["rewe", "EDEKA", "lidl", "ALDI NORD", "aldi  süd", "Aldi Su\u0308d", "Kaufland",
                   "Netto", "Aldi", "", "Rewe City", "dm"]
        survey = read_survey(self.csv(*(row(G_CORRECT, retailer=r) for r in written)), today=TODAY)
        self.assertEqual([r.retailer for r in survey.rows],
                         ["REWE", "EDEKA", "Lidl", "Aldi Nord", "Aldi Süd", "Aldi Süd", "Kaufland"])
        self.assertEqual(survey.rejected, [
            {"line": 9, "reason": "retailer_unknown"},
            {"line": 10, "reason": "retailer_unknown"},
            {"line": 11, "reason": "retailer_missing"},
            {"line": 12, "reason": "retailer_unknown"},
            {"line": 13, "reason": "retailer_unknown"},
        ])

    def test_header_must_be_exact(self):
        for header in ("gtin,chain,date", HEADER.replace("retailer", "chain"), HEADER + ",extra"):
            with self.subTest(header=header):
                path = self.dir / "bad.local.csv"
                path.write_text(header + "\n", encoding="utf-8")
                with self.assertRaises(SurveyError):
                    read_survey(path, today=TODAY)

    def test_semicolon_delimiter(self):
        path = self.dir / "semi.local.csv"
        path.write_text(HEADER.replace(",", ";") + f"\n2026-12-20;Lidl;{G_CORRECT};private_label;Testmarke;X;;35,5;"
                        "100;g\n", encoding="utf-8")
        survey = read_survey(path, ";", today=TODAY)
        self.assertEqual((survey.rejected, survey.rows[0].kcal, survey.rows[0].product_type),
                         ([], Decimal("35.5"), "private_label"))

    def test_template_has_only_examples_in_comments(self):
        template = ETL_DIR / "sample_check.template.csv"
        survey = read_survey(template, today=TODAY)
        self.assertEqual((survey.lines, survey.rows, survey.rejected), (0, [], []))
        # Uncommented, the examples are valid rows under the template's own header.
        lines = template.read_text(encoding="utf-8").splitlines()
        examples = [line.removeprefix("# EXAMPLE ") for line in lines if re.match(r"# EXAMPLE \d", line)]
        self.assertEqual(lines[0], HEADER)
        self.assertEqual(len(examples), 3)
        path = self.dir / "examples.local.csv"
        path.write_text("\n".join([lines[0], *examples]) + "\n", encoding="utf-8")
        parsed = read_survey(path, today=TODAY)
        self.assertEqual((len(parsed.rows), parsed.rejected), (3, []))


class DuplicateTest(Base):
    def test_duplicate_gtin_is_reported_separately(self):
        g1, g2, g3, g4 = (with_check(f"2000000001{n:02d}") for n in range(4))
        path = self.csv(
            row(g1, "REWE", "brand"),  # line 2
            row(g1, "REWE", "brand", day="2026-12-21"),  # the same pack again, same retailer
            row(g2, "REWE", "brand"),  # line 4
            row(g2, "Lidl", "brand"),  # across retailers
            row(g3, "EDEKA", "private_label", kcal="100"),  # line 6
            row(g3, "EDEKA", "private_label", kcal="110"),  # a conflicting value
            row(g4, "Kaufland", "brand"),
        )
        items = dedupe(read_survey(path, today=TODAY).rows)
        self.assertEqual(duplicates(items), [
            {"gtin": "0" + g1, "lines": [2, 3], "retailers": ["REWE"],
             "counted_in": {"retailer": "REWE", "product_type": "brand", "line": 2}, "conflict_fields": []},
            {"gtin": "0" + g2, "lines": [4, 5], "retailers": ["REWE", "Lidl"],
             "counted_in": {"retailer": "REWE", "product_type": "brand", "line": 4}, "conflict_fields": []},
            {"gtin": "0" + g3, "lines": [6, 7], "retailers": ["EDEKA"],
             "counted_in": {"retailer": "EDEKA", "product_type": "private_label", "line": 6},
             "conflict_fields": ["kcal"]},
        ])
        # Coverage counts each GTIN once, where it was first recorded: 7 rows, 4 GTINs, 4 in the cells.
        cells = coverage(items)["measured"]["cells"]
        self.assertEqual((cells["REWE"]["brand"], cells["Lidl"]["brand"], cells["EDEKA"]["private_label"],
                          cells["Kaufland"]["brand"]), (2, 0, 1, 1))
        self.assertEqual(sum(n for per in cells.values() for n in per.values()), 4)

        code, stdout, stderr = self.run_main(str(path), "--dry-run")
        self.assertEqual(code, 0, stderr)
        self.assertIn("7 valid, 0 rejected, 4 GTINs, 3 duplicate GTINs", stdout)
        self.assertIn(f"DUPLICATE 0{g2} lines 4, 5 (REWE, Lidl): counted once in REWE / brand (line 4)\n", stdout)
        self.assertIn(f"DUPLICATE 0{g3} lines 6, 7 (EDEKA): counted once in EDEKA / private_label (line 6); "
                      "kcal differ, not checked against the catalog", stdout)
        self.assertIn("COVERAGE REWE / brand: target 25 | measured 2 | short", stdout)

    def test_product_type_and_brand_differences_are_conflicts(self):
        path = self.csv(row(G_CORRECT, kind="brand", brand="A"), row(G_CORRECT, kind="private_label", brand="B"))
        (item,) = dedupe(read_survey(path, today=TODAY).rows)
        self.assertEqual(item.conflict_fields, ["product_type", "brand"])


class PlanTest(Base):
    def test_targets_validation(self):
        self.assertEqual(RETAILERS, ("REWE", "EDEKA", "Lidl", "Aldi Nord", "Aldi Süd", "Kaufland"))
        self.assertEqual(PRODUCT_TYPES, ("private_label", "brand"))
        self.assertEqual((sample_check.TARGET_PER_CELL, sample_check.TARGET_TOTAL), (25, 300))

        full = dedupe(read_survey(self.csv(*plan_rows()), today=TODAY).rows)
        cov = coverage(full)
        self.assertTrue(cov["complete"])
        self.assertEqual(cov["measured"]["unique_gtins"], 300)
        self.assertEqual({s for per in cov["status"].values() for s in per.values()}, {"met"})

        over = coverage(dedupe(read_survey(self.csv(*plan_rows(extra=("Lidl", "private_label"))),
                                           today=TODAY).rows))
        self.assertEqual((over["status"]["Lidl"]["private_label"], over["complete"]), ("over", False))

        empty = coverage([])
        self.assertFalse(empty["complete"])
        self.assertEqual(empty["status"], {r: {k: "short" for k in PRODUCT_TYPES} for r in RETAILERS})

    def test_a_chain_with_too_few_rows(self):
        path = self.csv(*plan_rows(drop=("EDEKA", "brand")))
        code, stdout, stderr = self.run_main(str(path), "--dry-run")
        self.assertEqual(code, 0, stderr)  # a partial survey is reported, not refused, by default
        self.assertIn("COVERAGE EDEKA / brand: target 25 | measured 24 | short", stdout)
        self.assertIn("COVERAGE EDEKA / private_label: target 25 | measured 25 | met", stdout)
        self.assertIn("COVERAGE INCOMPLETE", stdout)

        code, _, stderr = self.run_main(str(path), "--dry-run", "--require-full-plan")
        self.assertEqual(code, 2)
        self.assertIn("the plan is not met", stderr)
        # Without --dry-run the gate holds before any client is built.
        with patch.object(sample_check, "Api", side_effect=AssertionError("client built")):
            code, _, stderr = self.run_main(str(path), "--require-full-plan", "--api-url", "https://api.example.test",
                                            "--out", str(self.dir / "r.local.json"))
        self.assertEqual(code, 2)
        self.assertIn("nothing was sent", stderr)

        code, stdout, _ = self.run_main(str(self.csv(*plan_rows())), "--dry-run", "--require-full-plan")
        self.assertEqual(code, 0)
        self.assertIn("COVERAGE complete", stdout)

    def test_targets_and_measurements_are_kept_apart(self):
        items = dedupe(read_survey(self.csv(row(G_CORRECT, "Lidl", "private_label")), today=TODAY).rows)
        cov = coverage(items)
        # The target is the plan: it does not move with what was recorded.
        self.assertEqual(cov["target"], coverage([])["target"])
        self.assertEqual(cov["target"]["cells"]["Lidl"]["private_label"], 25)
        self.assertEqual(cov["measured"]["cells"]["Lidl"]["private_label"], 1)
        self.assertEqual(set(cov), {"target", "measured", "status", "complete"})
        self.assertNotIn("target", json.dumps(cov["measured"]))
        lines = coverage_lines(cov)
        self.assertEqual(lines[0], "PLAN 6 retailers x 2 product types x 25 = 300 products "
                                   "(targets, not measurements)")
        self.assertEqual(lines[1], "MEASURED 1 unique GTINs recorded")
        cell = re.compile(r"COVERAGE (.+) / (private_label|brand): target 25 \| measured (\d+) \| (met|short|over)")
        self.assertEqual(sum(1 for line in lines if cell.fullmatch(line)), 12)
        for line in lines:
            with self.subTest(line=line):
                # Never one mixed number: no "1/25", no coverage percentage.
                self.assertIsNone(re.search(r"\d\s*/\s*\d", line))
                self.assertNotIn("%", line)


class RulesTest(unittest.TestCase):
    def test_tolerance(self):
        five = Decimal(5)
        self.assertTrue(within_tolerance(Decimal(105), Decimal(100), five))
        self.assertFalse(within_tolerance(Decimal("105.1"), Decimal(100), five))
        self.assertTrue(within_tolerance(Decimal(22), Decimal(20), five))  # 5 % is 1 kcal; the 2 kcal floor holds
        self.assertFalse(within_tolerance(Decimal("22.1"), Decimal(20), five))
        self.assertTrue(within_tolerance(Decimal(2), Decimal(0), five))

    def test_energy_check(self):
        cases = [
            (detail(fid(1), 68), "g", ("correct", "kcal_within_tolerance", Decimal(68))),
            (detail(fid(1), 80), "g", ("wrong", "kcal_out_of_tolerance", Decimal(80))),
            (detail(fid(1), 68, unit="ml"), "g", ("wrong", "reference_unit_mismatch", Decimal(68))),
            (detail(fid(1), 170, amount=250), "g", ("wrong", "reference_amount_differs", Decimal(170))),
            ({"nutrients": []}, "g", ("wrong", "no_energy", None)),
        ]
        for food, unit, want in cases:
            with self.subTest(want=want):
                self.assertEqual(energy_check(food, Decimal(68), unit, Decimal(5)), want)

    def test_accuracy_targets_are_met_at_the_boundary(self):
        results = [Result(f"{n:014d}", "REWE", "brand", "correct", "", [fid(n)], Decimal(1), "g") for n in range(19)]
        results.append(Result("0" * 13 + "9", "REWE", "brand", "unknown", "no_match", [], Decimal(1), "g"))
        got = targets(results, ["REWE"])
        self.assertEqual([(t["scope"], t["pass"]) for t in got], [("overall", True), ("REWE", True), ("overall", True)])
        self.assertEqual(got[0]["measured_pct"], 95.0)
        self.assertTrue(all(t["target"] for t in got))

    def test_api_url(self):
        self.assertEqual(validate_api_url("https://api.example.test/"), "https://api.example.test")
        self.assertEqual(validate_api_url("http://localhost:8080"), "http://localhost:8080")
        self.assertEqual(validate_api_url("http://127.0.0.1:8080/base/"), "http://127.0.0.1:8080/base")
        self.assertEqual(validate_api_url("http://[::1]:8080"), "http://[::1]:8080")
        for bad in ("http://api.example.test", "ftp://localhost", "https://user:pw@api.example.test",
                    "https://api.example.test/?x=1", "http://localhost.example.test", "https://", "localhost:8080"):
            with self.subTest(bad=bad), self.assertRaises(ValueError):
                validate_api_url(bad)


class RunTest(Base):
    """A full run over each class, a duplicate across retailers, a conflicting duplicate and two retailers."""

    def test_classes_per_retailer_and_report(self):
        g_wrong, g_ambiguous, g_unknown, g_ml, g_conflict = (with_check(f"20000000001{n}") for n in range(5))
        mock = self.mock()
        a, b, c1, c2, e, other = fid(0xA), fid(0xB), fid(0xC1), fid(0xC2), fid(0xE), fid(0xF)
        mock.match(G_CORRECT, a)
        mock.match(g_wrong, b)
        mock.match(g_ambiguous, c1, c2)
        mock.match(g_ml, e)
        mock.details.update({a: detail(a, 68.4), b: detail(b, 120), e: detail(e, 47, unit="g"),
                             other: detail(other, 68)})
        mock.searches["Musterhof Testjoghurt Natur"] = [summary(other), summary(a)]
        path = self.csv(
            row(G_CORRECT, "REWE", "brand", name="Testjoghurt Natur", variant="3,5 % Fett, 500 g"),  # line 2
            row(G_CORRECT, "LIDL", "brand", name="Testjoghurt Natur", variant="3,5 % Fett, 500 g", day="2026-12-21"),
            row(g_wrong, "REWE", "private_label", name="Testquark", variant="250 g"),
            row(g_ambiguous, "REWE", "brand", name="Testsaft", variant="1 l", kcal="45", unit="ml"),
            row(g_unknown, "Lidl", "private_label", name="Testriegel", kcal="450"),
            row(g_ml, "Lidl", "brand", name="Testmilch", kcal="47", unit="ml"),
            row(g_conflict, "REWE", "brand", name="Testkaese", kcal="350"),  # line 8
            row(g_conflict, "EDEKA", "brand", name="Testkaese", kcal="380", day="2026-12-22"),
        )
        out_path = self.dir / "report.local.json"
        mock.details[a]["sources"] = [{"id": fid(0x5A), "provider": "off", "dataset_version": "py-etl4:off:off2:abc",
                                       "external_id": "x", "source_url": "", "license_identifier": "ODbL-1.0"},
                                      {"provider": "off", "dataset_version": "bad\nversion"}]
        code, stdout, stderr = self.run_main(str(path), "--api-url", mock.url, "--out", str(out_path),
                                             "--catalog-label", "release-2026-12")
        self.assertEqual(code, 0, stderr)
        report = json.loads(out_path.read_text(encoding="utf-8"))
        self.assertEqual(report["schema"], "ryft.sample_check.v3")
        by_gtin = {item["gtin"]: item for item in report["items"]}
        # v3: what compare reads. The catalog checked, the survey's digest, and per GTIN the deviation on the same
        # basis (None where the bases differ), the variant keys and the matched food's sources.
        self.assertEqual(report["catalog"], {"label": "release-2026-12",
                                             "dataset_versions": ["off py-etl4:off:off2:abc"]})
        self.assertEqual(report["survey"]["sha256"], hashlib.sha256(path.read_bytes()).hexdigest())
        self.assertEqual({g: (i["kcal_deviation"], i["within_tolerance"]) for g, i in by_gtin.items()}, {
            "0" + G_CORRECT: (0.4, True), "0" + g_wrong: (52, False), "0" + g_ambiguous: (None, None),
            "0" + g_unknown: (None, None), "0" + g_ml: (None, None)})
        self.assertEqual(by_gtin["0" + G_CORRECT]["survey_variant"],
                         sample_check.variant_key("Testjoghurt Natur 3,5 % Fett, 500 g"))
        self.assertIsNone(by_gtin["0" + G_CORRECT]["catalog_variant"])
        self.assertEqual(by_gtin["0" + G_CORRECT]["sources"], ["off py-etl4:off:off2:abc"])
        # The same report on both sides: every verified match kept, exit 0.
        code, compared, stderr = self.run_main("compare", "--before", str(out_path), "--after", str(out_path))
        self.assertEqual(code, 0, stderr)
        self.assertIn("COMPARE overall: kept 1 | improved 0 | worse 0 (without a reason 0) | new 0 | lost 0 | "
                      "unchanged 4", compared)

        self.assertEqual({g: (i["class"], i["reason"]) for g, i in by_gtin.items()}, {
            "0" + G_CORRECT: ("correct", "kcal_within_tolerance"),
            "0" + g_wrong: ("wrong", "kcal_out_of_tolerance"),
            "0" + g_ambiguous: ("ambiguous", "conflicted"),
            "0" + g_unknown: ("unknown", "no_match"),
            "0" + g_ml: ("wrong", "reference_unit_mismatch"),
        })
        self.assertEqual((by_gtin["0" + G_CORRECT]["retailer"], by_gtin["0" + G_CORRECT]["retailers"]),
                         ("REWE", ["REWE", "Lidl"]))
        # Every wrong match is listed by GTIN, with its food ID: none is only counted.
        self.assertEqual([(w["gtin"], w["food_ids"], w["catalog_kcal"]) for w in report["wrong"]],
                         [("0" + g_wrong, [b], 120), ("0" + g_ml, [e], 47)])
        self.assertIn(f"WRONG 0{g_wrong} (REWE / private_label)", stdout)
        self.assertIn(f"WRONG 0{g_ml} (Lidl / brand)", stdout)

        overall = report["overall"]
        self.assertEqual(overall["classes"], {"correct": 1, "ambiguous": 1, "unknown": 1, "wrong": 2})
        self.assertEqual((overall["gtins"], overall["correct_share_pct"]), (5, 20.0))
        self.assertEqual((overall["energy_comparable"], overall["energy_share_pct"]), (2, 50.0))
        # Name search only with a single barcode match: found at rank 2, two misses.
        self.assertEqual((by_gtin["0" + G_CORRECT]["name_search"], by_gtin["0" + G_CORRECT]["name_search_rank"]),
                         ("found", 2))
        self.assertEqual(by_gtin["0" + g_ambiguous]["name_search"], "not_applicable")
        self.assertEqual(by_gtin["0" + g_unknown]["name_search"], "not_applicable")
        self.assertEqual(overall["name_search"]["brand"], {"checked": 2, "found": 1, "found_share_pct": 50.0})
        self.assertEqual(overall["name_search"]["private_label"], {"checked": 1, "found": 0, "found_share_pct": 0.0})

        # Per retailer: a GTIN counts once, where it was first recorded.
        self.assertEqual(list(report["retailers"]), ["REWE", "Lidl"])
        self.assertEqual((report["retailers"]["REWE"]["gtins"], report["retailers"]["REWE"]["correct_share_pct"]),
                         (3, 33.3))
        self.assertEqual((report["retailers"]["Lidl"]["gtins"], report["retailers"]["Lidl"]["correct_share_pct"]),
                         (2, 0.0))

        # Duplicates in their own section; the conflicting one is never sent to the catalog.
        self.assertEqual(report["duplicates"], [
            {"gtin": "0" + G_CORRECT, "lines": [2, 3], "retailers": ["REWE", "Lidl"],
             "counted_in": {"retailer": "REWE", "product_type": "brand", "line": 2}, "conflict_fields": []},
            {"gtin": "0" + g_conflict, "lines": [8, 9], "retailers": ["REWE", "EDEKA"],
             "counted_in": {"retailer": "REWE", "product_type": "brand", "line": 8}, "conflict_fields": ["kcal"]},
        ])
        self.assertEqual((report["survey"]["unique_gtins"], report["survey"]["valid_rows"]), (6, 8))
        barcodes = [body["barcode"] for body in mock.posted("/v1/nutrition/foods/barcode")]
        self.assertEqual(sorted(barcodes), sorted([G_CORRECT, g_wrong, g_ambiguous, g_unknown, g_ml]))
        for body in mock.posted("/v1/nutrition/foods/search"):
            self.assertEqual((body["language"], body["market"], body["limit"]), ("de", "DE", 5))
        self.assertIn({"query": "Musterhof Testjoghurt Natur", "language": "de", "market": "DE", "limit": 5},
                      mock.posted("/v1/nutrition/foods/search"))

        # Coverage: the plan and the measurement side by side, in separate fields.
        cov = report["coverage"]
        self.assertEqual((cov["target"]["total"], cov["target"]["cells"]["REWE"]["brand"]), (300, 25))
        self.assertEqual(cov["measured"]["cells"]["REWE"], {"private_label": 1, "brand": 3})
        self.assertEqual(cov["measured"]["cells"]["Lidl"], {"private_label": 1, "brand": 1})
        self.assertEqual(cov["measured"]["cells"]["EDEKA"], {"private_label": 0, "brand": 0})
        self.assertFalse(cov["complete"])
        self.assertIn("COVERAGE REWE / brand: target 25 | measured 3 | short", stdout)

        # Accuracy targets are labelled as targets; this run misses all of them.
        self.assertEqual([(t["scope"], t["pass"]) for t in report["targets"]],
                         [("overall", False), ("REWE", False), ("Lidl", False), ("overall", False)])
        self.assertEqual(report["targets"][-1]["measured"], 2)
        self.assertIn("TARGET correct overall >= 95 % [overall]: measured 20.0 % -> FAIL", stdout)
        self.assertIn("TARGET silent wrong matches = 0 [overall]: measured 2 -> FAIL", stdout)

        # No search text, no token, no account in the report or on the console.
        raw = out_path.read_text(encoding="utf-8")
        for secret in ("Musterhof", "Testjoghurt", "Testquark", "Testkaese", TOKEN, "Bearer"):
            with self.subTest(secret=secret):
                self.assertNotIn(secret, raw)
                self.assertNotIn(secret, stdout)
                self.assertNotIn(secret, stderr)

    def test_leading_zero_gtin_is_sent_as_written(self):
        mock = self.mock()
        food = fid(1)
        mock.match(G_LEADING_ZERO, food)
        mock.details[food] = detail(food, 47, unit="ml")
        path = self.csv(row(G_LEADING_ZERO, "Kaufland", name="Testdrink", kcal="47", unit="ml"))
        out_path = self.dir / "r.local.json"
        code, _, stderr = self.run_main(str(path), "--api-url", mock.url, "--out", str(out_path))
        self.assertEqual(code, 0, stderr)
        self.assertEqual(mock.posted("/v1/nutrition/foods/barcode"), [{"barcode": G_LEADING_ZERO, "market": "DE"}])
        item = json.loads(out_path.read_text(encoding="utf-8"))["items"][0]
        self.assertEqual((item["gtin"], item["class"], item["retailer"]), ("00012345678905", "correct", "Kaufland"))

    def test_a_rejected_row_stops_the_run_before_any_request(self):
        mock = self.mock()
        path = self.csv(row(G_CORRECT), row(G_CORRECT, retailer="Netto"))
        code, _, stderr = self.run_main(str(path), "--api-url", mock.url, "--out", str(self.dir / "r.local.json"))
        self.assertEqual(code, 2)
        self.assertIn("REJECTED line 3: retailer_unknown", stderr)
        self.assertEqual(mock.requests, [])
        self.assertFalse((self.dir / "r.local.json").exists())

    def test_files_inside_a_git_repository_must_be_local(self):
        repo = self.dir / "repo"
        (repo / ".git").mkdir(parents=True)
        plain = repo / "survey.csv"
        plain.write_text(f"{HEADER}\n{row(G_CORRECT)}\n", encoding="utf-8")
        local = repo / "survey.local.csv"
        local.write_text(f"{HEADER}\n{row(G_CORRECT)}\n", encoding="utf-8")
        with patch.object(sample_check, "Api", side_effect=AssertionError("client built")):
            code, _, stderr = self.run_main(str(plain), "--dry-run")
            self.assertEqual(code, 2)
            self.assertIn("inside a git repository: name it *.local.csv", stderr)
            code, _, stderr = self.run_main(str(local), "--api-url", "https://api.example.test",
                                            "--out", str(repo / "report.json"))
            self.assertEqual(code, 2)
            self.assertIn("inside a git repository: name it *.local.json", stderr)
            self.assertFalse((repo / "report.json").exists())
        self.assertEqual(self.run_main(str(local), "--dry-run")[0], 0)
        # The shipped template sits in this repository and may be dry-run as it is, but never sent.
        self.assertEqual(self.run_main(str(ETL_DIR / "sample_check.template.csv"), "--dry-run")[0], 0)
        if sample_check.git_root(ETL_DIR) is None:
            self.skipTest("not a git checkout")
        code, _, stderr = self.run_main(str(ETL_DIR / "sample_check.template.csv"), "--api-url",
                                        "https://api.example.test", "--out", str(self.dir / "r.local.json"))
        self.assertEqual(code, 2)
        self.assertIn("name it *.local.csv", stderr)

    def test_dry_run_touches_no_network(self):
        path = self.csv(row(G_CORRECT), row(with_check("200000000002"), "Aldi Nord", "private_label"))
        with patch("socket.socket.connect", side_effect=AssertionError("network")), \
                patch("socket.create_connection", side_effect=AssertionError("network")), \
                patch.object(sample_check, "Api", side_effect=AssertionError("client built")):
            code, stdout, stderr = self.run_main(str(path), "--dry-run", "--api-url", "https://api.example.test",
                                                 env={})
        self.assertEqual(code, 0, stderr)
        self.assertIn("No request was sent", stdout)
        self.assertIn("COVERAGE Aldi Nord / private_label: target 25 | measured 1 | short", stdout)


class ClientTest(Base):
    def test_429_and_503_are_retried_honouring_retry_after(self):
        mock = self.mock()
        mock.script["/v1/nutrition/foods/barcode"] = [(429, {"Retry-After": "2"}), (503, {})]
        sleeps: list[float] = []
        api = Api(mock.url, TOKEN, min_interval=0, sleep=sleeps.append)
        out = api.barcode(G_CORRECT)
        self.assertEqual(out["matches"], [])
        self.assertEqual(sleeps, [2.0, 2.0])  # Retry-After 2, then the second backoff step without a header
        self.assertEqual(len(mock.posted("/v1/nutrition/foods/barcode")), 3)

    def test_retries_are_bounded(self):
        mock = self.mock()
        mock.script["/v1/nutrition/foods/barcode"] = [(429, {"Retry-After": "1"})] * 10
        sleeps: list[float] = []
        api = Api(mock.url, TOKEN, min_interval=0, sleep=sleeps.append)
        with self.assertRaises(ApiError) as ctx:
            api.barcode(G_CORRECT)
        self.assertIn("HTTP 429", str(ctx.exception))
        self.assertEqual((sleeps, len(mock.requests)), ([1.0, 1.0, 1.0], 4))

    def test_a_long_retry_after_is_not_waited_for(self):
        mock = self.mock()
        mock.script["/v1/nutrition/foods/barcode"] = [(503, {"Retry-After": "3600"})]
        sleeps: list[float] = []
        with self.assertRaisesRegex(ApiError, "above the 60 s bound"):
            Api(mock.url, TOKEN, min_interval=0, sleep=sleeps.append).barcode(G_CORRECT)
        self.assertEqual(sleeps, [])

    def test_redirects_are_refused(self):
        mock = self.mock()
        mock.script["/v1/nutrition/foods/barcode"] = [(302, {"Location": "/elsewhere"})]
        with self.assertRaisesRegex(ApiError, "HTTP 302"):
            Api(mock.url, TOKEN, min_interval=0, sleep=lambda s: None).barcode(G_CORRECT)
        self.assertEqual([p for _, p, _ in mock.requests], ["/v1/nutrition/foods/barcode"])

    def test_requests_are_paced(self):
        now = [100.0]
        sleeps: list[float] = []

        def sleep(seconds: float):
            sleeps.append(round(seconds, 6))
            now[0] += seconds

        api = Api("https://api.example.test", TOKEN, sleep=sleep, clock=lambda: now[0])
        for _ in range(3):
            api._pace()
        self.assertEqual(sleeps, [0.2, 0.2])

    def test_the_token_never_appears_in_errors_or_output(self):
        mock = self.mock(token="the-right-one")
        with self.assertRaises(ApiError) as ctx:
            Api(mock.url, TOKEN, min_interval=0, sleep=lambda s: None).barcode(G_CORRECT)
        text = "".join(traceback.format_exception(type(ctx.exception), ctx.exception, ctx.exception.__traceback__))
        self.assertIn("HTTP 401 (check RYFT_SAMPLE_TOKEN) code=unauthorized request_id=req-1", str(ctx.exception))
        self.assertNotIn(TOKEN, text)
        self.assertNotIn(TOKEN, repr(Api(mock.url, TOKEN)))

        path = self.csv(row(G_CORRECT))
        code, stdout, stderr = self.run_main(str(path), "--api-url", mock.url, "--out", str(self.dir / "r.local.json"))
        self.assertEqual(code, 3)
        self.assertIn("HTTP 401", stderr)
        self.assertNotIn(TOKEN, stdout + stderr)

        bad = TOKEN + "\nX-Injected: 1"
        code, stdout, stderr = self.run_main(str(path), "--api-url", mock.url, "--out", str(self.dir / "r.local.json"),
                                             env={"RYFT_SAMPLE_TOKEN": bad})
        self.assertEqual(code, 2)
        self.assertIn("whitespace or control characters", stderr)
        self.assertNotIn(TOKEN, stdout + stderr)

        code, _, stderr = self.run_main(str(path), "--api-url", mock.url, "--out", str(self.dir / "r.local.json"),
                                        env={})
        self.assertEqual(code, 2)
        self.assertIn("RYFT_SAMPLE_TOKEN is not set", stderr)

    def test_plain_http_to_another_host_is_refused_before_any_request(self):
        path = self.csv(row(G_CORRECT))
        with patch.object(sample_check, "Api", side_effect=AssertionError("client built")):
            code, _, stderr = self.run_main(str(path), "--api-url", "http://api.example.test", "--out",
                                            str(self.dir / "r.local.json"))
        self.assertEqual(code, 2)
        self.assertIn("must use https", stderr)


# --- compare: two v3 reports of one survey, before and after a catalog promote -----------------------------------

G1, G2, G3, G4, G5, G6 = ("0" + with_check(f"40000000000{n}") for n in range(1, 7))


def item(gtin: str, klass: str = "correct", food: int = 1, deviation=0.5, retailer: str = "REWE",
         kind: str = "brand", reason: str | None = None, survey_variant=None, catalog_variant=None) -> dict:
    """One report item as build_report writes it (v3)."""
    reasons = {"correct": "kcal_within_tolerance", "wrong": "kcal_out_of_tolerance", "unknown": "no_match",
               "ambiguous": "conflicted"}
    ids = {"unknown": [], "ambiguous": [fid(food), fid(food + 100)]}.get(klass, [fid(food)])
    comparable = klass in ("correct", "wrong") and deviation is not None
    return {"gtin": gtin, "retailer": retailer, "product_type": kind, "retailers": [retailer], "class": klass,
            "reason": reason or reasons[klass], "food_ids": ids, "label_kcal": 68,
            "catalog_kcal": 68 + deviation if comparable else None, "reference": "100 g",
            "name_search": "not_applicable", "name_search_rank": None,
            "kcal_deviation": deviation if comparable else None, "within_tolerance": klass == "correct" if comparable
            else None, "survey_variant": survey_variant, "catalog_variant": catalog_variant,
            "sources": ["off py-etl4:off:off2:abc"] if ids else []}


def report(*items: dict, label: str = "release-a", survey: str = "a" * 64, pct=5) -> dict:
    return {"schema": sample_check.SCHEMA, "generated_at": "2027-01-02T10:00:00Z", "market": "DE",
            "tolerance": {"pct": pct, "min_kcal": 2}, "survey": {"sha256": survey},
            "catalog": {"label": label, "dataset_versions": ["off py-etl4:off:off2:abc"]}, "items": list(items)}


class CompareTest(Base):
    def write(self, name: str, content) -> Path:
        path = self.dir / name
        path.write_text(content if isinstance(content, str) else json.dumps(content), encoding="utf-8")
        return path

    def compare(self, before: dict, after: dict, reasons: str | None = None) -> tuple[int, str, str]:
        argv = ["compare", "--before", str(self.write("before.local.json", before)),
                "--after", str(self.write("after.local.json", after))]
        if reasons is not None:
            argv += ["--reasons", str(self.write("reasons.local.csv", reasons))]
        return self.run_main(*argv)

    def test_worse_without_a_reason_fails(self):
        before = report(item(G1), item(G2))
        after = report(item(G1, "wrong", deviation=9), item(G2), label="release-b")
        code, out, err = self.compare(before, after)
        self.assertEqual(code, 1, err)
        self.assertIn(f"WORSE {G1} (REWE / brand): kcal_out_of_tolerance; before correct +0.5 kcal, after "
                      "wrong/kcal_out_of_tolerance +9 kcal; NO REASON RECORDED", out)
        self.assertIn("COMPARE REWE / brand: kept 1 | improved 0 | worse 1 (without a reason 1) | new 0 | lost 0 | "
                      "unchanged 0", out)
        self.assertIn("BEFORE catalog release-a (1 dataset versions)", out)
        self.assertIn("AFTER catalog release-b", out)
        self.assertTrue(out.rstrip().endswith("RESULT FAIL: 1 verified matches got worse without a recorded reason"))

    def test_worse_with_a_recorded_reason_passes(self):
        before = report(item(G1), item(G2))
        after = report(item(G1, "unknown"), item(G2, food=7))
        reasons = ("# why these may get worse\ngtin,reason\n"
                   f"{G1[1:]},\"withdrawn by the maker, no longer sold\"\n{G2},merged into the newer pack\n")
        code, out, err = self.compare(before, after, reasons)
        self.assertEqual(code, 0, err)
        self.assertIn(f"WORSE {G1} (REWE / brand): match_lost; before correct +0.5 kcal, after unknown/no_match n/a; "
                      "reason recorded: withdrawn by the maker, no longer sold", out)
        self.assertIn(f"WORSE {G2} (REWE / brand): food_changed;", out)
        self.assertIn("RESULT PASS: 0 verified matches", out)

    def test_improved_new_lost_and_unchanged_are_counted(self):
        before = report(item(G1), item(G2, "unknown"), item(G3, retailer="Lidl", kind="private_label"),
                        item(G5, "wrong", deviation=20))
        after = report(item(G1, deviation=1.5), item(G2), item(G4, retailer="Lidl", kind="private_label"),
                       item(G5, "ambiguous"))
        result = sample_check.compare(before, after, {G6: "not needed"})
        self.assertEqual({e["gtin"]: e["verdict"] for e in result["entries"]},
                         {G1: "kept", G2: "improved", G3: "lost", G4: "new", G5: "unchanged"})
        self.assertEqual([e["gtin"] for e in result["entries"]], sorted([G1, G2, G3, G4, G5]))
        cells = {(c["retailer"], c["product_type"]): c for c in result["cells"]}
        self.assertEqual(len(cells), len(RETAILERS) * len(PRODUCT_TYPES))
        self.assertEqual(cells[("REWE", "brand")], {"retailer": "REWE", "product_type": "brand", "kept": 1,
                                                    "improved": 1, "worse": 0, "new": 0, "lost": 0,
                                                    "unchanged": 1, "worse_without_reason": 0})
        self.assertEqual((cells[("Lidl", "private_label")]["new"], cells[("Lidl", "private_label")]["lost"]),
                         (1, 1))
        self.assertEqual(result["overall"]["kept"], 1)
        self.assertEqual(result["unused_reasons"], [G6])
        self.assertTrue(result["same_survey"])
        lines = sample_check.compare_lines(result)
        self.assertIn(f"LOST {G3} (Lidl / private_label): verified before, not in the after report", lines)
        self.assertIn(f"NOTE a reason is recorded for {G6}, which did not get worse", lines)
        self.assertEqual(lines[-1], "RESULT PASS: 0 verified matches got worse without a recorded reason")

    def test_what_counts_as_worse(self):
        old = item(G1, survey_variant="fat_3.5")
        cases = {
            "unknown": (item(G1, "unknown"), ["match_lost"]),
            "ambiguous": (item(G1, "ambiguous"), ["now_ambiguous"]),
            "kcal": (item(G1, "wrong", deviation=-12), ["kcal_out_of_tolerance"]),
            "unit": (item(G1, "wrong", deviation=None, reason="reference_unit_mismatch"), ["reference_mismatch"]),
            "energy": (item(G1, "wrong", deviation=None, reason="no_energy"), ["no_energy"]),
            "food": (item(G1, food=2), ["food_changed"]),
            "food and kcal": (item(G1, "wrong", food=2, deviation=30), ["kcal_out_of_tolerance", "food_changed"]),
            "variant": (item(G1, survey_variant="fat_3.5", catalog_variant="fat_1.5"), ["variant_mismatch"]),
            "variant served, equal": (item(G1, survey_variant="fat_3.5", catalog_variant="fat_3.5"), []),
            "deviation grows within tolerance": (item(G1, deviation=3.3), []),
        }
        for name, (new, expected) in cases.items():
            with self.subTest(name):
                self.assertEqual(sample_check.worse_problems(old, new), expected)
        # A mismatch the verified match already had is not new.
        same = item(G1, survey_variant="fat_3.5", catalog_variant="fat_1.5")
        self.assertEqual(sample_check.worse_problems(same, same), [])

    def test_schema_mismatch_is_refused(self):
        v2 = dict(report(item(G1)), schema="ryft.sample_check.v2")
        code, out, err = self.compare(v2, report(item(G1)))
        self.assertEqual((code, out), (2, ""))
        self.assertIn("--before: schema ryft.sample_check.v2; compare reads ryft.sample_check.v3 only", err)
        for broken, message in (({"schema": sample_check.SCHEMA}, "lacks items"),
                                (report(item(G1), item(G1)), f"GTIN {G1} appears twice"),
                                (report(dict(item(G1), gtin="123")), "without a GTIN-14"),
                                (report(dict(item(G1), **{"class": "maybe"})), "no known class")):
            with self.subTest(message):
                code, _, err = self.compare(report(item(G1)), broken)
                self.assertEqual(code, 2)
                self.assertIn(message, err)
        code, _, err = self.run_main("compare", "--before", str(self.write("x.local.json", "{not json")),
                                     "--after", str(self.write("y.local.json", report())))
        self.assertEqual(code, 2)
        self.assertIn("is not a JSON report", err)

    def test_reports_that_cannot_be_compared(self):
        code, _, err = self.compare(report(item(G1)), report(item(G1), pct=10))
        self.assertEqual(code, 2)
        self.assertIn("different kcal tolerances", err)
        code, _, err = self.compare(report(item(G1)), dict(report(item(G1)), market="AT"))
        self.assertEqual(code, 2)
        self.assertIn("different markets", err)

    def test_reasons_file_is_validated(self):
        before, after = report(item(G1)), report(item(G1, "unknown"))
        for content, message in ((f"{G1}\n", "two fields expected"),
                                 ("4000000000000,typo\n", "gtin_check_digit"),
                                 (f"{G1},\n", "reason_missing"),
                                 (f"{G1},{'x' * 301}\n", "longer than 300"),
                                 (f"{G1},one\n{G1[1:]},two\n", "has a reason already")):
            with self.subTest(message):
                code, _, err = self.compare(before, after, content)
                self.assertEqual(code, 2)
                self.assertIn(message, err)

    def test_the_output_is_deterministic_and_warns_about_another_survey(self):
        items = [item(G3), item(G1, "unknown"), item(G2, retailer="EDEKA")]
        before = report(*items)
        after = report(item(G2, retailer="EDEKA"), item(G1), item(G3, "wrong", deviation=8), survey="b" * 64)
        first = self.compare(before, after)
        second = self.compare(report(*reversed(items)), dict(after, items=list(reversed(after["items"]))))
        self.assertEqual(first, second)
        self.assertEqual(first[0], 1)
        self.assertIn("WARN the reports come from different survey files", first[1])
        self.assertLess(first[1].index("COMPARE REWE / private_label"), first[1].index("COMPARE EDEKA / brand"))


if __name__ == "__main__":
    unittest.main()
