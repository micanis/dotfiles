"""Read-only comparison of declared installations."""
import copy
import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile

FEATURE = Path(__file__).resolve().parent


def identity(item):
    return ('Nix', item['storePath']) if item.get('storePath') else (item['manager'], item['provider'], item['version'], item['name'])


def signature(items):
    return sorted(set((i['provider'], i['manager'], i['version'], i['scope']) for i in items))


def analyze(current, previous=None, reason=None):
    old = {p['id']: p for p in previous['packages']} if previous else {}
    new = {p['id']: p for p in current['packages']}
    changes, removed = [], []
    duplicates = 0
    for pkg in current['packages']:
        pkg['audit'] = {'changes': {}, 'duplicates': {}}
        for profile, items in pkg['installations'].items():
            if len(set(map(identity, items))) > 1:
                pkg['audit']['duplicates'][profile] = True
                duplicates += 1
    if previous:
        for package_id in sorted(old.keys() | new.keys()):
            before = old.get(package_id, {}).get('installations', {})
            after = new.get(package_id, {}).get('installations', {})
            deleted = {}
            for profile in sorted(before.keys() | after.keys()):
                a, b = before.get(profile, []), after.get(profile, [])
                if signature(a) == signature(b):
                    continue
                kinds = []
                if not a:
                    kinds = ['added']
                elif not b:
                    kinds = ['removed']
                    deleted[profile] = copy.deepcopy(a)
                else:
                    if {(i['provider'], i['manager']) for i in a} != {(i['provider'], i['manager']) for i in b}:
                        kinds.append('source-changed')
                    if {i['version'] for i in a} != {i['version'] for i in b}:
                        kinds.append('version-changed')
                    if {i['scope'] for i in a} != {i['scope'] for i in b}:
                        kinds.append('scope-changed')
                    if not kinds:
                        kinds.append('configuration-changed')
                changes.append({'packageId': package_id, 'profile': profile, 'kinds': kinds, 'before': a, 'after': b})
                if b:
                    new[package_id]['audit']['changes'][profile] = kinds
            if deleted:
                pkg = copy.deepcopy(old[package_id])
                pkg['installations'] = deleted
                pkg['audit'] = {'changes': {p: ['removed'] for p in deleted}, 'duplicates': {}}
                removed.append(pkg)
    current['analysis'] = {
        'baseline': {'available': previous is not None, 'revision': previous['revision'] if previous else None, 'reason': reason},
        'changes': changes, 'removedPackages': removed, 'duplicateCount': duplicates,
    }
    return current


def run(args, **kwargs):
    return subprocess.run(args, check=True, capture_output=True, text=True, timeout=180, **kwargs).stdout


def baseline(repo, current):
    ref = os.environ.get('DASHBOARD_BASE_REF') or ('HEAD' if current['dirty'] else 'HEAD^')
    try:
        revision = run(['git', '-C', str(repo), 'rev-parse', '--verify', '--end-of-options', ref + '^{commit}']).strip()
        digest = hashlib.sha256()
        for name in ['export.nix', 'selection.nix', 'normalize.jq']:
            digest.update((FEATURE / name).read_bytes())
        digest.update(os.environ.get('USER', '').encode())
        cache = FEATURE.parents[1] / '.tools/baselines' / (revision + '-' + digest.hexdigest()[:16] + '.json')
        if cache.exists():
            return json.loads(cache.read_text()), None
        with tempfile.TemporaryDirectory(prefix='dotfiles-baseline-') as directory:
            root = Path(directory).resolve()
            archive = root / 'source.tar'
            run(['git', '-C', str(repo), 'archive', '--format=tar', '-o', str(archive), revision])
            source = root / 'source'
            source.mkdir()
            run(['tar', '-xf', str(archive), '-C', str(source)])
            raw = run(['nix', 'eval', '--impure', '--json', '--file', str(FEATURE / 'export.nix'),
                       '--apply', 'export: export { repo = builtins.getEnv "DASHBOARD_REPO"; }'], env=dict(os.environ, DASHBOARD_REPO=str(source)))
            normalized = run(['jq', '--arg', 'revision', revision, '--arg', 'branch', ref,
                              '--arg', 'generatedAt', current['generatedAt'], '--argjson', 'dirty', 'false',
                              '-f', str(FEATURE / 'normalize.jq')], input=raw)
            data = json.loads(normalized)
            for pkg in data['packages']:
                for items in pkg['installations'].values():
                    for item in items:
                        item['size'] = {'status': 'unavailable' if item['manager'] == 'Nix' else 'unsupported',
                                        'narBytes': None, 'closureBytes': None, 'source': None, 'checkedAt': None}
            cache.parent.mkdir(parents=True, exist_ok=True)
            cache.write_text(json.dumps(data))
            return data, None
    except (subprocess.SubprocessError, OSError, ValueError) as error:
        print(f'Baseline unavailable ({ref}): {type(error).__name__}', file=sys.stderr)
        if isinstance(error, subprocess.CalledProcessError):
            print(error.stderr[-5000:], file=sys.stderr)
        return None, '比較元を取得できませんでした。初回コミットや過去の構成を評価できない場合は比較を省略します。'


if __name__ == '__main__':
    path = Path(sys.argv[1])
    data = json.loads(path.read_text())
    previous, reason = baseline(FEATURE.parents[2], data)
    path.write_text(json.dumps(analyze(data, previous, reason), ensure_ascii=False))
