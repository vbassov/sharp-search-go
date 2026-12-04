#!/usr/bin/env bash
# Prints the Claude Code marketplace file for a release, with the checksum of each plugin zip.
#
# Usage: scripts/marketplace.sh <version> <SHA256SUMS> >.claude-plugin/marketplace.json
set -euo pipefail

version=${1:?version, like v0.1.0}
sums=${2:?the SHA256SUMS file of the release}

repo=vbassov/sharp-search-go

for name in linux-x64 linux-arm64 macos-x64 macos-arm64 windows-x64; do
  sum=$(awk -v file="plugin-$name.zip" '$2 == file { print $1 }' "$sums")
  [ -n "$sum" ] || { echo "no checksum for plugin-$name.zip" >&2; exit 1; }
  jq -n --arg name "sharp-search-$name" --arg platform "$name" --arg sum "$sum" \
    --arg url "https://github.com/$repo/releases/download/$version/plugin-$name.zip" '{
      name: $name,
      description: ("Web search and page fetching for agents (" + $platform + ")."),
      source: {source: "archive", url: $url, sha256: $sum}
    }'
done | jq -s '{
  name: "sharp-search-go",
  owner: {name: "vbassov"},
  plugins: .
}'
