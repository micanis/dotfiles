export function indexPackage(pkg, profiles) {
  const installations = Object.values(pkg.installations).flat();
  const signatures = profiles.map(profile => JSON.stringify(
    (pkg.installations[profile.id] ?? [])
      .map(item => `${item.provider}:${item.version}:${item.scope}`).sort(),
  ));
  return {
    search: `${pkg.name} ${installations.map(item => item.description).join(' ')}`.toLocaleLowerCase(),
    common: profiles.every(profile => (pkg.installations[profile.id]?.length ?? 0) > 0),
    different: new Set(signatures).size > 1,
  };
}

export function matchesSource(item, source, state) {
  if (!item.search.includes(state.search.trim().toLocaleLowerCase())
      || (state.provider !== 'all' && source.provider !== state.provider)) return false;
  let profiles = source.profiles;
  const view = state.comparison;
  if (source.historical && view !== 'changed') return false;
  if (view === 'selected') profiles = source.selectedProfiles;
  if (view === 'automatic') profiles = source.automaticProfiles;
  if (view === 'changed') profiles = source.changedProfiles;
  if (view === 'duplicates') profiles = source.duplicateProfiles;
  return profiles.length > 0
    && (state.environment === 'all' || profiles.includes(state.environment))
    && (view !== 'different' || item.different)
    && (view !== 'common' || item.common);
}
