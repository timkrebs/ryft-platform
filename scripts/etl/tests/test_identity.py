"""Stable identities: the same source gives the same food, source and barcode keys on every run, and the same GTIN
from two products is two foods (the merge flags them `conflict`). Standard library only; the PostgreSQL side of
the same claims is in test_market.py."""

import unittest
import uuid

from identity import IMPORT_NAMESPACE, barcode_keys, food_uuid
from test_quality import ean, off_row
from transform import off_food


def run_keys(rows, version):
    """What one run over `rows` would write as keys: food ID (= source ID) and the barcode rows."""
    foods = [off_food(row, version) for row in rows]
    return ([food_uuid(food.provider, food.external_id) for food in foods],
            [key for food in foods for key in barcode_keys(food.provider, food.external_id, food.gtin, food.markets)])


class StableIdTests(unittest.TestCase):
    ROWS = [off_row("Haferflocken", code=ean("400000000010")),
            off_row("Joghurt", code="012345678905", countries=("en:germany", "en:austria")),
            off_row("Joghurt", code="0012345678905")]

    def test_two_runs_over_the_same_fixture_give_the_same_ids(self):
        first = run_keys(self.ROWS, "py-etl4:off:off2:" + "a" * 40)
        second = run_keys([dict(row) for row in self.ROWS], "py-etl4:off:off2:" + "a" * 40)
        self.assertEqual(first, second)
        # A new revision of unchanged content keeps every key: the version is not part of an identity.
        self.assertEqual(run_keys(self.ROWS, "py-etl4:off:off2:" + "b" * 40), first)

    def test_the_ids_are_the_documented_uuid5(self):
        self.assertEqual(food_uuid("off", "012345678905"), uuid.uuid5(IMPORT_NAMESPACE, "off:012345678905"))
        self.assertEqual(IMPORT_NAMESPACE, uuid.UUID("a7e40c6e-bfb4-47eb-ad64-aea61136db20"))  # Go's importedFoodNamespace

    def test_same_gtin_from_two_codes_is_two_foods_never_one(self):
        ids, barcodes = run_keys(self.ROWS[1:], "v")
        self.assertEqual(len(set(ids)), 2)
        self.assertEqual({gtin for _, _, gtin, _ in barcodes}, {"00012345678905"})
        self.assertEqual(sorted((original, market) for _, original, _, market in barcodes),
                         [("0012345678905", "DE"), ("012345678905", "AT"), ("012345678905", "DE")])

    def test_providers_never_share_an_id(self):
        self.assertNotEqual(food_uuid("off", "4006381333931"), food_uuid("bls", "4006381333931"))
        self.assertNotEqual(food_uuid("off", "4006381333931"), food_uuid("usda", "4006381333931"))

    def test_no_gtin_no_barcode_row(self):
        self.assertEqual(barcode_keys("bls", "M111300", None, ["DE"]), [])


if __name__ == "__main__":
    unittest.main()
