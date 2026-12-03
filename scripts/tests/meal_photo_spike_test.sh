#!/usr/bin/env bash
# scripts/spike/meal-photo.py's pure parts, without network or sips: the answer schema refuses a
# nutrient key, the JPEG strip drops EXIF and comments, the dry run's body carries no image bytes,
# the URL has the multi-region shape.
set -euo pipefail
cd "$(dirname "$0")/../.."
python3 -I scripts/spike/meal-photo.py --self-test
