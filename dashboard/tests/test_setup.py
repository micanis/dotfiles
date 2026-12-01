"""Keep displayed bootstrap commands aligned with the repository's entrypoint."""
import json
from pathlib import Path
import unittest

ROOT = Path(__file__).resolve().parents[2]


class SetupCommands(unittest.TestCase):
    def test_all_profiles_use_existing_entrypoints(self):
        data = json.loads((ROOT / 'dashboard/features/setup/data/setup.json').read_text())
        self.assertEqual(set(data), {'darwin', 'linux-gui', 'linux-headless', 'nixos'})
        prefix = 'curl -fsSL https://raw.githubusercontent.com/micanis/dotfiles/main/bootstrap/install.sh | '
        self.assertEqual(data['darwin']['command'], prefix + 'sh')
        installer = (ROOT / 'bootstrap/install.sh').read_text()
        for profile in ['linux-gui', 'linux-headless']:
            self.assertIn(profile, installer)
            self.assertEqual(data[profile]['command'], prefix + 'sh -s -- ' + profile)
        self.assertIsNone(data['nixos']['command'])
        self.assertIn('ハードウェア設定', data['nixos']['note'])
