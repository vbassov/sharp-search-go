#!/usr/bin/env bash
# Stage one native plugin from the release files and shared metadata.
set -euo pipefail

stage=${1:?release directory}
manifest=${2:?plugin metadata}
name=$(jq -er '.name' "$manifest" | tr -d '\r')
plugin=${3:?Codex output directory}/plugins/$name
mkdir -p "$plugin/.codex-plugin"
cp -a "$stage/." "$plugin/"
cp -a "$(dirname "$0")/../skills" "$plugin/skills"
jq '. + {skills: "./skills/", mcpServers: "./.mcp.json"}' "$manifest" >"$plugin/.codex-plugin/plugin.json"

# Codex resolves cwd against the installed plugin. Launch from there even on
# Windows, where a relative executable may resolve against the parent's cwd.
if [[ $name == *-windows-* ]]; then
  command=cmd.exe
  args='["/d", "/c", ".\\sharp-search.exe", "--profile", "standard"]'
  exe=.exe
else
  command=/bin/sh
  args='["-c", "exec ./sharp-search --profile standard"]'
  exe=
fi
chmod +x "$plugin/sharp-search$exe" "$plugin/rustxng$exe"
jq -n --arg command "$command" --argjson args "$args" '{
  mcpServers: {"sharp-search": {command: $command, args: $args, cwd: "."}}
}' >"$plugin/.mcp.json"
