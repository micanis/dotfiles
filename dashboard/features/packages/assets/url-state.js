const parameters = { search: 'q', environment: 'env', provider: 'source', comparison: 'compare' };

export function readFilterURL(controls) {
  const query = new URL(window.location.href).searchParams;
  for (const [id, control] of Object.entries(controls)) {
    const value = query.get(parameters[id]);
    if (id === 'search') control.value = value ?? '';
    else control.value = [...control.options].some(option => option.value === value) ? value : (id === 'comparison' ? 'selected' : 'all');
  }
}

export function writeFilterURL(state, mode) {
  const url = new URL(window.location.href);
  for (const [id, parameter] of Object.entries(parameters)) {
    const value = state[id];
    if (value === (id === 'search' ? '' : id === 'comparison' ? 'selected' : 'all')) url.searchParams.delete(parameter);
    else url.searchParams.set(parameter, value);
  }
  // Keep unrelated query parameters and the hash, including deployment subpaths.
  if (url.href !== window.location.href) window.history[`${mode}State`](null, '', url);
}
