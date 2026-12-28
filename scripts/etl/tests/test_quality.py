"""The OFF import's quality rules (D474): what a product is, its basis (g or ml), forms kept apart, unknown nutrients
absent, g/ml only with evidence, contradictions to the review queue. Standard library only."""

import re
import unittest
from pathlib import Path

from identity import food_uuid
from transform import (MODIFICATIONS, REVIEW_REASONS, Reject, bls_row_food, evidenced_density, load_curation,
                       modifications, name_form, off_food, off_package)

MIGRATION = Path(__file__).resolve().parents[3] / "backend/internal/db/migrations/0129_catalog_identity_review_retirement.sql"
BASE = {"energy-kcal": 170.0, "proteins": 10.0, "carbohydrates": 10.0, "fat": 10.0}
REVIEW_FIELDS = {"name", "brand", "nutrition_data_per", "product_quantity_unit", "nutriments_100g"}


def check_digit(body: str) -> str:
    total = sum(int(n) * (3 if pos % 2 == 0 else 1) for pos, n in enumerate(reversed(body)))
    return str((10 - total % 10) % 10)


def ean(body: str) -> str:
    return body + check_digit(body)


def off_row(name="Testprodukt", *, code=None, per="100g", unit="g", tags=("en:non-alcoholic-foods",),
            countries=("en:germany",), brands="Marke", nutriments=None, **extra):
    values = dict(BASE if nutriments is None else nutriments)
    return {"code": code or ean("400000000001"), "countries_tags": list(countries), "categories_tags": list(tags),
            "product_name": [{"lang": "de", "text": name}], "lang": "de", "brands": brands,
            "nutriments": [{"name": key, "100g": value} for key, value in values.items()],
            "nutrition_data_per": per, "product_quantity_unit": unit, **extra}


def amounts(food):
    return {nutrient.code: nutrient.amount for nutrient in food.nutrients}


class ProductTests(unittest.TestCase):
    def test_name_brand_variant_pack_nutrients_and_reference_are_captured(self):
        food = off_food(off_row("Vollmilch 3,5 % Fett", brands="Milbona, Lidl", per="100ml", unit="l",
                                tags=("en:dairies", "en:milks"), product_quantity="1", nutriments={
                                    "energy-kcal": 64, "energy-kj": 268, "proteins": 3.3, "carbohydrates": 4.8,
                                    "sugars": 4.8, "fat": 3.5, "saturated-fat": 2.3}), "v")
        self.assertEqual((food.name, food.brand, food.variant), ("Vollmilch 3,5 % Fett", "Milbona", "fat_3.5"))
        self.assertEqual((food.package_quantity, food.package_unit, food.reference_unit), (1000, "ml", "ml"))
        self.assertEqual(amounts(food), {"energy_kcal": 64, "energy_kj": 268, "protein": 3.3, "carbohydrates": 4.8,
                                         "total_sugar": 4.8, "fat": 3.5, "saturated_fat": 2.3})
        self.assertEqual({nutrient.method for nutrient in food.nutrients if nutrient.code == "fat"}, {"off:fat_100ml"})
        self.assertEqual(food.markets, ["DE"])

    def test_variant_keys(self):
        for name, key in (("Frischkäse light", "light"), ("Joghurt fettarm 1,5% Fett", "reduced_fat,fat_1.5"),
                          ("Cola Zero", "sugar_free"), ("Halbfettmargarine", "half_fat"), ("Haferflocken", None),
                          # Digits of another script are no fat level (the key is ASCII, as 0129's CHECK).
                          ("Joghurt \u0663,\u0665 % Fett", None), ("Joghurt 3,5 % Fett", "fat_3.5")):
            with self.subTest(name=name):
                self.assertEqual(off_food(off_row(name), "v").variant, key)

    def test_pack_size(self):
        for args, expected in ((("500", "g"), (500, "g")), (("1,5", "l"), (1500, "ml")), (("0.33", "L"), (330, "ml")),
                               (("2", "kg"), (2000, "g")), (("25", "cl"), (250, "ml")), (("abc", "g"), (None, None)),
                               (("500", "stück"), (None, None)), ((None, "g"), (None, None)), (("0", "g"), (None, None)),
                               (("2000", "kg"), (None, None))):
            with self.subTest(args=args):
                self.assertEqual(off_package(*args), expected)


class BasisTests(unittest.TestCase):
    """OFF nutrition_data_per 100ml, and 100g on a drink sold by volume, are a 100 ml reference."""

    DRINKS = [
        # name, per, product_quantity_unit, tags, extra, nutriments, expected basis
        ("Vollmilch", "100ml", "l", ("en:milks",), {}, None, "ml"),
        ("Vollmilch", "100g", "l", ("en:milks",), {}, None, "ml"),
        ("Haferdrink", "100ml", "l", ("en:plant-based-milk-alternatives",), {},
         {"energy-kcal": 46, "proteins": 1, "carbohydrates": 6.7, "fat": 1.5}, "ml"),
        ("Haferdrink", "100g", "ml", ("en:oat-based-drinks",), {},
         {"energy-kcal": 46, "proteins": 1, "carbohydrates": 6.7, "fat": 1.5}, "ml"),
        ("Orangensaft", "100g", "l", ("en:fruit-juices",), {},
         {"energy-kcal": 45, "proteins": 0.7, "carbohydrates": 10.4, "sugars": 9, "fat": 0.1}, "ml"),
        ("Mineralwasser", "100ml", "l", ("en:waters",), {},
         {"energy-kcal": 0, "proteins": 0, "carbohydrates": 0, "fat": 0}, "ml"),
        ("Cola", "100g", "", ("en:sodas",), {"serving_size": "330 ml"},
         {"energy-kcal": 42, "proteins": 0, "carbohydrates": 10.6, "sugars": 10.6, "fat": 0}, "ml"),
        ("Joghurt", "100g", "g", ("en:yogurts",), {}, None, "g"),
        ("Haferflocken", "100 g", "g", ("en:cereals",), {}, None, "g"),
    ]

    def test_drinks(self):
        for name, per, unit, tags, extra, nutriments, basis in self.DRINKS:
            with self.subTest(name=name, per=per, unit=unit):
                food = off_food(off_row(name, per=per, unit=unit, tags=tags, nutriments=nutriments, **extra), "v")
                self.assertEqual(food.reference_unit, basis)
                self.assertTrue(all(nutrient.method.endswith(f"_100{basis}") for nutrient in food.nutrients
                                    if nutrient.method.startswith("off:") and "_from_" not in nutrient.method))

    def test_an_unclear_basis_goes_to_review(self):
        for name, per, unit, tags, extra in (
                ("Saft", "100ml", "g", ("en:fruit-juices",), {}),  # per 100 ml, sold by mass: contradictory
                ("Saft", "serving", "l", ("en:fruit-juices",), {}),  # per serving: no 100 g/ml value
                ("Ketchup", "100g", "ml", ("en:sauces",), {}),  # sold by volume, not a drink: g or ml?
                ("Limonade", "100g", "", ("en:sodas",), {})):  # a drink without a pack unit
            with self.subTest(name=name, per=per, unit=unit):
                with self.assertRaisesRegex(Reject, "^unverified_100g_basis$") as caught:
                    off_food(off_row(name, per=per, unit=unit, tags=tags, **extra), "v")
                self.assertIn(caught.exception.reason, REVIEW_REASONS)
                self.assertEqual(set(caught.exception.fields), REVIEW_FIELDS)
                self.assertEqual(caught.exception.external_id, ean("400000000001"))

    def test_no_nutrition_data_is_its_own_reason_counted_not_queued(self):
        with self.assertRaisesRegex(Reject, "^no_nutrition_data$") as caught:
            off_food(off_row("Saft", tags=("en:fruit-juices",), no_nutrition_data=True), "v")
        self.assertNotIn("no_nutrition_data", REVIEW_REASONS)
        self.assertIsNone(caught.exception.fields)  # Tally queues only a reject with fields
        self.assertIsNone(caught.exception.external_id)


class UnknownStaysAbsentTests(unittest.TestCase):
    def test_a_missing_fat_is_no_row_and_never_zero(self):
        nutriments = {key: value for key, value in BASE.items() if key != "fat"}
        with self.assertRaisesRegex(Reject, "^missing_or_invalid_macro$") as caught:
            off_food(off_row(nutriments=nutriments), "v")
        self.assertIsNone(caught.exception.fields)  # incomplete, not contradictory: counted, not queued
        row = off_row()
        row["nutriments"] = [entry for entry in row["nutriments"] if entry["name"] != "fat"] + [{"name": "fat", "100g": None}]
        with self.assertRaisesRegex(Reject, "^missing_or_invalid_macro$"):
            off_food(row, "v")

    def test_an_optional_nutrient_the_label_lacks_is_absent(self):
        food = off_food(off_row(), "v")
        self.assertNotIn("saturated_fat", amounts(food))
        self.assertNotIn("fiber", amounts(food))
        known_zero = off_food(off_row(nutriments={**BASE, "saturated-fat": 0, "fiber": 0}), "v")
        self.assertEqual((amounts(known_zero)["saturated_fat"], amounts(known_zero)["fiber"]), (0, 0))


class GramsAndMillilitresTests(unittest.TestCase):
    def test_density_only_from_both_values_on_the_label(self):
        for text, density in (("1 l (1030 g)", 1.03), ("500 ml / 515 g", 1.03), ("1,5 l", None), ("500 g", None),
                              ("1 l, 2 l, 1030 g", None), ("1 l (10 kg)", None), ("", None), (None, None)):
            with self.subTest(text=text):
                self.assertEqual(evidenced_density(text, drink=True), density)
        food = off_food(off_row("Vollmilch", per="100ml", unit="l", tags=("en:milks",), quantity="1 l (1030 g)"), "v")
        self.assertEqual(food.density_g_ml, 1.03)
        self.assertIn("density_from_label", modifications(food))
        self.assertIsNone(off_food(off_row("Vollmilch", per="100ml", unit="l", tags=("en:milks",)), "v").density_g_ml)

    def test_density_only_for_drinks_and_never_from_what_a_pack_makes(self):
        # Two different things paired: what a powder makes, what it is for, a prepared amount, a multipack.
        for text in ("400 g ergibt 2 l", "500 g für 2 l", "makes 2 l (400 g)", "1 l zubereitet (250 g)",
                     "6 x 1 l (6180 g)", "6x1l 6180g", "2× 500 ml (1030 g)", "1 l x 6 (6180 g)"):
            with self.subTest(text=text):
                self.assertIsNone(evidenced_density(text, drink=True))
        self.assertIsNone(evidenced_density("1 l (1030 g)", drink=False))  # not a drink: no g/ml at all
        # A cocoa powder by mass, no drink tag: its "400 g ergibt 2 l" gives no density.
        powder = off_food(off_row("Kakaopulver", tags=("en:cocoa-powders",), quantity="400 g ergibt 2 l"), "v")
        self.assertEqual((powder.reference_unit, powder.density_g_ml), ("g", None))
        self.assertNotIn("density_from_label", modifications(powder))
        # A drink tag with a mass basis is still a drink: milk's "1 l" with the label's grams.
        milk = off_food(off_row("Vollmilch", per="100g", unit="l", tags=("en:milks",), quantity="1 l (1030 g)"), "v")
        self.assertEqual((milk.reference_unit, milk.density_g_ml), ("ml", 1.03))
        oat = off_food(off_row("Haferdrink", per="100ml", unit="l", tags=("en:oat-based-drinks",), quantity="1 l / 1020 g",
                               nutriments={"energy-kcal": 46, "proteins": 1, "carbohydrates": 6.7, "fat": 1.5}), "v")
        self.assertEqual((oat.reference_unit, oat.density_g_ml), ("ml", 1.02))
        # A 100 ml basis without a drink tag (per 100 ml as printed) counts as a drink too.
        self.assertEqual(off_food(off_row("Sirup", per="100ml", unit="ml", tags=("en:syrups",),
                                          quantity="500 ml (650 g)"), "v").density_g_ml, 1.3)

    def test_no_serving_is_converted_between_g_and_ml(self):
        self.assertEqual(off_food(off_row(serving_size="250 ml"), "v").portions, ())
        drink = off_food(off_row("Vollmilch", per="100ml", unit="l", tags=("en:milks",), serving_size="200 g"), "v")
        self.assertEqual(drink.portions, ())
        self.assertEqual(off_food(off_row("Vollmilch", per="100ml", unit="l", tags=("en:milks",), serving_size="200 ml"),
                                  "v").portions[0].volume_ml, 200)


class ContradictionTests(unittest.TestCase):
    CASES = [
        ({**BASE, "sugars": 12}, "sugars_exceed_carbohydrates"),
        ({**BASE, "saturated-fat": 11.5}, "saturated_fat_exceeds_fat"),
        ({**BASE, "energy-kj": 170}, "energy_kj_kcal_mismatch"),  # kcal typed into the kJ field
        ({**BASE, "energy-kcal": 300}, "atwater_deviation"),
        ({"energy-kcal": 2, "proteins": 0, "carbohydrates": 0.5, "fat": 0, "sugars": 0.8}, "sugars_exceed_carbohydrates"),
    ]
    WITHIN = [
        {**BASE, "sugars": 10.9},  # whole grams from 10 g: 1 g of rounding
        {**BASE, "saturated-fat": 10.8},
        {**BASE, "energy-kj": 711},  # 170 kcal x 4.184
        {**BASE, "energy-kj": 740},  # +4 %: the EU per-component factors
        {"energy-kcal": 2, "proteins": 0, "carbohydrates": 0.5, "fat": 0, "sugars": 0.6},  # 0.1 g steps: 0.2 g
        {"energy-kcal": 1, "energy-kj": 9, "proteins": 0, "carbohydrates": 0.2, "fat": 0},  # near zero: 8 kJ
    ]

    def test_contradictions_go_to_review_with_their_reason_and_fields(self):
        for nutriments, reason in self.CASES:
            with self.subTest(reason=reason, nutriments=nutriments):
                with self.assertRaises(Reject) as caught:
                    off_food(off_row("Etikett", nutriments=nutriments), "v")
                rejected = caught.exception
                self.assertEqual(rejected.reason, reason)
                self.assertIn(reason, REVIEW_REASONS)
                self.assertEqual(set(rejected.fields), REVIEW_FIELDS)
                self.assertEqual(rejected.fields["name"], "Etikett")
                self.assertEqual(rejected.fields["nutriments_100g"]["energy-kcal"], nutriments["energy-kcal"])

    def test_values_within_label_rounding_pass(self):
        for nutriments in self.WITHIN:
            with self.subTest(nutriments=nutriments):
                self.assertTrue(off_food(off_row(nutriments=nutriments), "v").nutrients)

    def test_kcal_derived_from_kj_is_not_a_mismatch(self):
        food = off_food(off_row(nutriments={"energy-kj": 711, "proteins": 10, "carbohydrates": 10, "fat": 10}), "v")
        self.assertIn("energy_kcal_from_kj", modifications(food))

    def test_bls_rejects_carry_their_review_fields(self):
        row = {"bls_code": "G999000", "name_de": "Testgemüse", "name_en": "", "energy_kcal": "300", "protein": "5",
               "fat": "2", "carbohydrates": "15"}
        with self.assertRaisesRegex(Reject, "^atwater_deviation$") as caught:
            bls_row_food(row, "v", load_curation())
        self.assertEqual(caught.exception.external_id, "G999000")
        self.assertEqual(caught.exception.fields["values_100g"]["energy_kcal"], 300)


class FormTests(unittest.TestCase):
    def test_forms_from_the_name(self):
        for name, form in (("Kartoffeln roh", "raw"), ("Kartoffeln gekocht", "cooked"), ("Linsen getrocknet", "dried"),
                           ("Pizza Margherita tiefgekühlt", "frozen"), ("Rösti zubereitet", "prepared"),
                           ("Raw Cashews", "raw"), ("Rohkost", None), ("Linsen", None)):
            with self.subTest(name=name):
                self.assertEqual(name_form(name), form)

    def test_a_brand_word_is_no_form(self):
        for name, brand, form in (("Raw Bite Cashew", "Raw Bite", None), ("RAW Proteinriegel", "Raw", None),
                                  ("Raw Cashews", "Marke", "raw"), ("Rawbite Kokos", "Rawbite", None),
                                  ("Frosta Gemüse tiefgekühlt", "Frosta", "frozen"),
                                  ("Gebacken & Co Brot", "Gebacken & Co", None), ("Brötchen gebacken", "", "baked")):
            with self.subTest(name=name, brand=brand):
                self.assertEqual(name_form(name, brand), form)
        self.assertIsNone(off_food(off_row("Raw Bite Cashew", brands="Raw Bite, Other"), "v").food_form)

    def test_two_forms_are_two_foods(self):
        raw = off_food(off_row("Kartoffeln roh", code=ean("400000000002")), "v")
        cooked = off_food(off_row("Kartoffeln gekocht", code=ean("400000000003")), "v")
        self.assertEqual((raw.food_form, cooked.food_form), ("raw", "cooked"))
        self.assertNotEqual(food_uuid("off", raw.external_id), food_uuid("off", cooked.external_id))
        self.assertNotEqual(raw.checksum, cooked.checksum)


class ProvenanceTests(unittest.TestCase):
    def test_modifications_are_the_closed_vocabulary_0129_accepts(self):
        migration = MIGRATION.read_text(encoding="utf-8")
        self.assertIn(r"'^([a-z0-9_]{1,40}(,[a-z0-9_]{1,40})*)?$'", migration)
        self.assertLessEqual(len(MODIFICATIONS), 16)
        for code in MODIFICATIONS:
            self.assertRegex(code, r"^[a-z0-9_]{1,40}$")
        foods = [off_food(off_row(), "v"), off_food(off_row(nutriments={**BASE, "salt": 1}), "v")]
        for food in foods:
            self.assertTrue(set(modifications(food)) <= set(MODIFICATIONS))
            self.assertEqual(modifications(food), sorted(modifications(food)))
        self.assertIn("sodium_from_salt", modifications(foods[1]))

    def test_review_reasons_are_valid_queue_reasons(self):
        for reason in REVIEW_REASONS:
            self.assertRegex(reason, re.compile(r"^[a-z0-9_]{1,64}$"))


if __name__ == "__main__":
    unittest.main()
