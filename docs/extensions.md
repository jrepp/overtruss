# Extend OverTruss with whole-module analyses

Run `overtruss graph --root /path/to/go/module` once and save its JSON output. A custom analysis can reuse it from any language. Go callers can also call `scan.Scan(root, cachePath)` and `tree.DependencyGraph()` from github.com/jrepp/overtruss/go/scan.

The v1 artifact identifies its schema as `overtruss/go-import-graph/v1` and records the module path. Each package entry has a module-relative directory and its sorted, unique direct internal imports. The root directory is `.`. The inventory includes isolated packages. Import edges omit test files and external modules. A Git checkout contributes tracked and staged files; an ordinary directory uses a filesystem walk. These are syntactic relationships across files, including platform variants. A build-specific call-graph question requires typed analysis with its build settings.

## Example: find the impact of changing one package

From this checkout:

```sh
go run ./cmd/overtruss graph > /tmp/overtruss-graph.json
python3 examples/import-impact/check.py go/scan < /tmp/overtruss-graph.json
```

The example follows reverse imports to find every direct or transitive dependent and counts each package once. To gate a downstream repository, choose a limit and run the same script with `--max-dependents N`. It exits 0 within the limit, 1 when it exceeds the limit, and 2 on an input error. Keep your own checker and its passing and failing graph examples in your repository. A large count identifies a package worth investigating. Measure build time or runtime before calling a change an optimization.

External graph consumers can run standalone in CI or plug directly into `truss/registry.yml` with `tool: command`. A command control executes from the repository root, optionally receives `go-import-graph/v1` on stdin, and prints [`overtruss/findings/v1`](../truss/schema/findings-v1.schema.json) JSON on stdout:

```yaml
  - code: go.architecture.import-impact
    family: architecture
    title: Bounded package fan-in
    rule: Shared packages stay within the declared dependent-package limit.
    fix: Split shared helpers by domain so unrelated packages stop coupling through one hub.
    mode: ratchet
    points: [ci]
    baseline: truss/baselines/go.architecture.import-impact.txt
    control:
      tool: command
      command: [python3, examples/import-impact/check.py, go/scan, --max-dependents, "8", --findings]
      input: go-import-graph/v1
      timeout_seconds: 30
```

Exit 0 or 1 with valid `overtruss/findings/v1` JSON feeds `overtruss check`, `overtruss audit`, `overtruss baseline`, `overtruss findings`, `overtruss allowances`, and the Truss Map. Exit 2, timeouts, or invalid JSON fail closed (`not_run`). To ship a check in the built-in catalog, bind a language-specific control and its fixtures as described in [working with trusses](dev/trusses.md). The [cache proposal](../docs-cms/rfcs/rfc-001-incremental-analysis-cache.md) describes the proposed extension cache contract.

## Map another language

The Truss Map reads one `overtruss/map/v1` bundle and nothing else, so a new language reaches the map, its kept runs and its comparisons by producing that bundle. Either write a Go `trussmap.Adapter` for the language, which supplies its language segment, vocabulary, project name, totals, units with their files, `depends_on` edges and coverage, and the coverage note, or have the language's own CLI write the bundle, as `overtruss-rust map` does. Then run:

```sh
overtruss map --bundle path/to/bundle.json
```

Check the bundle with `node site/test/contract.mjs path/to/bundle.json` from this checkout. The [map data contract](../docs-cms/rfcs/rfc-003-map-data-contract.md#language-adapters-and-package-boundaries) defines the adapter, the joins a bundle must satisfy, and how runs are kept and compared.
