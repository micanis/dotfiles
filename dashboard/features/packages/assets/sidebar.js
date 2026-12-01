const storageKey = 'dotfiles-atlas.sidebar-open';

export function initSidebar(root) {
  const sidebar = root.querySelector('#package-sidebar');
  const toggle = document.querySelector('#sidebar-toggle');
  let open = false;
  try {
    open = localStorage.getItem(storageKey) === 'true';
  } catch { /* Storage may be unavailable; keep the controls usable. */ }

  const update = (value, save = true) => {
    open = value;
    sidebar.hidden = !open;
    toggle.setAttribute('aria-expanded', String(open));
    const label = open ? 'サイドバーを閉じる' : 'サイドバーを開く';
    toggle.setAttribute('aria-label', label);
    toggle.title = label;
    if (save) {
      try { localStorage.setItem(storageKey, String(open)); } catch { /* Optional persistence. */ }
    }
  };
  toggle.disabled = false;
  toggle.addEventListener('click', () => update(!open));
  root.addEventListener('sidebar:open', () => update(true));
  document.addEventListener('keydown', event => {
    if (open && event.key === 'Escape' && !document.querySelector('dialog[open]')) {
      event.preventDefault();
      update(false);
      toggle.focus();
    }
  });
  document.addEventListener('pointerdown', event => {
    if (open && !sidebar.contains(event.target) && !toggle.contains(event.target)) update(false);
  });
  update(open, false);
}
