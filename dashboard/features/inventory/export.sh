#!/bin/sh
set -eu
feature_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
dashboard_dir=$(CDPATH= cd -- "$feature_dir/../.." && pwd)
repo_dir=$(CDPATH= cd -- "$dashboard_dir/.." && pwd)
mkdir -p "$dashboard_dir/data" "$dashboard_dir/.tools"
raw=$(mktemp)
# Keep incomplete snapshots outside Hugo's watched data directory.
output=$(mktemp "$dashboard_dir/.tools/inventory.XXXXXX")
trap 'rm -f "$raw" "$output"' 0
trap 'exit 130' INT
trap 'exit 143' TERM

DASHBOARD_REPO="$repo_dir" nix eval --impure --json --file "$feature_dir/export.nix" \
  --apply 'export: export { repo = builtins.getEnv "DASHBOARD_REPO"; }' > "$raw"

revision=$(git -C "$repo_dir" rev-parse HEAD)
branch=$(git -C "$repo_dir" branch --show-current)
dirty=false
if [ -n "$(git -C "$repo_dir" status --porcelain --untracked-files=no)" ]; then dirty=true; fi
jq --arg revision "$revision" \
  --arg branch "${branch:-detached HEAD}" \
  --arg generatedAt "$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
  --argjson dirty "$dirty" \
  -f "$feature_dir/normalize.jq" "$raw" > "$output"
uv run --isolated --no-project --managed-python --python 3.13 python "$feature_dir/sizes.py" "$output"
uv run --isolated --no-project --managed-python --python 3.13 python "$feature_dir/audit.py" "$output"
sh "$feature_dir/validate.sh" "$output"
mv "$output" "$dashboard_dir/data/inventory.json"
jq -r '"Inventory: \(.packages | length) packages across \(.profiles | length) profiles (\(.revision[0:7]))"' \
  "$dashboard_dir/data/inventory.json"
