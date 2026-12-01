"""Size collection must stay read-only and distinguish missing values from zero."""
from datetime import datetime, timedelta, timezone
import importlib.util
import json
from pathlib import Path
import subprocess
import unittest
from unittest.mock import Mock, patch

SPEC = importlib.util.spec_from_file_location("sizes", Path(__file__).resolve().parents[1] / "features/inventory/sizes.py")
sizes = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(sizes)
A = "/nix/store/" + "a" * 32 + "-example-a"
B = "/nix/store/" + "b" * 32 + "-example-b"
NOW = datetime(2026, 12, 1, tzinfo=timezone.utc)


def inventory(paths=(A, B)):
    return {"packages": [{"installations": {
        "darwin": [{"manager": "Nix", "storePath": paths[0]}],
        "linux-gui": [{"manager": "Nix", "storePath": path} for path in paths],
        "other": [{"manager": "Homebrew Cask", "storePath": None}],
    }}]}


def item(data, profile="darwin", index=0):
    return data["packages"][0]["installations"][profile][index]["size"]


class SizeCollection(unittest.TestCase):
    def test_local_and_cache_metadata_are_deduplicated(self):
        query = Mock(side_effect=[{A: {"narSize": 12, "closureSize": 32}},
                                  {B: {"narSize": 14, "closureSize": 64}}])
        result, cached = sizes.collect_sizes(inventory(), {}, query, NOW)
        self.assertEqual(query.call_args_list[0].args, ([A, B], None))
        self.assertEqual(query.call_args_list[1].args, ([B], sizes.CACHE_URL))
        self.assertEqual(item(result)["source"], "local-store")
        self.assertEqual(item(result, "linux-gui", 1)["source"], "binary-cache")
        self.assertEqual(cached[B]["closureBytes"], 64)
        self.assertEqual(item(result, "other")["status"], "unsupported")
        self.assertIsNone(item(result, "other")["closureBytes"])

    def test_missing_and_zero_are_different(self):
        query = Mock(side_effect=[{A: {"narSize": 0, "closureSize": 0}}, {}])
        result, _ = sizes.collect_sizes(inventory(), {}, query, NOW)
        self.assertEqual(item(result)["status"], "available")
        self.assertEqual(item(result)["closureBytes"], 0)
        self.assertEqual(item(result, "linux-gui", 1)["status"], "unavailable")
        self.assertIsNone(item(result, "linux-gui", 1)["closureBytes"])

    def test_positive_cache_needs_no_query(self):
        cached = {A: {"status": "available", "narBytes": 12, "closureBytes": 32,
                      "source": "binary-cache", "checkedAt": sizes.timestamp(NOW - timedelta(days=30))}}
        query = Mock()
        result, _ = sizes.collect_sizes(inventory((A,)), cached, query, NOW)
        query.assert_not_called()
        self.assertEqual(item(result)["closureBytes"], 32)

    def test_negative_cache_still_checks_new_local_installation(self):
        cached = {A: sizes.unavailable("unavailable", NOW - timedelta(minutes=10))}
        query = Mock(return_value={A: {"narSize": 10, "closureSize": 20}})
        result, _ = sizes.collect_sizes(inventory((A,)), cached, query, NOW)
        query.assert_called_once_with([A], None)
        self.assertEqual(item(result)["status"], "available")

    def test_negative_cache_skips_remote_until_expiry(self):
        cached = {A: sizes.unavailable("unavailable", NOW - timedelta(minutes=10))}
        query = Mock(return_value={})
        result, _ = sizes.collect_sizes(inventory((A,)), cached, query, NOW)
        query.assert_called_once_with([A], None)
        self.assertEqual(item(result)["checkedAt"], cached[A]["checkedAt"])
        expired = {A: sizes.unavailable("unavailable", NOW - timedelta(hours=2))}
        query.reset_mock()
        sizes.collect_sizes(inventory((A,)), expired, query, NOW)
        self.assertEqual(query.call_count, 2)

    def test_bad_metadata_is_not_published_as_size(self):
        query = Mock(return_value={A: {"narSize": 20, "closureSize": 10},
                                   B: {"narSize": True, "closureSize": 10}})
        result, _ = sizes.collect_sizes(inventory(), {}, query, NOW)
        self.assertIsNone(item(result)["closureBytes"])
        self.assertIsNone(item(result, "linux-gui", 1)["closureBytes"])

    def test_refresh_bypasses_negative_cache(self):
        cached = {A: sizes.unavailable("unavailable", NOW)}
        query = Mock(return_value={})
        sizes.collect_sizes(inventory((A,)), cached, query, NOW, refresh=True)
        self.assertEqual(query.call_count, 2)

    def test_queries_only_path_info_and_times_out_safely(self):
        with patch.object(sizes.subprocess, "run", side_effect=subprocess.TimeoutExpired("nix", 45)) as run:
            self.assertEqual(sizes.query_nix([A], sizes.CACHE_URL), {})
            command = run.call_args.args[0]
            self.assertEqual(command[:2], ["nix", "path-info"])
            self.assertIn("--closure-size", command)
            self.assertEqual(run.call_args.kwargs["input"], A + "\n")
            self.assertLessEqual(run.call_args.kwargs["timeout"], 45)

    def test_older_nix_json_format_fallback(self):
        unsupported = subprocess.CompletedProcess([], 1, "", "unrecognised flag '--json-format'")
        response = subprocess.CompletedProcess([], 0, json.dumps([{ "path": A, "narSize": 10, "closureSize": 20 }]), "")
        with patch.object(sizes.subprocess, "run", side_effect=[unsupported, response]) as run:
            self.assertEqual(sizes.query_nix([A])[A]["closureSize"], 20)
            self.assertNotIn("--json-format", run.call_args.args[0])
            self.assertIn("--offline", run.call_args.args[0])


if __name__ == "__main__":
    unittest.main()
