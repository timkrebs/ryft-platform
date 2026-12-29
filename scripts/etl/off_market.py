"""Open Food Facts by market: the country-of-sale selection, private labels, variants and pack sizes.

Standard library only. `off_de_report.py` (the dry-run report) and `run_etl.py --market` (the import) both use these
helpers, so the report counts what the import selects. A market is the country of sale (`countries_tags`), never the
GS1 prefix of the barcode: the prefix only names where the GTIN was issued.
"""

from __future__ import annotations

import math
import re
import unicodedata
from collections import Counter
from dataclasses import dataclass, field

# OFF country tag -> RYFT market. transform.OFF_MARKETS is this table.
MARKET_TAGS = {
    "en:germany": "DE", "en:austria": "AT", "en:switzerland": "CH",
    "en:european-union": "EU",
}
MARKETS = {market: tag for tag, market in MARKET_TAGS.items()}
COUNTRY = MARKETS["DE"]  # "en:germany"
GERMAN_PREFIX = ("400", "440")  # GS1 Germany; informational only, the selection is the country of sale


def market_tag(market: str) -> str:
    """The OFF country tag a market run selects by (`DE` -> `en:germany`). An unknown market is refused."""
    try:
        return MARKETS[market]
    except KeyError:
        raise ValueError(f"unknown OFF market {market!r}; expected one of {', '.join(sorted(MARKETS))}") from None


# German retailers' own brands. A HEURISTIC: an exact match on the folded brand (lowercase, no accents, letters and
# digits only) against this list, for any of a row's comma-separated brands. It misses spellings that are not here and
# cannot tell a retailer's brand from a manufacturer of the same name. Alnatura is a manufacturer and retailer whose
# products are sold elsewhere too: deliberately NOT on the list. Extend it in a reviewed diff, never at run time.
PRIVATE_LABELS = (
    # REWE group (REWE, PENNY)
    "ja!", "REWE", "REWE Bio", "REWE Beste Wahl", "REWE Feine Welt", "REWE to go", "Penny", "Naturgut",
    # EDEKA group (EDEKA, Netto Marken-Discount)
    "EDEKA", "EDEKA Bio", "EDEKA Herzstücke", "Gut & Günstig", "Gut&Günstig", "GUT&GÜNSTIG", "Netto",
    "BioBio",
    # Schwarz group (Lidl, Kaufland)
    "Lidl", "Milbona", "Pilos", "Solevita", "Crownfield", "Favorina", "Freeway", "Alesto", "Chef Select", "Deluxe",
    "Bio Organic", "Vemondo", "Lord Nelson", "Sondey", "Fin Carré", "Kania", "Combino", "Baresa", "Vitasia",
    "Eridanous", "Nautica", "Dulano", "Realvalle", "Snack Day", "Trattoria Alfredo", "Italiamo", "Belbake",
    "K-Classic", "K-Bio", "K-Favourites", "K-to-go", "K-Free",
    # ALDI Nord and ALDI SÜD
    "Aldi", "Milsani", "Gut Bio", "GutBio", "Lyttos", "Moser Roth", "Golden Bridge", "Rio d'Oro", "River",
    "Cucina Nobile", "Asia Green Garden", "Choceur", "Knusperone", "Le Gusto", "Gartenkrone", "Biotrend",
    "Just Veg!", "Mein Veggie Tag",
    # Drugstores and others
    "dm Bio", "dmBio", "Rossmann", "enerBiO", "Norma", "Globus",
)


def fold(value: str) -> str:
    """Lowercase, without accents, letters and digits only: `Gut & Günstig` and `GUT&GÜNSTIG` give `gutgunstig`."""
    decomposed = unicodedata.normalize("NFKD", value.casefold().replace("ß", "ss"))
    return "".join(c for c in decomposed if c.isalnum() and not unicodedata.combining(c))


PRIVATE_LABEL_KEYS = frozenset(fold(brand) for brand in PRIVATE_LABELS) - {""}

# Variants by name or pack size (a heuristic as well). The fat and sugar patterns run on the lowercase name.
# ASCII digits only: a key is stored as foods.variant (0129: ^[a-z0-9_.,]+$), and `\d` also matches other scripts'
# digits. The words keep Unicode word boundaries (`fettärmer`).
FAT = re.compile(r"((?a:\d)+(?:[.,](?a:\d)+)?)\s*%\s*fett\w*|\b(light|fettarm\w*|halbfett\w*)\b")
VARIANT_KEY = re.compile(r"[a-z0-9_.,]{1,120}", re.ASCII)
SUGAR_FREE = re.compile(r"\b(zuckerfrei\w*|ohne\s+zucker(?:zusatz)?|zero)\b")
QUANTITY = re.compile(r"\b\d+(?:[.,]\d+)?\s*(?:x\s*\d+(?:[.,]\d+)?\s*)?(?:kg|g|ml|cl|dl|l)\b")


def german_prefix(code: str | None) -> bool:
    """A GS1 Germany prefix (400 to 440) on an EAN-13, an EAN-8, or a GTIN-14 with a leading 0."""
    if code is None or not re.fullmatch(r"[0-9]+", code):
        return False
    if len(code) in (8, 13):
        prefix = code[:3]
    elif len(code) == 14 and code[0] == "0":
        prefix = code[1:4]
    else:
        return False
    return GERMAN_PREFIX[0] <= prefix <= GERMAN_PREFIX[1]


def private_label(brands: str | None) -> str | None:
    """The folded key of the first of a row's brands on PRIVATE_LABELS, or None."""
    for part in (brands or "").split(","):
        key = fold(part)
        if key in PRIVATE_LABEL_KEYS:
            return key
    return None


def pack_size(quantity, unit, text) -> str | None:
    """`500g` from product_quantity and its unit, else the folded `quantity` text, else None."""
    raw = str(quantity).strip().replace(",", ".") if quantity is not None else ""
    try:
        value = float(raw)
    except ValueError:
        value = None
    if value is not None and math.isfinite(value) and value > 0:
        return f"{value:g}{(unit or '').strip().lower()}"
    folded = fold(text or "")
    return folded or None


def variant_signature(name: str, quantity=None, unit=None, text=None) -> tuple[str, tuple]:
    """The name stem without fat, sugar and quantity markers, and the variant (fat, sugar-free, pack size).

    Two accepted rows with the same normalized brand and stem but different signatures are variants of one product.
    A pack size written in the name counts when product_quantity and quantity are both empty."""
    from categorizer import normalize  # stdlib-only too; imported here so this module has no import cycle

    lower = name.lower()
    fat = tuple(sorted({(number or word).replace(",", ".") for number, word in FAT.findall(lower)}))
    sugar = bool(SUGAR_FREE.search(lower))
    in_name = [re.sub(r"\s+", "", found.replace(",", ".")) for found in QUANTITY.findall(lower)]
    size = pack_size(quantity, unit, text) or (in_name[0] if in_name else None)
    stem = normalize(QUANTITY.sub(" ", SUGAR_FREE.sub(" ", FAT.sub(" ", lower))))
    return stem, (fat, sugar, size)


# The words of FAT's second group as variant keys (the catalog column `foods.variant`, 0129).
FAT_WORDS = (("light", "light"), ("fettarm", "reduced_fat"), ("halbfett", "half_fat"))


def variant_key(name: str) -> str | None:
    """The fat and sugar markers of a name as a compact key (`fat_3.5`, `light`, `reduced_fat`, `half_fat`: in the
    order the name has them, then `sugar_free`; joined by commas), or None. The same patterns as variant_signature."""
    lower = name.lower()
    parts = []
    for number, word in FAT.findall(lower):
        if number:
            parts.append(f"fat_{number.replace(',', '.')}")
        else:
            parts.append(next(key for prefix, key in FAT_WORDS if word.startswith(prefix)))
    if SUGAR_FREE.search(lower):
        parts.append("sugar_free")
    key = ",".join(dict.fromkeys(parts))[:120]
    return key if VARIANT_KEY.fullmatch(key) else None  # never a key the catalog's CHECK refuses


@dataclass
class AcceptedSplit:
    """The accepted foods of a market run split for the dry run: private labels (the PRIVATE_LABELS heuristic on
    any of the row's brands), other brands, no brand, and drinks (a 100 ml reference). A private label is never
    counted as a brand; drinks overlap the other three."""

    counts: Counter = field(default_factory=Counter)
    by_private_label: Counter = field(default_factory=Counter)

    def add(self, row: dict, food) -> None:
        label = private_label(row.get("brands"))
        if label is not None:
            self.counts["private_label"] += 1
            self.by_private_label[label] += 1
        elif food.brand.strip():
            self.counts["brand"] += 1
        else:
            self.counts["no_brand"] += 1
        if food.reference_unit == "ml":
            self.counts["drinks"] += 1

    def summary(self) -> dict:
        return {"accepted_split": {"heuristic": True,
                                   **{name: self.counts[name] for name in ("private_label", "brand", "no_brand", "drinks")},
                                   "by_private_label": dict(sorted(self.by_private_label.items(),
                                                                   key=lambda item: (-item[1], item[0])))}}
