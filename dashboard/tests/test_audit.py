import copy
import sys
from pathlib import Path
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / 'features/inventory'))
from audit import analyze


def installation(**changes):
    return dict(name='example', manager='Nix', provider='nixpkgs', version='1', scope='user', storePath='/nix/store/a-example', **changes)


def inventory(items=None):
    return {'revision': 'a' * 40, 'packages': [{'id': 'example', 'name': 'example', 'installations': items or {'darwin': [installation()]}}]}


class AuditTests(unittest.TestCase):
    def test_no_baseline_is_not_all_added(self):
        data = analyze(inventory())
        self.assertFalse(data['analysis']['baseline']['available'])
        self.assertEqual(data['analysis']['changes'], [])

    def test_add_remove_and_historical_record(self):
        old, new = inventory(), inventory({'linux-gui': [installation()]})
        result = analyze(new, old)['analysis']
        self.assertEqual({(c['profile'], tuple(c['kinds'])) for c in result['changes']},
                         {('darwin', ('removed',)), ('linux-gui', ('added',))})
        self.assertEqual(set(result['removedPackages'][0]['installations']), {'darwin'})
        self.assertEqual(result['removedPackages'][0]['audit']['changes'], {'darwin': ['removed']})

    def test_version_provider_and_scope(self):
        old, new = inventory(), inventory()
        new['packages'][0]['installations']['darwin'][0].update(version='2', provider='llm-agents', scope='system')
        changes = analyze(new, old)['analysis']['changes']
        self.assertEqual(set(changes[0]['kinds']), {'version-changed', 'source-changed', 'scope-changed'})
        self.assertEqual(changes[0]['before'][0]['version'], '1')
        self.assertEqual(changes[0]['after'][0]['version'], '2')

    def test_metadata_and_rebuild_do_not_create_changes(self):
        old, new = inventory(), inventory()
        new['packages'][0]['installations']['darwin'][0].update(size={'closureBytes': 999}, storePath='/nix/store/b-example')
        self.assertEqual(analyze(new, old)['analysis']['changes'], [])

    def test_same_binary_in_two_scopes_is_not_duplicate(self):
        a = installation()
        b = dict(a, scope='system')
        self.assertEqual(analyze(inventory({'darwin': [a, b]}))['analysis']['duplicateCount'], 0)

    def test_different_environment_is_not_duplicate(self):
        self.assertEqual(analyze(inventory({'darwin': [installation()], 'linux-gui': [dict(installation(), provider='homebrew', storePath=None)]}))['analysis']['duplicateCount'], 0)

    def test_different_binary_and_different_provider_are_candidates(self):
        for b in [dict(installation(), storePath='/nix/store/b-example'), dict(installation(), manager='Homebrew Cask', provider='homebrew', storePath=None)]:
            with self.subTest(candidate=b):
                data = analyze(inventory({'darwin': [installation(), b]}))
                self.assertEqual(data['analysis']['duplicateCount'], 1)
                self.assertTrue(data['packages'][0]['audit']['duplicates']['darwin'])


if __name__ == '__main__':
    unittest.main()
