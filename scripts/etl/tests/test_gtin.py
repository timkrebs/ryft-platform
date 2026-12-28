"""GTIN-8/12/13/14 as text, the same rules as Go's nutrition.CheckGTIN: both read tests/gtin_cases.json.
Standard library only."""

import json
import unittest
from pathlib import Path

from transform import gtin, gtin_check

CASES = json.loads((Path(__file__).with_name("gtin_cases.json")).read_text(encoding="utf-8"))["cases"]
REASONS = {"ok", "non_digit", "length", "all_zeros", "check_digit"}


class SharedGtinTableTests(unittest.TestCase):
    def test_every_case_matches_the_table(self):
        for case in CASES:
            with self.subTest(input=case["input"], note=case["note"]):
                self.assertEqual(case["valid"], case["gtin14"] is not None)
                self.assertEqual(case["valid"], case["reason"] == "ok")
                self.assertEqual(gtin_check(case["input"]), (case["gtin14"], case["reason"]))
                self.assertEqual(gtin(case["input"]), case["gtin14"])

    def test_the_table_covers_every_rule(self):
        self.assertEqual({case["reason"] for case in CASES}, REASONS)
        notes = " ".join(case["note"] for case in CASES)
        for kind in ("GTIN-8", "UPC-12", "EAN-13", "GTIN-14", "leading zero", "wrong check digit", "all zeros",
                     "space", "tab", "letter"):
            self.assertIn(kind, notes)

    def test_leading_zeros_are_kept_and_padded_to_14(self):
        for case in CASES:
            if case["valid"]:
                with self.subTest(input=case["input"]):
                    self.assertEqual(len(case["gtin14"]), 14)
                    self.assertTrue(case["gtin14"].endswith(case["input"]))

    def test_one_gtin_from_three_codes(self):
        codes = ("012345678905", "0012345678905", "00012345678905")
        self.assertEqual({gtin(code) for code in codes}, {"00012345678905"})

    def test_not_a_string_is_no_gtin(self):
        for value in (None, 4006381333931, b"4006381333931"):
            with self.subTest(value=value):
                self.assertEqual(gtin_check(value), (None, "non_digit"))


if __name__ == "__main__":
    unittest.main()
