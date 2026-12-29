"""The import comparison (D474): what a run would do to the catalog, food by food, before it does it.

Standard library only: every database read goes through a connection the caller passes (psycopg in the ETL), in a
read-only transaction. A dry run with a database and every write compare first; the write then applies only what the
comparison lets through. The release path (PR B) calls `compare_release`.

Classes (closed): `added` (no source row yet), `updated` (the checksum differs; `parts` says what changed),
`unchanged`, `held_back` (the write leaves the catalog as it is: a rejected or skipped row, a change that needs
review, a released `reject` decision, a stale revision, an occupied ID, a BLS/USDA row no longer in the source, a
retirement the share guard refuses) and `deactivated` (a complete market run takes the market from a food it did
not accept). Lines carry catalog data only: IDs, class, parts and reason codes.
"""

from __future__ import annotations

import json
from collections import Counter
from contextlib import contextmanager
from dataclasses import dataclass, field, replace
from datetime import datetime
from decimal import Decimal
from typing import IO

from identity import food_uuid
from off_market import fold, private_label
from transform import ATTRIBUTIONS, Food, modifications, source_revision

CLASSES = ("added", "updated", "unchanged", "held_back", "deactivated")
# The changed parts of an updated food, in this order. The same closed vocabulary as nutrition.food_changes.parts
# (0129). `formulation` (ingredients) is reserved: no source the ETL reads projects ingredients, so it is never
# emitted. `other` means the checksum changed in a part not listed (portions, aliases, category, density) and no
# listed part changed.
PARTS = ("nutrients", "formulation", "pack_size", "variant", "form", "name", "brand", "markets", "other")
# A change from the source that may be another product under the same code (OFF only, and only when our transform
# is the same on both sides: a change our code makes is reviewed in its pull request). Held back, queued as
# `change_needs_review`, applied once a released `accept` names the revision.
REVIEW_KCAL_FRACTION = 0.30
REVIEW_KCAL_FLOOR = 20.0
CHANGE_REVIEW_REASON = "change_needs_review"
# The held-back reasons the write filters out. The others (stale revision, occupied ID) are passed to the merge,
# which writes nothing for them, so its outcome counts stay as they were.
WITHHELD = ("review_rejected", "needs_review:")
READ_CHUNK = 5_000  # external IDs per read of the rejected rows
NINE = Decimal("1e-9")
SIX = Decimal("1e-6")


@dataclass(frozen=True)
class Stored:
    """A source row as the catalog holds it, with its food's fields and this source's nutrients per 100."""

    external_id: str
    source_id: str
    food_id: str
    checksum: bytes | None
    dataset_version: str
    revision: str | None
    source_updated_at: datetime | None
    attribution: str | None
    modifications: tuple[str, ...]
    status: str
    markets: tuple[str, ...]
    name: str
    brand: str
    food_form: str | None
    package: tuple[Decimal | None, str | None]
    variant: str | None
    nutrients: dict  # (code, basis) -> Decimal
    conflicted: bool
    retired: tuple[str, ...] = ()  # the markets a retirement took from this source (0129 etl_retired_markets)


@dataclass(frozen=True)
class Decision:
    kind: str
    decision: str
    revision: str | None
    released: bool


@dataclass
class CatalogRead:
    """One batch's view of the catalog: its source rows, the stable IDs already taken by a food without that source,
    the review decisions, and the (GTIN, market) pairs an active public food already holds."""

    stored: dict = field(default_factory=dict)
    occupied: set = field(default_factory=set)
    decisions: dict = field(default_factory=dict)
    gtins: set = field(default_factory=set)


@dataclass(frozen=True)
class Item:
    external_id: str
    stable_id: str
    klass: str
    parts: tuple[str, ...] = ()
    reasons: tuple[str, ...] = ()
    in_catalog: bool = False

    def line(self, provider: str, market: str | None) -> dict:
        return {"provider": provider, "market": market, "external_id": self.external_id, "stable_id": self.stable_id,
                "class": self.klass, "parts": list(self.parts), "reasons": list(self.reasons),
                "in_catalog": self.in_catalog}


@dataclass(frozen=True)
class Comparison:
    provider: str
    market: str | None
    complete: bool
    items: tuple[Item, ...]
    duplicates: int = 0
    new_brands: int = 0
    new_private_labels: tuple[str, ...] = ()
    retirement: dict | None = None

    def summary(self) -> dict:
        """Counts per class, reason codes per class, changed parts of the updated foods, the new brands and private
        labels among the added ones, and the market's retirement as the comparison sees it. Deterministic."""
        counts = Counter(item.klass for item in self.items)
        reasons: dict[str, Counter] = {klass: Counter() for klass in CLASSES}
        parts = Counter()
        for item in self.items:
            reasons[item.klass].update(item.reasons)
            if item.klass == "updated":
                parts.update(item.parts)
        result = {"provider": self.provider, "market": self.market, "complete": self.complete,
                  "counts": {klass: counts.get(klass, 0) for klass in CLASSES}, "duplicates": self.duplicates,
                  "reasons": {klass: dict(sorted(found.items())) for klass, found in reasons.items() if found},
                  "parts": {part: parts[part] for part in PARTS if parts[part]},
                  "new_brands": self.new_brands, "new_private_labels": len(self.new_private_labels),
                  "new_private_label_keys": list(self.new_private_labels)}
        if self.retirement is not None:
            result["retirement"] = dict(self.retirement)
        return result

    def lines(self) -> list[dict]:
        return [item.line(self.provider, self.market) for item in self.items]

    def write_jsonl(self, stream: IO[str]) -> int:
        for line in self.lines():
            stream.write(json.dumps(line, sort_keys=True, ensure_ascii=False) + "\n")
        return len(self.items)

    def changed(self) -> set[tuple[str, str]]:
        """(provider, external ID) of every item the write may change: added, updated, deactivated, and unchanged
        rows whose provenance or market the write fills in."""
        return {(self.provider, item.external_id) for item in self.items
                if item.klass in ("added", "updated", "deactivated")
                or (item.klass == "unchanged" and set(item.reasons) & {"provenance_backfill", "restore_market"})}


# --- Pure rules ---------------------------------------------------------------------------------------------------

def decimal(value, places: Decimal = NINE) -> Decimal | None:
    """One spelling per amount: the float as written, rounded as the column stores it (numeric(20,9), (16,6))."""
    if value is None:
        return None
    return (Decimal(value) if isinstance(value, str) else Decimal(repr(float(value)))).quantize(places)


def new_nutrients(food: Food) -> dict:
    return {(n.code, food.reference_unit): decimal(n.amount) for n in food.nutrients}


def food_level(stored: Stored, food: Food) -> bool:
    """The merge writes a food's own fields only when the source belongs to the food of its own ID (a source moved
    to another canonical food keeps that food's fields), so only then do those parts change."""
    return stored.food_id == str(food_uuid(food.provider, food.external_id))


def package(food: Food) -> tuple[Decimal | None, str | None]:
    return decimal(food.package_quantity, SIX), food.package_unit


def written_markets(stored: Stored, food: Food, market: str | None) -> tuple[str, ...]:
    """The food's markets the merge writes for an update (merge_catalog.sql). An update never removes a market (only
    etl_retire_unseen does): the stored ones stay. A market run adds its own market when the release tags it, and
    nothing else, so a DE run leaves AT as it is, tagged or not. A run without a market adds the release's markets
    except those a retirement took from this source (only that market's own run gives one back)."""
    if market is not None:
        added = {market} & set(food.markets)
    else:
        added = {m for m in food.markets if m not in stored.retired}
    return tuple(sorted(set(stored.markets) | added))


def changed_parts(stored: Stored, food: Food, market: str | None = None) -> list[str]:
    """What an update changes, in PARTS order. Empty when the checksum is the same. `market` is the run's market."""
    if stored.checksum == food.checksum:
        return []
    found = set()
    if stored.nutrients != new_nutrients(food):
        found.add("nutrients")
    if food_level(stored, food):
        for part, old, new in (("name", stored.name, food.name), ("brand", stored.brand, food.brand),
                               ("pack_size", stored.package, package(food)), ("variant", stored.variant, food.variant),
                               ("form", stored.food_form, food.food_form),
                               ("markets", tuple(sorted(stored.markets)), written_markets(stored, food, market))):
            if old != new:
                found.add(part)
    return [part for part in PARTS if part in found] or ["other"]


def transform_of(version: str) -> str:
    """The dataset version without its source revision: pipeline and transform (`py-etl4:off:off2`)."""
    return version.rsplit(":", 1)[0]


def kcal(nutrients: dict) -> tuple[str, Decimal] | None:
    for (code, basis), amount in sorted(nutrients.items()):
        if code == "energy_kcal":
            return basis, amount
    return None


def review_change(stored: Stored, food: Food) -> list[str]:
    """The reasons an OFF update needs review before it is applied: the energy moves by more than 30 % and more
    than 20 kcal per 100, the basis moves between g and ml, or a pack size, variant or form that both sides state
    differs. A first value (a field added by a newer transform) is no reason, and nothing is a reason when our
    transform differs between the two versions."""
    if food.provider != "off" or transform_of(stored.dataset_version) != transform_of(food.version):
        return []
    reasons = []
    old, new = kcal(stored.nutrients), kcal(new_nutrients(food))
    if old and new:
        if old[0] != new[0]:
            reasons.append("basis")
        elif abs(new[1] - old[1]) > max(old[1] * Decimal(str(REVIEW_KCAL_FRACTION)), Decimal(str(REVIEW_KCAL_FLOOR))):
            reasons.append("kcal")
    if food_level(stored, food):
        for reason, before, after in (("pack_size", stored.package[0], package(food)[0]),
                                      ("variant", stored.variant, food.variant),
                                      ("form", stored.food_form, food.food_form)):
            both = before is not None and after is not None
            if reason == "pack_size":
                before, after = stored.package, package(food)
            if both and before != after:
                reasons.append(reason)
    return reasons


def review_fields(stored: Stored, food: Food, reasons: list[str]) -> dict:
    """The review row of a held change: catalog fields only, before and after."""
    def side(nutrients, pack, variant, form):
        energy = kcal(nutrients)
        return {"kcal": float(energy[1]) if energy else None, "basis": energy[0] if energy else None,
                "package_quantity": float(pack[0]) if pack[0] is not None else None, "package_unit": pack[1],
                "variant": variant, "form": form}
    return {"name": food.name, "brand": food.brand or None, "reasons": reasons,
            "old": side(stored.nutrients, stored.package, stored.variant, stored.food_form),
            "new": side(new_nutrients(food), package(food), food.variant, food.food_form)}


def stale(stored: Stored, food: Food) -> bool:
    """The merge's `conflict` for a known source: the same dataset version with other content, or an older source
    timestamp. Nothing is written."""
    return stored.dataset_version == food.version or (
        stored.source_updated_at is not None
        and (food.source_updated_at is None or food.source_updated_at < stored.source_updated_at))


def provenance_backfill(stored: Stored, food: Food) -> bool:
    """The merge fills an unchanged row's revision, attribution and modifications when they differ."""
    attribution = food.attribution or ATTRIBUTIONS.get(food.provider)
    return stored.revision is None or stored.attribution != attribution or \
        list(stored.modifications) != modifications(food)


def released(decisions: list[Decision], decision: str, kind: str | None = None, revision: str | None = None) -> bool:
    return any(d.released and d.decision == decision and (kind is None or d.kind == kind)
               and (revision is None or d.revision == revision) for d in decisions)


def withheld(item: Item) -> bool:
    return item.klass == "held_back" and any(reason.startswith(WITHHELD) for reason in item.reasons)


def merge_order(foods: list[Food]) -> list[Food]:
    """The candidate the merge keeps per source ID (newest source timestamp, then checksum, then input order)."""
    chosen: dict[tuple[str, str], tuple] = {}
    for ordinal, food in enumerate(foods):
        stamp = food.source_updated_at
        key = (0 if stamp else 1, -stamp.timestamp() if stamp else 0.0, food.checksum, ordinal)
        current = chosen.get((food.provider, food.external_id))
        if current is None or key < current[0]:
            chosen[(food.provider, food.external_id)] = (key, food)
    return [food for _, food in sorted(chosen.values(), key=lambda pair: pair[0][3])]


def unique_reviews(items: list[tuple[str, str, dict]]) -> list[tuple[str, str, dict]]:
    """One item per (external ID, reason), the review queue's key (and so per kind, which the reason decides): the
    last one's fields, in the order the keys first appear. The same product twice in one batch (OFF has duplicate
    codes) would otherwise reach one upsert twice, which PostgreSQL refuses for the whole statement. Both write paths
    use it: the batch path (import_pg.write_reviews) and the release's staging (release.stage_batch)."""
    found: dict[tuple[str, str], dict] = {}
    for external_id, reason, fields in items:
        found[(external_id, reason)] = fields
    return [(external_id, reason, fields) for (external_id, reason), fields in found.items()]


# --- Catalog reads (read-only) -----------------------------------------------------------------------------------

STORED_SQL = """
SELECT s.external_id, s.id::text, s.food_id::text, s.checksum, s.dataset_version, s.revision, s.source_updated_at,
       s.attribution, s.modifications, f.status, f.markets, f.canonical_name, f.brand, f.food_form,
       f.package_quantity::text, f.package_unit, f.variant,
       coalesce((SELECT jsonb_object_agg(v.code || '|' || v.reference_unit, v.amount::text)
                 FROM nutrition.nutrient_values v
                 WHERE v.food_id = s.food_id AND v.source_id = s.id AND v.reference_amount = 100), '{}'::jsonb),
       EXISTS (SELECT FROM nutrition.barcodes b WHERE b.food_id = s.food_id AND b.validation_status = 'conflict'),
       nutrition.etl_retired_markets(s.id)
FROM nutrition.food_sources s JOIN nutrition.foods f ON f.id = s.food_id
WHERE s.provider = %(provider)s AND s.external_id = ANY(%(ids)s) AND f.owner_user_id IS NULL
"""
OCCUPIED_SQL = "SELECT id::text FROM nutrition.foods WHERE id = ANY(%(ids)s::uuid[])"
DECISIONS_SQL = """
SELECT external_id, kind, decision, revision, released_at IS NOT NULL FROM nutrition.review_decisions
WHERE provider = %(provider)s AND external_id = ANY(%(ids)s)
"""
GTINS_SQL = """
SELECT DISTINCT b.gtin, b.market FROM nutrition.barcodes b JOIN nutrition.foods f ON f.id = b.food_id
WHERE b.gtin = ANY(%(gtins)s) AND f.status = 'active' AND f.owner_user_id IS NULL
"""
BRANDS_SQL = """
SELECT DISTINCT f.brand FROM nutrition.foods f JOIN nutrition.food_sources s ON s.food_id = f.id
WHERE s.provider = %(provider)s AND f.owner_user_id IS NULL AND f.brand <> ''
"""
# The retirement's scope, as nutrition.etl_retire_unseen counts it: public, active, OFF-only foods in the market.
MARKET_SQL = """
SELECT s.external_id, f.id::text FROM nutrition.foods f JOIN nutrition.food_sources s ON s.food_id = f.id
WHERE f.owner_user_id IS NULL AND f.status = 'active' AND %(market)s = ANY(f.markets) AND s.provider = 'off'
  AND nutrition.etl_food_off_only(f.id)
"""
# Every source of a provider (a USDA kind by the tag in its dataset version): what a complete run did not read.
PROVIDER_SQL = """
SELECT s.external_id, s.food_id::text FROM nutrition.food_sources s JOIN nutrition.foods f ON f.id = s.food_id
WHERE s.provider = %(provider)s AND f.owner_user_id IS NULL
  AND (%(tag)s::text IS NULL OR strpos(s.dataset_version, ':' || %(tag)s::text || ':') > 0)
"""


def stored_rows(rows) -> dict[str, Stored]:
    stored = {}
    for (external_id, source_id, food_id, checksum, version, revision, updated, attribution, mods, status, markets,
         name, brand, form, quantity, unit, variant, nutrients, conflicted, retired) in rows:
        stored[external_id] = Stored(
            external_id, source_id, food_id, bytes(checksum) if checksum is not None else None, version, revision,
            updated, attribution, tuple(mods or ()), status, tuple(markets or ()), name, brand, form,
            (decimal(quantity, SIX), unit), variant,
            {tuple(key.split("|", 1)): decimal(amount) for key, amount in (nutrients or {}).items()}, bool(conflicted),
            tuple(retired or ()))
    return stored


def read_stored(executor, provider: str, external_ids: list[str]) -> dict[str, Stored]:
    """`executor` is a connection or a cursor (its `execute` returns a cursor)."""
    if not external_ids:
        return {}
    return stored_rows(executor.execute(STORED_SQL, {"provider": provider, "ids": sorted(set(external_ids))}).fetchall())


@contextmanager
def read_only(conn):
    """A read-only transaction: whatever the connection, nothing in it can write."""
    with conn.transaction():
        conn.execute("SET TRANSACTION READ ONLY")
        yield conn


def read_batch(conn, provider: str, external_ids: list[str], gtins: list[str]) -> CatalogRead:
    ids = sorted(set(external_ids))
    if not ids:
        return CatalogRead()
    with read_only(conn):
        stored = read_stored(conn, provider, ids)
        missing = [str(food_uuid(provider, external_id)) for external_id in ids if external_id not in stored]
        occupied = {row[0] for row in conn.execute(OCCUPIED_SQL, {"ids": missing}).fetchall()} if missing else set()
        decisions: dict[str, list[Decision]] = {}
        for external_id, kind, decision, revision, done in conn.execute(
                DECISIONS_SQL, {"provider": provider, "ids": ids}).fetchall():
            decisions.setdefault(external_id, []).append(Decision(kind, decision, revision, done))
        pairs = set(conn.execute(GTINS_SQL, {"gtins": sorted(set(gtins))}).fetchall()) if gtins else set()
    return CatalogRead(stored, occupied, decisions, {tuple(pair) for pair in pairs})


def read_brands(conn, provider: str) -> set[str]:
    with read_only(conn):
        return {fold(brand) for (brand,) in conn.execute(BRANDS_SQL, {"provider": provider}).fetchall()} - {""}


def read_scope(conn, provider: str, market: str | None, tag: str | None) -> dict[str, str]:
    """external ID -> food ID: the market's retirement scope (OFF with a market), or every source of the provider."""
    with read_only(conn):
        if provider == "off":
            rows = conn.execute(MARKET_SQL, {"market": market}).fetchall() if market else []
        else:
            rows = conn.execute(PROVIDER_SQL, {"provider": provider, "tag": tag}).fetchall()
    return {external_id: food_id for external_id, food_id in rows}


# --- The comparer -------------------------------------------------------------------------------------------------

class Comparer:
    """Compares one source's run with the catalog, batch by batch (OFF streams), then `finish` adds what the run did
    not read. `conn` is read from only. `tag` scopes a USDA kind (`foundation`, `sr-legacy`)."""

    def __init__(self, conn, provider: str, market: str | None = None, complete: bool = False,
                 max_share: float = 0.2, tag: str | None = None) -> None:
        self.conn, self.provider, self.market, self.complete = conn, provider, market, complete
        self.max_share, self.tag = max_share, tag
        self.items: dict[str, Item] = {}
        self.accepted: set[str] = set()
        self.rejected: dict[str, str] = {}
        self.duplicates = 0
        self.reviews: list = []
        self.brands: set[str] | None = None
        self.new_brands: set[str] = set()
        self.new_labels: set[str] = set()
        self.gtin_owner: dict[tuple[str, str], str] = {}
        self.comparison: Comparison | None = None

    def add(self, foods: list[Food]) -> None:
        """Classify one batch of accepted foods against the catalog as it is now."""
        foods = [food for food in foods if food.provider == self.provider]
        candidates = merge_order(foods)
        self.duplicates += len(foods) - len(candidates)
        fresh = [food for food in candidates if food.external_id not in self.items]
        self.duplicates += len(candidates) - len(fresh)
        if not fresh:
            return
        read = read_batch(self.conn, self.provider, [food.external_id for food in fresh],
                          [food.gtin for food in fresh if food.gtin])
        if self.brands is None and self.provider == "off":
            self.brands = read_brands(self.conn, self.provider)
        for food in fresh:
            self.accepted.add(food.external_id)
            self.rejected.pop(food.external_id, None)  # read twice, accepted once: accepted wins (as etl_mark_seen)
            item = self.classify(food, read)
            self.items[food.external_id] = item
            self.note_gtins(food, item)

    def classify(self, food: Food, read: CatalogRead) -> Item:
        stored = read.stored.get(food.external_id)
        decisions = read.decisions.get(food.external_id, [])
        stable = str(food_uuid(food.provider, food.external_id))
        revision = source_revision(food.version)
        if released(decisions, "reject"):
            return Item(food.external_id, stored.food_id if stored else stable, "held_back", (), ("review_rejected",),
                        stored is not None)
        if stored is None:
            if stable in read.occupied:
                return Item(food.external_id, stable, "held_back", (), ("id_occupied",))
            reasons = ["gtin_conflict"] if food.gtin and any((food.gtin, m) in read.gtins for m in food.markets) else []
            self.note_brand(food)
            return Item(food.external_id, stable, "added", (), tuple(reasons))
        flags = []
        if stored.conflicted:
            flags.append("gtin_conflict")
        if self.market and self.market in food.markets and self.market not in stored.markets:
            flags.append("restore_market")
        if stored.checksum == food.checksum:
            if provenance_backfill(stored, food):
                flags.append("provenance_backfill")
            return Item(food.external_id, stored.food_id, "unchanged", (), tuple(flags), True)
        if stale(stored, food):
            return Item(food.external_id, stored.food_id, "held_back", (), ("stale_revision",), True)
        parts = changed_parts(stored, food, self.market)
        if needs := review_change(stored, food):
            if released(decisions, "accept", "changed_product", revision):
                flags.append("review_accepted")
            else:
                self.reviews.append((food.external_id, CHANGE_REVIEW_REASON, review_fields(stored, food, needs)))
                return Item(food.external_id, stored.food_id, "held_back", tuple(parts),
                            tuple(f"needs_review:{reason}" for reason in needs), True)
        return Item(food.external_id, stored.food_id, "updated", tuple(parts), tuple(flags), True)

    def note_brand(self, food: Food) -> None:
        key = fold(food.brand)
        if not key or self.brands is None or key in self.brands:
            return
        label = private_label(food.brand)
        (self.new_labels if label else self.new_brands).add(label or key)

    def note_gtins(self, food: Food, item: Item) -> None:
        """Two foods of this run on one GTIN in one market: both are written and the merge flags them (D474 point 5),
        so both items say `gtin_conflict`."""
        if not food.gtin or item.klass not in ("added", "updated", "unchanged"):
            return
        for market in food.markets:
            other = self.gtin_owner.setdefault((food.gtin, market), food.external_id)
            if other != food.external_id:
                for external_id in (other, food.external_id):
                    found = self.items[external_id]
                    if "gtin_conflict" not in found.reasons:
                        self.items[external_id] = replace(found, reasons=found.reasons + ("gtin_conflict",))

    def add_rejected(self, rejected: list[tuple[str, str]]) -> None:
        """Rows the transform rejected or skipped: (external ID, reason). Held back; `in_catalog` once finished."""
        for external_id, reason in rejected:
            if external_id in self.items or external_id in self.rejected:
                continue
            self.rejected[external_id] = reason

    def take_reviews(self) -> list:
        reviews, self.reviews = self.reviews, []
        return reviews

    def writable(self, foods: list[Food]) -> list[Food]:
        return [food for food in foods if not (food.external_id in self.items and withheld(self.items[food.external_id]))]

    def finish(self) -> Comparison:
        """Add the rejected rows, and what a complete run did not read: the market's foods it did not accept
        (deactivated, or held back when the share guard refuses) for OFF, every source no longer in the source for
        BLS and USDA (held back: those providers never deactivate)."""
        items = dict(self.items)
        rejected_ids = sorted(self.rejected)
        known: dict[str, Stored] = {}
        for start in range(0, len(rejected_ids), READ_CHUNK):
            known.update(read_batch(self.conn, self.provider, rejected_ids[start:start + READ_CHUNK], []).stored)
        for external_id in rejected_ids:
            reason = self.rejected[external_id]
            stored = known.get(external_id)
            items[external_id] = Item(external_id, stored.food_id if stored else str(food_uuid(self.provider, external_id)),
                                      "held_back", (), (reason if reason == "skipped" else f"rejected:{reason}",),
                                      stored is not None)
        retirement = None
        if self.complete and (self.provider != "off" or self.market):
            scope = read_scope(self.conn, self.provider, self.market, self.tag)
            if self.provider == "off":
                retirement = self.retire(scope, items)
            else:
                for external_id in sorted(set(scope) - set(items)):
                    items[external_id] = Item(external_id, scope[external_id], "held_back", (), ("not_in_source",), True)
        self.comparison = Comparison(self.provider, self.market, self.complete,
                                     tuple(items[key] for key in sorted(items)), self.duplicates,
                                     len(self.new_brands), tuple(sorted(self.new_labels)), retirement)
        return self.comparison

    def retire(self, scope: dict[str, str], items: dict[str, Item]) -> dict:
        """The market's foods this run did not accept, as nutrition.etl_retire_unseen will see them."""
        foods: dict[str, list[str]] = {}
        for external_id, food_id in scope.items():
            foods.setdefault(food_id, []).append(external_id)
        unseen = {food_id: ids for food_id, ids in foods.items() if not set(ids) & self.accepted}
        guard = {"active_foods": len(foods), "unseen_foods": len(unseen), "max_share": self.max_share}
        if not self.accepted:
            return {**guard, "skipped": "no accepted row"}
        refused = len(unseen) > self.max_share * len(foods)
        for food_id, ids in unseen.items():
            for external_id in ids:
                reason = f"rejected:{self.rejected[external_id]}" if external_id in self.rejected else "not_sold"
                items[external_id] = Item(external_id, food_id, "held_back" if refused else "deactivated",
                                          () if refused else ("markets",),
                                          (reason, "retire_refused") if refused else (reason,), True)
        return {**guard, "refused": refused}


def compare_release(conn, provider: str, market: str | None, foods: list[Food], complete: bool, *,
                    rejected: list[tuple[str, str]] = (), max_share: float = 0.2, tag: str | None = None) -> Comparison:
    """The comparison of one source (and market) with the catalog, read-only: the entry point of the release path."""
    comparer = Comparer(conn, provider, market, complete, max_share, tag)
    comparer.add(list(foods))
    comparer.add_rejected(list(rejected))
    return comparer.finish()
