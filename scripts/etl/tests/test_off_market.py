"""The market selection and the dry run's split of accepted rows (off_market.py). Standard library only."""

import unittest

from off_market import MARKET_TAGS, MARKETS, AcceptedSplit, fold, market_tag
from test_quality import ean, off_row
from transform import OFF_MARKETS, off_food


class MarketTagTests(unittest.TestCase):
    def test_a_market_is_a_country_tag_never_a_prefix(self):
        self.assertEqual(market_tag("DE"), "en:germany")
        self.assertEqual({MARKETS[market]: market for market in MARKETS}, MARKET_TAGS)
        self.assertEqual(OFF_MARKETS, MARKET_TAGS)  # the import and the report select the same tags
        for market in ("FR", "de", "", None):
            with self.subTest(market=market), self.assertRaises(ValueError):
                market_tag(market)


class AcceptedSplitTests(unittest.TestCase):
    def split(self, *rows):
        split = AcceptedSplit()
        for row in rows:
            split.add(row, off_food(row, "v"))
        return split.summary()["accepted_split"]

    def test_private_labels_brands_no_brand_and_drinks(self):
        milk = off_row("Vollmilch 3,5 % Fett", code=ean("400000000102"), brands="Milbona, Lidl", per="100ml", unit="l",
                       tags=("en:dairies", "en:milks"),
                       nutriments={"energy-kcal": 64, "proteins": 3.3, "carbohydrates": 4.8, "fat": 3.5})
        oat = off_row("Haferdrink", code=ean("400000000103"), brands="Oatly", per="100ml", unit="l",
                      tags=("en:plant-based-milk-alternatives",),
                      nutriments={"energy-kcal": 46, "proteins": 1.0, "carbohydrates": 6.6, "fat": 1.5})
        split = self.split(milk, oat,
                           off_row("Haferflocken", code=ean("400000000104"), brands="Gut & Günstig"),
                           off_row("Linsen", code=ean("400000000105"), brands=None),
                           off_row("Nudeln", code=ean("400000000106"), brands="Barilla"))
        self.assertEqual(split, {"heuristic": True, "private_label": 2, "brand": 2, "no_brand": 1, "drinks": 2,
                                 "by_private_label": {fold("Gut & Günstig"): 1, fold("Milbona"): 1}})

    def test_a_private_label_anywhere_in_brands_counts_once_not_as_a_brand(self):
        split = self.split(off_row("Joghurt", code=ean("400000000107"), brands="Müller, Milbona"))
        self.assertEqual((split["private_label"], split["brand"]), (1, 0))

    def test_empty(self):
        self.assertEqual(AcceptedSplit().summary(), {"accepted_split": {
            "heuristic": True, "private_label": 0, "brand": 0, "no_brand": 0, "drinks": 0, "by_private_label": {}}})


if __name__ == "__main__":
    unittest.main()
