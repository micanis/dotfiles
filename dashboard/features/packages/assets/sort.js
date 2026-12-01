export function initSort(root, { rows, inventory, providers }) {
  const body = root.querySelector('#package-rows');
  const table = root.querySelector('#package-table');
  const buttons = [...root.querySelectorAll('button[data-sort]')];
  const mobileKey = root.querySelector('#sort-key');
  const mobileDirection = root.querySelector('#sort-direction');
  const labels = Object.fromEntries(buttons.map(button => [button.dataset.sort, button.querySelector('[data-sort-label]').textContent]));
  const profiles = new Map(inventory.profiles.map(profile => [profile.id, profile.label]));
  const sources = new Map(rows.map(row => [row.key, row]));
  const entries = [...body.children].map(element => {
    const source = sources.get(element.dataset.row);
    return {
      element,
      values: {
        name: source.name,
        provider: providers[source.provider],
        version: source.version,
        size: source.size?.known > 0 ? source.size.maxBytes : null,
        environment: source.profiles.map(profile => profiles.get(profile)).join(' / '),
      },
    };
  });
  const collator = new Intl.Collator('ja', { numeric: true, sensitivity: 'base' });
  let state;

  function readURL() {
    const query = new URL(window.location.href).searchParams;
    return {
      key: Object.hasOwn(labels, query.get('sort')) ? query.get('sort') : 'name',
      direction: query.get('order') === 'desc' ? 'desc' : 'asc',
    };
  }

  function apply(mode) {
    entries.sort((a, b) => {
      const first = a.values[state.key];
      const second = b.values[state.key];
      // Missing versions stay at the end in either direction.
      if (state.key === 'version' && (!first || !second) && first !== second) return first ? -1 : 1;
      if (state.key === 'size' && (first === null || second === null) && first !== second) return first === null ? 1 : -1;
      const compared = state.key === 'size' ? (first ?? 0) - (second ?? 0) : collator.compare(first, second);
      return compared * (state.direction === 'asc' ? 1 : -1)
        || collator.compare(a.values.name, b.values.name)
        || collator.compare(a.values.provider, b.values.provider)
        || collator.compare(a.values.version, b.values.version)
        || a.element.dataset.row.localeCompare(b.element.dataset.row);
    });
    body.replaceChildren(...entries.map(entry => entry.element));
    table.scrollTop = 0;
    for (const button of buttons) {
      const active = button.dataset.sort === state.key;
      const indicator = button.querySelector('[data-sort-indicator]');
      button.disabled = false;
      button.closest('th').setAttribute('aria-sort', active ? (state.direction === 'asc' ? 'ascending' : 'descending') : 'none');
      button.setAttribute('aria-label', `${labels[button.dataset.sort]}を${active && state.direction === 'asc' ? '降順' : '昇順'}で並べ替え`);
      indicator.textContent = active ? (state.direction === 'asc' ? '↑' : '↓') : '↕';
      indicator.classList.toggle('text-primary', active);
      indicator.classList.toggle('text-base-content/40', !active);
    }
    mobileKey.disabled = false;
    mobileDirection.disabled = false;
    mobileKey.value = state.key;
    mobileDirection.querySelector('span').textContent = state.direction === 'asc' ? '↑' : '↓';
    mobileDirection.setAttribute('aria-label', `${labels[state.key]}を${state.direction === 'asc' ? '降順' : '昇順'}で並べ替え`);

    if (mode) {
      const url = new URL(window.location.href);
      if (state.key === 'name') url.searchParams.delete('sort'); else url.searchParams.set('sort', state.key);
      if (state.direction === 'asc') url.searchParams.delete('order'); else url.searchParams.set('order', state.direction);
      if (url.href !== window.location.href) window.history[`${mode}State`](null, '', url);
    }
  }

  for (const button of buttons) button.addEventListener('click', () => {
    const key = button.dataset.sort;
    state = { key, direction: state.key === key && state.direction === 'asc' ? 'desc' : 'asc' };
    apply('push');
  });
  mobileKey.addEventListener('change', () => {
    state = { key: mobileKey.value, direction: 'asc' };
    apply('push');
  });
  mobileDirection.addEventListener('click', () => {
    state.direction = state.direction === 'asc' ? 'desc' : 'asc';
    apply('push');
  });
  window.addEventListener('popstate', () => {
    state = readURL();
    apply(null);
  });
  state = readURL();
  apply('replace');
}
