"""COPY catalog batches into transaction-local PostgreSQL staging tables."""

from __future__ import annotations

import json
import os
import re
import uuid
from dataclasses import asdict
from decimal import Decimal
from pathlib import Path

import psycopg
from psycopg.conninfo import conninfo_to_dict
from psycopg.types.json import Jsonb

from categorizer import normalize
from comparison import changed_parts, read_stored
from identity import IMPORT_LOCK, IMPORT_NAMESPACE, food_uuid  # noqa: F401 (IMPORT_NAMESPACE: the tests' import)
# ATTRIBUTIONS: the provider's citation on every source row it writes (transform.ATTRIBUTIONS).
from transform import ATTRIBUTIONS, Food, Portion, modifications, source_revision

MERGE_SQL = Path(__file__).with_name("merge_catalog.sql")
SUPABASE_CA = "/etc/ryft/supabase-ca.crt"
POSTGRES_PORT = 5432
SUPABASE_CONNECTION_KEYS = {"host", "port", "dbname", "user", "password", "sslmode", "sslrootcert"}
SUPABASE_POOLER = re.compile(r"aws-[0-9]+-[a-z0-9-]+\.pooler\.supabase\.com")
SUPABASE_PROJECT = re.compile(r"[a-z0-9]{20}")
STAGING_SQL = """
CREATE TEMP TABLE etl_batch (
    ordinal integer NOT NULL, provider text NOT NULL, external_id text NOT NULL, stable_id uuid NOT NULL,
    version text NOT NULL, source_url text NOT NULL, license text NOT NULL, checksum bytea NOT NULL,
    source_updated_at timestamptz, name text NOT NULL, brand text NOT NULL, food_type text NOT NULL,
    quality text NOT NULL, normalized_brand text NOT NULL, completeness smallint NOT NULL, markets text[] NOT NULL,
    gtin text, names jsonb NOT NULL, nutrients jsonb NOT NULL, category text NOT NULL,
    confidence numeric NOT NULL, score_profile jsonb NOT NULL, portions jsonb NOT NULL,
    is_canonical_staple boolean NOT NULL, canonical_group_key text, food_form text, subtitles jsonb NOT NULL,
    attribution text, density_g_ml numeric, revision text NOT NULL, modifications text[] NOT NULL,
    package_quantity numeric, package_unit text, variant text, changes text[], change_market text
) ON COMMIT DROP
"""


def validate_supabase_dsn(dsn: str) -> dict[str, str]:
    """Validate hosted TCP options before libpq attempts authentication."""
    host = os.environ.get("SUPABASE_POOLER_HOST", "")
    project = os.environ.get("SUPABASE_PROJECT_REF", "")
    if not SUPABASE_POOLER.fullmatch(host) or not SUPABASE_PROJECT.fullmatch(project):
        raise ValueError("configure the approved Supabase pooler host and project for Cloud Run")
    try:
        params = conninfo_to_dict(dsn)
    except psycopg.ProgrammingError:
        raise ValueError("Cloud Run DATABASE_URL is not a valid PostgreSQL connection string") from None
    if params.keys() - SUPABASE_CONNECTION_KEYS or os.environ.get("PGSERVICE"):
        raise ValueError("Cloud Run DATABASE_URL has unsupported PostgreSQL connection settings")
    if params.get("host") != host or params.get("port") != str(POSTGRES_PORT):
        raise ValueError("Cloud Run DATABASE_URL must use the approved Supabase session pooler")
    if params.get("dbname") != "postgres" or not re.fullmatch(rf"[a-zA-Z0-9_]+\.{project}", params.get("user", "")):
        raise ValueError("Cloud Run DATABASE_URL must name the approved Supabase database and project login")
    if params.get("sslmode") != "verify-full" or params.get("sslrootcert", SUPABASE_CA) != SUPABASE_CA:
        raise ValueError("Cloud Run DATABASE_URL requires sslmode=verify-full and the bundled Supabase CA")
    return {**params, "sslrootcert": SUPABASE_CA, "hostaddr": "", "gssencmode": "disable"}


def connect() -> psycopg.Connection:
    """Use verified hosted TCP, a native Cloud SQL socket, or a local libpq DSN."""
    instance = os.environ.get("INSTANCE_CONNECTION_NAME")
    dsn = os.environ.get("DATABASE_URL")
    options = {"connect_timeout": 10, "application_name": "nutrition-etl", "client_encoding": "UTF8"}
    if instance:
        if dsn or not re.fullmatch(r"[a-z0-9.-]+:[a-z0-9-]+:[a-z0-9-]+", instance):
            raise ValueError("use a valid INSTANCE_CONNECTION_NAME without DATABASE_URL")
        user = os.environ.get("PGUSER")
        database = os.environ.get("PGDATABASE")
        if not user or not database:
            raise ValueError("PGUSER and PGDATABASE are required with the Cloud SQL socket")
        return psycopg.connect(host=f"/cloudsql/{instance}", hostaddr="", port=POSTGRES_PORT, user=user, dbname=database,
                               autocommit=True, **options)
    if not dsn:
        raise ValueError("set DATABASE_URL or configure the Cloud SQL socket")
    if os.environ.get("CLOUD_RUN_JOB") or os.environ.get("K_SERVICE"):
        return psycopg.connect(autocommit=True, **options, **validate_supabase_dsn(dsn))
    return psycopg.connect(dsn, autocommit=True, **options)


def measure_text(value: float | None) -> str | None:
    """One spelling per number, so 110, 110.0 and 1.1e2 give the same portion ID."""
    return None if value is None else format(Decimal(str(value)).normalize(), "f")


def source_portion_uuid(namespace: uuid.UUID, key: str, portion: Portion) -> uuid.UUID:
    """A keyed portion keeps its ID while its measure is unchanged.

    The measure is part of the ID: a source that changes a portion's grams or millilitres
    gets a new ID and the old one is retired. A selection saved against the old ID is
    then rejected instead of silently logging the new amount.
    """
    measure = {"unit": portion.unit, "weight_g": measure_text(portion.weight_g), "volume_ml": measure_text(portion.volume_ml)}
    return uuid.uuid5(namespace, f"source-portion:{key}|{json.dumps(measure, sort_keys=True)}")


def staging_row(food: Food, ordinal: int, changes: list[str] | None = None, market: str | None = None) -> tuple:
    """One etl_batch row. `changes` are the parts an update changes (comparison.changed_parts, read in the batch's
    transaction), for the change history (nutrition.food_changes). `market` is the run's market: the history's, and
    the one retired market an update may write back (merge_catalog.sql)."""
    off = food.provider == "off"
    if off:
        url, license_id, food_type = (
            f"https://world.openfoodfacts.org/product/{food.external_id}", "ODbL-1.0", "branded"
        )
    elif food.provider == "usda":
        url, license_id, food_type = (
            f"https://fdc.nal.usda.gov/food-details/{food.external_id}/nutrients", "CC0-1.0", "generic"
        )
    elif food.provider == "bls":
        url, license_id, food_type = "https://doi.org/10.25826/Data20251217-134202-0", "CC-BY-4.0", "generic"
    else:
        raise ValueError("unsupported catalog provider")
    names = [
        {"lang": lang, "label": label, "normalized": normalize(label), "alias": alias}
        for pairs, alias in ((food.names, False), (food.aliases, True))
        for lang, label in pairs
    ]
    namespace = food_uuid(food.provider, food.external_id)
    portions = []
    for portion in food.portions:
        data = asdict(portion)
        # The legacy text stays in the payload: the merge compares it with the Go importer's manual rows.
        legacy_label = data["legacy_label"] or portion.label
        legacy = {"label": legacy_label, "unit": portion.unit, "weight_g": portion.weight_g, "volume_ml": portion.volume_ml}
        legacy_id = uuid.uuid5(namespace, "portion:" + json.dumps(legacy, sort_keys=True))
        key = portion.source_portion_id or portion.portion_key
        portion_id = source_portion_uuid(namespace, key, portion) if key else legacy_id
        if off:
            data["labels"] = {"de": "Portion", "en": "Serving"}
        portions.append({**data, "id": str(portion_id), "legacy_id": str(legacy_id)})
    return (
        ordinal, food.provider, food.external_id, namespace,
        food.version, url, license_id, food.checksum, food.source_updated_at, food.name, food.brand, food_type,
        "warnings" if food.warnings else "source_reported", normalize(food.brand), food.completeness, food.markets, food.gtin, Jsonb(names),
        Jsonb([{"code": n.code, "amount": n.amount, "method": n.method, "basis": food.reference_unit} for n in food.nutrients]), food.category.name,
        food.category.confidence, Jsonb(food.category.profile), Jsonb(portions), food.is_canonical_staple,
        food.canonical_group_key, food.food_form, Jsonb(food.subtitles),
        food.attribution or ATTRIBUTIONS.get(food.provider), food.density_g_ml,
        source_revision(food.version), modifications(food), food.package_quantity, food.package_unit, food.variant,
        changes, market,
    )


def batch_changes(cursor, foods: list[Food], market: str | None = None) -> dict[tuple[str, str], list[str]]:
    """The changed parts of every food of the batch the catalog holds with another checksum, read in the batch's own
    transaction under the import lock, so the change history names what this merge overwrites."""
    changes = {}
    for provider in sorted({food.provider for food in foods}):
        stored = read_stored(cursor, provider, [food.external_id for food in foods if food.provider == provider])
        for food in foods:
            if food.provider == provider and (found := stored.get(food.external_id)) and found.checksum != food.checksum:
                changes[(provider, food.external_id)] = changed_parts(found, food, market)
    return changes


def load_batch(conn: psycopg.Connection, foods: list[Food], market: str | None = None) -> dict[str, int]:
    if not foods:
        return {}
    with conn.transaction(), conn.cursor() as cursor:
        cursor.execute("SELECT pg_advisory_xact_lock(%s::bigint)", (IMPORT_LOCK,))
        changes = batch_changes(cursor, foods, market)
        cursor.execute(STAGING_SQL)
        with cursor.copy("COPY etl_batch FROM STDIN") as copy:
            for i, food in enumerate(foods):
                copy.write_row(staging_row(food, i, changes.get((food.provider, food.external_id)), market))
        cursor.execute(MERGE_SQL.read_text(), prepare=False)
        while cursor.nextset():
            pass
        return dict(cursor.fetchall())


# The review queue and the market scope (0129). Each call is one transaction under the import lock, like a batch.
REVIEW_SQL = """
INSERT INTO nutrition.import_review (provider, external_id, revision, reason, fields, run_id)
SELECT %(provider)s, r.external_id, %(revision)s, r.reason, r.fields, %(run)s
FROM jsonb_to_recordset(%(items)s) r(external_id text, reason text, fields jsonb)
ON CONFLICT (provider, external_id, reason)
DO UPDATE SET revision=excluded.revision, fields=excluded.fields, run_id=excluded.run_id, last_seen_at=now()
"""


def unique_reviews(items: list[tuple[str, str, dict]]) -> list[tuple[str, str, dict]]:
    """One item per (external ID, reason), the review queue's key (and so per kind, which the reason decides): the
    last one's fields, in the order the keys first appear. The same product twice in one batch (OFF has duplicate
    codes) would otherwise reach one upsert twice, which PostgreSQL refuses for the whole statement."""
    found: dict[tuple[str, str], dict] = {}
    for external_id, reason, fields in items:
        found[(external_id, reason)] = fields
    return [(external_id, reason, fields) for (external_id, reason), fields in found.items()]


def write_reviews(conn: psycopg.Connection, provider: str, revision: str, run: uuid.UUID,
                  items: list[tuple[str, str, dict]]) -> int:
    """Upsert the rejected rows (external ID, reason, minimal fields) of one batch into the review queue. A rerun of
    the same product and reason updates its one row (revision, fields, last_seen_at, run_id), so the queue holds one
    row per product and reason, never one per run; a duplicate within the batch is written once. Nothing to write,
    no call."""
    if not items:
        return 0
    payload = [{"external_id": external_id, "reason": reason, "fields": fields}
               for external_id, reason, fields in unique_reviews(items)]
    with conn.transaction(), conn.cursor() as cursor:
        cursor.execute("SELECT pg_advisory_xact_lock(%s::bigint)", (IMPORT_LOCK,))
        cursor.execute(REVIEW_SQL, {"provider": provider, "revision": revision, "run": run, "items": Jsonb(payload)})
        return cursor.rowcount


def mark_seen(conn: psycopg.Connection, run: uuid.UUID | None, provider: str, market: str,
              external_ids: list[str]) -> int:
    """Tell the catalog that these accepted rows are in `market` in this run. With a run (a complete market run) they
    are recorded as seen, so the retirement after the run spares them; without one (a partial run) nothing is
    recorded. Either way a row an earlier run retired from the market gets it back. Returns the rows restored."""
    if not external_ids:
        return 0
    with conn.transaction(), conn.cursor() as cursor:
        cursor.execute("SELECT pg_advisory_xact_lock(%s::bigint)", (IMPORT_LOCK,))
        cursor.execute("SELECT nutrition.etl_mark_seen(%s, %s, %s, %s)", (run, provider, market, external_ids))
        return int(cursor.fetchone()[0])


def mark_rejected(conn: psycopg.Connection, run: uuid.UUID, provider: str, market: str, external_ids: list[str]) -> int:
    """Tell the catalog that a complete market run read these rows but rejected them. They still leave the market at
    the retirement, recorded as `rejected` instead of `not_sold`, and count towards its share guard. Returns the rows
    recorded (those the catalog holds)."""
    if not external_ids:
        return 0
    with conn.transaction(), conn.cursor() as cursor:
        cursor.execute("SELECT pg_advisory_xact_lock(%s::bigint)", (IMPORT_LOCK,))
        cursor.execute("SELECT nutrition.etl_mark_rejected(%s, %s, %s, %s)", (run, provider, market, external_ids))
        return int(cursor.fetchone()[0])


def retire_unseen(conn: psycopg.Connection, run: uuid.UUID, provider: str, market: str, max_share: float) -> dict:
    """After a complete, validated market run: the provider's public foods in `market` that the run did not accept
    lose the market (and its barcode rows); a food left without any market becomes inactive. `rejected_foods` were
    read but rejected, `not_sold_foods` not read at all. The function refuses, changing nothing, when more than
    `max_share` (at most 0.5) of the market's active foods would go, both kinds together (a broken source, not
    churn)."""
    with conn.transaction(), conn.cursor() as cursor:
        cursor.execute("SELECT pg_advisory_xact_lock(%s::bigint)", (IMPORT_LOCK,))
        cursor.execute("SELECT * FROM nutrition.etl_retire_unseen(%s, %s, %s, %s)", (run, provider, market, max_share))
        names = [column.name for column in cursor.description]
        return dict(zip(names, cursor.fetchone(), strict=True))
