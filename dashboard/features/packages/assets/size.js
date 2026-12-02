export function formatBytes(bytes) {
  if (typeof bytes !== 'number' || !Number.isFinite(bytes) || bytes < 0) return '未取得';
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB'];
  let value = bytes;
  let unit = 0;
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024;
    unit++;
  }
  return `${value.toFixed(unit === 0 || value >= 10 ? 0 : 1)} ${units[unit]}`;
}

// Mirrors size-reason.html: why an installation has no size.
export function sizeReason(installation, { reasons, providers }) {
  if (installation.manager !== 'Nix') return reasons.unsupported;
  return reasons[providers[installation.provider]] ?? reasons.unknown;
}
