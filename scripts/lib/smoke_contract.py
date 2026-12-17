"""The contract fields the app reads since K1-K3, checked by scripts/smoke_prod.sh after a deploy (docs/API.md).

    python3 -I scripts/lib/smoke_contract.py me|day|sync < the route's JSON answer

    me    GET /v1/me          goal_detail, focus_metrics        (D436)
    day   GET /v1/days/{day}  score.drivers, each entry's usual (D437)
    sync  GET /v1/me/sync     import_coverage                   (D438)

Prints one line. Exit 0: every field is there with its documented type, and the line names the fields. Exit 1: the
line names the first field that is not. A field the contract lets be null or empty is checked for presence and type
only. The line goes to the deploy log, so it never carries a value from the answer, only field and JSON type names.
"""

import json
import re
import sys

DAY = re.compile(r"\d{4}-\d{2}-\d{2}")


class Broken(Exception):
    """A field is missing or has another type than documented."""


def kind(value):
    """The JSON type's name; bool before number, since Python's bool is an int."""
    if value is None:
        return "null"
    for types, name in ((bool, "bool"), (int, "int"), (float, "number"), (str, "string"), (list, "array")):
        if isinstance(value, types):
            return name
    return "object"


def field(obj, where, key, *kinds):
    """obj[key], which must be present (null counts as present) and one of the JSON types."""
    name = f"{where}.{key}" if where else key
    if key not in obj:
        raise Broken(f"{name} is missing")
    got = kind(obj[key])
    if got not in kinds:
        raise Broken(f"{name} is {got}, want {' or '.join(kinds)}")
    return obj[key]


def check_me(body):
    field(body, "", "goal_detail", "string", "null")
    for entry in field(body, "", "focus_metrics", "array"):
        if kind(entry) != "string":
            raise Broken(f"focus_metrics has an entry that is {kind(entry)}, want string")
    return "goal_detail, focus_metrics"


def check_day(body):
    score = field(body, "", "score", "object")
    drivers = field(score, "score", "drivers", "array")
    for driver in drivers:
        if kind(driver) != "object":
            raise Broken(f"score.drivers has an entry that is {kind(driver)}, want object")
        usual = field(driver, "score.drivers[]", "usual", "object", "null")
        if usual is not None:
            field(usual, "score.drivers[].usual", "low", "int", "number")
            field(usual, "score.drivers[].usual", "high", "int", "number")
            field(usual, "score.drivers[].usual", "days", "int")
    # An empty array is valid (no driver applies), but then no usual was read: say so instead of claiming it.
    return "score.drivers with usual" if drivers else "score.drivers (empty, so no usual to read)"


def check_sync(body):
    # An object, not null: the contract allows null only until the first accepted upload, and the smoke just sent one.
    coverage = field(body, "", "import_coverage", "object")
    for key in ("from", "to"):
        day = field(coverage, "import_coverage", key, "string", "null")
        if day is not None and DAY.fullmatch(day) is None:
            raise Broken(f"import_coverage.{key} is not a YYYY-MM-DD day")
    for key in ("sleep_nights", "workouts", "heart_rate_days"):
        field(coverage, "import_coverage", key, "int")
    field(coverage, "import_coverage", "complete", "bool")
    return "import_coverage"


CHECKS = {"me": check_me, "day": check_day, "sync": check_sync}


def main(args):
    if len(args) != 1 or args[0] not in CHECKS:
        sys.exit("usage: smoke_contract.py me|day|sync < answer.json")
    try:
        body = json.load(sys.stdin)
        if kind(body) != "object":
            raise Broken(f"the answer is {kind(body)}, want object")
        print(CHECKS[args[0]](body))
    except Broken as error:
        print(error)
        return 1
    except ValueError:
        print("the answer is not JSON")
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
