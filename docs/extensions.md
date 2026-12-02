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

External graph consumers run as separate CI commands. To ship a check in the built-in catalog, bind a language-specific control and its fixtures as described in [working with trusses](dev/trusses.md). The [cache proposal](../docs-cms/rfcs/rfc-001-incremental-analysis-cache.md) describes the proposed extension cache contract.
