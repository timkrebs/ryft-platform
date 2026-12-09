# shellcheck shell=bash

smoke_upload_pages() {
  local dir=$1 pages=$2 i page counts code response="$1/response"
  for ((i=1; i<=pages; i++)); do
    page=$(printf '%s/page-%03d.json' "$dir" "$i")
    counts=$(python3 -c 'import json,sys; p=json.load(sys.stdin); print("%d samples, %d sleep" % (len(p["samples"]), len(p["sleep"])))' < "$page") || return
    echo "→ POST /v1/sync (gzip) page $i/$pages ($counts)"
    gzip -c "$page" > "$dir/upload.gz" || return
    code=$(curl -sS -o "$response" -w '%{http_code}' -X POST "$INGEST_URL/v1/sync" -H "Authorization: Bearer $API_KEY" \
      -H 'Content-Type: application/json' -H 'Content-Encoding: gzip' --data-binary @"$dir/upload.gz") || return
    API_KEY="$API_KEY" python3 -I "$HERE/lib/sync_response.py" --page "$i/$pages" --status "$code" "$response" || return
  done
}
