"""Exercise the inventory contract independently of Nix package evaluation."""
import copy
import json
from pathlib import Path
import subprocess
import tempfile
import sys
import unittest

DASHBOARD = Path(__file__).resolve().parents[1]
FEATURE = DASHBOARD / "features/inventory"
sys.path.insert(0, str(FEATURE))
from audit import analyze

PROFILE_ENTRIES = {
    "darwin": "hosts/darwin/default.nix",
    "linux-gui": "hosts/linux-gui/home.nix",
    "linux-headless": "hosts/linux-headless/home.nix",
    "nixos": "hosts/nixos/configuration.nix",
}


class InventoryContract(unittest.TestCase):
    def setUp(self):
        package = {
            "name": "Example", "version": "1.0", "description": "Fixture",
            "provider": "nixpkgs", "manager": "Nix", "scope": "user",
            "entry": PROFILE_ENTRIES["darwin"],
            "declarations": ["modules/home/common/packages.nix"],
            "declarationKind": "definition",
            "selection": {"kind": "selected", "reason": "package-list", "evidence": [{"option": "home.packages", "file": "modules/home/common/packages.nix"}]},
            "storePath": "/nix/store/00000000000000000000000000000000-fixture",
            "size": {"status": "unavailable", "narBytes": None, "closureBytes": None,
                     "source": None, "checkedAt": "2026-12-01T00:00:00Z"},
        }
        self.raw = [
            {"id": profile, "label": profile, "subtitle": "Fixture",
             "platform": "test-platform", "entry": entry,
             "packages": [copy.deepcopy(package)]}
            for profile, entry in PROFILE_ENTRIES.items()
        ]
        self.inventory = self.normalize(self.raw)

    def normalize(self, raw):
        result = subprocess.run([
            "jq", "--arg", "revision", "a" * 40,
            "--arg", "branch", "test", "--argjson", "dirty", "false",
            "--arg", "generatedAt", "2026-12-01T00:00:00Z",
            "-f", str(FEATURE / "normalize.jq"),
        ], input=json.dumps(raw), text=True, capture_output=True, check=True)
        return analyze(json.loads(result.stdout))

    def validate(self, inventory):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "inventory.json"
            path.write_text(json.dumps(inventory))
            return subprocess.run(["sh", str(FEATURE / "validate.sh"), str(path)],
                                  text=True, capture_output=True)

    def test_valid_inventory(self):
        result = self.validate(self.inventory)
        self.assertEqual(result.returncode, 0, result.stderr)

    def test_normalization_preserves_scope_and_version(self):
        original = self.raw[0]["packages"][0]
        self.raw[0]["packages"] += [
            copy.deepcopy(original),
            dict(original, scope="system"),
            dict(original, version="2.0", name="EXAMPLE"),
        ]
        inventory = self.normalize(self.raw)
        self.assertEqual(len(inventory["packages"]), 1)
        entries = inventory["packages"][0]["installations"]["darwin"]
        self.assertEqual({(item["scope"], item["version"]) for item in entries},
                         {("user", "1.0"), ("system", "1.0"), ("user", "2.0")})
        self.assertEqual(inventory["profiles"][0]["count"], 1)
        result = self.validate(inventory)
        self.assertEqual(result.returncode, 0, result.stderr)

    def test_invalid_data_is_rejected(self):
        def installation(data):
            return data["packages"][0]["installations"]["darwin"][0]

        cases = {
            "schema version": lambda data: data.update(schemaVersion=2),
            "count mismatch": lambda data: data["profiles"][0].update(count=99),
            "missing profile": lambda data: data["profiles"].pop(),
            "duplicate ID": lambda data: data["packages"].append(copy.deepcopy(data["packages"][0])),
            "unknown provider": lambda data: installation(data).update(provider="unknown"),
            "path traversal": lambda data: installation(data).update(declarations=["../README.md"]),
            "absolute path": lambda data: installation(data).update(declarations=["/etc/passwd"]),
            "missing source": lambda data: installation(data).update(declarations=["missing-source.nix"]),
            "unknown profile": lambda data: data["packages"][0]["installations"].update(other=[installation(data)]),
            "negative size": lambda data: installation(data)["size"].update(status="available", narBytes=-1, closureBytes=10, source="local-store", checkedAt="2026-12-01T00:00:00Z"),
            "missing measured size": lambda data: installation(data)["size"].update(status="available"),
            "invalid baseline": lambda data: data["analysis"]["baseline"].update(available=True, revision="invalid"),
            "invalid selection": lambda data: installation(data)["selection"].update(kind="guess"),
            "invalid store path": lambda data: installation(data).update(storePath="/etc/passwd"),
        }
        for name, mutate in cases.items():
            with self.subTest(name=name):
                data = copy.deepcopy(self.inventory)
                mutate(data)
                self.assertNotEqual(self.validate(data).returncode, 0)

    def test_current_repository_provenance(self):
        data = json.loads((DASHBOARD / "data/inventory.json").read_text())
        packages = {package["id"]: package for package in data["packages"]}
        ghostty = packages["ghostty"]["installations"]
        self.assertEqual(ghostty["darwin"][0]["manager"], "Homebrew Cask")
        self.assertEqual(ghostty["linux-gui"][0]["provider"], "nixpkgs")
        self.assertNotIn("linux-headless", ghostty)
        codex = packages["codex"]["installations"]
        self.assertEqual(codex["darwin"][0]["provider"], "llm-agents")
        for profile in ["linux-gui", "linux-headless", "nixos"]:
            self.assertEqual(codex[profile][0]["provider"], "official-binary")
        self.assertEqual(packages['git']['installations']['darwin'][0]['selection']['kind'], 'selected')
        self.assertIn('programs.git.enable', [item['option'] for item in packages['git']['installations']['darwin'][0]['selection']['evidence']])
        self.assertEqual(packages['hm-session-vars.sh']['installations']['darwin'][0]['selection']['kind'], 'automatic')
        # Git is enabled through programs.git rather than an explicit home.packages entry.
        self.assertEqual(set(packages["git"]["installations"]), set(PROFILE_ENTRIES))


if __name__ == "__main__":
    unittest.main()
