"""Catalog identities: the same source row gets the same IDs on every run. Standard library only.

A food and its source share one ID, uuid5(IMPORT_NAMESPACE, "<provider>:<external_id>"); a barcode row is keyed by
(source ID, original barcode, market). Nothing random goes in, so two runs over the same input write the same keys,
and a second source with the same barcode is a second food (flagged `conflict` by the merge), never merged into the
first.
"""

from __future__ import annotations

import uuid

# Matches Go's importedFoodNamespace and nutritionImportLock.
IMPORT_NAMESPACE = uuid.UUID("a7e40c6e-bfb4-47eb-ad64-aea61136db20")
IMPORT_LOCK = 7419020


def food_uuid(provider: str, external_id: str) -> uuid.UUID:
    """The food ID and source ID of one provider row (also the namespace of its portion IDs)."""
    return uuid.uuid5(IMPORT_NAMESPACE, f"{provider}:{external_id}")


def barcode_keys(provider: str, external_id: str, gtin: str | None, markets: list[str]) -> list[tuple[str, str, str, str]]:
    """The barcode rows the merge writes for one food: (source ID, original barcode, GTIN-14, market), one per
    market. The original barcode is the OFF code as text, so its leading zeros stay."""
    if gtin is None:
        return []
    source = str(food_uuid(provider, external_id))
    return [(source, external_id, gtin, market) for market in markets]
