"""review.py against a fake connection (standard library only): the read-only commands read in a read-only
transaction, never a session setting."""

import io
import re
import sys
import types
import unittest
from contextlib import contextmanager, redirect_stderr, redirect_stdout
from pathlib import Path
from unittest import mock

import comparison
import review

ETL = Path(__file__).resolve().parents[1]
CODE = "4012345678901"  # an EAN-13: what an OFF external ID is


class FakeError(Exception):
    """psycopg.Error as review.main reads it: a SQLSTATE and the server's message (which may name the code)."""

    def __init__(self, sqlstate, message):
        super().__init__(message)
        self.sqlstate = sqlstate
        self.diag = types.SimpleNamespace(message_primary=message)


class FakeCursor:
    def __init__(self, rows=()):
        self.rows = list(rows)
        self.description = [types.SimpleNamespace(name=f"c{i}") for i in range(len(self.rows[0]) if self.rows else 0)]

    def __iter__(self):
        return iter(self.rows)

    def fetchall(self):
        return self.rows

    def fetchone(self):
        return self.rows[0] if self.rows else None


class FakeConn:
    """Records every statement, BEGIN and COMMIT included. `answers`: (substring, rows or an exception)."""

    def __init__(self, answers=()):
        self.answers, self.log = list(answers), []

    def __enter__(self):
        return self

    def __exit__(self, *exc):
        return False

    @contextmanager
    def transaction(self):
        self.log.append("BEGIN")
        yield
        self.log.append("COMMIT")

    def execute(self, sql, params=None):
        self.log.append(" ".join(sql.split()))
        for needle, answer in self.answers:
            if needle in sql:
                if isinstance(answer, Exception):
                    raise answer
                return FakeCursor(answer)
        return FakeCursor()


def run(argv, conn):
    """review.main with the fake connection; psycopg and import_pg are stand-ins (no package needed)."""
    fake_psycopg = types.ModuleType("psycopg")
    fake_psycopg.Error = FakeError
    fake_import_pg = types.ModuleType("import_pg")
    fake_import_pg.connect = lambda: conn
    out, err = io.StringIO(), io.StringIO()
    with mock.patch.dict(sys.modules, {"psycopg": fake_psycopg, "import_pg": fake_import_pg}), \
            redirect_stdout(out), redirect_stderr(err):
        code = review.main(argv)
    return code, out.getvalue(), err.getvalue()


class ReadOnlyTests(unittest.TestCase):
    def test_the_read_commands_run_in_one_read_only_transaction(self):
        for argv in (["list"], ["show", "off", CODE], ["release"]):
            with self.subTest(argv=argv):
                conn = FakeConn([("nutrition.food_open_issues(f.id)", [("food",)])])  # `show` finds the food
                code, _, err = run(argv, conn)
                self.assertEqual(code, 0, err)
                self.assertEqual(conn.log[:2], ["BEGIN", "SET TRANSACTION READ ONLY"])
                self.assertEqual(conn.log[-1], "COMMIT")
                self.assertEqual(conn.log.count("BEGIN"), 1)
                self.assertFalse([sql for sql in conn.log if "SESSION" in sql.upper()])

    def test_the_writing_commands_are_not_read_only(self):
        for argv, needle, rows in ((["decide", "off", CODE, "--kind", "duplicate", "--decision", "hold", "--note", "n"],
                                    "etl_review_decide", [("r1",)]),
                                   (["release", "--apply"], "etl_review_release", [(0,)])):
            with self.subTest(argv=argv):
                conn = FakeConn([(needle, rows)])
                code, _, err = run(argv, conn)
                self.assertEqual(code, 0, err)
                self.assertFalse([sql for sql in conn.log if "READ ONLY" in sql.upper()])

    def test_comparison_reads_begin_read_only(self):
        conn = FakeConn()
        with comparison.read_only(conn):
            conn.execute("SELECT 1")
        self.assertEqual(conn.log, ["BEGIN", "SET TRANSACTION READ ONLY", "SELECT 1", "COMMIT"])

    def test_no_session_wide_read_only_setting_is_left(self):
        for name in ("run_etl.py", "review.py", "comparison.py", "import_pg.py"):
            with self.subTest(file=name):
                found = re.search(r"(?i)SET\s+SESSION\s+CHARACTERISTICS", (ETL / name).read_text(encoding="utf-8"))
                self.assertIsNone(found)


if __name__ == "__main__":
    unittest.main()
