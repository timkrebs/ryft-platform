"""The import comparison (D474): classes, changed parts, the changes that need review, the market's retirement as the
comparison sees it, determinism, and the 0129 objects it relies on. Standard library only: the catalog reads are
replaced by fixtures (tests/test_conditions.py runs the same against PostgreSQL in CI)."""

import io
import json
import re
import unittest
from dataclasses import replace
from pathlib import Path
from unittest import mock

import comparison
from comparison import (CLASSES, PARTS, CatalogRead, Comparer, Decision, Stored, changed_parts, compare_release,
                        decimal, new_nutrients, package, review_change)
from identity import food_uuid
from test_quality import MIGRATION, ean, off_row
from transform import ATTRIBUTIONS, bls_row_food, load_curation, modifications, off_food, off_version, source_revision

VERSION = off_version("py-etl4", "a" * 40)
NEXT = off_version("py-etl4", "b" * 40)
MERGE_SQL = Path(__file__).resolve().parents[1] / "merge_catalog.sql"


def stored_of(food, **changes) -> Stored:
    """The catalog row a write of `food` leaves behind (as comparison.read_stored returns it), changed as given."""
    stored = Stored(food.external_id, str(food_uuid(food.provider, food.external_id)),
                    str(food_uuid(food.provider, food.external_id)), food.checksum, food.version,
                    source_revision(food.version), food.source_updated_at,
                    food.attribution or ATTRIBUTIONS.get(food.provider), tuple(modifications(food)), "active",
                    tuple(food.markets), food.name, food.brand, food.food_form, package(food), food.variant,
                    new_nutrients(food), False)
    return replace(stored, **changes)


def product(code, name="Haferflocken", version=VERSION, **extra):
    return off_food(off_row(name, code=code, quantity="500 g", product_quantity="500", **extra), version)


class FakeCatalog:
    """comparison.read_batch / read_scope / read_brands over a dict of Stored rows."""

    def __init__(self, stored=(), occupied=(), decisions=None, gtins=(), scope=None, brands=()):
        self.stored = {row.external_id: row for row in stored}
        self.occupied, self.decisions, self.gtins = set(occupied), decisions or {}, set(gtins)
        self.scope, self.brands = scope or {}, set(brands)

    def __enter__(self):
        self.patches = [mock.patch.object(comparison, "read_batch", side_effect=self.read_batch),
                        mock.patch.object(comparison, "read_scope", side_effect=lambda *a: dict(self.scope)),
                        mock.patch.object(comparison, "read_brands", side_effect=lambda *a: set(self.brands))]
        for patch in self.patches:
            patch.start()
        return self

    def __exit__(self, *exc):
        for patch in self.patches:
            patch.stop()

    def read_batch(self, conn, provider, external_ids, gtins):
        return CatalogRead({key: self.stored[key] for key in external_ids if key in self.stored}, set(self.occupied),
                           {key: self.decisions[key] for key in external_ids if key in self.decisions}, set(self.gtins))


def classes(result):
    return {item.external_id: (item.klass, item.parts, item.reasons) for item in result.items}


class ChangedPartsTests(unittest.TestCase):
    def setUp(self):
        self.food = product(ean("400000001001"))

    def test_the_same_checksum_changes_nothing(self):
        self.assertEqual(changed_parts(stored_of(self.food), self.food), [])

    def test_each_part_is_named_in_the_closed_order(self):
        old = stored_of(self.food, checksum=b"x" * 32, name="Alter Name", brand="Andere",
                        package=(decimal(1000, comparison.SIX), "g"), variant="light", food_form="raw",
                        markets=("AT",), nutrients={("energy_kcal", "g"): decimal(171)})
        self.assertEqual(changed_parts(old, self.food),
                         ["nutrients", "pack_size", "variant", "form", "name", "brand", "markets"])
        self.assertEqual(changed_parts(stored_of(self.food, checksum=b"x" * 32), self.food), ["other"])

    def test_a_source_of_another_food_changes_its_own_parts_only(self):
        """The merge writes a food's own fields only for the food of the source's ID."""
        old = stored_of(self.food, checksum=b"x" * 32, food_id=str(food_uuid("usda", "1")), name="Anders",
                        nutrients={("energy_kcal", "g"): decimal(171)})
        self.assertEqual(changed_parts(old, self.food), ["nutrients"])

    def test_a_market_another_run_retired_is_no_change_and_only_its_own_run_writes_it_back(self):
        """AT retired the product; the release still lists AT. A DE run, or a run without a market, writes DE only
        (merge_catalog.sql), so `markets` is no part of its update; an AT run gives AT back."""
        both = product(ean("400000001003"), countries=("en:germany", "en:austria"))
        self.assertEqual(both.markets, ["AT", "DE"])
        old = stored_of(both, checksum=b"x" * 32, name="Alter Name", markets=("DE",), retired=("AT",))
        for market, written, parts in ((None, ("DE",), ["name"]), ("DE", ("DE",), ["name"]),
                                       ("AT", ("AT", "DE"), ["name", "markets"])):
            with self.subTest(market=market):
                self.assertEqual(comparison.written_markets(old, both, market), written)
                self.assertEqual(changed_parts(old, both, market), parts)
        # Retired from DE too (inactive, no market): a DE run writes DE back, as its etl_mark_seen restores it.
        gone = replace(old, markets=(), retired=("AT", "DE"))
        self.assertEqual(comparison.written_markets(gone, both, "DE"), ("DE",))
        self.assertEqual(comparison.written_markets(gone, both, None), ())

    def test_an_update_never_takes_a_market_away_and_a_market_run_adds_only_its_own(self):
        """Only etl_retire_unseen removes a market. A DE run keeps AT whose tag is gone and does not add AT that is
        newly tagged; a run without a market keeps the stored markets and adds the tagged ones."""
        de_only = product(ean("400000001004"))
        both = product(ean("400000001005"), countries=("en:germany", "en:austria"))
        self.assertEqual((de_only.markets, both.markets), (["DE"], ["AT", "DE"]))
        tag_gone = stored_of(de_only, checksum=b"x" * 32, name="Alter Name", markets=("AT", "DE"))
        newly_tagged = stored_of(both, checksum=b"x" * 32, name="Alter Name", markets=("DE",))
        only_at = stored_of(both, checksum=b"x" * 32, name="Alter Name", markets=("AT",))
        for old, food, market, written, parts in (
                (tag_gone, de_only, "DE", ("AT", "DE"), ["name"]),
                (tag_gone, de_only, None, ("AT", "DE"), ["name"]),
                (newly_tagged, both, "DE", ("DE",), ["name"]),
                (newly_tagged, both, "AT", ("AT", "DE"), ["name", "markets"]),
                (newly_tagged, both, None, ("AT", "DE"), ["name", "markets"]),
                (only_at, both, "DE", ("AT", "DE"), ["name", "markets"])):  # DE added, AT kept
            with self.subTest(stored=old.markets, release=food.markets, market=market):
                self.assertEqual(comparison.written_markets(old, food, market), written)
                self.assertEqual(changed_parts(old, food, market), parts)

    def test_amounts_compare_as_the_columns_store_them(self):
        self.assertEqual(decimal("170.000000000"), decimal(170.0))
        self.assertEqual(decimal("0.000000001"), decimal(1e-9))
        self.assertEqual(decimal("500.000000", comparison.SIX), decimal(500, comparison.SIX))

    def test_the_vocabulary_is_the_migrations(self):
        sql = MIGRATION.read_text(encoding="utf-8")
        found = re.search(r"parts <@ ARRAY\[(.*?)\]::text\[\]", sql, re.S).group(1)
        self.assertEqual(tuple(re.findall(r"'([a-z_]+)'", found)), PARTS)


class ReviewChangeTests(unittest.TestCase):
    def setUp(self):
        self.food = product(ean("400000001002"), version=NEXT)

    def old(self, **changes):
        return stored_of(self.food, **{"checksum": b"x" * 32, "dataset_version": VERSION, **changes})

    def test_a_jump_in_energy_needs_review_a_small_change_does_not(self):
        self.assertEqual(review_change(self.old(nutrients={("energy_kcal", "g"): decimal(120)}), self.food), ["kcal"])
        self.assertEqual(review_change(self.old(nutrients={("energy_kcal", "g"): decimal(160)}), self.food), [])
        # 30 % of a small value is less than the 20 kcal floor: 10 -> 25 kcal is a label correction, not a product.
        low = off_food(off_row("Wasser", code=self.food.external_id, nutriments={
            "energy-kcal": 25, "proteins": 1, "carbohydrates": 5, "fat": 0}), NEXT)
        self.assertEqual(review_change(stored_of(low, checksum=b"x" * 32, dataset_version=VERSION,
                                                 nutrients={("energy_kcal", "g"): decimal(10)}), low), [])

    def test_pack_variant_form_and_basis_need_review_only_when_both_sides_state_them(self):
        self.assertEqual(review_change(self.old(package=(decimal(1000, comparison.SIX), "g")), self.food), ["pack_size"])
        self.assertEqual(review_change(self.old(package=(None, None)), self.food), [])  # a first value
        varied = product(self.food.external_id, "Joghurt 3,5 % Fett", version=NEXT)
        self.assertEqual(review_change(stored_of(varied, checksum=b"x" * 32, dataset_version=VERSION,
                                                 variant="fat_1.5"), varied), ["variant"])
        self.assertEqual(review_change(self.old(food_form="raw"), self.food), [])  # the new side states no form
        self.assertEqual(review_change(self.old(nutrients={("energy_kcal", "ml"): decimal(170)}), self.food), ["basis"])

    def test_a_change_of_our_transform_is_no_review(self):
        upgrade = self.old(dataset_version="py-etl4:off:off1:" + "a" * 40, nutrients={("energy_kcal", "ml"): decimal(1)})
        self.assertEqual(review_change(upgrade, self.food), [])

    def test_bls_and_usda_changes_are_never_held(self):
        row = {"bls_code": "H999001", "name_de": "Testmehl", "name_en": "", "energy_kcal": "350", "protein": "10",
               "carbohydrates": "70", "fat": "2", "fiber": "5"}
        food = bls_row_food(row, "py-etl4:bls_4_0:staples3:new", load_curation())
        old = stored_of(food, checksum=b"x" * 32, dataset_version="py-etl4:bls_4_0:staples3:old",
                        nutrients={("energy_kcal", "g"): decimal(100)})
        self.assertEqual(review_change(old, food), [])


class ComparerTests(unittest.TestCase):
    def test_every_class_with_reasons(self):
        codes = [ean(f"40000000110{n}") for n in range(8)]
        added, updated, unchanged, stale, held, rejected, gone, conflict = codes
        foods = {code: product(code, f"Produkt {code}", version=NEXT) for code in codes}
        catalog = FakeCatalog(
            stored=[stored_of(foods[updated], checksum=b"x" * 32, dataset_version=VERSION,
                              nutrients={("energy_kcal", "g"): decimal(171)}),
                    stored_of(foods[unchanged]),
                    stored_of(foods[stale], checksum=b"x" * 32),  # the same dataset version, other content
                    stored_of(foods[held], checksum=b"x" * 32, dataset_version=VERSION,
                              nutrients={("energy_kcal", "g"): decimal(400)}),
                    stored_of(foods[rejected]),
                    stored_of(foods[gone])],
            gtins=[(foods[conflict].gtin, "DE")],
            scope={code: str(food_uuid("off", code)) for code in (updated, unchanged, stale, held, rejected, gone)})
        with catalog:
            result = compare_release(object(), "off", "DE",
                                     [foods[code] for code in (added, updated, unchanged, stale, held, conflict)],
                                     True, rejected=[(rejected, "atwater_deviation")], max_share=0.5)
        self.assertEqual(classes(result), {
            added: ("added", (), ()),
            updated: ("updated", ("nutrients",), ()),
            unchanged: ("unchanged", (), ()),
            stale: ("held_back", (), ("stale_revision",)),
            held: ("held_back", ("nutrients",), ("needs_review:kcal",)),
            rejected: ("deactivated", ("markets",), ("rejected:atwater_deviation",)),
            gone: ("deactivated", ("markets",), ("not_sold",)),
            conflict: ("added", (), ("gtin_conflict",)),
        })
        summary = result.summary()
        self.assertEqual(summary["counts"], {"added": 2, "updated": 1, "unchanged": 1, "held_back": 2, "deactivated": 2})
        self.assertEqual(summary["reasons"]["held_back"], {"needs_review:kcal": 1, "stale_revision": 1})
        self.assertEqual(summary["parts"], {"nutrients": 1})
        self.assertEqual(summary["retirement"], {"active_foods": 6, "unseen_foods": 2, "max_share": 0.5, "refused": False})
        self.assertEqual(result.changed(), {("off", code) for code in (added, updated, rejected, gone, conflict)})

    def test_the_share_guard_holds_the_retirement_back(self):
        keep, gone = ean("400000001201"), ean("400000001202")
        food = product(keep, version=NEXT)
        catalog = FakeCatalog(stored=[stored_of(food)], scope={keep: "f1", gone: "f2"})
        with catalog:
            result = compare_release(object(), "off", "DE", [food], True, max_share=0.2)
        self.assertEqual(classes(result)[gone], ("held_back", (), ("not_sold", "retire_refused")))
        self.assertTrue(result.summary()["retirement"]["refused"])
        with catalog:  # a partial run never retires
            self.assertNotIn(gone, classes(compare_release(object(), "off", "DE", [food], False)))

    def test_a_released_reject_and_an_accepted_change(self):
        code, other = ean("400000001301"), ean("400000001302")
        food, change = product(code, version=NEXT), product(other, version=NEXT)
        old = stored_of(change, checksum=b"x" * 32, dataset_version=VERSION, nutrients={("energy_kcal", "g"): decimal(400)})
        decisions = {code: [Decision("contradictory", "reject", "a" * 40, True)],
                     other: [Decision("changed_product", "accept", "b" * 40, True)]}
        with FakeCatalog(stored=[old], decisions=decisions):
            comparer = Comparer(object(), "off")
            comparer.add([food, change])
            self.assertEqual(comparer.writable([food, change]), [change])  # a reject keeps it out of the write
            result = comparer.finish()
        self.assertEqual(classes(result), {code: ("held_back", (), ("review_rejected",)),
                                           other: ("updated", ("nutrients",), ("review_accepted",))})
        self.assertEqual(comparer.take_reviews(), [])
        # An accept for another revision does not count: held, and queued for review with both sides.
        decisions[other] = [Decision("changed_product", "accept", "c" * 40, True)]
        with FakeCatalog(stored=[old], decisions=decisions):
            comparer = Comparer(object(), "off")
            comparer.add([change])
            ((external_id, reason, fields),) = comparer.take_reviews()
        self.assertEqual((external_id, reason, fields["reasons"], fields["old"]["kcal"], fields["new"]["kcal"]),
                         (other, "change_needs_review", ["kcal"], 400.0, 170.0))
        self.assertEqual(comparer.writable([change]), [])

    def test_bls_never_deactivates_a_food_no_longer_accepted(self):
        """H764400 (D318): accepted in an earlier write, rejected by the mass guard since. Held back, still listed."""
        curation = load_curation()
        row = {"bls_code": "H764400", "name_de": "Sojamehl, vollfett", "name_en": "", "energy_kcal": "450",
               "protein": "40", "carbohydrates": "10", "fat": "20", "fiber": "20"}
        kept = bls_row_food({**row, "bls_code": "H764401", "fiber": "5"}, "py-etl4:bls_4_0:staples3:x", curation)
        old = stored_of(kept, external_id="H764400", source_id=str(food_uuid("bls", "H764400")),
                        food_id=str(food_uuid("bls", "H764400")))
        scope = {"H764400": old.food_id, "H764401": str(food_uuid("bls", "H764401")), "M000001": "f3"}
        with FakeCatalog(stored=[old, stored_of(kept)], scope=scope):
            result = compare_release(object(), "bls", None, [kept], True, rejected=[("H764400", "macro_mass_exceeds_105_g")])
        self.assertEqual(classes(result), {"H764400": ("held_back", (), ("rejected:macro_mass_exceeds_105_g",)),
                                           "H764401": ("unchanged", (), ()),
                                           "M000001": ("held_back", (), ("not_in_source",))})
        self.assertEqual(result.summary()["counts"]["deactivated"], 0)
        self.assertTrue(all(item.in_catalog for item in result.items))

    def test_new_brands_and_private_labels(self):
        foods = [product(ean("40000000140" + str(n)), brands=brand, version=NEXT)
                 for n, brand in enumerate(("Milbona", "Neue Marke", "Alte Marke", "Neue Marke", "K-Classic"))]
        with FakeCatalog(brands={"altemarke", "kclassic"}):
            summary = compare_release(object(), "off", "DE", foods, False).summary()
        self.assertEqual((summary["new_brands"], summary["new_private_labels"], summary["new_private_label_keys"]),
                         (1, 1, ["milbona"]))

    def test_two_foods_of_one_run_on_one_gtin_are_both_flagged_and_both_added(self):
        upc = "012345678905"
        first, second = product(upc, "Eins", version=NEXT), product("0" + upc, "Zwei", version=NEXT)
        with FakeCatalog():
            result = compare_release(object(), "off", "DE", [first, second], False)
        self.assertEqual({key: value[:1] + value[2:] for key, value in classes(result).items()},
                         {upc: ("added", ("gtin_conflict",)), "0" + upc: ("added", ("gtin_conflict",))})

    def test_duplicates_follow_the_merge_and_accepted_wins_over_rejected(self):
        code = ean("400000001501")
        food = product(code, version=NEXT)
        with FakeCatalog():
            comparer = Comparer(object(), "off", "DE", True)
            comparer.add_rejected([(code, "atwater_deviation")])
            comparer.add([food, food])
            comparer.add([food])
            result = comparer.finish()
        self.assertEqual((result.duplicates, classes(result)), (2, {code: ("added", (), ())}))

    def test_two_runs_over_the_same_input_give_the_same_output(self):
        codes = [ean(f"40000000160{n}") for n in range(5)]
        foods = [product(code, f"Produkt {n}", version=NEXT) for n, code in enumerate(codes)]
        catalog = FakeCatalog(stored=[stored_of(foods[0], checksum=b"x" * 32, dataset_version=VERSION)],
                              scope={codes[0]: "a", "4000000016999": "z"})
        outputs = []
        for order in (foods, list(reversed(foods))):
            with catalog:
                result = compare_release(object(), "off", "DE", order, True, rejected=[(codes[4], "invalid_name")],
                                         max_share=0.5)
            stream = io.StringIO()
            result.write_jsonl(stream)
            outputs.append((json.dumps(result.summary(), sort_keys=True), stream.getvalue()))
        self.assertEqual(outputs[0], outputs[1])
        lines = [json.loads(line) for line in outputs[0][1].splitlines()]
        self.assertEqual([line["external_id"] for line in lines], sorted(line["external_id"] for line in lines))
        self.assertEqual(set(lines[0]), {"provider", "market", "external_id", "stable_id", "class", "parts", "reasons",
                                         "in_catalog"})  # catalog data only
        self.assertTrue(set(line["class"] for line in lines) <= set(CLASSES))


class MigrationTests(unittest.TestCase):
    """The 0129 objects the comparison, the merge and the review rely on."""

    @classmethod
    def setUpClass(cls):
        cls.sql = MIGRATION.read_text(encoding="utf-8")

    def test_every_function_is_closed_and_pins_its_search_path(self):
        functions = re.findall(r"CREATE OR REPLACE FUNCTION (nutrition\.[a-z_]+)\(", self.sql)
        for name in functions:
            with self.subTest(function=name):
                self.assertRegex(self.sql, rf"REVOKE ALL ON FUNCTION {re.escape(name)}\(")
        bodies = re.findall(r"CREATE OR REPLACE FUNCTION .*?AS \$\$", self.sql, re.S)
        self.assertEqual(len(bodies), len(functions))
        for body in bodies:
            self.assertIn("SET search_path = pg_catalog, pg_temp", body)

    def test_new_tables_have_row_level_security_and_only_the_etl_role(self):
        for table in ("food_changes", "review_decisions"):
            with self.subTest(table=table):
                self.assertIn(f"ALTER TABLE nutrition.{table} ENABLE ROW LEVEL SECURITY", self.sql)
                self.assertIn(f"REVOKE ALL ON nutrition.{table} FROM PUBLIC", self.sql)
                grants = re.findall(rf"GRANT [A-Z, ()a-z_]+ ON nutrition\.{table} TO (\w+)", self.sql)
                self.assertEqual(set(grants), {"ryft_nutrition_etl"})
        self.assertNotRegex(self.sql, r"GRANT[^;]*TO ryft_api")  # nothing in 0129 is granted to the API role

    def test_review_kinds_are_one_table(self):
        from review import KINDS, REASON_KINDS
        table = re.search(r"kind text NOT NULL CHECK \(kind IN \((.*?)\)\)", self.sql, re.S).group(1)
        self.assertEqual(tuple(re.findall(r"'([a-z_]+)'", table)), KINDS)
        decide = re.search(r"IF p_kind IS NULL OR p_kind NOT IN \((.*?)\)", self.sql, re.S).group(1)
        self.assertEqual(tuple(re.findall(r"'([a-z_]+)'", decide)), KINDS)
        cases = dict(re.findall(r"WHEN '([a-z0-9_]+)' THEN '([a-z_]+)'", re.search(
            r"FUNCTION nutrition.etl_review_kind.*?\$\$(.*?)\$\$", self.sql, re.S).group(1)))
        self.assertEqual(cases, REASON_KINDS)
        self.assertEqual(comparison.CHANGE_REVIEW_REASON, "change_needs_review")

    def test_the_verified_guard_and_the_demotions_are_triggers(self):
        for trigger, table, timing in (("nutrition_foods_verified_guard", "foods", "BEFORE"),
                                       ("nutrition_values_verified_guard", "nutrient_values", "BEFORE"),
                                       ("nutrition_barcodes_conflict_demotes", "barcodes", "AFTER"),
                                       ("nutrition_import_review_demotes", "import_review", "AFTER")):
            with self.subTest(trigger=trigger):
                self.assertRegex(self.sql, rf"CREATE TRIGGER {trigger} {timing} [A-Z ,_a-z]+ ON nutrition\.{table}\b")

    def test_the_merge_writes_the_history_before_it_overwrites(self):
        merge = MERGE_SQL.read_text(encoding="utf-8")
        self.assertLess(merge.index("INSERT INTO nutrition.food_changes"), merge.index("UPDATE nutrition.foods f"))
        self.assertLess(merge.index("INSERT INTO nutrition.food_changes"),
                        merge.index("DELETE FROM nutrition.nutrient_values"))

    def test_the_merge_keeps_stored_markets_before_it_writes_markets_or_barcodes(self):
        merge = MERGE_SQL.read_text(encoding="utf-8")
        keep = merge.index("nutrition.etl_retired_markets(x.source_id)")
        self.assertLess(merge.index("CREATE TEMP TABLE etl_delta"), keep)
        self.assertLess(keep, merge.index("UPDATE nutrition.foods f"))
        self.assertLess(keep, merge.index("INSERT INTO nutrition.barcodes"))
        self.assertLess(keep, merge.index("DELETE FROM nutrition.barcodes"))  # the stored rows are read first
        self.assertIn("THEN m = x.change_market", merge)  # a market run adds its own market only
        self.assertIn("unnest(f.markets || w.added)", merge)  # the food keeps its stored markets
        self.assertIn("unnest(d.barcode_markets) market", merge)  # the barcode rows follow the same rule
        self.assertIn("nutrition.etl_retired_markets(s.id)", comparison.STORED_SQL)
        self.assertRegex(self.sql, r"GRANT EXECUTE ON FUNCTION nutrition\.etl_retired_markets\(uuid\) TO ryft_nutrition_etl")


if __name__ == "__main__":
    unittest.main()
