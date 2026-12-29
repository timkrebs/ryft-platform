#!/usr/bin/env python3
"""The catalog review (D474, migration 0129), without a dashboard. Run as the ETL role (DATABASE_URL).

  python review.py list [--kind KIND ...] [--limit N] [--all] [--releases N]
  python review.py show <provider> <external_id>
  python review.py decide <provider> <external_id> [--kind KIND] --decision accept|reject|hold --note TEXT
  python review.py release [--apply]

`list` and `show` only read (in a read-only transaction). `decide` records one decision through
nutrition.etl_review_decide and changes no catalog row. `release` is a dry run that prints what it would release;
with `--apply` it applies every unreleased accept and reject in one transaction through nutrition.etl_review_release.
A note is free text about the product (1 to 500 characters): never a name, an address or any other personal data.
Every command prints JSON lines and ends with a counts line.
"""

from __future__ import annotations

import argparse
import json
import sys
from collections import defaultdict
from decimal import Decimal

from categorizer import normalize
from comparison import read_only
from off_market import fold, variant_signature

KINDS = ("contradictory", "gtin_conflict", "implausible_kcal", "reference_amount", "changed_product", "outdated",
         "missing_variant", "duplicate")
PROVIDERS = ("off", "usda", "bls")
DECISIONS = ("accept", "reject", "hold")
# nutrition.etl_review_kind (0129): the kind of a review row's reason. Any other reason is `contradictory`.
REASON_KINDS = {"energy_exceeds_950_kcal": "implausible_kcal", "unverified_100g_basis": "reference_amount",
                "change_needs_review": "changed_product"}
NOTE_LIMIT = 500
IMPLAUSIBLE_KCAL = 900  # per 100 g or ml: above it no food is plausible (fat alone is 900)
DEFAULT_RELEASES = 3  # a source not seen in the provider's newest N revisions is outdated
DUPLICATE_LIST = 10


def review_kind(reason: str) -> str:
    return REASON_KINDS.get(reason, "contradictory")


def check_note(text: str) -> str:
    """A note about the product, never about a person: 1 to 500 characters, no `@` (an address)."""
    note = (text or "").strip()
    if not 1 <= len(note) <= NOTE_LIMIT:
        raise ValueError(f"a note of 1 to {NOTE_LIMIT} characters is required")
    if "@" in note:
        raise ValueError("a note must not contain an address (no personal data)")
    return note


# --- Pure groupings (catalog rows: provider, external_id, food_id, name, brand, quantity, unit, variant, revision) --

def missing_variants(rows: list[tuple]) -> list[dict]:
    """Products of one brand and base name (the name without fat, sugar and quantity markers) whose variants differ,
    where a member lacks what tells it apart: a variant key while another member has one, or a pack size while
    another member has one."""
    groups: dict[tuple, list[tuple]] = defaultdict(list)
    for row in rows:
        provider, external_id, food_id, name, brand, quantity, unit, variant, revision = row
        if not fold(brand or ""):
            continue
        stem, signature = variant_signature(name, quantity, unit)
        groups[(fold(brand), stem)].append((row, signature))
    items = []
    for (brand, stem), members in sorted(groups.items()):
        if len({signature for _, signature in members}) < 2:
            continue
        any_variant = any(row[7] for row, _ in members)
        any_pack = any(row[5] is not None for row, _ in members)
        for row, _ in members:
            missing = [part for part, absent, elsewhere in (("variant", not row[7], any_variant),
                                                            ("pack_size", row[5] is None, any_pack))
                       if absent and elsewhere]
            if missing:
                items.append(item("missing_variant", row, {"base_name": stem, "members": len(members),
                                                           "missing": missing}))
    return items


def duplicates(rows: list[tuple]) -> list[dict]:
    """Different foods with the same brand, normalised name, pack size and variant: possibly one product twice."""
    groups: dict[tuple, list[tuple]] = defaultdict(list)
    for row in rows:
        provider, external_id, food_id, name, brand, quantity, unit, variant, revision = row
        if not fold(brand or ""):
            continue
        groups[(fold(brand), normalize(name), str(quantity), unit, variant)].append(row)
    items = []
    for key, members in sorted(groups.items(), key=lambda pair: tuple(str(part) for part in pair[0])):
        if len({row[2] for row in members}) < 2:
            continue
        for row in members:
            others = sorted(other[1] for other in members if other[2] != row[2])[:DUPLICATE_LIST]
            items.append(item("duplicate", row, {"others": others}))
    return items


def item(kind: str, row: tuple, detail: dict) -> dict:
    provider, external_id, food_id, name, brand = row[:5]
    return {"kind": kind, "provider": provider, "external_id": external_id, "food_id": str(food_id) if food_id else None,
            "name": name, "brand": brand or None, "revision": row[8] if len(row) > 8 else None, "detail": detail}


def open_items(items: list[dict], decisions: dict, include_decided: bool) -> list[dict]:
    """Every item without a released accept or reject for its revision (held and unreleased ones carry their
    decision), sorted. `decisions`: (kind, provider, external_id) -> (decision, revision, released)."""
    result = []
    for found in items:
        decision = decisions.get((found["kind"], found["provider"], found["external_id"]))
        settled = decision is not None and decision[2] and decision[0] in ("accept", "reject") \
            and decision[1] == found["revision"]
        if settled and not include_decided:
            continue
        if decision is not None:
            found = {**found, "decision": {"decision": decision[0], "revision": decision[1], "released": decision[2]}}
        result.append(found)
    unique = {(found["kind"], found["provider"], found["external_id"]): found for found in result}
    return [unique[key] for key in sorted(unique)]


# --- Queries (as the ETL role; every read in a read-only transaction) ----------------------------------------------

QUEUE_SQL = """
SELECT nutrition.etl_review_kind(r.reason), r.provider, r.external_id, s.food_id, coalesce(f.canonical_name, r.fields->>'name'),
       coalesce(f.brand, r.fields->>'brand', ''), r.revision, r.reason, r.fields, r.last_seen_at::text
FROM nutrition.import_review r
LEFT JOIN nutrition.food_sources s ON s.provider = r.provider AND s.external_id = r.external_id
LEFT JOIN nutrition.foods f ON f.id = s.food_id
ORDER BY 1, 2, 3, r.reason
"""
GTIN_SQL = """
SELECT s.provider, s.external_id, f.id, f.canonical_name, f.brand, s.revision,
       array_agg(DISTINCT b.gtin || '/' || b.market ORDER BY b.gtin || '/' || b.market)
FROM nutrition.barcodes b JOIN nutrition.food_sources s ON s.id = b.source_id JOIN nutrition.foods f ON f.id = b.food_id
WHERE b.validation_status = 'conflict' AND f.owner_user_id IS NULL
GROUP BY s.provider, s.external_id, f.id, f.canonical_name, f.brand, s.revision
"""
IMPLAUSIBLE_SQL = """
SELECT s.provider, s.external_id, f.id, f.canonical_name, f.brand, s.revision, v.amount::text, v.reference_unit
FROM nutrition.nutrient_values v JOIN nutrition.food_sources s ON s.id = v.source_id JOIN nutrition.foods f ON f.id = v.food_id
WHERE f.owner_user_id IS NULL AND f.status = 'active' AND v.code = 'energy_kcal' AND v.reference_amount = 100
  AND v.amount > %(limit)s
"""
# Missing: no value per 100 for the source at all. Wrong: the basis contradicts the pack (per 100 ml on a pack sold
# by mass, or the reverse).
REFERENCE_SQL = """
SELECT s.provider, s.external_id, f.id, f.canonical_name, f.brand, s.revision,
       CASE WHEN NOT EXISTS (SELECT FROM nutrition.nutrient_values v WHERE v.source_id = s.id AND v.food_id = f.id
                             AND v.reference_amount = 100) THEN 'missing' ELSE 'basis_contradicts_pack' END
FROM nutrition.food_sources s JOIN nutrition.foods f ON f.id = s.food_id
WHERE f.owner_user_id IS NULL AND f.status = 'active'
  AND (NOT EXISTS (SELECT FROM nutrition.nutrient_values v WHERE v.source_id = s.id AND v.food_id = f.id
                   AND v.reference_amount = 100)
       OR (f.package_unit IS NOT NULL AND EXISTS (
           SELECT FROM nutrition.nutrient_values v WHERE v.source_id = s.id AND v.food_id = f.id
             AND v.reference_amount = 100 AND v.code = 'energy_kcal' AND v.reference_unit <> f.package_unit)))
"""
# A source whose revision is not among its provider's newest N (by when a revision was last imported).
OUTDATED_SQL = """
WITH revisions AS (
    SELECT provider, revision, max(imported_at) AS last_import,
           row_number() OVER (PARTITION BY provider ORDER BY max(imported_at) DESC, revision) AS rank
    FROM nutrition.food_sources WHERE revision IS NOT NULL GROUP BY provider, revision
)
SELECT s.provider, s.external_id, f.id, f.canonical_name, f.brand, s.revision, s.imported_at::text
FROM nutrition.food_sources s JOIN nutrition.foods f ON f.id = s.food_id
WHERE f.owner_user_id IS NULL AND f.status = 'active'
  AND NOT EXISTS (SELECT FROM revisions r WHERE r.provider = s.provider AND r.revision = s.revision
                  AND r.rank <= %(releases)s)
"""
CATALOG_SQL = """
SELECT s.provider, s.external_id, f.id, f.canonical_name, f.brand, f.package_quantity::text, f.package_unit,
       f.variant, s.revision
FROM nutrition.foods f JOIN nutrition.food_sources s ON s.food_id = f.id
WHERE f.owner_user_id IS NULL AND f.status = 'active' AND s.provider = 'off'
ORDER BY s.external_id
"""
DECISIONS_SQL = "SELECT kind, provider, external_id, decision, revision, released_at IS NOT NULL FROM nutrition.review_decisions"
PREVIEW_SQL = """
SELECT d.kind, d.decision, count(*),
       count(*) FILTER (WHERE d.decision = 'reject' AND EXISTS (
           SELECT FROM nutrition.food_sources s JOIN nutrition.foods f ON f.id = s.food_id
           WHERE s.provider = d.provider AND s.external_id = d.external_id AND f.status = 'active'
             AND f.owner_user_id IS NULL AND NOT EXISTS (
                 SELECT FROM nutrition.food_sources o WHERE o.food_id = f.id AND o.provider NOT IN ('off', 'usda', 'bls'))))
FROM nutrition.review_decisions d WHERE d.released_at IS NULL
GROUP BY d.kind, d.decision ORDER BY 1, 2
"""


def collect(conn, kinds: list[str], releases: int) -> list[dict]:
    items: list[dict] = []
    if set(kinds) & {"contradictory", "implausible_kcal", "reference_amount", "changed_product"}:
        for kind, provider, external_id, food_id, name, brand, revision, reason, fields, seen in conn.execute(QUEUE_SQL):
            if kind in kinds:
                items.append(item(kind, (provider, external_id, food_id, name, brand, None, None, None, revision),
                                  {"reason": reason, "last_seen_at": seen, "fields": fields}))
    if "gtin_conflict" in kinds:
        for provider, external_id, food_id, name, brand, revision, gtins in conn.execute(GTIN_SQL):
            items.append(item("gtin_conflict", (provider, external_id, food_id, name, brand, None, None, None, revision),
                              {"gtins": list(gtins)}))
    if "implausible_kcal" in kinds:
        for provider, external_id, food_id, name, brand, revision, amount, basis in conn.execute(
                IMPLAUSIBLE_SQL, {"limit": IMPLAUSIBLE_KCAL}):
            items.append(item("implausible_kcal", (provider, external_id, food_id, name, brand, None, None, None, revision),
                              {"kcal": str(Decimal(amount).normalize()), "basis": basis}))
    if "reference_amount" in kinds:
        for provider, external_id, food_id, name, brand, revision, problem in conn.execute(REFERENCE_SQL):
            items.append(item("reference_amount", (provider, external_id, food_id, name, brand, None, None, None, revision),
                              {"problem": problem}))
    if "outdated" in kinds:
        for provider, external_id, food_id, name, brand, revision, imported in conn.execute(
                OUTDATED_SQL, {"releases": releases}):
            items.append(item("outdated", (provider, external_id, food_id, name, brand, None, None, None, revision),
                              {"imported_at": imported, "releases": releases}))
    if set(kinds) & {"missing_variant", "duplicate"}:
        rows = [tuple(row) for row in conn.execute(CATALOG_SQL)]
        if "missing_variant" in kinds:
            items.extend(missing_variants(rows))
        if "duplicate" in kinds:
            items.extend(duplicates(rows))
    return items


def decisions_of(conn) -> dict:
    return {(kind, provider, external_id): (decision, revision, done)
            for kind, provider, external_id, decision, revision, done in conn.execute(DECISIONS_SQL)}


def emit(value: dict) -> None:
    print(json.dumps(value, sort_keys=True, ensure_ascii=False, default=str), flush=True)


def command_list(conn, args) -> None:
    kinds = args.kind or list(KINDS)
    found = open_items(collect(conn, kinds, args.releases), decisions_of(conn), args.all)
    counts: dict[str, int] = defaultdict(int)
    shown: dict[str, int] = defaultdict(int)
    for entry in found:
        counts[entry["kind"]] += 1
        if shown[entry["kind"]] < args.limit:
            shown[entry["kind"]] += 1
            emit(entry)
    emit({"counts": {kind: counts.get(kind, 0) for kind in kinds}, "shown": sum(shown.values())})


SHOW_SQL = {
    "food": """SELECT f.id, f.canonical_name, f.brand, f.food_type, f.status, f.quality, f.markets, f.food_form,
                      f.package_quantity::text, f.package_unit, f.variant, nutrition.food_open_issues(f.id)
               FROM nutrition.food_sources s JOIN nutrition.foods f ON f.id = s.food_id
               WHERE s.provider = %(provider)s AND s.external_id = %(id)s AND f.owner_user_id IS NULL""",
    "source": """SELECT s.id, s.dataset_version, s.revision, s.license_identifier, s.attribution, s.modifications,
                        s.source_updated_at::text, s.imported_at::text
                 FROM nutrition.food_sources s WHERE s.provider = %(provider)s AND s.external_id = %(id)s""",
    "nutrients": """SELECT v.code, v.amount::text, v.reference_amount::text, v.reference_unit, v.method FROM nutrition.nutrient_values v
                    JOIN nutrition.food_sources s ON s.id = v.source_id
                    WHERE s.provider = %(provider)s AND s.external_id = %(id)s ORDER BY v.code""",
    "barcodes": """SELECT b.original_barcode, b.gtin, b.market, b.validation_status FROM nutrition.barcodes b
                   JOIN nutrition.food_sources s ON s.id = b.source_id
                   WHERE s.provider = %(provider)s AND s.external_id = %(id)s ORDER BY b.market, b.gtin""",
    "reviews": """SELECT reason, nutrition.etl_review_kind(reason), revision, fields, first_seen_at::text, last_seen_at::text
                  FROM nutrition.import_review WHERE provider = %(provider)s AND external_id = %(id)s ORDER BY reason""",
    "decisions": """SELECT kind, decision, revision, note, decided_at::text, released_at::text, effect
                    FROM nutrition.review_decisions WHERE provider = %(provider)s AND external_id = %(id)s ORDER BY kind""",
    "changes": """SELECT c.dataset_version, c.from_revision, c.to_revision, c.parts, c.market,
                         c.old_package_quantity::text, c.old_package_unit, c.new_package_quantity::text,
                         c.new_package_unit, c.old_variant, c.new_variant, c.old_kcal::text, c.new_kcal::text,
                         c.changed_at::text
                  FROM nutrition.food_changes c JOIN nutrition.food_sources s ON s.id = c.source_id
                  WHERE s.provider = %(provider)s AND s.external_id = %(id)s ORDER BY c.changed_at DESC LIMIT 20""",
}


def command_show(conn, args) -> None:
    params = {"provider": args.provider, "id": args.external_id}
    shown = {}
    for name, sql in SHOW_SQL.items():
        cursor = conn.execute(sql, params)
        columns = [column.name for column in cursor.description]
        shown[name] = [dict(zip(columns, row, strict=True)) for row in cursor.fetchall()]
    if not shown["food"] and not shown["reviews"]:
        raise ValueError("this product is neither in the catalog nor in the review queue")
    emit({"provider": args.provider, "external_id": args.external_id, **shown})
    emit({"counts": {name: len(rows) for name, rows in shown.items()}})


def item_kinds(conn, provider: str, external_id: str) -> list[str]:
    """The kinds an item is open under without a catalog scan: its review rows and a barcode conflict."""
    kinds = {review_kind(reason) for (reason,) in conn.execute(
        "SELECT reason FROM nutrition.import_review WHERE provider = %s AND external_id = %s", (provider, external_id))}
    if conn.execute("""SELECT 1 FROM nutrition.barcodes b JOIN nutrition.food_sources s ON s.id = b.source_id
                       WHERE s.provider = %s AND s.external_id = %s AND b.validation_status = 'conflict' LIMIT 1""",
                    (provider, external_id)).fetchone():
        kinds.add("gtin_conflict")
    return sorted(kinds)


def command_decide(conn, args) -> None:
    note = check_note(args.note)
    kind = args.kind
    if kind is None:
        kinds = item_kinds(conn, args.provider, args.external_id)
        if len(kinds) != 1:
            raise ValueError("pass --kind: this product is open under "
                             f"{', '.join(kinds) if kinds else 'no review row or conflict'}")
        kind = kinds[0]
    (revision,) = conn.execute("SELECT nutrition.etl_review_decide(%s, %s, %s, %s, %s)",
                               (kind, args.provider, args.external_id, args.decision, note)).fetchone()
    emit({"decided": {"kind": kind, "provider": args.provider, "external_id": args.external_id,
                      "decision": args.decision, "revision": revision or None, "released": False}})
    emit({"counts": {"decided": 1}})


def command_release(conn, args) -> None:
    if not args.apply:
        preview = [{"kind": kind, "decision": decision, "count": count, "would_inactivate": inactivate}
                   for kind, decision, count, inactivate in conn.execute(PREVIEW_SQL)]
        for row in preview:
            emit(row)
        emit({"mode": "dry-run", "counts": {decision: sum(row["count"] for row in preview if row["decision"] == decision)
                                            for decision in DECISIONS},
              "would_inactivate": sum(row["would_inactivate"] for row in preview), "apply": "rerun with --apply"})
        return
    cursor = conn.execute("SELECT * FROM nutrition.etl_review_release()")
    columns = [column.name for column in cursor.description]
    emit({"mode": "applied", "counts": dict(zip(columns, cursor.fetchone(), strict=True))})


def arguments(argv: list[str] | None = None) -> argparse.Namespace:
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    commands = parser.add_subparsers(dest="command", required=True)
    listing = commands.add_parser("list", help="open review items, JSON lines, then counts per kind")
    listing.add_argument("--kind", action="append", choices=KINDS)
    listing.add_argument("--limit", type=int, default=50, help="items printed per kind (all are counted)")
    listing.add_argument("--all", action="store_true", help="also the items with a released decision")
    listing.add_argument("--releases", type=int, default=DEFAULT_RELEASES,
                         help=f"outdated: not seen in the provider's newest N revisions (default {DEFAULT_RELEASES})")
    show = commands.add_parser("show", help="one product: food, provenance, nutrients, barcodes, reviews, history")
    decide = commands.add_parser("decide", help="record accept, reject or hold (no catalog change)")
    for sub in (show, decide):
        sub.add_argument("provider", choices=PROVIDERS)
        sub.add_argument("external_id")
    decide.add_argument("--kind", choices=KINDS, help="needed when the item is open under several kinds")
    decide.add_argument("--decision", choices=DECISIONS, required=True)
    decide.add_argument("--note", required=True, help="about the product only, no personal data (1 to 500 characters)")
    release = commands.add_parser("release", help="dry run of the release; --apply applies it in one transaction")
    release.add_argument("--apply", action="store_true")
    args = parser.parse_args(argv)
    if args.command == "list" and (args.limit < 0 or args.releases < 1):
        parser.error("--limit must be >= 0 and --releases >= 1")
    return args


def main(argv: list[str] | None = None) -> int:
    args = arguments(argv)
    if args.command == "decide":
        try:
            check_note(args.note)  # before connecting
        except ValueError as error:
            print(f"review failed: {error}", file=sys.stderr)
            return 1
    import psycopg  # the requirements; the pure parts above need only the standard library

    from import_pg import connect
    command = {"list": command_list, "show": command_show, "decide": command_decide,
               "release": command_release}[args.command]
    try:
        with connect() as conn:
            if read_only_command(args):
                # Read-only per transaction, never as a session setting: over the session pooler a backend handed
                # on without a reset would keep that setting for the next client.
                with read_only(conn):
                    command(conn, args)
            else:
                command(conn, args)
    except ValueError as error:
        print(f"review failed: {error}", file=sys.stderr)
        return 1
    except psycopg.Error as error:
        print(f"review failed: {database_failure(error.sqlstate)}", file=sys.stderr)
        return 1
    return 0


def read_only_command(args: argparse.Namespace) -> bool:
    return args.command in ("list", "show") or (args.command == "release" and not args.apply)


# The database's own message can carry an external ID (an OFF code is a barcode): only the SQLSTATE and this text
# are printed.
DATABASE_FAILURES = {
    "22023": "a kind, provider, decision or note was refused, or there is nothing to decide for this product",
    "25006": "the command tried to write in a read-only transaction",
    "42501": "permission denied: run as the ETL role",
    "55P03": "the catalog is locked by an import; try again",
}


def database_failure(sqlstate: str | None) -> str:
    if not sqlstate:
        return "database error (connection)"
    return f"database error ({sqlstate}): {DATABASE_FAILURES.get(sqlstate, 'see the SQLSTATE')}"


if __name__ == "__main__":
    sys.exit(main())
