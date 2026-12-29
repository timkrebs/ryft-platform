"""The pure parts of catalog releases (D474): where a resumed run continues and how it proves the source is the
staged one, the counters it carries over, and the checks a staged release must pass. Standard library only; the
database parts are in test_release.py (CI)."""

import unittest
import uuid
from collections import Counter
from types import SimpleNamespace

import comparison
import release as release_module
from comparison import Item
from release import (COMPLETE, INCREMENTAL, LEASE_SECONDS, MAX_DB_BYTES, MAX_REVIEW_SHARE, RELEASE_DUPLICATES,
                     RETIRE_SHARE_CAP, STORED_LABEL_KEYS, ReadCursor, Release, ReleaseKey, ReleaseRefused,
                     check_backup_ref, check_database_size, check_release, lease_blocks, merge_drift, plan_batch,
                     pre_promote_drift, promote, refuse_rollback, require_comparison, restore_tally, retire_drift,
                     review_share, rollback, rollback_drift, run_holder, split_carried, stored_comparison, tally_state)


def rows(*codes):
    return [{"code": code} for code in codes]


def read(cursor, batches):
    return [row["code"] for batch in batches for row in cursor.take(batch)]


def counters():
    tally = SimpleNamespace(outcomes=Counter(), categories=Counter(), rejects=Counter(), warnings=Counter(),
                            review_queue=0)
    split = SimpleNamespace(counts=Counter(), by_private_label=Counter())
    return tally, split


class ReadCursorTests(unittest.TestCase):
    def test_a_fresh_run_takes_every_row_and_digests_them_in_order(self):
        cursor = ReadCursor()
        self.assertEqual(cursor.digest(), "")
        self.assertEqual(read(cursor, [rows("1", "2"), rows("3")]), ["1", "2", "3"])
        self.assertEqual(cursor.rows, 3)
        other = ReadCursor()
        read(other, [rows("1"), rows("2", "3")])
        self.assertEqual(other.digest(), cursor.digest())  # the batch boundaries do not matter, the order does
        reordered = ReadCursor()
        read(reordered, [rows("2", "1", "3")])
        self.assertNotEqual(reordered.digest(), cursor.digest())

    def test_a_resumed_run_skips_the_staged_rows_across_other_batch_sizes(self):
        first = ReadCursor()
        read(first, [rows("1", "2"), rows("3")])  # the aborted run staged 3 rows
        resumed = ReadCursor(first.rows, first.digest())
        self.assertTrue(resumed.skipping)
        self.assertEqual(read(resumed, [rows("1"), rows("2", "3", "4"), rows("5")]), ["4", "5"])
        self.assertFalse(resumed.skipping)
        resumed.finish()
        whole = ReadCursor()
        read(whole, [rows("1", "2", "3", "4", "5")])
        self.assertEqual(resumed.digest(), whole.digest())  # the stored digest goes on as if nothing had stopped

    def test_another_source_is_refused_at_the_resume_point(self):
        first = ReadCursor()
        read(first, [rows("1", "2", "3")])
        resumed = ReadCursor(first.rows, first.digest())
        with self.assertRaisesRegex(ReleaseRefused, "differs from the staged one after 3 rows"):
            read(resumed, [rows("1", "3", "2", "4")])

    def test_a_source_shorter_than_the_staged_rows_is_refused(self):
        first = ReadCursor()
        read(first, [rows("1", "2", "3")])
        resumed = ReadCursor(first.rows, first.digest())
        self.assertEqual(read(resumed, [rows("1", "2")]), [])
        with self.assertRaisesRegex(ReleaseRefused, "ended after 2 rows"):
            resumed.finish()

    def test_a_resume_point_needs_both_parts(self):
        for skip, digest in ((3, ""), (0, "a" * 64), (-1, "")):
            with self.subTest(skip=skip), self.assertRaises(ValueError):
                ReadCursor(skip, digest)


class TallyTests(unittest.TestCase):
    def test_the_counters_survive_a_resume(self):
        tally, split = counters()
        tally.outcomes.update(processed=10, accepted=6, rejected=4)
        tally.rejects.update(atwater_deviation=3, missing_or_invalid_macro=1)
        tally.categories.update(dairy=6)
        tally.warnings.update(low_energy=1)
        tally.review_queue = 3
        split.counts.update(private_label=2, brand=4)
        split.by_private_label.update(milbona=2)
        state = tally_state(tally, split)
        again, again_split = counters()
        restore_tally(state, again, again_split)
        self.assertEqual(vars(again), vars(tally))
        self.assertEqual(vars(again_split), vars(split))
        empty, empty_split = counters()
        restore_tally({}, empty, empty_split)  # a new release starts at zero
        self.assertEqual((sum(empty.outcomes.values()), empty.review_queue), (0, 0))


class CheckTests(unittest.TestCase):
    def state(self, processed, accepted, review_queue):
        return {"outcomes": {"processed": processed, "accepted": accepted}, "review_queue": review_queue}

    def test_a_complete_release_passes(self):
        self.assertIsNone(check_release(self.state(100, 40, 59), 40, MAX_REVIEW_SHARE))

    def test_the_checks(self):
        for state, staged, reason in (
                (self.state(100, 0, 10), 0, "no accepted row"),
                (self.state(100, 40, 10), 39, "39 rows staged for 40 accepted"),
                (self.state(100, 20, 71), 20, "review share 0.710 is above 0.7")):
            with self.subTest(reason=reason):
                self.assertEqual(check_release(state, staged, MAX_REVIEW_SHARE), reason)

    def test_a_compared_release_counts_its_carried_codes_and_its_duplicates(self):
        """With the comparison a release stages the changes and carries the rest: both count, a code read twice
        once."""
        state = {"outcomes": {"processed": 100, "accepted": 40, RELEASE_DUPLICATES: 2}, "review_queue": 10}
        self.assertIsNone(check_release(state, 30, MAX_REVIEW_SHARE, 8))
        self.assertEqual(check_release(state, 30, MAX_REVIEW_SHARE, 9),
                         "30 rows staged and 9 carried for 40 accepted (2 read twice)")
        self.assertIsNone(check_release(self.state(100, 40, 10), 32, MAX_REVIEW_SHARE, 8))

    def test_the_default_review_share_passes_the_measured_de_run(self):
        # report.md, OFF DE at revision 027bc8b2: 435,010 rows; review reasons 258,070 + 1,479 + 27 + 21.
        state = self.state(435_010, 47_011, 258_070 + 1_479 + 27 + 21)
        self.assertAlmostEqual(review_share(state), 0.596761, places=5)
        self.assertIsNone(check_release(state, 47_011, MAX_REVIEW_SHARE))
        self.assertEqual(review_share(self.state(0, 0, 0)), 0.0)


class PromoteGuardTests(unittest.TestCase):
    """What promote() refuses before it touches the database (it is never reached here: no connection)."""

    def test_the_retire_share_is_capped_as_the_database_caps_it(self):
        self.assertEqual(RETIRE_SHARE_CAP, 0.5)  # 0129's etl_retire_unseen
        for share in (0.51, 1.0, -0.1, float("nan"), None):
            with self.subTest(share=share), self.assertRaisesRegex(ReleaseRefused, "from 0 to 0.5"):
                promote(None, uuid.uuid4(), None, share)
            with self.subTest(share=share, rollback=True), self.assertRaisesRegex(ReleaseRefused, "from 0 to 0.5"):
                rollback(None, "off", "DE", share)

    def test_a_backup_reference_is_an_id_or_a_timestamp(self):
        for good in ("2026-12-28T21:00:00Z", "backup-123", "pitr:2026-12-28T21:00:00+01:00", "a" * 200):
            with self.subTest(good=good):
                self.assertEqual(check_backup_ref(good), good)
        self.assertIsNone(check_backup_ref(None))
        for bad in ("", "has space", "a" * 201, "-leading", "semi;colon", "new\nline"):
            with self.subTest(bad=bad), self.assertRaisesRegex(ReleaseRefused, "backup reference"):
                check_backup_ref(bad)
            with self.subTest(bad=bad), self.assertRaisesRegex(ReleaseRefused, "backup reference"):
                promote(None, uuid.uuid4(), None, 0.2, backup_ref=bad)

    def test_a_catalog_dump_is_named_by_the_sha256_of_its_sums(self):
        """RB5: the catalog-only dump (OPERATIONS.md, The first release) is a reference too, exactly dump-sha256:<hex>."""
        good = "dump-sha256:" + "0123456789abcdef" * 4
        self.assertEqual(check_backup_ref(good), good)
        for bad in ("dump-sha256:" + "A" * 64, "dump-sha256:" + "a" * 63, "dump-sha256:" + "a" * 65, "dump-sha256:"):
            with self.subTest(bad=bad), self.assertRaisesRegex(ReleaseRefused, "catalog dump reference"):
                check_backup_ref(bad)


def food(code, *, stamp=None, checksum=b"c"):
    return SimpleNamespace(provider="off", external_id=code, source_updated_at=stamp, checksum=checksum, markets=["DE"])


def item(code, klass, parts=(), reasons=()):
    return Item(code, "00000000-0000-0000-0000-000000000000", klass, tuple(parts), tuple(reasons))


class PlanTests(unittest.TestCase):
    """What a release run stages after the comparison: only what the merge changes; the rest is carried."""

    def test_new_and_changed_are_staged_the_rest_is_carried(self):
        foods = [food("1"), food("2"), food("3"), food("4"), food("5"), food("6"), food("1")]
        items = {"1": item("1", "added"), "2": item("2", "updated", ("nutrients", "name")),
                 "3": item("3", "unchanged"), "4": item("4", "unchanged", reasons=("provenance_backfill",)),
                 "5": item("5", "held_back", ("nutrients",), ("needs_review:kcal",)),
                 "6": item("6", "held_back", reasons=("stale_revision",))}
        plan = plan_batch(foods, set(), items)
        self.assertEqual([(f.external_id, klass, parts) for f, klass, parts in plan.staged],
                         [("1", "added", ()), ("2", "updated", ("nutrients", "name")), ("4", "unchanged", ())])
        self.assertEqual([(f.external_id, klass) for f, klass in plan.carried],
                         [("3", "unchanged"), ("5", "held_back"), ("6", "held_back")])
        self.assertEqual(plan.duplicates, 1)  # "1" twice in the batch: the merge keeps one

    def test_a_code_compared_in_an_earlier_batch_is_a_duplicate(self):
        plan = plan_batch([food("1"), food("2")], {"1"}, {"1": item("1", "added"), "2": item("2", "added")})
        self.assertEqual(([f.external_id for f, *_ in plan.staged], plan.carried, plan.duplicates), (["2"], [], 1))

    def test_the_merges_candidate_is_planned(self):
        old, new = food("1", stamp=SimpleNamespace(timestamp=lambda: 1.0)), food("1", stamp=None)
        newest = food("1", stamp=SimpleNamespace(timestamp=lambda: 2.0), checksum=b"n")
        plan = plan_batch([old, new, newest], set(), {"1": item("1", "updated", ("name",))})
        self.assertIs(plan.staged[0][0], newest)

    def test_a_carried_code_without_content_anywhere_is_staged(self):
        carried = [(food("1"), "unchanged"), (food("2"), "unchanged"), (food("3"), "held_back")]
        release = uuid.uuid4()
        staged, seen = split_carried(carried, {"1": (b"x" * 32, release), "2": (b"y" * 32, None)})
        self.assertEqual([(f.external_id, klass, parts) for f, klass, parts in staged], [("2", "unchanged", ())])
        self.assertEqual(seen, [("1", b"x" * 32, release), ("3", None, None)])  # held back: seen, never merged

    def test_the_stored_comparison_caps_the_label_keys_not_the_count(self):
        keys = [f"label{index:04d}" for index in range(STORED_LABEL_KEYS + 5)]
        summary = {"counts": {"added": 1}, "new_private_labels": len(keys), "new_private_label_keys": keys}
        stored = stored_comparison(summary)
        self.assertEqual((len(stored["new_private_label_keys"]), stored["new_private_labels"]),
                         (STORED_LABEL_KEYS, STORED_LABEL_KEYS + 5))
        small = {**summary, "new_private_label_keys": keys[:3]}
        self.assertIs(stored_comparison(small), small)


class DriftTests(unittest.TestCase):
    """The promote's re-check of the stored comparison against the live catalog: any difference refuses it."""

    comparison = {"retirement": {"active_foods": 100, "unseen_foods": 4}}

    def test_a_catalog_as_compared_passes(self):
        self.assertIsNone(pre_promote_drift(self.comparison, 100, 0, 0, {}))
        self.assertIsNone(pre_promote_drift(self.comparison, 100, 0, 0, {"updated": 0}))
        self.assertIsNone(pre_promote_drift({}, 7, 0, 0))  # no retirement predicted (incremental before 0130 sec. 7)
        self.assertIsNone(merge_drift({"added": 2, "updated": 3}, {"inserted": 2, "updated": 3, "duplicates": 0}))
        self.assertIsNone(retire_drift(self.comparison, 4))
        self.assertIsNone(retire_drift(self.comparison, 3))  # others seen: fewer may go, never more
        self.assertIsNone(retire_drift({"retirement": {"skipped": "incremental"}}, 0))

    def test_every_drift_is_named(self):
        for reason, expected in (
                (pre_promote_drift(self.comparison, 100, 0, 2), "2 staged rows have no comparison class"),
                (pre_promote_drift(self.comparison, 100, 0, 0, {"updated": 1, "added": 2}),
                 "staged rows no longer have the class the comparison gave them (2 added, 1 updated)"),
                (pre_promote_drift(self.comparison, 101, 0, 0), "the market has 101 active foods, the comparison "
                                                                 "counted 100"),
                (pre_promote_drift(self.comparison, 100, 3, 0), "3 foods the release carries unchanged changed"),
                (merge_drift({"added": 2}, {"inserted": 1, "conflict": 1}), "the merge gave {'inserted': 1, "
                                                                            "'updated': 0, 'unchanged': 0, "
                                                                            "'conflict': 1}"),
                (retire_drift(self.comparison, 5), "the retirement takes 5 foods out of the market, the comparison "
                                                   "showed 4")):
            with self.subTest(expected=expected):
                self.assertIsNotNone(reason)
                self.assertIn(expected, reason)

    def test_a_release_without_a_stored_comparison_is_never_promoted(self):
        """CR3: nothing to check the catalog against, so the promote refuses and says how to restage."""
        release_id = uuid.uuid4()
        require_comparison(release_id, {"counts": {}})
        require_comparison(release_id, {})  # stored, if empty: the checks still run against it
        with self.assertRaisesRegex(ReleaseRefused, rf"release {release_id} has no stored comparison.*nothing "
                                                    r"promoted.*--write --stage-only --new-release with the same "
                                                    r"revision and input"):
            require_comparison(release_id, None)

    def test_a_rollback_refuses_a_conflict_or_content_it_did_not_restore(self):
        """CR4: checked in the rollback's transaction, before its commit."""
        self.assertIsNone(rollback_drift({"updated": 1, "unchanged": 2, "duplicates": 0}, {"codes": 3, "differ": 0}))
        self.assertIsNone(rollback_drift({"conflict": 0}, {"codes": 0, "differ": 0}))
        for merged, verify, expected in (
                ({"updated": 1, "conflict": 2}, {"codes": 3, "differ": 0}, "the merge left 2 rows as conflicts"),
                ({"updated": 1, "conflict": 1}, {"codes": 3, "differ": 1}, "the merge left 1 rows as conflicts"),
                ({"updated": 1}, {"codes": 3, "differ": 1}, "1 of the target's 3 codes hold other content")):
            with self.subTest(expected=expected):
                self.assertIn(expected, rollback_drift(merged, verify))
                with self.assertRaisesRegex(ReleaseRefused, f"would not restore its content: {expected}.*nothing "
                                                            "rolled back"):
                    refuse_rollback(uuid.uuid4(), rollback_drift(merged, verify))
        refuse_rollback(uuid.uuid4(), None)


class ReviewDedupeTests(unittest.TestCase):
    """CR11: both write paths keep one review row per product and reason with the newest fields (the last read)."""

    def test_the_release_path_shares_the_batch_paths_helper(self):
        self.assertIs(release_module.unique_reviews, comparison.unique_reviews)
        items = [("1", "atwater_deviation", {"n": 1}), ("2", "atwater_deviation", {"n": 2}),
                 ("1", "atwater_deviation", {"n": 3}), ("1", "change_needs_review", {"n": 4})]
        self.assertEqual(comparison.unique_reviews(items), [("1", "atwater_deviation", {"n": 3}),
                                                            ("2", "atwater_deviation", {"n": 2}),
                                                            ("1", "change_needs_review", {"n": 4})])
        # A later batch's row replaces an earlier one's too (the same key across batches).
        self.assertIn("DO UPDATE SET fields = excluded.fields", release_module.STAGE_REVIEWS_SQL)


class ScopeTests(unittest.TestCase):
    def test_the_scope_is_part_of_the_identity(self):
        complete = ReleaseKey("off", "DE", "r", "a" * 64, "v")
        incremental = ReleaseKey("off", "DE", "r", "a" * 64, "v", INCREMENTAL)
        self.assertEqual(complete.scope, COMPLETE)
        self.assertTrue(complete.matches(Release(uuid.uuid4(), complete, "active")))
        self.assertFalse(incremental.matches(Release(uuid.uuid4(), complete, "active")))
        self.assertTrue(incremental.matches(Release(uuid.uuid4(), incremental, "validated")))


def held(lease, *, live=True, holder=None):
    return Release(uuid.uuid4(), ReleaseKey("off", "DE", "r", "a" * 64, "v"), "staging", lease=lease, lease_live=live,
                   lease_holder=holder)


class LeaseTests(unittest.TestCase):
    """RB1: Cloud Run retries a failed task once (max_retries = 1). The retry is the same execution and task, so it
    takes its dead attempt's live lease over at once; every other run waits for the lease (600 s) as before."""

    def test_the_holder_is_the_execution_and_task(self):
        self.assertEqual(run_holder({"CLOUD_RUN_EXECUTION": "nutrition-etl-job-x7k2p", "CLOUD_RUN_TASK_INDEX": "0"}),
                         "nutrition-etl-job-x7k2p/0")
        self.assertEqual(run_holder({"CLOUD_RUN_EXECUTION": "nutrition-etl-job-x7k2p"}), "nutrition-etl-job-x7k2p/0")
        for env in ({}, {"CLOUD_RUN_EXECUTION": ""}, {"CLOUD_RUN_EXECUTION": "Bad Name"},
                    {"CLOUD_RUN_EXECUTION": "a" * 64}, {"CLOUD_RUN_EXECUTION": "job-1", "CLOUD_RUN_TASK_INDEX": "x"}):
            with self.subTest(env=env):
                self.assertIsNone(run_holder(env))  # outside Cloud Run (or malformed): no takeover

    def test_who_waits_for_a_lease(self):
        mine, other = uuid.uuid4(), uuid.uuid4()
        execution = "nutrition-etl-job-x7k2p/0"
        for current, holder, blocks, why in (
                (held(other, holder=execution), execution, False, "the retry of the same task takes it over"),
                (held(other, holder=execution), "nutrition-etl-job-other/0", True, "another execution waits"),
                (held(other, holder=execution), "nutrition-etl-job-x7k2p/1", True, "another task waits"),
                (held(other, holder=execution), None, True, "a local run waits"),
                (held(other, holder=None), None, True, "two local runs: the second waits"),
                (held(other, holder=None), execution, True, "a lease without holder is nobody's to take"),
                (held(other, live=False, holder="x/0"), None, False, "an expired lease is free"),
                (held(mine, holder=None), None, False, "the run's own lease")):
            with self.subTest(why=why):
                self.assertEqual(lease_blocks(current, mine, holder), blocks)
        self.assertEqual(LEASE_SECONDS, 600)  # the runbook's "wait for the lease (10 min) and rerun"


class DiskTests(unittest.TestCase):
    """RB2: a market write and a promote refuse to start above --max-db-bytes (default 5 GiB of the 8 GB disk)."""

    def test_the_threshold(self):
        self.assertEqual(MAX_DB_BYTES, 5 * 1024**3)
        check_database_size(MAX_DB_BYTES, MAX_DB_BYTES)  # at the threshold: runs
        check_database_size(350 * 1024**2, MAX_DB_BYTES)
        with self.assertRaisesRegex(ReleaseRefused, rf"is {MAX_DB_BYTES + 1} bytes, above --max-db-bytes "
                                                    rf"{MAX_DB_BYTES}.*nothing staged or promoted"):
            check_database_size(MAX_DB_BYTES + 1, MAX_DB_BYTES)
        with self.assertRaisesRegex(ReleaseRefused, "above --max-db-bytes 1000"):
            check_database_size(1001, 1000)


if __name__ == "__main__":
    unittest.main()
