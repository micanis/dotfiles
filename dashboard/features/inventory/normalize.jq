{
  schemaVersion: 1,
  revision: $revision,
  branch: $branch,
  generatedAt: $generatedAt,
  dirty: $dirty,
  profiles: map(. + {count: ([.packages[].name | ascii_downcase] | unique | length)} | del(.packages)),
  packages: (
    [ .[] | .id as $profile | .packages[] | {profile: $profile, package: .} ]
    | group_by(.package.name | ascii_downcase)
    | map({
        id: (.[0].package.name | ascii_downcase),
        name: .[0].package.name,
        installations: (
          group_by(.profile)
          | map({key: .[0].profile, value: (map(.package) | unique_by([.scope, .provider, .manager, .version, .storePath]))})
          | from_entries
        )
      })
    | sort_by(.id)
  )
}
