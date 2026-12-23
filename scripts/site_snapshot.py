#!/usr/bin/env python3
"""Reduce an overtruss/map/v1 bundle to the figures the landing page draws.

    python3 scripts/site_snapshot.py GO_BUNDLE.json RUST_CHECK_COUNT > site/src/data/map-snapshot.json

Run through `just site-snapshot`, which produces both inputs from the CLIs.
"""

import json
from pathlib import Path
import sys
from typing import Any


def summarize_bundle(bundle: dict[str, Any], rust_checks: int) -> dict[str, Any]:
    status: dict[str, str] = {o["truss_code"]: o["status"] for o in bundle["result"]["outcomes"]}
    occurrences: list[dict[str, Any]] = bundle["occurrences"]
    units = [
        {
            "id": unit["id"],
            "group": unit["group"],
            "lines": sum(f["lines"] for f in unit["files"]),
            "files": len(unit["files"]),
            "depends_on": unit["depends_on"],
            "findings": sum(
                1
                for occ in occurrences
                if occ.get("path") == unit["id"] or occ.get("path", "").startswith(f"{unit['id']}/")
            ),
        }
        for unit in bundle["units"]
    ]
    families: dict[str, list[dict[str, str]]] = {}
    for check in bundle["catalog"]:
        families.setdefault(check["family"], []).append(
            {"code": check["code"], "title": check["title"], "status": status.get(check["code"], "not-run")}
        )
    ordered = sorted(families.items(), key=lambda item: -len(item[1]))
    values = list(status.values())
    return {
        "project": bundle["project"],
        "commit": bundle["result"]["head_commit"][:7],
        "language": bundle["vocabulary"]["language"],
        "totals": bundle["totals"],
        "checks": {
            "catalog": len(bundle["catalog"]),
            "run": len(values),
            "clean": values.count("pass"),
            "findings": values.count("violation"),
        },
        "occurrences": len(occurrences),
        "units": units,
        "families": [{"name": name, "checks": checks} for name, checks in ordered],
        "rust": {"checks": rust_checks},
    }


def main() -> int:
    bundle = json.loads(Path(sys.argv[1]).read_text(encoding="utf-8"))
    snapshot = summarize_bundle(bundle, int(sys.argv[2]))
    json.dump(snapshot, sys.stdout, indent=1)
    print()
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
