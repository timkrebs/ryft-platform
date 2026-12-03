#!/usr/bin/env bash
# scripts/spike/meal-photo.py's pure parts, without network or sips: the answer schema refuses a
# nutrient key, the JPEG strip drops EXIF and comments, the dry run's body carries no image bytes,
# the URL has the multi-region shape, both providers get the same prompt, image block and schema.
# Then both dry runs end to end (no photos, so no sips): the direct API's key never shows, and a
# real run without the key stops before anything is sent.
set -euo pipefail
cd "$(dirname "$0")/../.."
spike=scripts/spike/meal-photo.py
python3 -I "$spike" --self-test

fake="sk-ant-selftest-must-not-print"
out=$(ANTHROPIC_API_KEY="$fake" python3 -I "$spike" --dry-run --provider anthropic)
case "$out" in *"$fake"*) echo "FAIL: the dry run printed the API key" >&2; exit 1 ;; esac
for want in "POST https://api.anthropic.com/v1/messages" "x-api-key: <\$ANTHROPIC_API_KEY, redacted>" \
            "anthropic-version: 2026-10-21" '"model": "claude-haiku-5-5"' "base64 characters omitted" \
            '"output_config"' "nothing was sent"; do
  case "$out" in *"$want"*) ;; *) echo "FAIL: anthropic dry run lacks: $want" >&2; exit 1 ;; esac
done
case "$out" in *anthropic_version*) echo "FAIL: anthropic_version in the direct API's body" >&2; exit 1 ;; esac

out=$(python3 -I "$spike" --dry-run --project p)
for want in "locations/eu/publishers/anthropic/models/claude-haiku-5-5:rawPredict" \
            "Authorization: Bearer <gcloud auth print-access-token>" '"anthropic_version": "vertex-2023-10-16"'; do
  case "$out" in *"$want"*) ;; *) echo "FAIL: vertex dry run lacks: $want" >&2; exit 1 ;; esac
done

if err=$(env -u ANTHROPIC_API_KEY python3 -I "$spike" --provider anthropic scripts/tests 2>&1); then
  echo "FAIL: a run without ANTHROPIC_API_KEY must stop" >&2; exit 1
fi
case "$err" in *"no API key"*) ;; *) echo "FAIL: unexpected stop: $err" >&2; exit 1 ;; esac
echo "ok: meal-photo dry runs"
