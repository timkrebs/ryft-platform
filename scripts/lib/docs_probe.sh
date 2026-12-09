#!/usr/bin/env bash
# Check the public domain from the checkout, using only the checked-in Hosting policy.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
base=${1%/}
expected=$(jq -er '[.hosting.headers[].headers[] | select(.key == "Content-Security-Policy").value]
  | select(length == 1) | .[0] | strings' web/science-docs/firebase.docs.json) \
  || { echo "::error title=site::could not read the configured docs policy"; exit 1; }

probe() {
  local path=$1 status=$2
  curl --disable -s --retry 3 --max-time 30 -o /dev/null -w '{"status":%{http_code},"headers":%{header_json}}' "$base/$path" \
    | jq -se --argjson status "$status" --arg csp "$expected" --arg none "'none'" '
        def restrictive:
          split(";") | map([scan("\\S+")] | select(length > 0)) as $directives |
          all("default-src", "script-src", "frame-ancestors", "object-src", "base-uri", "form-action";
            . as $required |
            [$directives[] | select((.[0] | ascii_downcase) == $required) | .[1:]] == [[$none]]);
        length == 1 and (.[0] |
          .status == $status and .headers["content-security-policy"] == [$csp] and
          (.headers["content-security-policy"][0] | restrictive))' >/dev/null \
    || { echo "::error title=site::expected HTTP $status and the required docs policy"; exit 1; }
}

probe overview 200
probe "missing-$GITHUB_RUN_ID-$RANDOM" 404
