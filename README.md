# OverTruss

OverTruss checks the structure of a codebase, from individual lint findings to package boundaries, import edges, and call-graph reachability. A **truss** is one checkable claim. Its **truss code** identifies one language implementation across reports, baselines and acceptance evidence. In `go.architecture.declared-import-edges`, go is the language, architecture the family and declared-import-edges the rule.

Go has 67 trusses. The experimental native Rust tool ships three Cargo workspace checks covering path dependency membership, registry version constraints, and Git commit pins. Run `overtruss llms` or `overtruss-rust llms` to print the embedded [agent guide](truss/llms.txt).

## Run from source

Use Go 1.27.4 or newer and golangci-lint 2.14.0. From this checkout:

```sh
go build -o bin/overtruss ./cmd/overtruss
bin/overtruss map
bin/overtruss audit --root /path/to/go-module
```

With just installed, `just map` runs the same command from the checkout. Open `.overtruss/map.html` in a browser. The map brings audit findings, baseline changes, acceptance examples and package dependencies into one offline report. Pass `--coverage cover.out` to include measured package coverage, or `--out report.html` to choose a destination. The **Audit profile** section exports the underlying audit JSON and compares counts with an earlier audit.

For a second Go module using a local checkout, pin the tool, then vendor it with the module:

```sh
go mod edit -replace github.com/jrepp/overtruss=/absolute/path/to/overtruss
go get -tool github.com/jrepp/overtruss/cmd/overtruss
go mod vendor
go tool overtruss map
```

Once a release is published, use `go get -tool github.com/jrepp/overtruss/cmd/overtruss@VERSION` with its tag. The Go tool dependency includes the embedded catalog and manual. Lint-backed trusses invoke the separately installed golangci-lint executable.

## Whole-codebase extensions

Use `overtruss graph` to export the Go module’s package dependencies. The [extension example](docs/extensions.md) follows transitive dependents using Python and can gate a project-specific impact budget. The [acceleration-cache proposal](docs-cms/rfcs/rfc-001-incremental-analysis-cache.md) includes an executable million-line benchmark and a migration path from the existing syntax cache.

## Project layout

| Path | Purpose |
| --- | --- |
| cmd/overtruss | CLI, worker orchestration, end-to-end acceptance runner |
| internal/engine | Registry validation, evidence, gate decisions, remediation plans |
| truss | Registry, repository baselines and embedded manual |
| go | Scanning, typed analysis, reachability, coverage, and Go acceptance cases |
| rust | Native Cargo CLI, workspace dependency checks and acceptance workspaces |
| site | Astro static documentation for GitHub Pages |
| .agents/skills | Authoring, investigation and adoption workflows |
| docs-cms | Engineering decisions, proposals, memos and product requirements |

The language folders sit directly at the root. Future implementations can add `python/`, `typescript/`, or `elixir/` with their own packaging and acceptance fixtures. Use python, typescript and elixir as the corresponding language segments. The Go module stays at the repository root to preserve its install path. Cargo discovers its native tool through the root workspace manifest.

The map and manual share a document layout and base stylesheet in [cmd/overtruss/pages](cmd/overtruss/pages). Each page has its own template and page-specific stylesheet. Run `just truss-manual` after editing shared assets or manual templates, then `just map` to regenerate the local report. Both pages embed their assets for offline use.

Run `just ci` before tagging a release. Its parallel lanes verify Go units, Go acceptance, the strict Go self-check, CLI journeys, Rust, Astro, and a vendored downstream installation. The downstream test runs the installed tool offline and uses its graph to exercise an external check at passing and failing thresholds.

Contribute a regression with a minimal failing example, a passing counterpart, and an expected measurement. Run `just regression TRUSS_CODE` locally. CI runs the full fixture catalog. Zero-tolerance rules need no baseline file. The trusted PR check reports changes to recorded allowances and requires independent approval for growth. [Contributor guide](docs/dev/trusses.md#recording-a-regression)

`just self-check` runs `overtruss check --strict --point ci .` over the entire Go module. Blocking checks must pass and counted occurrences must fit their recorded allowances. The Go unit lane also generates fresh package coverage and audits every mechanical truss, including observe-mode checks. Audit findings are reported under their configured modes. Review-only trusses require review evidence and have separate acceptance cases. The Rust lane checks the project’s own Cargo workspace as well as its fixtures.

Each recipe is also an independent CI entry point. For local parity, install just, Go 1.27.4+, golangci-lint 2.14.0, stable Rust with rustfmt, and Node 26 with npm.

Run `just test` for the Go suite and its executable acceptance matrix. See [working with trusses](docs/dev/trusses.md) for adoption and [the code crosswalk](docs/truss-codes.md) for Policygate migrations.

## Static site

Run `just site-test` to install locked dependencies, build the Astro site in site/dist, and check its links and embedded documents. Run `npm --prefix site run dev` for a local preview under /overtruss/.

After creating the GitHub repository, select **Settings → Pages → Build and deployment → Source → GitHub Actions**. The workflow builds the site alongside the test jobs. A successful main-branch run deploys its artifact at https://jrepp.github.io/overtruss/. To deploy after enabling Pages, run the **Verify and publish** workflow on main.

## Documentation

Run `uvx docuchango bootstrap` for the documentation workflow and `uvx docuchango bootstrap --guide agent` for contributor guidance. The repository was initialized with `uvx docuchango init --project-id overtruss --project-name OverTruss`. Start new documents from docs-cms/templates, set project_id to overtruss, and run `uvx docuchango validate` from the repository root.

OverTruss is distributed under the [MIT License](LICENSE).
