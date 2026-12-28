"""BLS pre-check (D474): the committed extract is the one its manifest describes, and the transform's counts over it are
7,140 processed, 7,104 accepted, 20 skipped (the curated twins of USDA staples) and 16 rejected, by reason. Standard
library only: CI runs it with every ETL test, and so does a laptop without the requirements."""

import csv
import hashlib
import json
import unittest
from collections import Counter

from transform import (BLS_CSV_PATH, BLS_TRANSFORM_VERSION, STAPLES, REVIEW_REASONS, Reject, Skip, bls_row_food,
                       load_curation, verify_bls_extract)

MANIFEST_PATH = BLS_CSV_PATH.with_suffix(".manifest.json")
SOURCE_SHA256 = "524bbefe25b691f5cb3de7a9f3e27fa2967aebfeabf217d99414ba7806e78c60"  # BLS_4_0_Daten_2025_DE.xlsx
CSV_SHA256 = "6c1dc665f0542ed82f785747bff5ef5fe89c195dcd875fdede616d1278045ba9"


@unittest.skipUnless(BLS_CSV_PATH.is_file(), "the BLS extract is not committed in this checkout")
class BlsPrecheckTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.manifest = json.loads(MANIFEST_PATH.read_text(encoding="utf-8"))
        curation = load_curation()
        cls.counts, cls.reasons, cls.skipped, cls.review = Counter(), Counter(), set(), Counter()
        with BLS_CSV_PATH.open(encoding="utf-8", newline="") as stream:
            for row in csv.DictReader(stream):
                cls.counts["processed"] += 1
                try:
                    bls_row_food(row, "precheck", curation)
                except Skip:
                    cls.counts["skipped"] += 1
                    cls.skipped.add(row["bls_code"])
                except Reject as rejected:
                    cls.counts["rejected"] += 1
                    cls.reasons[rejected.reason] += 1
                    if rejected.fields is not None:
                        cls.review[rejected.reason] += 1
                else:
                    cls.counts["accepted"] += 1
        cls.twins = set(curation.twins)

    def test_the_extract_is_the_pinned_one(self):
        verify_bls_extract(BLS_CSV_PATH)  # the CSV matches the manifest's csv_sha256
        self.assertEqual(hashlib.sha256(BLS_CSV_PATH.read_bytes()).hexdigest(), CSV_SHA256)
        self.assertEqual(self.manifest["csv_sha256"], CSV_SHA256)
        self.assertEqual(self.manifest["source"]["sha256"], SOURCE_SHA256)
        self.assertEqual(self.manifest["converter_version"], 2)
        self.assertEqual(BLS_TRANSFORM_VERSION, "bls2")
        self.assertEqual(STAPLES["version"], 3)

    def test_the_counts(self):
        self.assertEqual(dict(self.counts), {"processed": 7140, "accepted": 7104, "skipped": 20, "rejected": 16})
        self.assertEqual(self.counts["processed"],
                         self.counts["accepted"] + self.counts["skipped"] + self.counts["rejected"])
        self.assertEqual(dict(self.reasons),
                         {"atwater_deviation": 12, "missing_or_invalid_macro": 3, "macro_mass_exceeds_105_g": 1})

    def test_the_20_are_the_curated_twins(self):
        """7,140 - 7,104 = 36 = 20 skipped + 16 rejected. The 20 are not rejections: each is a curated twin of a USDA
        staple (bls_curation.v1.json), and the staple serves it."""
        self.assertEqual(len(self.skipped), 20)
        self.assertEqual(self.skipped, self.twins)

    def test_the_review_queue_gets_the_contradictory_rejections(self):
        """12 Atwater deviations and the one mass over 105 g are contradictions (review queue); the 3 rows without a
        fat value are incomplete and only counted."""
        self.assertEqual(dict(self.review), {"atwater_deviation": 12, "macro_mass_exceeds_105_g": 1})
        self.assertTrue(set(self.review) <= REVIEW_REASONS)


if __name__ == "__main__":
    unittest.main()
