"""The reviewed list of Foundation foods that USDA replaced under a new FDC ID, and when a run may retire them.

The merge matches foods by (provider, external_id). When USDA gives a Foundation food a new FDC ID, the old one stays
`active` next to its successor. `foundation_superseded.v1.json` names such pairs after a human compared two releases
(the NDB number is stable across FDC IDs). A run applies an entry only when it can prove the replacement from its own
rows (see `plan`); rows are never deleted, so saved meals keep their references.
"""

from __future__ import annotations

import json
import re
from collections import Counter
from dataclasses import dataclass
from datetime import date
from pathlib import Path

from transform import STAPLES

SUPERSEDED_PATH = Path(__file__).with_name("foundation_superseded.v1.json")
FDC_ID = re.compile(r"[1-9][0-9]{0,19}")  # the shape usda_food accepts as an external ID
NDB_NUMBER = re.compile(r"[0-9]{1,10}")
RELEASE_DAY = re.compile(r"\d{4}-\d{2}-\d{2}")
ENTRY_KEYS = {"fdc_id", "successor_fdc_id", "release", "ndb_number", "note"}
NOTE_LIMIT = 500


@dataclass(frozen=True)
class Supersession:
    fdc_id: str
    successor_fdc_id: str
    release: str
    ndb_number: str
    note: str


def load_superseded(path: Path = SUPERSEDED_PATH) -> tuple[Supersession, ...]:
    """Parse and validate the list. Any defect is a ValueError, so a bad file fails the run before the first write."""
    try:
        data = json.loads(path.read_text(encoding="utf-8"))
    except json.JSONDecodeError as error:
        raise ValueError(f"{path.name}: not valid JSON ({error.msg})") from error
    if not isinstance(data, dict) or set(data) != {"version", "entries"} or data["version"] != 1 \
            or not isinstance(data["entries"], list):
        raise ValueError(f'{path.name}: expected {{"version": 1, "entries": [...]}}')
    entries: list[Supersession] = []
    for position, raw in enumerate(data["entries"], 1):
        where = f"{path.name} entry {position}"
        if not isinstance(raw, dict) or set(raw) != ENTRY_KEYS \
                or not all(isinstance(value, str) for value in raw.values()):
            raise ValueError(f"{where}: expected string fields {', '.join(sorted(ENTRY_KEYS))}")
        for key in ("fdc_id", "successor_fdc_id"):
            if not FDC_ID.fullmatch(raw[key]):
                raise ValueError(f"{where}: {key} must be a digit string without leading zero")
        if not NDB_NUMBER.fullmatch(raw["ndb_number"]):
            raise ValueError(f"{where}: ndb_number must be a digit string")
        if raw["fdc_id"] == raw["successor_fdc_id"]:
            raise ValueError(f"{where}: fdc_id and successor_fdc_id are the same")
        for key in ("fdc_id", "successor_fdc_id"):
            if raw[key] in STAPLES["usda"]:
                raise ValueError(f"{where}: {key} {raw[key]} is a curated staple; a staple is never retired or a successor")
        if not RELEASE_DAY.fullmatch(raw["release"]):
            raise ValueError(f"{where}: release must be YYYY-MM-DD")
        try:
            date.fromisoformat(raw["release"])
        except ValueError as error:
            raise ValueError(f"{where}: release is not a calendar date") from error
        if not 1 <= len(raw["note"].strip()) <= NOTE_LIMIT:
            raise ValueError(f"{where}: note must be 1 to {NOTE_LIMIT} characters")
        entries.append(Supersession(**raw))
    predecessors = [entry.fdc_id for entry in entries]
    duplicates = sorted(id for id, count in Counter(predecessors).items() if count > 1)
    if duplicates:
        raise ValueError(f"{path.name}: duplicate fdc_id {', '.join(duplicates)}")
    chained = sorted({entry.successor_fdc_id for entry in entries} & set(predecessors))
    if chained:
        raise ValueError(f"{path.name}: {', '.join(chained)} is both a predecessor and a successor")
    return tuple(entries)


class IdTracker:
    """Wraps a row normalizer and remembers which FDC IDs the run processed and which it accepted."""

    def __init__(self, normalize_row) -> None:
        self.normalize_row = normalize_row
        self.processed: set[str] = set()
        self.accepted: set[str] = set()

    def __call__(self, row, version: str):
        self.processed.add(row["fdc_id"])
        food = self.normalize_row(row, version)  # a Skip or Reject leaves the ID processed, not accepted
        self.accepted.add(food.external_id)
        return food


def plan(entries: tuple[Supersession, ...], release: str | None, full: bool,
         tracker: IdTracker) -> tuple[list[Supersession], Counter]:
    """The entries this run may apply, and a counted reason for every one it may not.

    An entry applies only when the run staged the official release the entry was reviewed against (so the release is
    known and digest-pinned), scanned all of it (a limit cannot prove the predecessor's absence), saw the successor
    and accepted it, and did not see the predecessor in its rows.
    """
    applicable: list[Supersession] = []
    skipped: Counter = Counter()
    for entry in entries:
        if release is None:
            skipped["not_an_official_release"] += 1
        elif entry.release != release:
            skipped["other_release"] += 1
        elif not full:
            skipped["limited_run"] += 1
        elif entry.fdc_id in tracker.processed:
            skipped["predecessor_in_release"] += 1
        elif entry.successor_fdc_id not in tracker.processed:
            skipped["successor_missing"] += 1
        elif entry.successor_fdc_id not in tracker.accepted:
            skipped["successor_not_accepted"] += 1
        else:
            applicable.append(entry)
    return applicable, skipped


def report(listed: int, applicable: list[Supersession], skipped: Counter, retired: int | None) -> dict:
    result = {"listed": listed, "applicable": len(applicable), "skipped": dict(sorted(skipped.items()))}
    if retired is not None:
        result["retired"] = retired
    return result
