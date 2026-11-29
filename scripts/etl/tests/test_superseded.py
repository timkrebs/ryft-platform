"""Superseded Foundation foods: the list's validation, the rules of `plan` (standard library only) and, with
RYFT_ETL_TEST_DATABASE_URL, the retiring itself under the ETL role."""

import json
import os
import unittest
import uuid
from collections import Counter
from functools import partial
from pathlib import Path
from tempfile import TemporaryDirectory

from superseded import SUPERSEDED_PATH, IdTracker, Supersession, load_superseded, plan, report
from transform import STAPLES, Reject, usda_food

FOUNDATION_VERSION = "py-etl4:staples3:foundation:" + "0" * 64
SR_LEGACY_VERSION = "py-etl4:staples3:sr-legacy:" + "1" * 64

ENTRY = {"fdc_id": "1000", "successor_fdc_id": "2000", "release": "2026-10-29", "ndb_number": "9003",
         "note": "Apples, raw: same NDB number in both releases"}


def write_list(directory: Path, entries, version=1) -> Path:
    path = directory / "list.json"
    path.write_text(json.dumps({"version": version, "entries": entries}), encoding="utf-8")
    return path


def rows(*ids):
    return [{"fdc_id": id, "description": "Apples, raw", "publication_date": "2026-01-01", "nutrients": [
        {"id": key, "amount": amount} for key, amount in (("1008", 48), ("1003", 0), ("1004", 0), ("1005", 12))]}
        for id in ids]


def tracked(*ids):
    """A tracker that has seen these FDC IDs, all accepted."""
    tracker = IdTracker(partial(usda_food, notes=None))
    for row in rows(*ids):
        tracker(row, "revision")
    return tracker


class ListTests(unittest.TestCase):
    def test_the_shipped_list_loads_and_starts_empty(self):
        self.assertEqual(json.loads(SUPERSEDED_PATH.read_text(encoding="utf-8")), {"version": 1, "entries": []})
        self.assertEqual(load_superseded(), ())

    def test_a_valid_entry_loads(self):
        with TemporaryDirectory() as directory:
            [entry] = load_superseded(write_list(Path(directory), [ENTRY]))
        self.assertEqual(entry, Supersession(**ENTRY))

    def test_invalid_lists_are_refused(self):
        other = {**ENTRY, "fdc_id": "3000", "successor_fdc_id": "1000"}
        cases = {
            "version": ([], 2),
            "same id": ([{**ENTRY, "successor_fdc_id": "1000"}], 1),
            "not digits": ([{**ENTRY, "fdc_id": "10a0"}], 1),
            "leading zero": ([{**ENTRY, "successor_fdc_id": "0200"}], 1),
            "number type": ([{**ENTRY, "fdc_id": 1000}], 1),
            "ndb not digits": ([{**ENTRY, "ndb_number": "n/a"}], 1),
            "date format": ([{**ENTRY, "release": "2026-10"}], 1),
            "not a date": ([{**ENTRY, "release": "2026-13-40"}], 1),
            "empty note": ([{**ENTRY, "note": " "}], 1),
            "extra key": ([{**ENTRY, "reviewed_by": "x"}], 1),
            "missing key": ([{key: value for key, value in ENTRY.items() if key != "note"}], 1),
            "duplicate predecessor": ([ENTRY, {**ENTRY, "successor_fdc_id": "2001"}], 1),
            "chain": ([ENTRY, {**ENTRY, "fdc_id": "2000", "successor_fdc_id": "3000"}], 1),
            "chain the other way": ([ENTRY, other], 1),
        }
        for name, (entries, version) in cases.items():
            with self.subTest(name), TemporaryDirectory() as directory:
                with self.assertRaises(ValueError):
                    load_superseded(write_list(Path(directory), entries, version))

    def test_a_curated_staple_is_neither_retired_nor_a_successor(self):
        staple = sorted(STAPLES["usda"])[0]
        for name, entry in (("predecessor", {**ENTRY, "fdc_id": staple}),
                            ("successor", {**ENTRY, "successor_fdc_id": staple})):
            with self.subTest(name), TemporaryDirectory() as directory:
                with self.assertRaisesRegex(ValueError, f"{staple} is a curated staple"):
                    load_superseded(write_list(Path(directory), [entry]))

    def test_a_broken_file_is_refused(self):
        with TemporaryDirectory() as directory:
            path = Path(directory) / "list.json"
            path.write_text("{", encoding="utf-8")
            with self.assertRaisesRegex(ValueError, "not valid JSON"):
                load_superseded(path)
            path.write_text("[]", encoding="utf-8")
            with self.assertRaises(ValueError):
                load_superseded(path)


class PlanTests(unittest.TestCase):
    entry = Supersession(**ENTRY)

    def test_an_entry_applies_when_the_release_is_whole_and_shows_only_the_successor(self):
        applicable, skipped = plan((self.entry,), "2026-10-29", True, tracked("2000", "5000"))
        self.assertEqual((applicable, dict(skipped)), ([self.entry], {}))

    def test_every_failed_condition_is_skipped_with_its_reason(self):
        cases = {
            "not_an_official_release": ((self.entry,), None, True, tracked("2000")),
            "other_release": ((self.entry,), "2026-04-30", True, tracked("2000")),
            "limited_run": ((self.entry,), "2026-10-29", False, tracked("2000")),
            "predecessor_in_release": ((self.entry,), "2026-10-29", True, tracked("1000", "2000")),
            "successor_missing": ((self.entry,), "2026-10-29", True, tracked("5000")),
        }
        for reason, (entries, release, full, tracker) in cases.items():
            with self.subTest(reason):
                applicable, skipped = plan(entries, release, full, tracker)
                self.assertEqual((applicable, dict(skipped)), ([], {reason: 1}))

    def test_a_rejected_successor_is_skipped(self):
        tracker = IdTracker(partial(usda_food, notes=None))
        broken = {**rows("2000")[0], "nutrients": []}  # no macros: validation rejects it
        with self.assertRaises(Reject):
            tracker(broken, "revision")
        self.assertEqual((tracker.processed, tracker.accepted), ({"2000"}, set()))
        applicable, skipped = plan((self.entry,), "2026-10-29", True, tracker)
        self.assertEqual((applicable, dict(skipped)), ([], {"successor_not_accepted": 1}))

    def test_a_rejected_predecessor_still_counts_as_in_the_release(self):
        tracker = tracked("2000")
        with self.assertRaises(Reject):
            tracker({**rows("1000")[0], "nutrients": []}, "revision")
        applicable, skipped = plan((self.entry,), "2026-10-29", True, tracker)
        self.assertEqual((applicable, dict(skipped)), ([], {"predecessor_in_release": 1}))

    def test_the_report_has_retired_only_for_a_write(self):
        self.assertEqual(report(2, [self.entry], Counter(other_release=1), None),
                         {"listed": 2, "applicable": 1, "skipped": {"other_release": 1}})
        self.assertEqual(report(0, [], Counter(), 0), {"listed": 0, "applicable": 0, "skipped": {}, "retired": 0})


@unittest.skipUnless(os.getenv("RYFT_ETL_TEST_DATABASE_URL"), "requires a disposable migrated PostgreSQL database")
class RetireTests(unittest.TestCase):
    def setUp(self):
        import psycopg
        from import_pg import IMPORT_NAMESPACE
        self.namespace = IMPORT_NAMESPACE
        self.db = self.enterContext(psycopg.connect(os.environ["RYFT_ETL_TEST_DATABASE_URL"], autocommit=True))
        self.db.execute("SET ROLE ryft_nutrition_etl")

    @staticmethod
    def new_id():
        return str(uuid.uuid4().int % 10**17 + 10**17)

    def load(self, *ids, version=FOUNDATION_VERSION):
        from import_pg import load_batch
        self.assertEqual(load_batch(self.db, [usda_food(row, version) for row in rows(*ids)])["inserted"], len(ids))

    def food_id(self, fdc_id):
        return uuid.uuid5(self.namespace, f"usda:{fdc_id}")

    def status(self, fdc_id):
        return self.db.execute("SELECT status FROM nutrition.foods WHERE id=%s", (self.food_id(fdc_id),)).fetchone()[0]

    def retire(self, pairs, predecessors=None):
        from import_pg import retire_superseded
        return retire_superseded(self.db, pairs, predecessors if predecessors is not None else [old for old, _ in pairs])

    def test_retires_once_and_keeps_every_row(self):
        old, new = self.new_id(), self.new_id()
        self.load(old, new)
        self.assertEqual(self.retire([(old, new)]), 1)
        self.assertEqual((self.status(old), self.status(new)), ("inactive", "active"))
        # Nothing is deleted: the food, its source and its nutrients stay for saved meals.
        self.assertEqual(self.db.execute("""SELECT (SELECT count(*) FROM nutrition.food_sources WHERE food_id=%(id)s),
            (SELECT count(*) FROM nutrition.nutrient_values WHERE food_id=%(id)s) > 0""",
                                         {"id": self.food_id(old)}).fetchone(), (1, True))
        self.assertEqual(self.retire([(old, new)]), 0)  # a rerun finds nothing active
        self.assertEqual(self.status(old), "inactive")

    def test_a_predecessor_still_in_the_release_is_skipped(self):
        old, new = self.new_id(), self.new_id()
        self.load(old, new)
        entry = Supersession(old, new, "2026-10-29", "9003", "note")
        applicable, skipped = plan((entry,), "2026-10-29", True, tracked(old, new))
        self.assertEqual((applicable, dict(skipped)), ([], {"predecessor_in_release": 1}))
        self.assertEqual(self.retire([(entry.fdc_id, entry.successor_fdc_id)] if applicable else []), 0)
        self.assertEqual(self.status(old), "active")

    def test_an_sr_legacy_source_is_never_retired(self):
        """SR Legacy FDC IDs are provider `usda` too; only a Foundation source may be retired."""
        legacy, new = self.new_id(), self.new_id()
        self.load(legacy, version=SR_LEGACY_VERSION)
        self.load(new)
        self.assertEqual(self.retire([(legacy, new)]), 0)
        self.assertEqual((self.status(legacy), self.status(new)), ("active", "active"))

    def test_a_missing_or_inactive_successor_retires_nothing(self):
        old, missing, gone = self.new_id(), self.new_id(), self.new_id()
        self.load(old, gone)
        self.db.execute("RESET ROLE")
        self.db.execute("UPDATE nutrition.foods SET status='inactive' WHERE id=%s", (self.food_id(gone),))
        self.db.execute("SET ROLE ryft_nutrition_etl")
        self.assertEqual(self.retire([(old, missing)]), 0)
        self.assertEqual(self.retire([(old, gone)]), 0)
        self.assertEqual(self.status(old), "active")
        entry = Supersession(old, missing, "2026-10-29", "9003", "note")
        applicable, skipped = plan((entry,), "2026-10-29", True, tracked(self.new_id()))
        self.assertEqual((applicable, dict(skipped)), ([], {"successor_missing": 1}))

    def test_owned_and_multi_source_foods_are_untouched(self):
        new, owned, shared, other_usda, listed_pair = (self.new_id() for _ in range(5))
        self.load(new, shared, other_usda, listed_pair)
        user, owned_food = uuid.uuid4(), uuid.uuid4()
        self.db.execute("RESET ROLE")
        self.db.execute("INSERT INTO public.users (id,name) VALUES (%s, 'ETL fixture')", (user,))
        self.db.execute("""INSERT INTO nutrition.foods (id,owner_user_id,canonical_name,food_type,quality)
            VALUES (%s,%s,'Own apple','custom','user_reported')""", (owned_food, user))
        self.db.execute("""INSERT INTO nutrition.food_sources (id,food_id,provider,external_id,dataset_version,license_identifier)
            VALUES (%s,%s,'usda',%s,'v1','CC0-1.0')""", (uuid.uuid4(), owned_food, owned))
        # A second source on the same food: another USDA ID the list does not name, and an OFF barcode.
        for fdc_id, extra in ((shared, ("off", str(uuid.uuid4()))), (other_usda, ("usda", self.new_id()))):
            self.db.execute("""INSERT INTO nutrition.food_sources (id,food_id,provider,external_id,dataset_version,license_identifier)
                VALUES (%s,%s,%s,%s,'v1','CC0-1.0')""", (uuid.uuid4(), self.food_id(fdc_id), *extra))
        # Two listed predecessors on one food are fine: every source is a listed predecessor.
        second = self.new_id()
        self.db.execute("""INSERT INTO nutrition.food_sources (id,food_id,provider,external_id,dataset_version,license_identifier)
            VALUES (%s,%s,'usda',%s,'v1','CC0-1.0')""", (uuid.uuid4(), self.food_id(listed_pair), second))
        self.db.execute("SET ROLE ryft_nutrition_etl")
        pairs = [(owned, new), (shared, new), (other_usda, new), (listed_pair, new)]
        self.assertEqual(self.retire(pairs, [owned, shared, other_usda, listed_pair, second]), 1)
        self.assertEqual([self.status(id) for id in (shared, other_usda, listed_pair)], ["active", "active", "inactive"])
        self.db.execute("RESET ROLE")
        self.assertEqual(self.db.execute("SELECT status FROM nutrition.foods WHERE id=%s", (owned_food,)).fetchone(),
                         ("active",))

    def test_a_listed_but_skipped_id_on_the_same_food_keeps_it_active(self):
        """run() passes the applicable predecessors only: a second source that is listed but not applied blocks it."""
        new, old, skipped_id = self.new_id(), self.new_id(), self.new_id()
        self.load(new, old)
        self.db.execute("RESET ROLE")
        self.db.execute("""INSERT INTO nutrition.food_sources (id,food_id,provider,external_id,dataset_version,license_identifier)
            VALUES (%s,%s,'usda',%s,'v1','CC0-1.0')""", (uuid.uuid4(), self.food_id(old), skipped_id))
        self.db.execute("SET ROLE ryft_nutrition_etl")
        self.assertEqual(self.retire([(old, new)], [old]), 0)
        self.assertEqual(self.status(old), "active")
        self.assertEqual(self.retire([(old, new)], [old, skipped_id]), 1)  # both applicable: the food goes
        self.assertEqual(self.status(old), "inactive")


if __name__ == "__main__":
    unittest.main()
