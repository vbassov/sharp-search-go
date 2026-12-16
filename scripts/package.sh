#!/usr/bin/env bash
# Builds the release files: one archive per platform with sharp-search and rustxng, and one Claude
# Code plugin zip per platform. Optionally stage Codex plugins in a separate directory.
#
# Usage: scripts/package.sh <version> <rustxng-dir> <out-dir> [codex-dir]
#   <rustxng-dir> holds one folder per platform, rustxng-<name>/rustxng[.exe], as the build jobs
#   upload them.
set -euo pipefail

version=${1:?version, like v0.1.0}
rustxng_dir=${2:?folder with the rustxng binaries}
out=${3:?output folder}

repo=vbassov/sharp-search-go
root=$(cd "$(dirname "$0")/.." && pwd)
mkdir -p "$out"
out=$(cd "$out" && pwd)
rustxng_dir=$(cd "$rustxng_dir" && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# name goos goarch
platforms=(
  "linux-x64 linux amd64"
  "linux-arm64 linux arm64"
  "macos-x64 darwin amd64"
  "macos-arm64 darwin arm64"
  "windows-x64 windows amd64"
)

for entry in "${platforms[@]}"; do
  read -r name goos goarch <<<"$entry"
  exe=""
  [ "$goos" = windows ] && exe=".exe"

  rustxng="$rustxng_dir/rustxng-$name/rustxng$exe"
  [ -f "$rustxng" ] || { echo "missing $rustxng" >&2; exit 1; }

  # The files of one platform.
  base="sharp-search-$version-$name"
  stage="$work/$base"
  mkdir -p "$stage"
  (cd "$root" && CGO_ENABLED=0 GOOS=$goos GOARCH=$goarch go build -trimpath -ldflags "-s -w" -o "$stage/sharp-search$exe" .)
  install -m 0755 "$rustxng" "$stage/rustxng$exe"
  cp "$root/LICENSE" "$root/THIRD_PARTY_NOTICES.md" "$root/README.md" "$stage/"

  # The plain archive.
  if [ "$goos" = windows ]; then
    (cd "$work" && zip -qr "$out/$base.zip" "$base")
  else
    (cd "$work" && tar -czf "$out/$base.tar.gz" "$base")
  fi

  # The plugin: the same files, with the plugin manifest and the MCP server entry. The plugin name
  # carries the platform, because a plugin is one folder and a marketplace entry cannot pick a
  # file by operating system.
  plugin="$work/plugin-$name"
  mkdir -p "$plugin/.claude-plugin"
  cp -a "$stage/." "$plugin/"
  cp -a "$root/skills" "$plugin/skills"
  jq -n --arg name "sharp-search-$name" --arg version "${version#v}" --arg repo "https://github.com/$repo" '{
    name: $name,
    version: $version,
    description: "Web search and page fetching for agents, with Safari TLS fingerprints. No browser, no API keys.",
    author: {name: "vbassov"},
    repository: $repo,
    license: "MIT"
  }' >"$plugin/.claude-plugin/plugin.json"
  # The plugin runs RustXNG with the full profile: the standard one has no web search engines. Long
  # pages are saved in the plugin's data folder, which Claude Code keeps across updates.
  jq -n --arg command "\${CLAUDE_PLUGIN_ROOT}/sharp-search$exe" --arg save "\${CLAUDE_PLUGIN_DATA}/pages" '{
    mcpServers: {"sharp-search": {command: $command, args: ["--profile", "full", "--save-dir", $save]}}
  }' >"$plugin/.mcp.json"
  (cd "$plugin" && zip -qr "$out/plugin-$name.zip" .)
  if [[ -n ${4:-} ]]; then
    bash "$root/scripts/codex-plugin.sh" "$stage" "$plugin/.claude-plugin/plugin.json" "$4"
  fi
done

(cd "$out" && sha256sum -- * >SHA256SUMS)
echo "wrote $(ls "$out" | wc -l) files to $out"
