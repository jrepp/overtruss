"""List the packages that depend directly or transitively on one directory."""

import argparse
from collections import defaultdict
import json
import sys


def dependents(graph, directory):
    if graph["schema"] != "overtruss/go-import-graph/v1":
        raise ValueError("unsupported graph schema")
    packages = {package["directory"]: package["imports"] for package in graph["packages"]}
    if directory not in packages:
        raise ValueError(f"unknown package directory: {directory}")
    importers = defaultdict(set)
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


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("directory", help="module-relative package directory")
    parser.add_argument("--max-dependents", type=int, help="fail when the count exceeds this limit")
    args = parser.parse_args()
    if args.max_dependents is not None and args.max_dependents < 0:
        parser.error("--max-dependents must be nonnegative")
    try:
        impacted = dependents(json.load(sys.stdin), args.directory)
    except (KeyError, ValueError, TypeError) as error:
        parser.exit(2, f"import-impact: {error}\n")
    print(json.dumps({"directory": args.directory, "dependent_packages": impacted, "count": len(impacted)}))
    return int(args.max_dependents is not None and len(impacted) > args.max_dependents)


if __name__ == "__main__":
    sys.exit(main())
