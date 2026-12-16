#!/usr/bin/env bash
# Generate the marketplace on main from the exact plugin tree published by CI.
set -euo pipefail

root=${1:?Codex output directory}
sha=${2:?plugin commit}
jq -se --arg sha "$sha" '{
  name: "sharp-search-go",
  interface: {displayName: "Sharp Search Go"},
  plugins: map({
    name,
    source: {
      source: "git-subdir",
      url: "https://github.com/vbassov/sharp-search-go.git",
      path: ("./plugins/" + .name),
      ref: "codex-plugins",
      sha: $sha
    },
    policy: {installation: "AVAILABLE", authentication: "ON_INSTALL"},
    category: "Productivity"
  })
}' "$root"/plugins/*/.codex-plugin/plugin.json
