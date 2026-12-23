"""List the packages that depend directly or transitively on one directory."""

import argparse
from collections import defaultdict
import json
import sys
from typing import Any

type ImportGraph = dict[str, Any]


def dependents(graph: ImportGraph, directory: str) -> list[str]:
    if graph["schema"] != "overtruss/go-import-graph/v1":
        raise ValueError("unsupported graph schema")
    packages: dict[str, list[str]] = {package["directory"]: package["imports"] for package in graph["packages"]}
    if directory not in packages:
        raise ValueError(f"unknown package directory: {directory}")
    importers: dict[str, set[str]] = defaultdict(set)
    for owner, imports in packages.items():
        for dependency in imports:
            importers[dependency].add(owner)

    visited = {directory}
    pending = [directory]
    while pending:
        unseen = importers[pending.pop()] - visited
        visited.update(unseen)
        pending.extend(unseen)
    return sorted(visited - {directory})


def findings_payload(directory: str, impacted: list[str], max_dependents: int | None) -> dict[str, Any]:
    findings: list[dict[str, Any]] = []
    if max_dependents is not None and len(impacted) > max_dependents:
        findings.append({
            "key": directory,
            "file": directory,
            "weight": len(impacted) - max_dependents,
            "message": f"{len(impacted)} dependent package(s) exceed limit {max_dependents} ({', '.join(impacted)})",
        })
    return {"schema": "overtruss/findings/v1", "findings": findings}


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("directory", help="module-relative package directory")
    parser.add_argument("--max-dependents", type=int, help="fail when the count exceeds this limit")
    parser.add_argument("--findings", action="store_true", help="emit overtruss/findings/v1 JSON for tool: command")
    args = parser.parse_args()
    if args.max_dependents is not None and args.max_dependents < 0:
        parser.error("--max-dependents must be nonnegative")
    try:
        impacted = dependents(json.load(sys.stdin), args.directory)
    except (KeyError, ValueError, TypeError) as error:
        parser.exit(2, f"import-impact: {error}\n")
    exceeded = args.max_dependents is not None and len(impacted) > args.max_dependents
    if args.findings:
        print(json.dumps(findings_payload(args.directory, impacted, args.max_dependents)))
    else:
        print(json.dumps({"directory": args.directory, "dependent_packages": impacted, "count": len(impacted)}))
    return int(exceeded)


if __name__ == "__main__":
    sys.exit(main())
