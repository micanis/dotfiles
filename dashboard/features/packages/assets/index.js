import { initSidebar } from './sidebar.js';
import { initFilters } from './filters.js';
import { initDetails } from './detail.js';
import { initSort } from './sort.js';
import { indexPackage, matchesSource } from './model.js';

export function initPackages(context) {
  const root = document.querySelector('#packages');
  const { inventory } = context;
  const packages = new Map([...inventory.packages, ...(inventory.analysis?.removedPackages ?? [])].map(pkg => [pkg.id, indexPackage(pkg, inventory.profiles)]));
  const sources = new Map(context.rows.map(row => [row.key, row]));
  const rows = [...root.querySelectorAll('#package-rows tr')];
  const counter = root.querySelector('#result-count');
  const emptyState = root.querySelector('#empty-state');
  const table = root.querySelector('#package-table');
  const heading = root.querySelector('#packages-heading');
  const comparison = root.querySelector('#comparison');
  const viewCounts = [...root.querySelectorAll('[data-view-count]')];
  const views = [...new Set(viewCounts.map(element => element.dataset.viewCount))];

  initSidebar(root);
  initSort(root, context);
  initDetails(root, context);
  const filters = initFilters(root, state => {
    const baseline = inventory.analysis?.baseline;
    const comparisonNote = root.querySelector('#comparison-note');
    comparisonNote.hidden = state.comparison !== 'changed';
    comparisonNote.textContent = baseline?.available
      ? `比較元 ${baseline.revision.slice(0, 7)} → 現在の構成${inventory.dirty ? '（未コミットの変更を含む）' : ''}`
      : baseline?.reason || '比較元がありません';
    let count = 0;
    const packageIds = new Set();
    for (const row of rows) {
      const matches = matchesSource(packages.get(row.dataset.package), sources.get(row.dataset.row), state);
      row.hidden = !matches;
      if (matches) {
        count++;
        packageIds.add(row.dataset.package);
      }
    }
    counter.textContent = `${packageIds.size} パッケージ · ${count} 導入経路`;
    heading.textContent = comparison.selectedOptions[0]?.textContent ?? '';
    // Each view's package count under the current search, source and environment.
    const totals = Object.fromEntries(views.map(view => [view, new Set()]));
    for (const row of rows) {
      const item = packages.get(row.dataset.package);
      const source = sources.get(row.dataset.row);
      for (const view of views) {
        if (matchesSource(item, source, { ...state, comparison: view })) totals[view].add(row.dataset.package);
      }
    }
    for (const element of viewCounts) element.textContent = totals[element.dataset.viewCount].size;
    emptyState.hidden = count !== 0;
    table.hidden = count === 0;
  });
  filters.refresh();
}
