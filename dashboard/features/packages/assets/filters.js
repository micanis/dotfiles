import { readFilterURL, writeFilterURL } from './url-state.js';

export function initFilters(root, onChange) {
  const controls = Object.fromEntries(
    ['search', 'environment', 'provider', 'comparison'].map(id => [id, root.querySelector(`#${id}`)]),
  );
  const shortcuts = [...root.querySelectorAll('[data-filter]')];
  const state = () => Object.fromEntries(Object.entries(controls).map(([id, element]) => [id, element.value]));
  const publish = (mode = 'push') => {
    const current = state();
    for (const button of shortcuts) {
      button.setAttribute('aria-pressed', String(current[button.dataset.filter] === button.dataset.value));
    }
    if (mode) writeFilterURL(current, mode);
    onChange(current);
  };
  readFilterURL(controls);
  for (const button of shortcuts) {
    button.disabled = false;
    button.addEventListener('click', () => {
      controls[button.dataset.filter].value = button.dataset.value;
      publish();
    });
  }
  for (const [id, control] of Object.entries(controls)) {
    // Typing replaces the current entry; discrete filter selections can be
    // revisited with Back/Forward without adding an entry for every keystroke.
    control.addEventListener('input', () => publish(id === 'search' ? 'replace' : 'push'));
  }
  window.addEventListener('popstate', () => {
    readFilterURL(controls);
    publish(null);
  });
  root.querySelector('#reset').addEventListener('click', () => {
    for (const [id, control] of Object.entries(controls)) control.value = id === 'search' ? '' : id === 'comparison' ? 'selected' : 'all';
    publish();
  });
  document.addEventListener('keydown', event => {
    const editing = document.activeElement?.matches('input, textarea, select, [contenteditable="true"]');
    if (event.key === '/' && !event.metaKey && !event.ctrlKey && !event.altKey && !editing && !document.querySelector('dialog[open]')) {
      event.preventDefault();
      root.dispatchEvent(new Event('sidebar:open'));
      controls.search.focus();
    }
  });
  return {
    refresh: () => publish('replace'),
  };
}
