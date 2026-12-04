#!/usr/bin/env python3
"""Reduce an overtruss/map/v1 bundle to the figures the landing page draws.

    python3 scripts/site_snapshot.py GO_BUNDLE.json RUST_CHECK_COUNT > site/src/data/map-snapshot.json

Run through `just site-snapshot`, which produces both inputs from the CLIs.
"""
import json
import sys

bundle = json.load(open(sys.argv[1]))
status = {o["truss_code"]: o["status"] for o in bundle["result"]["outcomes"]}
occurrences = bundle["occurrences"]
units = [
    {
        "id": u["id"],
        "group": u["group"],
        "lines": sum(f["lines"] for f in u["files"]),
        "files": len(u["files"]),
        "depends_on": u["depends_on"],
        "findings": sum(1 for o in occurrences if o.get("path") == u["id"] or o.get("path", "").startswith(u["id"] + "/")),
    }
    for u in bundle["units"]
]
families = {}
for check in bundle["catalog"]:
    families.setdefault(check["family"], []).append(
        {"code": check["code"], "title": check["title"], "status": status.get(check["code"], "not-run")}
    )
ordered = sorted(families.items(), key=lambda item: -len(item[1]))
values = list(status.values())
json.dump(
    {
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
        "rust": {"checks": int(sys.argv[2])},
    },
    sys.stdout,
    indent=1,
)
print()
