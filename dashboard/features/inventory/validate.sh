#!/bin/sh
set -eu
feature_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
dashboard_dir=$(CDPATH= cd -- "$feature_dir/../.." && pwd)
repo_dir=$(CDPATH= cd -- "$dashboard_dir/.." && pwd)
inventory_file=${1:-"$dashboard_dir/data/inventory.json"}

jq --slurpfile providers "$feature_dir/data/providers.json" \
  -e -f "$feature_dir/validate.jq" "$inventory_file" > /dev/null

# Source paths have already been checked for traversal and control characters.
jq -r '[.profiles[].entry, (.packages[].installations[][] | .entry, .declarations[])]
  | unique[] | select(. != null and (startswith("upstream/") | not))' "$inventory_file" |
while IFS= read -r source; do
  if [ ! -f "$repo_dir/$source" ]; then
    printf 'Invalid inventory: source file does not exist: %s\n' "$source" >&2
    exit 1
  fi
done
printf 'Inventory validation passed.\n'
