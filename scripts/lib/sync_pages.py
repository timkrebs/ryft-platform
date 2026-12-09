"""Pack synth.py records into sync requests without splitting a UTC start day."""
import argparse
from collections import defaultdict
import json
from pathlib import Path
import sys

DEFAULT_LIMIT = 10_000
RECORD_KINDS = ("samples", "sleep", "workouts")


def empty_records():
    return {kind: [] for kind in RECORD_KINDS}


def sync_pages(payload, max_samples=DEFAULT_LIMIT, max_sleep=DEFAULT_LIMIT):
    if max_samples < 0 or max_sleep < 0:
        raise ValueError("record limits must be nonnegative")
    by_day = defaultdict(empty_records)
    for kind in RECORD_KINDS:
        for record in payload.get(kind, []):
            by_day[record["start"][:10]][kind].append(record)

    pages = []
    page = {**payload, **empty_records()}
    for day, records in sorted(by_day.items()):
        for kind, limit in (("samples", max_samples), ("sleep", max_sleep)):
            if len(records[kind]) > limit:
                raise ValueError(f"{day} has {len(records[kind])} {kind}, exceeding the limit of {limit}")
        if (len(page["samples"]) + len(records["samples"]) > max_samples or
                len(page["sleep"]) + len(records["sleep"]) > max_sleep):
            pages.append(page)
            page = {**payload, **empty_records()}
        for kind, group in records.items():
            page[kind].extend(group)
    pages.append(page)  # Even an empty payload is one valid request.
    return pages


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("input", nargs="?", type=Path, help="synth JSON file (default: stdin)")
    parser.add_argument("--output-dir", type=Path, required=True)
    parser.add_argument("--max-samples", type=int, default=DEFAULT_LIMIT)
    parser.add_argument("--max-sleep", type=int, default=DEFAULT_LIMIT)
    args = parser.parse_args()
    try:
        if args.input is None:
            payload = json.load(sys.stdin)
        else:
            with args.input.open() as src:
                payload = json.load(src)
        pages = sync_pages(payload, args.max_samples, args.max_sleep)
        args.output_dir.mkdir(parents=True, exist_ok=True)
        if any(args.output_dir.glob("page-*.json")):
            parser.error("output directory already contains sync pages")
        for n, page in enumerate(pages, 1):
            with (args.output_dir / f"page-{n:03}.json").open("x") as out:
                json.dump(page, out)
    except (OSError, ValueError) as err:
        parser.exit(1, f"sync_pages: {err}\n")
    print(len(pages))


if __name__ == "__main__":
    main()
