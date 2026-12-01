def ensure($condition; $message):
  if $condition then . else error("Invalid inventory: " + $message) end;
def nonempty: type == "string" and length > 0;
def safe_path:
  type == "string" and length > 0
  and (startswith("/") | not)
  and (contains("\\") | not)
  and (test("[[:cntrl:]]|(^|/)\\.\\.?(/|$)") | not);
def bytes: type == "number" and . >= 0 and floor == .;
def size_metadata:
  type == "object"
  and (if .status == "available" then
    (.narBytes | bytes) and (.closureBytes | bytes) and .closureBytes >= .narBytes
    and (.source == "local-store" or .source == "binary-cache")
    and (.checkedAt | type == "string" and test("^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z$"))
  else
    (.status == "unavailable" or .status == "unsupported")
    and .narBytes == null and .closureBytes == null and .source == null
  end);

ensure(type == "object" and .schemaVersion == 1; "unsupported schemaVersion")
| ensure(.revision | type == "string" and test("^([0-9a-f]{40}|[0-9a-f]{64})$"); "revision must be a Git commit")
| ensure(.branch | nonempty; "branch is required")
| ensure(.dirty | type == "boolean"; "dirty must be boolean")
| ensure(.generatedAt | type == "string" and test("^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z$"); "generatedAt must be UTC ISO 8601")
| ensure(.profiles | type == "array"; "profiles must be an array")
| ensure((.profiles | map(.id) | sort) == ["darwin", "linux-gui", "linux-headless", "nixos"]; "all four profiles are required exactly once")
| ensure(all(.profiles[];
    (.label | nonempty) and (.subtitle | nonempty) and (.platform | nonempty)
    and (.entry | safe_path)
    and (.count | type == "number" and . >= 0 and floor == .)
  ); "invalid profile metadata")
| ensure(.packages | type == "array" and length > 0; "packages must not be empty")
| ensure(all(.packages[];
    (.name | nonempty) and (.id == (.name | ascii_downcase))
    and (.installations | type == "object" and length > 0)
  ); "invalid package metadata")
| ensure((.packages | map(.id) | length) == (.packages | map(.id) | unique | length); "duplicate package IDs")
| (.profiles | map(.id)) as $profile_ids
| ensure(all(.packages[].installations | to_entries[];
    (.key as $profile | $profile_ids | index($profile) != null)
    and (.value | type == "array" and length > 0)
  ); "installation references an unknown or empty profile")
| ensure(all(.packages[].installations[][];
    (.name | nonempty) and (.version | type == "string") and (.description | type == "string")
    and (.scope == "user" or .scope == "system")
    and (.manager == "Nix" or .manager == "Homebrew Cask" or .manager == "Mac App Store")
    and (.provider as $provider | $providers[0] | has($provider))
    and (.entry | safe_path)
    and (.selection.kind == "selected" or .selection.kind == "automatic" or .selection.kind == "unknown")
    and (.selection.reason == "package-list" or .selection.reason == "enabled-option" or .selection.reason == "module-default")
    and (.selection.evidence | type == "array" and all(.[]; (.option | nonempty) and (.file | safe_path)))
    and (if .selection.kind == "selected" then (.selection.evidence | length > 0) else true end)
    and (.declarationKind == "entry" or .declarationKind == "definition")
    and (.declarations | type == "array" and length > 0 and all(.[]; safe_path))
  ); "invalid installation metadata, provider, or source path")
| ensure(all(.packages[]; . as $package | all(.installations[][]; .name | ascii_downcase == $package.id)); "installation name does not match package ID")
| ensure(all(.packages[].installations[][];
    (.size | size_metadata)
    and (if .manager == "Nix" then
      (.storePath | type == "string" and test("^/nix/store/[0-9abcdfghijklmnpqrsvwxyz]{32}-[^/[:cntrl:]]+$"))
      and .size.status != "unsupported"
    else .storePath == null and .size.status == "unsupported" end)
  ); "invalid package size or store path")
| . as $inventory
| ensure(all(.profiles[]; . as $profile |
    ([$inventory.packages[] | select(.installations | has($profile.id))] | length) == $profile.count
  ); "profile counts disagree with package rows")
| ensure(.analysis.baseline.available | type == "boolean"; "baseline availability is required")
| ensure(if .analysis.baseline.available then (.analysis.baseline.revision | type == "string" and test("^[0-9a-f]{40}$")) else .analysis.baseline.revision == null end; "invalid baseline revision")
| ensure(.analysis.changes | type == "array" and all(.[];
    (.packageId | nonempty) and (.profile as $profile | $profile_ids | index($profile) != null)
    and (.kinds | type == "array" and length > 0 and all(.[]; . == "added" or . == "removed" or . == "version-changed" or . == "source-changed" or . == "scope-changed" or . == "configuration-changed"))
    and (.before | type == "array") and (.after | type == "array")
  ); "invalid changes")
| ensure(.analysis.removedPackages | type == "array"; "removed packages must be an array")
| ensure(if .analysis.baseline.available then true else (.analysis.changes | length == 0) and (.analysis.removedPackages | length == 0) end; "changes require a baseline")
| true
