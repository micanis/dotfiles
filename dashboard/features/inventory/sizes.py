"""Collect NAR sizes from metadata only; never realise or download a package."""
import argparse
import copy
from datetime import datetime, timedelta, timezone
import json
from pathlib import Path
import re
import subprocess
import tempfile

CACHE_URL = "https://cache.nixos.org"
STORE_PATH = re.compile(r"^/nix/store/[0-9abcdfghijklmnpqrsvwxyz]{32}-[^/\x00-\x1f]+$")
NEGATIVE_TTL = timedelta(hours=1)


def timestamp(now):
    return now.isoformat(timespec="seconds").replace("+00:00", "Z")


def unavailable(status, now=None):
    return {"status": status, "narBytes": None, "closureBytes": None,
            "source": None, "checkedAt": timestamp(now) if now else None}


def valid_measurement(value):
    return (isinstance(value, dict)
            and value.get("status") == "available"
            and type(value.get("narBytes")) is int
            and type(value.get("closureBytes")) is int
            and 0 <= value["narBytes"] <= value["closureBytes"]
            and value.get("source") in ["local-store", "binary-cache"]
            and isinstance(value.get("checkedAt"), str)
            and re.fullmatch(r"\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z", value["checkedAt"]) is not None)


def query_nix(paths, store=None):
    if not paths:
        return {}
    command = ["nix", "path-info", "--json", "--json-format", "1", "--closure-size", "--stdin"]
    if store:
        command += ["--store", store, "--option", "download-attempts", "1",
                    "--option", "connect-timeout", "3", "--option", "stalled-download-timeout", "5"]
    else:
        command += ["--offline"]
    try:
        result = subprocess.run(command, input="\n".join(paths) + "\n", text=True,
                                capture_output=True, timeout=45 if store else 15)
        # Older Nix versions do not have --json-format. Keep the metadata reader
        # compatible without falling back to a command that realises paths.
        if result.returncode and "--json-format" in result.stderr and "unrecogn" in result.stderr:
            position = command.index("--json-format")
            command = command[:position] + command[position + 2:]
            result = subprocess.run(command, input="\n".join(paths) + "\n", text=True,
                                    capture_output=True, timeout=45 if store else 15)
        data = json.loads(result.stdout)
        if isinstance(data, list):
            return {item["path"]: item for item in data if isinstance(item, dict) and "path" in item}
        return data if isinstance(data, dict) else {}
    except (OSError, subprocess.TimeoutExpired, json.JSONDecodeError):
        # Size is optional metadata. A failed cache must not prevent publishing
        # the package list, and missing metadata must never become zero bytes.
        return {}


def collect_sizes(inventory, cached, query=query_nix, now=None, refresh=False):
    now = now or datetime.now(timezone.utc)
    result = copy.deepcopy(inventory)
    installations = [item for package in result["packages"]
                     for items in package["installations"].values() for item in items]
    paths = sorted({item.get("storePath") for item in installations
                    if item["manager"] == "Nix" and STORE_PATH.fullmatch(item.get("storePath") or "")})
    measurements = {}
    for path in paths:
        value = cached.get(path)
        if refresh or not isinstance(value, dict):
            continue
        if valid_measurement(value):
            measurements[path] = value
        elif value.get("status") == "unavailable":
            try:
                checked = datetime.fromisoformat(value["checkedAt"].replace("Z", "+00:00"))
                if timedelta(0) <= now - checked < NEGATIVE_TTL:
                    measurements[path] = unavailable("unavailable", checked)
            except (KeyError, ValueError, TypeError):
                pass

    for store in [None, CACHE_URL]:
        pending = [path for path in paths if path not in measurements
                   or (store is None and measurements[path]["status"] == "unavailable")]
        if not pending:
            break
        information = query(pending, store)
        for path in pending:
            info = information.get(path)
            if not isinstance(info, dict):
                continue
            candidate = {"status": "available", "narBytes": info.get("narSize"),
                         "closureBytes": info.get("closureSize"),
                         "source": "binary-cache" if store else "local-store",
                         "checkedAt": timestamp(now)}
            if valid_measurement(candidate):
                measurements[path] = candidate

    for path in paths:
        measurements.setdefault(path, unavailable("unavailable", now))
    for item in installations:
        if item["manager"] != "Nix":
            item["size"] = unavailable("unsupported")
        else:
            item["size"] = measurements.get(item.get("storePath"), unavailable("unavailable", now))
    return result, {**cached, **measurements}


def write_json(path, data):
    path.parent.mkdir(parents=True, exist_ok=True)
    temporary = None
    try:
        with tempfile.NamedTemporaryFile(mode="w", encoding="utf-8", dir=path.parent,
                                         prefix="inventory.", delete=False) as output:
            temporary = Path(output.name)
            json.dump(data, output, ensure_ascii=False, indent=2)
            output.write("\n")
        temporary.replace(path)
    finally:
        if temporary and temporary.exists():
            temporary.unlink()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("inventory", type=Path)
    parser.add_argument("--refresh", action="store_true")
    args = parser.parse_args()
    dashboard = Path(__file__).resolve().parents[2]
    cache_path = dashboard / ".tools/package-sizes.json"
    try:
        cached = json.loads(cache_path.read_text()).get("entries", {})
        if not isinstance(cached, dict):
            cached = {}
    except (OSError, ValueError, AttributeError):
        cached = {}
    inventory = json.loads(args.inventory.read_text())
    print("Checking Nix size metadata (no package builds or downloads)...", flush=True)
    result, measurements = collect_sizes(inventory, cached, refresh=args.refresh)
    write_json(cache_path, {"version": 1, "entries": measurements})
    write_json(args.inventory, result)
    items = [item for package in result["packages"] for values in package["installations"].values()
             for item in values if item["manager"] == "Nix"]
    known = sum(item["size"]["status"] == "available" for item in items)
    print(f"Size metadata: {known}/{len(items)} Nix installations available; others remain unknown.")


if __name__ == "__main__":
    main()
