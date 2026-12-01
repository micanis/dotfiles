export const changeLabels = {
  added: '追加', removed: '削除', 'version-changed': 'バージョン変更',
  'source-changed': '導入元変更', 'scope-changed': 'スコープ変更', 'configuration-changed': '構成変更',
};
export function describeInstallations(items, providers) {
  return [...new Set(items.map(item => `${providers[item.provider]} / ${item.version || '未取得'} / ${item.scope === 'user' ? 'ユーザー' : 'システム'}`))].join('、') || 'なし';
}
