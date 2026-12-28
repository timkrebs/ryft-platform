"""The offline survey check (sample_check.py) against a local HTTP mock of the three catalog routes.

All GTINs, names and values here are invented. The `20` prefix is GS1's in-store range, never a national product.
"""

from __future__ import annotations

import io
import json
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

import sample_check
from sample_check import (Api, ApiError, Result, SurveyError, dedupe, energy_check, normalize_gtin, read_survey,
                          targets, validate_api_url, within_tolerance)

TODAY = date(2026, 12, 28)
# Built at runtime from harmless words so no secret scanner reads it as a credential.
TOKEN = "-".join(("tok", "fixture", "do", "not", "print"))
HEADER = "gtin,chain,survey_date,product_name,brand,variant,kcal,reference_amount,reference_unit"
ETL_DIR = Path(__file__).resolve().parent.parent


def with_check(body: str) -> str:
    """Appends the GS1 check digit (weights 3, 1, 3, ... from the right of the body)."""
    total = sum(int(d) * (3 if i % 2 == 0 else 1) for i, d in enumerate(reversed(body)))
    return body + str((10 - total % 10) % 10)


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

    def test_normalize(self):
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


class SurveyTest(Base):
    def test_rows_are_rejected_with_a_reason(self):
        path = self.csv(
            f"{G_LEADING_ZERO},rewe,2026-12-20,Testmilch,Musterhof,\"1,5 % Fett, 1 l\",47,100,ml",  # line 2: valid
            "2000000000016,Rewe,2026-12-20,X,Y,,47,100,g",  # bad check digit
            f"{G_CORRECT},Rewe,2026-12-20,X,Y,,abc,100,g",
            f"{G_CORRECT},Rewe,2026-12-20,X,Y,,47,250,g",
            f"{G_CORRECT},Rewe,2026-12-20,X,Y,,47,100,l",
            f"{G_CORRECT},Rewe,20.12.2026,X,Y,,47,100,g",
            f"{G_CORRECT},Rewe,2026-12-29,X,Y,,47,100,g",  # after today
            f"{G_CORRECT},Rewe,2026-12-20,,Y,,47,100,g",
            f"{G_CORRECT},Rewe,2026-12-20,X,Y,47,100,g",  # a column short
            f"{G_CORRECT},,2026-12-20,X,Y,,47,100,g",
            f"{G_CORRECT},Rewe,2026-12-20,{'N' * 95},Marke,,47,100,g",  # the search text would pass 100 chars
            f"{G_CORRECT},Rewe,2026-12-20,X,Y,,901,100,g",
            "",
            "# a comment line",
            f"{G_CORRECT},Rewe,2026-12-20,X,Y,,\"52,5\",100,g",  # valid, decimal comma
        )
        survey = read_survey(path, today=TODAY)
        self.assertEqual(survey.rejected, [
            {"line": 3, "reason": "gtin_check_digit"},
            {"line": 4, "reason": "kcal_invalid"},
            {"line": 5, "reason": "reference_amount_not_100"},
            {"line": 6, "reason": "reference_unit_invalid"},
            {"line": 7, "reason": "survey_date_invalid"},
            {"line": 8, "reason": "survey_date_invalid"},
            {"line": 9, "reason": "product_name_missing"},
            {"line": 10, "reason": "column_count"},
            {"line": 11, "reason": "chain_missing"},
            {"line": 12, "reason": "search_text_too_long"},
            {"line": 13, "reason": "kcal_invalid"},
        ])
        self.assertEqual(len(survey.rows), 2)
        first, last = survey.rows
        self.assertEqual((first.gtin, first.gtin14, first.chain), (G_LEADING_ZERO, "00012345678905", "Rewe"))
        self.assertEqual((first.variant, first.kcal, first.reference_unit), ("1,5 % Fett, 1 l", Decimal(47), "ml"))
        self.assertEqual((last.line, last.kcal), (16, Decimal("52.5")))

    def test_header_must_be_exact(self):
        path = self.dir / "bad.local.csv"
        path.write_text("gtin,chain,date\n", encoding="utf-8")
        with self.assertRaises(SurveyError):
            read_survey(path, today=TODAY)

    def test_semicolon_delimiter(self):
        path = self.dir / "semi.local.csv"
        path.write_text(HEADER.replace(",", ";") + f"\n{G_CORRECT};Lidl;2026-12-20;X;;;35,5;100;g\n",
                        encoding="utf-8")
        survey = read_survey(path, ";", today=TODAY)
        self.assertEqual((survey.rejected, survey.rows[0].kcal, survey.rows[0].staple), ([], Decimal("35.5"), True))

    def test_template_has_only_examples_in_comments(self):
        survey = read_survey(ETL_DIR / "sample_check.template.csv", today=TODAY)
        self.assertEqual((survey.lines, survey.rows, survey.rejected), (0, [], []))

    def test_dedupe_and_survey_conflict(self):
        g2 = with_check("200000000002")
        path = self.csv(
            f"{G_CORRECT},Rewe,2026-12-20,X,Y,500 g,68,100,g",
            f"{G_CORRECT},REWE,2026-12-21,X,Y,500  G,68.0,100,g",  # the same pack again: no conflict
            f"{G_CORRECT},Lidl,2026-12-21,X,Y,500 g,68,100,g",
            f"{g2},Rewe,2026-12-20,X,Y,500 g,100,100,g",
            f"{g2},Edeka,2026-12-20,X,Y,1 kg,110,100,g",
        )
        items = dedupe(read_survey(path, today=TODAY).rows)
        self.assertEqual([(i.row.gtin14, i.chains, i.conflict_fields) for i in items], [
            ("0" + G_CORRECT, ["Rewe", "Lidl"], []),
            ("0" + g2, ["Rewe", "Edeka"], ["kcal", "variant"]),
        ])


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

    def test_targets_are_met_at_the_boundary(self):
        results = [Result(f"{n:014d}", ["Rewe"], False, "correct", "", [fid(n)], Decimal(1), "g") for n in range(19)]
        results.append(Result("0" * 13 + "9", ["Rewe"], False, "unknown", "no_match", [], Decimal(1), "g"))
        got = targets(results, ["Rewe"])
        self.assertEqual([(t["scope"], t["pass"]) for t in got], [("overall", True), ("Rewe", True), ("overall", True)])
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
    """A full run over each class, dedupe, a survey conflict and two chains."""

    def test_classes_per_chain_and_report(self):
        g_wrong, g_ambiguous, g_unknown, g_ml, g_staple, g_conflict = (
            with_check(f"20000000001{n}") for n in range(6))
        mock = self.mock()
        a, b, c1, c2, e, other, generic = fid(0xA), fid(0xB), fid(0xC1), fid(0xC2), fid(0xE), fid(0xF), fid(0x5)
        mock.match(G_CORRECT, a)
        mock.match(g_wrong, b)
        mock.match(g_ambiguous, c1, c2)
        mock.match(g_ml, e)
        mock.details.update({a: detail(a, 68.4), b: detail(b, 120), e: detail(e, 47, unit="g"),
                             other: detail(other, 68), generic: detail(generic, 34, food_type="generic")})
        mock.searches["Musterhof Testjoghurt Natur"] = [summary(other), summary(a)]
        mock.searches["Brokkolitest lose"] = [summary(other), summary(generic, "generic")]
        path = self.csv(
            f"{G_CORRECT},Rewe,2026-12-20,Testjoghurt Natur,Musterhof,\"3,5 % Fett, 500 g\",68,100,g",
            f"{G_CORRECT},LIDL,2026-12-21,Testjoghurt Natur,Musterhof,\"3,5 % Fett, 500 g\",68,100,g",
            f"{g_wrong},Rewe,2026-12-20,Testquark,Musterhof,250 g,68,100,g",
            f"{g_ambiguous},Rewe,2026-12-20,Testsaft,Musterhof,1 l,45,100,ml",
            f"{g_unknown},Lidl,2026-12-21,Testriegel,Musterhof,40 g,450,100,g",
            f"{g_ml},Lidl,2026-12-21,Testmilch,Musterhof,1 l,47,100,ml",
            f"{g_staple},Rewe,2026-12-20,Brokkolitest lose,,,35,100,g",
            f"{g_conflict},Rewe,2026-12-20,Testkaese,Musterhof,200 g,350,100,g",
            f"{g_conflict},Edeka,2026-12-22,Testkaese,Musterhof,200 g,380,100,g",
        )
        out_path = self.dir / "report.local.json"
        code, stdout, stderr = self.run_main(str(path), "--api-url", mock.url, "--out", str(out_path))
        self.assertEqual(code, 0, stderr)
        report = json.loads(out_path.read_text(encoding="utf-8"))
        by_gtin = {item["gtin"]: item for item in report["items"]}

        self.assertEqual({g: (i["class"], i["reason"]) for g, i in by_gtin.items()}, {
            "0" + G_CORRECT: ("correct", "kcal_within_tolerance"),
            "0" + g_wrong: ("wrong", "kcal_out_of_tolerance"),
            "0" + g_ambiguous: ("ambiguous", "conflicted"),
            "0" + g_unknown: ("unknown", "no_match"),
            "0" + g_ml: ("wrong", "reference_unit_mismatch"),
            "0" + g_staple: ("unknown", "no_match"),
        })
        # Every wrong match is listed by GTIN, with its food ID: none is only counted.
        self.assertEqual([(w["gtin"], w["food_ids"], w["catalog_kcal"]) for w in report["wrong"]],
                         [("0" + g_wrong, [b], 120), ("0" + g_ml, [e], 47)])
        self.assertIn(f"WRONG 0{g_wrong}", stdout)
        self.assertIn(f"WRONG 0{g_ml}", stdout)

        overall = report["overall"]
        self.assertEqual(overall["classes"], {"correct": 1, "ambiguous": 1, "unknown": 2, "wrong": 2})
        self.assertEqual((overall["gtins"], overall["correct_share_pct"]), (6, 16.7))
        self.assertEqual((overall["energy_comparable"], overall["energy_share_pct"]), (2, 50.0))
        # Name search: the correct one at rank 2, the staple through a generic food, two branded misses.
        self.assertEqual((by_gtin["0" + G_CORRECT]["name_search"], by_gtin["0" + G_CORRECT]["name_search_rank"]),
                         ("found", 2))
        self.assertEqual((by_gtin["0" + g_staple]["name_search"], by_gtin["0" + g_staple]["name_search_rank"]),
                         ("found", 2))
        self.assertEqual(by_gtin["0" + g_ambiguous]["name_search"], "not_applicable")
        self.assertEqual(overall["name_search"]["branded"], {"checked": 3, "found": 1, "found_share_pct": 33.3})
        self.assertEqual(overall["name_search"]["staples"], {"checked": 1, "found": 1, "found_share_pct": 100.0})

        # Per chain: a GTIN counts once per chain it was surveyed in; the conflict-only chain has no numbers.
        self.assertEqual(sorted(report["chains"]), ["Lidl", "Rewe"])
        self.assertEqual((report["chains"]["Rewe"]["gtins"], report["chains"]["Rewe"]["correct_share_pct"]), (4, 25.0))
        self.assertEqual((report["chains"]["Lidl"]["gtins"], report["chains"]["Lidl"]["correct_share_pct"]), (3, 33.3))
        self.assertEqual(report["survey"]["conflicts"],
                         [{"gtin": "0" + g_conflict, "chains": ["Rewe", "Edeka"], "fields": ["kcal"]}])
        self.assertEqual((report["survey"]["unique_gtins"], report["survey"]["valid_rows"]), (7, 9))
        # The survey conflict is never sent to the catalog; every other GTIN once.
        barcodes = [body["barcode"] for body in mock.posted("/v1/nutrition/foods/barcode")]
        self.assertEqual(sorted(barcodes), sorted([G_CORRECT, g_wrong, g_ambiguous, g_unknown, g_ml, g_staple]))
        for body in mock.posted("/v1/nutrition/foods/search"):
            self.assertEqual((body["language"], body["market"], body["limit"]), ("de", "DE", 5))
        self.assertIn({"query": "Musterhof Testjoghurt Natur", "language": "de", "market": "DE", "limit": 5},
                      mock.posted("/v1/nutrition/foods/search"))

        # Targets are labelled as targets; this run misses all three.
        self.assertEqual([(t["scope"], t["pass"]) for t in report["targets"]],
                         [("overall", False), ("Lidl", False), ("Rewe", False), ("overall", False)])
        self.assertEqual(report["targets"][-1]["measured"], 2)
        self.assertIn("TARGET correct overall >= 95 % [overall]: measured 16.7 % -> FAIL", stdout)
        self.assertIn("TARGET silent wrong matches = 0 [overall]: measured 2 -> FAIL", stdout)

        # No search text, no token, no account in the report or on the console.
        raw = out_path.read_text(encoding="utf-8")
        for secret in ("Musterhof", "Testjoghurt", "Brokkolitest", "Testkaese", TOKEN, "Bearer"):
            with self.subTest(secret=secret):
                self.assertNotIn(secret, raw)
                self.assertNotIn(secret, stdout)
                self.assertNotIn(secret, stderr)

    def test_leading_zero_gtin_is_sent_as_written(self):
        mock = self.mock()
        food = fid(1)
        mock.match(G_LEADING_ZERO, food)
        mock.details[food] = detail(food, 47, unit="ml")
        path = self.csv(f"{G_LEADING_ZERO},dm,2026-12-20,Testdrink,Musterhof,,47,100,ml")
        out_path = self.dir / "r.local.json"
        code, _, stderr = self.run_main(str(path), "--api-url", mock.url, "--out", str(out_path))
        self.assertEqual(code, 0, stderr)
        self.assertEqual(mock.posted("/v1/nutrition/foods/barcode"), [{"barcode": G_LEADING_ZERO, "market": "DE"}])
        item = json.loads(out_path.read_text(encoding="utf-8"))["items"][0]
        self.assertEqual((item["gtin"], item["class"], item["chains"]), ("00012345678905", "correct", ["dm"]))

    def test_a_rejected_row_stops_the_run_before_any_request(self):
        mock = self.mock()
        path = self.csv(f"{G_CORRECT},Rewe,2026-12-20,X,Y,,68,100,g", "2000000000016,Rewe,2026-12-20,X,Y,,68,100,g")
        code, _, stderr = self.run_main(str(path), "--api-url", mock.url, "--out", str(self.dir / "r.local.json"))
        self.assertEqual(code, 2)
        self.assertIn("REJECTED line 3: gtin_check_digit", stderr)
        self.assertEqual(mock.requests, [])
        self.assertFalse((self.dir / "r.local.json").exists())

    def test_files_inside_a_git_repository_must_be_local(self):
        repo = self.dir / "repo"
        (repo / ".git").mkdir(parents=True)
        row = f"{G_CORRECT},Rewe,2026-12-20,X,Y,,68,100,g"
        plain = repo / "survey.csv"
        plain.write_text(f"{HEADER}\n{row}\n", encoding="utf-8")
        local = repo / "survey.local.csv"
        local.write_text(f"{HEADER}\n{row}\n", encoding="utf-8")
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
        path = self.csv(f"{G_CORRECT},Rewe,2026-12-20,X,Y,,68,100,g", f"{G_CORRECT},Kiosk,2026-12-20,X,Y,,68,100,g")
        with patch("socket.socket.connect", side_effect=AssertionError("network")), \
                patch("socket.create_connection", side_effect=AssertionError("network")), \
                patch.object(sample_check, "Api", side_effect=AssertionError("client built")):
            code, stdout, stderr = self.run_main(str(path), "--dry-run", "--api-url", "https://api.example.test",
                                                 env={})
        self.assertEqual(code, 0, stderr)
        self.assertIn("No request was sent", stdout)
        self.assertIn("Chains not in the known list (check the spelling): Kiosk", stdout)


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

        path = self.csv(f"{G_CORRECT},Rewe,2026-12-20,X,Y,,68,100,g")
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
        path = self.csv(f"{G_CORRECT},Rewe,2026-12-20,X,Y,,68,100,g")
        with patch.object(sample_check, "Api", side_effect=AssertionError("client built")):
            code, _, stderr = self.run_main(str(path), "--api-url", "http://api.example.test", "--out",
                                            str(self.dir / "r.local.json"))
        self.assertEqual(code, 2)
        self.assertIn("must use https", stderr)


if __name__ == "__main__":
    unittest.main()
