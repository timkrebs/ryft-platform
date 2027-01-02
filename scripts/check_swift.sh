#!/usr/bin/env bash
# Contract check from the iOS side (macOS + Swift toolchain; not part of smoke/CI).
# 0. Offline, no stack: compiles the "Swift mirror" block of docs/API.md and decodes the
#    daily brief's examples in it (the json blocks annotated model.CoachBrief and
#    []model.CoachDecision), the coach note's and the AI consent's, and the meal recognition's
#    (the drafts, the per-purpose AI states, the two request bodies, GET /v1/me) with the app's
#    decoder settings, asserting the facts each example is for (scripts/swift/CheckFixtures.swift).
# 1. Compiles the "Swift mirror" block of docs/API.md and decodes every endpoint of a
#    running stack with the app's decoder settings.
# 2. If the app checkout exists (APP_DIR, default ../app/Ryft), compiles the app's
#    current wire models (APP_SOURCES, relative to APP_DIR) and decodes every endpoint
#    the app calls, asserting the lenient decoders did not silently drop data.
#   API_URL=http://localhost:8082 API_KEY=... ./scripts/check_swift.sh [YYYY-MM-DD]
#   FIXTURES_ONLY=1 ./scripts/check_swift.sh   # step 0 only: no running stack needed
set -euo pipefail
HERE=$(cd "$(dirname "$0")" && pwd)
ROOT=$(dirname "$HERE")
TODAY=${1:-$(date +%F)}
APP_DIR=${APP_DIR:-$ROOT/../app/Ryft}
APP_SOURCES=${APP_SOURCES:-Networking/Models.swift Networking/SleepMath.swift App/Formatting.swift}
WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT

python3 - "$ROOT/docs/API.md" "$WORK/Mirror.swift" <<'PY'
import re, sys
doc = open(sys.argv[1]).read().split("## Swift mirror", 1)[1]
block = re.search(r"```swift\n(.*?)```", doc, re.S)
open(sys.argv[2], "w").write(block.group(1))
PY

# Step 0: the daily brief's examples, offline. The blocks keep the order of the doc (nine briefs, one decision list).
python3 - "$ROOT/docs/API.md" "$WORK/coach" <<'PY'
import os, re, sys
doc = open(sys.argv[1]).read()
out = sys.argv[2]
os.makedirs(out)
briefs = re.findall(r"<!-- type: model\.CoachBrief -->\n```json\n(.*?)```", doc, re.S)
decisions = re.findall(r"<!-- type: \[\]model\.CoachDecision -->\n```json\n(.*?)```", doc, re.S)
if len(briefs) != 9 or len(decisions) != 1:
    sys.exit("docs/API.md: want 9 CoachBrief blocks and 1 []CoachDecision block, found %d and %d" % (len(briefs), len(decisions)))
for i, b in enumerate(briefs, 1):
    open(os.path.join(out, "brief_%d.json" % i), "w").write(b)
open(os.path.join(out, "decisions.json"), "w").write(decisions[0])
# The coach's note and the AI consent (D366-D369): every block is written out, in the order of the doc.
def blocks(t):
    return re.findall(r"<!-- type: %s -->\n```json\n(.*?)```" % re.escape(t), doc, re.S)
# D480/D481: decode every annotated activity block, including consecutive examples.
import json
for kind, count in {"ActivityPut": 9, "Activity": 7, "ActivityPause": 1, "ActivityDay": 2,
                    "ActivityLink": 2, "ActivityScoring": 3, "ActivityList": 1, "ActivityChanges": 2,
                    "ActivityConflict": 2, "ActivityGone": 2}.items():
    values = [json.loads(b) for b in blocks("model." + kind)]
    for b in blocks("model." + kind + "*2"):
        values.extend(json.loads(line) for line in b.splitlines() if line.strip())
    if len(values) != count:
        sys.exit(f"docs/API.md: expected {count} {kind} examples, found {len(values)}")
    with open(os.path.join(out, kind + ".json"), "w") as f:
        json.dump(values, f)
plus = blocks("model.CoachPlus")
notes = blocks("[]model.CoachNote")
note = blocks("model.CoachNote")
reasons = blocks("[]model.CoachReason")
ai = blocks("model.AIConsent")
if len(plus) != 4 or len(notes) != 1 or len(note) != 1 or len(reasons) != 1 or len(ai) != 1:
    sys.exit("docs/API.md: want 4 CoachPlus, 1 CoachNote, 1 []CoachNote, 1 []CoachReason and 1 AIConsent block, found %d, %d, %d, %d, %d" % (len(plus), len(note), len(notes), len(reasons), len(ai)))
for i, b in enumerate(plus, 1):
    open(os.path.join(out, "plus_%d.json" % i), "w").write(b)
open(os.path.join(out, "note.json"), "w").write(note[0])
open(os.path.join(out, "notes.json"), "w").write(notes[0])
open(os.path.join(out, "reasons.json"), "w").write(reasons[0])
open(os.path.join(out, "ai_consent.json"), "w").write(ai[0])
# Meal recognition from a photo and the AI consent per purpose (D370-D374): every block is written out, in the order of the doc.
drafts = blocks("model.NutritionRecognitionDraft")      # ready, no_food, failed (timeout), expired, confirmed
states = blocks("model.AIConsentPurposeState")          # meal_photo granted, meal_photo never asked
image_post = blocks("model.NutritionRecognitionImagePost")
confirm = blocks("model.NutritionRecognitionConfirm")
user = blocks("model.User")                             # the full GET /v1/me example (the shape excerpts are not JSON)
if len(drafts) != 5 or len(states) != 2 or len(image_post) != 1 or len(confirm) != 1 or len(user) != 1:
    sys.exit("docs/API.md: want 5 NutritionRecognitionDraft, 2 AIConsentPurposeState, 1 NutritionRecognitionImagePost, 1 NutritionRecognitionConfirm and 1 User block, found %d, %d, %d, %d, %d" % (len(drafts), len(states), len(image_post), len(confirm), len(user)))
for i, b in enumerate(drafts, 1):
    open(os.path.join(out, "recognition_%d.json" % i), "w").write(b)
for i, b in enumerate(states, 1):
    open(os.path.join(out, "ai_state_%d.json" % i), "w").write(b)
open(os.path.join(out, "recognition_post.json"), "w").write(image_post[0])
open(os.path.join(out, "recognition_confirm.json"), "w").write(confirm[0])
open(os.path.join(out, "user.json"), "w").write(user[0])
memory = {
    "personal_match": blocks("model.NutritionRecognitionCandidate"),
    "memory_patch": [b for b in blocks("model.UserPatch") if '"recognition_memory"' in b],
    "memory_export": [b for b in blocks("model.NutritionMealExportPage") if '"recognition_memory"' in b],
    "correction_rates": blocks("model.NutritionRecognitionCorrections"),
}
for name, examples in memory.items():
    if len(examples) != 1:
        sys.exit("docs/API.md: want one %s example, found %d" % (name, len(examples)))
    open(os.path.join(out, name + ".json"), "w").write(examples[0])
if '"recognition_correction_contributions"' not in memory["memory_export"][0]:
    sys.exit("docs/API.md: the recognition memory export example must include correction contributions")
PY
echo "→ the daily brief's examples (offline)"
mkdir "$WORK/fixtures"
cp "$HERE/swift/CheckFixtures.swift" "$WORK/fixtures/main.swift"
swiftc -swift-version 5 -o "$WORK/fixtures/check" "$WORK/Mirror.swift" "$HERE/swift/Support.swift" "$WORK/fixtures/main.swift"
COACH_FIXTURES="$WORK/coach" "$WORK/fixtures/check" "$TODAY"
if [ -n "${FIXTURES_ONLY:-}" ]; then exit 0; fi

# The documented answer of POST /v1/train/import, decoded with the mirror as it stands in the doc.
python3 - "$ROOT/docs/API.md" "$WORK/import_response.json" <<'PY'
import re, sys
doc = open(sys.argv[1]).read()
m = re.search(r"Response `200 TrainImportResponse`.*?```json\n(.*?)```", doc, re.S)
open(sys.argv[2], "w").write(m.group(1))
PY
export IMPORT_EXAMPLE="$WORK/import_response.json"

echo "→ Swift mirror from docs/API.md"
mkdir "$WORK/mirror"
cp "$HERE/swift/CheckMirror.swift" "$WORK/mirror/main.swift"
swiftc -swift-version 5 -o "$WORK/mirror/check" "$WORK/Mirror.swift" "$HERE/swift/Support.swift" "$WORK/mirror/main.swift"
"$WORK/mirror/check" "$TODAY"

if [ -f "$APP_DIR/Networking/Models.swift" ]; then
  echo "→ the app's current models ($APP_DIR: $APP_SOURCES)"
  mkdir "$WORK/app"
  cp "$HERE/swift/CheckApp.swift" "$WORK/app/main.swift"
  srcs=()
  for f in $APP_SOURCES; do srcs+=("$APP_DIR/$f"); done
  swiftc -swift-version 5 -o "$WORK/app/check" "${srcs[@]}" "$HERE/swift/Support.swift" "$WORK/app/main.swift"
  "$WORK/app/check" "$TODAY"
else
  echo "→ $APP_DIR/Networking/Models.swift not found, skipping the app compatibility check"
fi
