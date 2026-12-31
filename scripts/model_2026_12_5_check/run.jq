# Each account's decision in one rescore execution, from its log entries (gcloud logging read --format=json, the
# job's jsonPayload as logx.NewCloud writes it: message, user_id, from). Output, one compact line:
#   {"done":bool,"users":n,"decisions":[{"user_id":..,"outcome":"rescored|skipped|failed|unclear","first_day":..}]}
# rescored carries the logged first day (from); a rescored line without a valid date is unclear. Anything that is
# not a lower-case UUID is dropped, so the account is unclear in the check. No value of the line is printed.
def uuid: test("^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$");
def day: test("^[0-9]{4}-[0-9]{2}-[0-9]{2}$");
[ (. // [])[] | (.jsonPayload? // empty) | select(type == "object") ] as $lines
| ($lines | map(select(.message == "rescore done"))) as $done
| {
    done: ($done | length == 1),
    users: (if ($done | length) == 1 and ($done[0].users | type) == "number" then $done[0].users else -1 end),
    decisions: [
      $lines[]
      | select((.user_id | type) == "string" and (.user_id | uuid))
      | if .message == "user rescored" then
          if (.from | type) == "string" and (.from | day)
          then {user_id, outcome: "rescored", first_day: .from}
          else {user_id, outcome: "unclear", first_day: null} end
        elif .message == "user skipped, no consent" then {user_id, outcome: "skipped", first_day: null}
        elif .message == "rescore user" or .message == "load user" then {user_id, outcome: "failed", first_day: null}
        else empty end
    ]
  }
