#!/usr/bin/env bash
# Fetch the Forgejo API document the client is generated from, from Forgejo itself. Every Forgejo server serves a description of its own API at
# /swagger.v1.json, to anyone who asks, and that is the one source: this starts a throwaway server of the published image pinned in forgejo-swagger.pin,
# asks it for /swagger.v1.json, and removes it again.
#
# The document is Forgejo's own, so it is not committed: git ignores it, and what is committed is the pin, the definitions imported from the document
# and the client generated from those. What is fetched is held to the checksum in the pin, so what is generated from is known to be what was reviewed.
#
#   api-defs/get.sh                  # make sure the pinned document is on disk: fetch it when it is missing or is not the one pinned
#   api-defs/get.sh --repin [image]  # fetch the document of an image (default the newest of the pinned major release) and pin that one
#
# Needs docker, curl and jq. make runs the first form before anything that reads the document.
set -euo pipefail
cd "$(dirname "$0")/.."

svc=forgejo
pin="api-defs/${svc}-swagger.pin"

# checksum is the sha256 of a document's content, however it is laid out: keys sorted, no spacing
checksum() {
  if command -v sha256sum >/dev/null 2>&1; then
    jq -cS . "$1" | sha256sum | cut -d' ' -f1
  else
    jq -cS . "$1" | shasum -a 256 | cut -d' ' -f1
  fi
}

# fetch writes the document a fresh server of an image serves to a file
fetch() {
  echo "==> fetching the API document from a throwaway $1..." >&2
  FORGEJO_TEST_IMAGE="$1" ./.scripts/testenv.sh spec > "$2"
  jq -e '.info.version and .paths' "$2" >/dev/null || { echo "get.sh: $1 did not serve an API document" >&2; exit 1; }
}

fetched="$(mktemp)"
trap 'rm -f "$fetched"' EXIT

if [ "${1:-}" = "--repin" ]; then
  major="$(sed -n 's/^version=\([0-9]*\).*/\1/p' "$pin" 2>/dev/null || true)"
  image="${2:-codeberg.org/forgejo/forgejo:${major:-15}}"
  fetch "$image" "$fetched"
  # Forgejo gives its version with the Gitea one it follows after a +, as 15.0.14+gitea-1.22.0
  version="$(jq -r .info.version "$fetched")"
  version="${version%%+*}"
  sha256="$(checksum "$fetched")"
  cp "$fetched" "api-defs/${svc}-swagger-${version}.json"
  printf '%s\n' "# The Forgejo API document sdk/forgejo is generated from: its version, the published image whose server serves it at /swagger.v1.json, and the sha256 of its content." "# Written by api-defs/get.sh --repin, read by api-defs/get.sh. The document is fetched from a running server of that image and is not kept in this repository." "version=${version}" "image=codeberg.org/forgejo/forgejo:${version}" "sha256=${sha256}" > "$pin"
  echo "$svc: pinned ${version} (${sha256})"
  exit 0
fi

[ -f "$pin" ] || { echo "get.sh: $pin is missing; run api-defs/get.sh --repin" >&2; exit 1; }
version="$(sed -n 's/^version=//p' "$pin")"
image="$(sed -n 's/^image=//p' "$pin")"
sha256="$(sed -n 's/^sha256=//p' "$pin")"
doc="api-defs/${svc}-swagger-${version}.json"

if [ -f "$doc" ] && [ "$(checksum "$doc")" = "$sha256" ]; then
  exit 0
fi

fetch "$image" "$fetched"
got="$(checksum "$fetched")"
if [ "$got" != "$sha256" ]; then
  echo "get.sh: the document $image serves is not the one pinned" >&2
  echo "  pinned:  $sha256" >&2
  echo "  fetched: $got" >&2
  echo "the image changed under its tag, or the pin is stale; api-defs/get.sh --repin $image pins what it serves now, and make generate shows what that changes" >&2
  exit 1
fi
cp "$fetched" "$doc"
echo "$svc: fetched $doc"
