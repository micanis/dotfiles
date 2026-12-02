import { formatBytes, sizeReason } from './size.js';
import { changeLabels, describeInstallations } from './audit.js';
function textElement(tag, text, className) {
  const element = document.createElement(tag);
  element.textContent = text;
  if (className) element.className = className;
  return element;
}

export function initDetails(root, { inventory, rows, providers, sizeReasons, repository }) {
  const dialog = document.querySelector('#package-detail');
  const packages = new Map(inventory.packages.map(pkg => [pkg.id, pkg]));
  const sources = new Map(rows.map(row => [row.key, row]));

  function open(key, profileId) {
    const source = sources.get(key);
    const pkg = source.historical
      ? inventory.analysis.removedPackages.find(item => item.id === source.packageId)
      : packages.get(source.packageId);
    const profiles = inventory.profiles.filter(profile => source.profiles.includes(profile.id) && (!profileId || profile.id === profileId));
    dialog.querySelector('#detail-name').textContent = pkg.name;
    dialog.querySelector('#detail-profile').textContent = `${providers[source.provider]} · ${source.version || 'バージョン未取得'}`;
    const content = dialog.querySelector('#detail-content');
    content.replaceChildren();
    for (const profile of profiles) {
      const changes = inventory.analysis?.changes.filter(item => item.packageId === pkg.id && item.profile === profile.id) ?? [];
      for (const change of changes) {
        const note = textElement('section', '', 'mt-5 border border-base-300 p-3 text-sm');
        note.append(textElement('h3', `${profile.label} · ${change.kinds.map(kind => changeLabels[kind]).join('・')}`, 'font-semibold'));
        note.append(textElement('p', `以前: ${describeInstallations(change.before, providers)}`, 'mt-2 break-words'));
        note.append(textElement('p', `現在: ${describeInstallations(change.after, providers)}`, 'mt-1 break-words'));
        content.append(note);
      }
      if (pkg.audit?.duplicates[profile.id]) {
        content.append(textElement('p', `${profile.label}: 同じパッケージ名で異なる実体が複数あります。意図した併用か確認してください。${describeInstallations(pkg.installations[profile.id], providers)}`, 'mt-5 border-l-2 border-warning pl-3 text-sm'));
      }
      for (const installation of pkg.installations[profile.id].filter(item =>
        item.provider === source.provider && item.manager === source.manager && item.version === source.version)) {
        const section = textElement('section', '', 'mt-6 border-t border-base-300 pt-5');
        const scope = installation.scope === 'user' ? 'ユーザー環境 / Home Manager' : 'システム環境';
        section.append(textElement('h3', `${profile.label} · ${scope}`, 'mb-4 text-sm font-semibold'));
        const dl = document.createElement('dl');
        dl.className = 'grid grid-cols-[6rem_minmax(0,1fr)] gap-3 text-sm';
        const fields = [
          ['選択区分', installation.selection?.kind === 'selected' ? '自分で選んだもの' : installation.selection?.kind === 'automatic' ? '自動導入' : '判定できません'],
          ['選択の根拠', installation.selection?.evidence?.map(item => item.option).join('、') || (installation.selection?.kind === 'automatic' ? '上流モジュールによる追加' : '判定できません')],
          ['導入方法', installation.manager],
          ['導入元', providers[installation.provider]],
          ['バージョン', installation.version || '未取得'],
          ['説明', installation.description || '—'],
        ];
        if (pkg.audit?.duplicates[profile.id] && installation.storePath) fields.push(['実体', installation.storePath]);
        const size = installation.size;
        const reason = sizeReason(installation, sizeReasons);
        fields.push(['依存込み目安', size?.status === 'available' ? formatBytes(size.closureBytes) : reason.label]);
        if (size?.status === 'available') {
          fields.push(['主出力', formatBytes(size.narBytes)],
            ['容量の取得元', size.source === 'local-store' ? 'ローカル Nix メタデータ' : '公式キャッシュのメタデータ'],
            ['容量確認', new Date(size.checkedAt).toLocaleString('ja-JP')]);
        } else {
          fields.push(['容量情報', reason.detail]);
        }
        for (const [label, value] of fields) {
          dl.append(textElement('dt', label, 'text-base-content/60'), textElement('dd', value, 'break-all'));
        }
        dl.append(textElement('dt', installation.declarationKind === 'entry' ? '構成の入口' : '宣言元', 'text-base-content/60'));
        const sources = textElement('dd', '', 'space-y-2');
        for (const file of installation.declarations) {
          if (file.startsWith('upstream/')) sources.append(textElement('span', `上流モジュール: ${file.slice(9)}`));
          else {
            const link = textElement('a', file, 'link link-primary block font-mono text-sm break-all');
            link.href = `${repository}/blob/${source.historical ? inventory.analysis.baseline.revision : inventory.revision}/${file.split('/').map(encodeURIComponent).join('/')}`;
            sources.append(link);
          }
        }
        dl.append(sources);
        section.append(dl);
        content.append(section);
      }
    }
    dialog.showModal();
  }

  root.addEventListener('click', event => {
    const button = event.target.closest('button[data-row]');
    if (button) open(button.dataset.row, button.dataset.profile);
  });
}
