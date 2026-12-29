"""The conditions of an import against a real catalog (D474, Data and identity): stable IDs, what users saved, private
foods, market scope, nothing changed outside the comparison, the review decisions and the verified guard.

PostgreSQL only (RYFT_ETL_TEST_DATABASE_URL, the ETL step in CI). Own fixture foods with random codes; every row is
removed afterwards."""

import os
import unittest
import uuid

import psycopg

from comparison import Comparer, compare_release
from identity import food_uuid
from import_pg import load_batch, mark_seen
from run_etl import Scope, process, retirement
from test_bls import CURATION, csv_row
from test_market import random_ean
from test_quality import off_row
from transform import bls_row_food, off_food, off_version

# Every catalog table that holds a food's rows, read as the owner (RLS hides nothing): the before/after snapshot.
SNAPSHOT = (
    "SELECT id::text, row_to_json(t)::text FROM nutrition.foods t WHERE id = ANY(%(ids)s)",
    "SELECT food_id::text, row_to_json(t)::text FROM nutrition.food_sources t WHERE food_id = ANY(%(ids)s)",
    "SELECT food_id::text, row_to_json(t)::text FROM nutrition.food_names t WHERE food_id = ANY(%(ids)s)",
    "SELECT food_id::text, row_to_json(t)::text FROM nutrition.nutrient_values t WHERE food_id = ANY(%(ids)s)",
    "SELECT food_id::text, row_to_json(t)::text FROM nutrition.barcodes t WHERE food_id = ANY(%(ids)s)",
    "SELECT food_id::text, row_to_json(t)::text FROM nutrition.portions t WHERE food_id = ANY(%(ids)s)",
    "SELECT food_id::text, row_to_json(t)::text FROM nutrition.classifications t WHERE food_id = ANY(%(ids)s)",
)
FAT = {"energy-kcal": 250, "proteins": 10, "carbohydrates": 30, "fat": 10}  # 40 + 120 + 90; 170 -> 250: review
SMALL = {"energy-kcal": 180, "proteins": 10, "carbohydrates": 12.5, "fat": 10}  # 40 + 50 + 90; +10 kcal: no review
BLS_CODE = "H999901"


@unittest.skipUnless(os.getenv("RYFT_ETL_TEST_DATABASE_URL"), "requires a disposable migrated PostgreSQL database")
class ConditionTests(unittest.TestCase):
    def setUp(self):
        self.db = self.enterContext(psycopg.connect(os.environ["RYFT_ETL_TEST_DATABASE_URL"], autocommit=True))
        self.version = off_version("py-etl-test", uuid.uuid4().hex + "0" * 8)
        self.codes, self.users, self.custom = [], [], []
        self.addCleanup(self.wipe)
        self.db.execute("SET ROLE ryft_nutrition_etl")

    def wipe(self):
        self.db.execute("RESET ROLE")
        ids = [food_uuid("off", code) for code in self.codes] + [food_uuid("bls", BLS_CODE)] + self.custom
        external = [*self.codes, BLS_CODE]
        self.db.execute("DELETE FROM nutrition.review_decisions WHERE external_id = ANY(%s)", (external,))
        self.db.execute("DELETE FROM nutrition.import_review WHERE external_id = ANY(%s)", (external,))
        self.db.execute("DELETE FROM nutrition.meal_items WHERE food_id = ANY(%s) OR user_id = ANY(%s)", (ids, self.users))
        self.db.execute("DELETE FROM nutrition.foods WHERE id = ANY(%s) OR owner_user_id = ANY(%s)", (ids, self.users))
        self.db.execute("DELETE FROM public.users WHERE id = ANY(%s)", (self.users,))

    # --- fixtures ---------------------------------------------------------------------------------------------------

    def row(self, name, countries=("en:germany",), code=None, **extra):
        code = code or random_ean()
        if code not in self.codes:
            self.codes.append(code)
        return off_row(name, code=code, countries=countries, **extra)

    def next_version(self):
        self.version = off_version("py-etl-test", uuid.uuid4().hex + "1" * 8)

    def run_off(self, rows, scope=None, seen=()):
        """A written OFF run through the comparison, as run_etl.run does it. `seen`: the other catalog foods a complete
        run read (marked seen by the caller), so the comparison counts them as accepted too."""
        comparer = Comparer(self.db, "off", scope.market if scope else None, bool(scope and scope.complete), 0.5)
        comparer.accepted.update(seen)
        result = process([rows], off_food, self.version, self.db, "off", scope=scope, comparer=comparer)
        return result, comparer.comparison

    def as_owner(self, statement, params=()):
        self.db.execute("RESET ROLE")
        try:
            cursor = self.db.execute(statement, params)
            return cursor.fetchall() if cursor.description else None
        finally:
            self.db.execute("SET ROLE ryft_nutrition_etl")

    def snapshot(self, ids):
        found: dict[str, list[str]] = {}
        for statement in SNAPSHOT:
            for food_id, row in self.as_owner(statement, {"ids": list(ids)}):
                found.setdefault(food_id, []).append(row)
        return {food_id: sorted(rows) for food_id, rows in found.items()}

    def others_in(self, market):
        return [external_id for (external_id,) in self.db.execute(
            """SELECT s.external_id FROM nutrition.food_sources s JOIN nutrition.foods f ON f.id=s.food_id
               WHERE s.provider='off' AND f.status='active' AND %s = ANY(f.markets) AND NOT (s.external_id = ANY(%s))""",
            (market, self.codes)).fetchall()]

    def user_saves(self, code):
        """A member who favoured the food and logged it with its serving: (meal item, portion)."""
        food_id = food_uuid("off", code)
        (portion,) = self.as_owner("SELECT id FROM nutrition.portions WHERE food_id=%s", (food_id,))[0]
        user, request, meal, item = (uuid.uuid4() for _ in range(4))
        self.users.append(user)
        for statement, params in (
                ("INSERT INTO public.users (id,name) VALUES (%s, 'ETL condition fixture')", (user,)),
                ("INSERT INTO nutrition.food_favorites (user_id, food_id) VALUES (%s,%s)", (user, food_id)),
                ("INSERT INTO nutrition.meal_requests (user_id,request_id) VALUES (%s,%s)", (user, request)),
                ("""INSERT INTO nutrition.meals (id,user_id,client_request_id,request_hash,consumed_at,timezone,local_date,
                    meal_type,input_method,name,notes) VALUES (%s,%s,%s,sha256('conditions'::bytea),now(),'UTC',
                    current_date,'snack','manual_search','','')""", (meal, user, request)),
                ("""INSERT INTO nutrition.meal_items (id,meal_id,user_id,position,food_id,food_name,brand,quantity,unit,
                    portion_id,weight_g,nutrients,sources,calculation_version,created_at)
                    VALUES (%s,%s,%s,0,%s,'Bedingung Testprodukt','Marke',1,'portion',%s,30,'{"energy_kcal":51}','[]',1,
                    now())""", (item, meal, user, food_id, portion))):
            self.as_owner(statement, params)
        return item, portion

    def saved(self, item, portion):
        return (self.as_owner("SELECT food_id, portion_id, weight_g, nutrients FROM nutrition.meal_items WHERE id=%s",
                              (item,))[0],
                self.as_owner("SELECT count(*) FROM nutrition.food_favorites f JOIN nutrition.meal_items i "
                              "ON i.user_id=f.user_id AND i.food_id=f.food_id WHERE i.id=%s", (item,))[0][0],
                self.as_owner("SELECT count(*) FROM nutrition.portions WHERE id=%s", (portion,))[0][0])

    def decide(self, kind, code, decision, provider="off"):
        return self.db.execute("SELECT nutrition.etl_review_decide(%s, %s, %s, %s, 'Fixture-Entscheidung')",
                               (kind, provider, code, decision)).fetchone()[0]

    def release(self):
        cursor = self.db.execute("SELECT * FROM nutrition.etl_review_release()")
        return dict(zip([column.name for column in cursor.description], cursor.fetchone()))

    def status(self, code):
        return self.as_owner("SELECT status, quality FROM nutrition.foods WHERE id=%s", (food_uuid("off", code),))[0]

    # --- identity and what users saved ------------------------------------------------------------------------------

    def test_ids_favourites_portions_and_meal_snapshots_survive_an_update_and_a_retirement(self):
        product = self.row("Bedingung Testprodukt", serving_size="30 g")
        keeps = [self.row(f"Bleibt Testprodukt {n}") for n in range(3)]
        result, comparison = self.run_off([product, *keeps])
        self.assertEqual(result["counts"]["inserted"], 4)
        self.assertEqual(comparison.summary()["counts"]["added"], 4)
        food_id = food_uuid("off", product["code"])
        item, portion = self.user_saves(product["code"])
        before = self.saved(item, portion)
        self.assertEqual(before[1:], (1, 1))

        # A new release with other names and a new brand, same serving: the same food ID, an `updated` item and a
        # change-history row naming the parts.
        self.next_version()
        renamed = self.row("Bedingung Testprodukt neu", code=product["code"], serving_size="30 g", brands="Andere")
        result, comparison = self.run_off([renamed, *keeps])
        self.assertEqual((result["counts"]["updated"], result["counts"]["unchanged"]), (1, 3))
        (changed,) = [entry for entry in comparison.items if entry.klass == "updated"]
        self.assertEqual((changed.external_id, changed.stable_id), (product["code"], str(food_id)))
        self.assertEqual(changed.parts, ("name", "brand"))
        history = self.db.execute("""SELECT c.food_id, c.parts, c.to_revision FROM nutrition.food_changes c
            JOIN nutrition.food_sources s ON s.id=c.source_id WHERE s.external_id=%s""", (product["code"],)).fetchall()
        self.assertEqual(history, [(food_id, ["name", "brand"], self.version.rsplit(":", 1)[-1])])
        self.assertEqual(self.saved(item, portion), before)  # favourite, portion ID and the nutrient snapshot

        # A rerun of the same release: unchanged, nothing new in the history (one row per dataset version).
        _, comparison = self.run_off([renamed, *keeps])
        self.assertEqual(comparison.summary()["counts"]["unchanged"], 4)
        self.assertEqual(self.db.execute("""SELECT count(*) FROM nutrition.food_changes c JOIN nutrition.food_sources s
            ON s.id=c.source_id WHERE s.external_id=%s""", (product["code"],)).fetchone(), (1,))

        # A complete DE run that no longer reads it: retired (inactive, never deleted); what users saved stays.
        scope = Scope(uuid.uuid4(), "DE", complete=True)
        others = self.others_in("DE")
        mark_seen(self.db, scope.run, "off", "DE", others)
        result, comparison = self.run_off(keeps, scope, seen=others)
        self.assertEqual(comparison.summary()["retirement"]["refused"], False)
        self.assertEqual(retirement(self.db, scope, result, 0.5)["foods_inactivated"], 1)
        self.assertEqual([(entry.klass, entry.reasons) for entry in comparison.items
                          if entry.external_id == product["code"]], [("deactivated", ("not_sold",))])
        self.assertEqual(self.status(product["code"])[0], "inactive")
        self.assertEqual(self.saved(item, portion), before)

        # Back on sale: the same ID again.
        result, _ = self.run_off([renamed], Scope(uuid.uuid4(), "DE", complete=False))
        self.assertEqual((result["restored"], self.status(product["code"])[0]), (1, "active"))

    def complete_de(self, rows):
        """A complete DE run that read `rows` and saw every other active DE food here: (result, comparison, scope)."""
        scope = Scope(uuid.uuid4(), "DE", complete=True)
        others = self.others_in("DE")
        mark_seen(self.db, scope.run, "off", "DE", others)
        result, comparison = self.run_off(rows, scope, seen=others)
        return result, comparison, scope

    def test_a_product_that_leaves_a_release_and_comes_back_is_the_same_food_never_added(self):
        product = self.row("Wiederkehr Testprodukt", serving_size="30 g")
        keeps = [self.row(f"Wiederkehr Bleibt {n}") for n in range(3)]
        self.run_off([product, *keeps])
        food_id = food_uuid("off", product["code"])
        item, portion = self.user_saves(product["code"])
        before = self.saved(item, portion)
        # Release 2 does not have it: a complete DE run retires it (inactive, nothing deleted).
        self.next_version()
        result, _, scope = self.complete_de(keeps)
        self.assertEqual(retirement(self.db, scope, result, 0.5)["foods_inactivated"], 1)
        self.assertEqual(self.status(product["code"])[0], "inactive")
        # Release 3 has it again, renamed, same serving: the old ID, `updated` (restoring DE), never `added`.
        self.next_version()
        back = self.row("Wiederkehr Testprodukt neu", code=product["code"], serving_size="30 g")
        result, comparison, scope = self.complete_de([back, *keeps])
        (entry,) = [entry for entry in comparison.items if entry.external_id == product["code"]]
        self.assertEqual((entry.klass, entry.stable_id, entry.reasons, entry.in_catalog),
                         ("updated", str(food_id), ("restore_market",), True))
        self.assertIn("name", entry.parts)
        self.assertEqual(comparison.summary()["counts"]["added"], 0)
        self.assertEqual((result["counts"]["inserted"], result["counts"]["updated"], result["restored"]), (0, 1, 1))
        self.assertEqual(retirement(self.db, scope, result, 0.5)["unseen_foods"], 0)
        self.assertEqual(self.status(product["code"])[0], "active")
        self.assertEqual(self.as_owner("""SELECT count(DISTINCT s.food_id), count(*) FROM nutrition.food_sources s
            WHERE s.provider='off' AND s.external_id=%s""", (product["code"],)), [(1, 1)])  # no duplicate food
        self.assertEqual(self.as_owner("SELECT markets FROM nutrition.foods WHERE id=%s", (food_id,)), [(["DE"],)])
        self.assertEqual(self.saved(item, portion), before)  # favourite, portion ID and the meal snapshot

    # --- private foods, market scope, nothing outside the comparison ------------------------------------------------

    def test_private_foods_are_untouched_and_never_matched(self):
        product = self.row("Mein Müsli", brands="Hausmarke")
        user, food, source = uuid.uuid4(), uuid.uuid4(), uuid.uuid4()
        self.users.append(user)
        self.custom.append(food)
        self.as_owner("INSERT INTO public.users (id,name) VALUES (%s, 'ETL condition fixture')", (user,))
        self.as_owner("""INSERT INTO nutrition.foods (id, owner_user_id, canonical_name, brand, food_type, quality, markets)
            VALUES (%s, %s, 'Mein Müsli', 'Hausmarke', 'custom', 'user_reported', '{DE}')""", (food, user))
        self.as_owner("""INSERT INTO nutrition.food_sources (id, food_id, provider, external_id, dataset_version,
            license_identifier) VALUES (%s, %s, 'off', %s, 'custom', 'ODbL-1.0')""", (source, food, f"custom-{source}"))
        before = self.snapshot([food])
        self.run_off([product])
        self.next_version()
        _, comparison = self.run_off([self.row("Mein Müsli", code=product["code"], brands="Hausmarke",
                                               nutriments=FAT)])
        self.assertEqual(self.snapshot([food]), before)
        self.assertNotIn(str(food), {entry.stable_id for entry in comparison.items})
        self.assertNotIn(f"custom-{source}", {entry.external_id for entry in comparison.items})
        self.assertNotEqual(food_uuid("off", product["code"]), food)

    def test_a_de_partial_run_does_not_touch_at_and_changes_only_what_the_comparison_lists(self):
        de, both, at = (self.row("Nur DE Testprodukt"), self.row("Beide Testprodukt", ("en:germany", "en:austria")),
                        self.row("Nur AT Testprodukt", ("en:austria",)))
        same = self.row("Gleich Testprodukt")
        self.run_off([de, both, at, same])
        ids = [food_uuid("off", code) for code in self.codes]
        before = self.snapshot(ids)

        # The next release, read in DE with --limit: `de` changes, `both` changes, `same` does not, `at` is not read.
        self.next_version()
        rows = [self.row("Nur DE Testprodukt", code=de["code"], nutriments=SMALL),
                self.row("Beide Testprodukt neu", ("en:germany", "en:austria"), code=both["code"]), same]
        foods = [off_food(row, self.version) for row in rows]
        dry = compare_release(self.db, "off", "DE", foods, False)
        self.assertEqual(compare_release(self.db, "off", "DE", foods, False), dry)  # deterministic
        self.assertEqual(self.snapshot(ids), before)  # the dry run reads only
        _, comparison = self.run_off(rows, Scope(uuid.uuid4(), "DE", complete=False))
        self.assertEqual(comparison.lines(), dry.lines())  # the write did what the dry run said
        after = self.snapshot(ids)

        changed = {food_id for food_id in set(before) | set(after) if before.get(food_id) != after.get(food_id)}
        listed = {str(food_uuid(provider, external_id)) for provider, external_id in comparison.changed()}
        self.assertEqual(changed, listed)  # every changed row is in the comparison, and nothing listed is unchanged
        self.assertEqual(listed, {str(food_uuid("off", de["code"])), str(food_uuid("off", both["code"]))})
        at_id = str(food_uuid("off", at["code"]))
        self.assertEqual(after[at_id], before[at_id])
        self.assertNotIn(at["code"], {entry.external_id for entry in comparison.items})
        self.assertEqual(self.as_owner("SELECT markets FROM nutrition.foods WHERE id=%s",
                                       (food_uuid("off", both["code"]),))[0][0], ["AT", "DE"])

    def markets_of(self, code):
        """(the food's markets, its barcode rows' markets, the retirements recorded for its source)."""
        food_id = food_uuid("off", code)
        (markets,) = self.as_owner("SELECT markets FROM nutrition.foods WHERE id=%s", (food_id,))[0]
        barcodes = [m for (m,) in self.as_owner(
            "SELECT market FROM nutrition.barcodes WHERE food_id=%s ORDER BY market", (food_id,))]
        (retired,) = self.as_owner("""SELECT count(*) FROM nutrition.market_retirements r
            JOIN nutrition.food_sources s ON s.id=r.source_id WHERE s.provider='off' AND s.external_id=%s""", (code,))[0]
        return markets, barcodes, retired

    def test_a_de_run_neither_takes_at_away_nor_adds_it(self):
        """Only a complete market run, through etl_retire_unseen and its share guard, takes a market away. A DE run,
        partial or complete, keeps AT (and its barcode rows, with no retirement recorded) on a food whose AT tag is
        gone, and does not add AT to a food newly tagged AT. A run without a market adds the tagged AT and still
        removes nothing."""
        lost = self.row("AT weg Testprodukt", ("en:germany", "en:austria"))
        gained = self.row("AT neu Testprodukt")
        self.run_off([lost, gained])
        self.assertEqual((self.markets_of(lost["code"]), self.markets_of(gained["code"])),
                         ((["AT", "DE"], ["AT", "DE"], 0), (["DE"], ["DE"], 0)))

        def release(suffix, lost_countries, gained_countries):
            self.next_version()
            return [self.row(f"AT weg Testprodukt {suffix}", lost_countries, code=lost["code"]),
                    self.row(f"AT neu Testprodukt {suffix}", gained_countries, code=gained["code"])]

        for complete in (False, True):
            with self.subTest(complete=complete):
                rows = release(f"de{int(complete)}", ("en:germany",), ("en:germany", "en:austria"))
                dry = compare_release(self.db, "off", "DE", [off_food(row, self.version) for row in rows], complete)
                if complete:
                    result, comparison, scope = self.complete_de(rows)
                    self.assertEqual(retirement(self.db, scope, result, 0.5)["unseen_foods"], 0)
                else:
                    _, comparison = self.run_off(rows, Scope(uuid.uuid4(), "DE", complete=False))
                self.assertEqual([line for line in comparison.lines() if line["external_id"] in self.codes],
                                 [line for line in dry.lines() if line["external_id"] in self.codes])
                for entry in comparison.items:
                    if entry.external_id in (lost["code"], gained["code"]):
                        self.assertEqual((entry.klass, entry.parts), ("updated", ("name",)))  # `markets` unchanged
                self.assertEqual(self.markets_of(lost["code"]), (["AT", "DE"], ["AT", "DE"], 0))
                self.assertEqual(self.markets_of(gained["code"]), (["DE"], ["DE"], 0))

        # A run without a market: the tagged AT is added; the AT of the other food, no longer tagged, stays.
        rows = release("ohne", ("en:germany",), ("en:germany", "en:austria"))
        _, comparison = self.run_off(rows)
        parts = {entry.external_id: entry.parts for entry in comparison.items}
        self.assertEqual((parts[lost["code"]], parts[gained["code"]]), (("name",), ("name", "markets")))
        self.assertEqual(self.markets_of(lost["code"]), (["AT", "DE"], ["AT", "DE"], 0))
        self.assertEqual(self.markets_of(gained["code"]), (["AT", "DE"], ["AT", "DE"], 0))

    # --- review decisions ---------------------------------------------------------------------------------------------

    def test_a_released_reject_keeps_the_product_out(self):
        bad, *keeps = [self.row(f"Abgelehnt Testprodukt {n}") for n in range(3)]
        self.run_off([bad, *keeps])
        self.assertEqual(self.decide("contradictory", bad["code"], "reject"), self.version.rsplit(":", 1)[-1])
        self.assertTrue(self.db.execute("SELECT nutrition.food_open_issues(%s)",
                                        (food_uuid("off", bad["code"]),)).fetchone()[0])  # unreleased: open
        counts = self.release()
        self.assertGreaterEqual(counts["inactivated"], 1)
        self.assertEqual(self.status(bad["code"])[0], "inactive")
        effect = self.as_owner("SELECT effect FROM nutrition.review_decisions WHERE external_id=%s", (bad["code"],))
        self.assertEqual(effect, [("inactivated",)])
        # Any later run holds it back and writes nothing for it; a returning product does not bring it back.
        self.next_version()
        changed = self.row("Abgelehnt Testprodukt 0", code=bad["code"], nutriments=FAT)
        before = self.snapshot([food_uuid("off", bad["code"])])
        _, comparison = self.run_off([changed, *keeps], Scope(uuid.uuid4(), "DE", complete=False))
        self.assertEqual([(entry.klass, entry.reasons) for entry in comparison.items if entry.external_id == bad["code"]],
                         [("held_back", ("review_rejected",))])
        self.assertEqual(self.snapshot([food_uuid("off", bad["code"])]), before)

    def test_a_changed_product_waits_for_review_then_applies_once_accepted(self):
        product = self.row("Geaendert Testprodukt")
        self.run_off([product])
        self.next_version()
        changed = self.row("Geaendert Testprodukt", code=product["code"], nutriments=FAT)  # 170 -> 250 kcal: +47 %
        before = self.snapshot([food_uuid("off", product["code"])])
        _, comparison = self.run_off([changed])
        (held,) = comparison.items
        self.assertEqual((held.klass, held.reasons, held.parts), ("held_back", ("needs_review:kcal",), ("nutrients",)))
        self.assertEqual(self.snapshot([food_uuid("off", product["code"])]), before)  # not written
        review = self.as_owner("SELECT reason, revision FROM nutrition.import_review WHERE external_id=%s",
                               (product["code"],))
        self.assertEqual(review, [("change_needs_review", self.version.rsplit(":", 1)[-1])])
        # Hold is open and never released; accept is released, then the same release applies.
        self.decide("changed_product", product["code"], "hold")
        self.assertGreaterEqual(self.release()["held"], 1)
        _, comparison = self.run_off([changed])
        self.assertEqual(comparison.items[0].klass, "held_back")
        self.decide("changed_product", product["code"], "accept")
        self.release()
        result, comparison = self.run_off([changed])
        self.assertEqual((comparison.items[0].klass, comparison.items[0].reasons), ("updated", ("review_accepted",)))
        self.assertEqual(result["counts"]["updated"], 1)
        history = self.db.execute("""SELECT c.parts, c.old_kcal, c.new_kcal FROM nutrition.food_changes c
            JOIN nutrition.food_sources s ON s.id=c.source_id WHERE s.external_id=%s""", (product["code"],)).fetchall()
        self.assertEqual([(parts, float(old), float(new)) for parts, old, new in history], [(["nutrients"], 170.0, 250.0)])

    def test_bls_rows_rejected_later_stay_and_are_held_back_never_deactivated(self):
        food = bls_row_food(csv_row(BLS_CODE, "Bedingung, BLS-Testlebensmittel"), "py-etl-test:bls_4_0:cond:csv",
                            CURATION)
        self.as_owner("DELETE FROM nutrition.foods WHERE id=%s", (food_uuid("bls", BLS_CODE),))
        self.assertEqual(load_batch(self.db, [food])["inserted"], 1)
        # The next BLS release rejects the row (as H764400, D318): the comparison holds it back, nothing leaves.
        comparison = compare_release(self.db, "bls", None, [], True, rejected=[(BLS_CODE, "macro_mass_exceeds_105_g")])
        (entry,) = [entry for entry in comparison.items if entry.external_id == BLS_CODE]
        self.assertEqual((entry.klass, entry.reasons, entry.in_catalog),
                         ("held_back", ("rejected:macro_mass_exceeds_105_g",), True))
        self.assertEqual(comparison.summary()["counts"]["deactivated"], 0)
        self.assertEqual(self.as_owner("SELECT status FROM nutrition.foods WHERE id=%s",
                                       (food_uuid("bls", BLS_CODE),)), [("active",)])

    # --- the verified guard -------------------------------------------------------------------------------------------

    def test_an_unresolved_conflict_or_review_is_never_verified(self):
        first = self.row("Geprueft Testprodukt")
        self.run_off([first])
        first_id = food_uuid("off", first["code"])
        self.as_owner("UPDATE nutrition.foods SET quality='verified' WHERE id=%s", (first_id,))  # no open issue
        # A second product on the same GTIN: both conflicted, and the verified one goes back.
        second_code = "0" + first["code"]  # the GTIN-14 spelling of the same EAN-13: another product
        second = self.row("Anderes Testprodukt", code=second_code)
        self.run_off([second])
        self.assertEqual(self.status(first["code"]), ("active", "source_reported"))
        for statement in ("UPDATE nutrition.foods SET quality='verified' WHERE id=%s",
                          "UPDATE nutrition.nutrient_values SET quality='verified' WHERE food_id=%s"):
            with self.subTest(statement=statement), self.assertRaises(psycopg.errors.CheckViolation):
                self.as_owner(statement, (first_id,))
        # Resolved: the other product rejected and released; its GTIN is refreshed and the first may be verified.
        self.decide("gtin_conflict", second_code, "reject")
        self.release()
        self.as_owner("UPDATE nutrition.foods SET quality='verified' WHERE id=%s", (first_id,))
        self.assertEqual(self.status(first["code"]), ("active", "verified"))
        # A review row that opens later sets it back.
        self.as_owner("""INSERT INTO nutrition.import_review (provider, external_id, reason, revision, fields, run_id)
            VALUES ('off', %s, 'atwater_deviation', 'fixture', '{}', gen_random_uuid())""", (first["code"],))
        self.assertEqual(self.status(first["code"]), ("active", "source_reported"))

    def test_the_review_tables_and_functions_are_closed_to_the_api(self):
        self.db.execute("SET ROLE ryft_api")
        for statement in ("SELECT count(*) FROM nutrition.food_changes",
                          "SELECT count(*) FROM nutrition.review_decisions",
                          "SELECT nutrition.food_open_issues(gen_random_uuid())",
                          "SELECT nutrition.etl_review_decide('duplicate', 'off', 'x', 'hold', 'n')",
                          "SELECT * FROM nutrition.etl_review_release()"):
            with self.subTest(statement=statement), self.assertRaises(psycopg.errors.InsufficientPrivilege):
                self.db.execute(statement)
        self.db.execute("SET ROLE ryft_nutrition_etl")
        with self.assertRaises(psycopg.errors.InsufficientPrivilege):  # only the two functions write decisions
            self.db.execute("""INSERT INTO nutrition.review_decisions (kind, provider, external_id, decision, note)
                VALUES ('duplicate', 'off', 'x', 'hold', 'n')""")
        with self.assertRaisesRegex(psycopg.errors.InvalidParameterValue, "without an address"):
            self.db.execute("SELECT nutrition.etl_review_decide('duplicate', 'off', 'x', 'hold', 'a@b')")


if __name__ == "__main__":
    unittest.main()
