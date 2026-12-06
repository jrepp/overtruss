---
id: rfc-003
project_id: overtruss
doc_uuid: 3cbef8a5-c7ab-4edc-abe7-37e66414b63b
title: One data contract between each language's audit and the shared pages
status: Draft
author: OverTruss contributors
created: 2026-12-03T19:51:35Z
tags: [cli, contract, map, parity, rust]
---

# Summary

Every language's OverTruss CLI produces one versioned JSON bundle, `overtruss/map/v1`, from a whole-project audit. The Truss Map, the audit inventory and the manual are shared static pages that read that bundle and nothing else. A JSON Schema and a checker of the joins the pages rely on define the contract. Each producer and the pages are tested against it, so a language cannot drift from another without a failing test.

# Motivation

Each language has a complete native OverTruss, and no language's users consume another language's packages. That leaves two ways for the map and the audit to stay alike: re-implement the pages per language and review them into agreement, or fix the data that crosses from producer to page.

Today the first is the only option. The Go map is a Go template (`cmd/overtruss/pages/map.html`) that renders the truss list, the package list and the scope numbers from Go structs, and its labels say "Go lines", "Packages" and "Import graph". Its graph payload is keyed by Go directory. The Rust CLI prints finding lines and has no result artifact. A Rust map built now would be a second template with its own data shapes.

A contract removes that. A producer is correct when its bundle conforms. A page is correct when it renders any conforming bundle. Neither needs to know the other's language.

# Detailed Design

## The bundle

`overtruss/map/v1` is one JSON object. Its schema is `truss/schema/map-v1.schema.json`.

| Field | Contents |
| --- | --- |
| `language` | The first segment of every truss code in the bundle |
| `project` | Display name: a Go module path or a Cargo workspace name |
| `registry` | Where the catalog came from, for display |
| `vocabulary` | The nouns the pages print |
| `totals` | Source files and physical lines the producer measured |
| `catalog` | Every truss the audit knows: code, family, title, rule, fix, mode, points, control, allowance |
| `result` | The `truss-result/v1` artifact of the audit run |
| `occurrences` | One row per measured occurrence: truss code, file path, text |
| `units` | The dependency graph |
| `coverage_note` | Why coverage is absent or partial |
| `coverage_source` | Optional. Where a coverage profile came from when the producer generated it for this bundle |
| `previews` | Optional. Uncurated inventories observed for checks that have no result: truss code, label, detail, count and the text of each occurrence. At most one per code, each naming a catalog code. They are observations, never audit outcomes |

The schema refuses any field it does not name. Adding a field means changing the schema in the same commit, which is where drift becomes visible.

## Units

A unit is the node of the dependency graph: a package in Go, a module in Rust. Each unit has an `id`, a `group`, the ids it `depends_on`, its `files` with physical line counts, and optionally `coverage` and `components`.

- `id` is the name a developer uses: a Go package directory such as `internal/engine`, a Rust module path such as `overtruss_rust::checks`.
- `group` is the coarser zoom level: the first directory segment in Go, the crate in Rust.
- A file belongs to exactly one unit. A Rust module declared inline folds into the nearest ancestor that owns a file.
- File paths are repository-relative and slash-separated.

The richer per-language exports stay as they are. `overtruss/go-import-graph/v1` and `overtruss/rust-item-graph/v1` serve refactoring and analysis; `units` is the projection the pages draw.

## Vocabulary

`vocabulary` carries the display name of the language, the singular and plural of unit and group, and four edge labels. Go sends package, directory and "Imports" / "Imported by". Rust sends module, crate and "Uses" / "Used by". No page hard-codes a language's term. An optional `not_run_hint` is advice for checks that did not run; Go sends the `go list -deps` and proxy guidance and Rust omits it. The page prints it as text, with backquoted runs as code, and never as markup.

## Result

`truss-result/v1` already exists in Go (`internal/engine/result.go`) and is not Go-specific in shape. This RFC gives it a schema, `truss/schema/truss-result-v1.schema.json`. The only addition is the optional boolean `generated` on `coverage_scope`, which says the map ran the tests that produced the profile. The Rust CLI will produce the same artifact. Go's output for this repository validates against the schema as written.

## Joins

The schema fixes shape. The pages also depend on references resolving, so the checker in `site/test/contract.mjs` refuses a bundle when any of these fail:

- Catalog codes and unit ids are unique, and each file appears in one unit.
- Every catalog code starts with `language` and its second segment equals `family`.
- Every `depends_on` target is a unit id.
- Every outcome, exclusion and occurrence names a catalog code.
- Every preview names a catalog code, and no code has two previews.
- Every result site label is a unit id.
- A file's `uses` name files of the same unit.
- When `run.family` is set, every catalog truss belongs to that family.

The site-label rule is the one that makes the heatmap and the per-unit finding lists work identically in every language.

## What the pages derive

The pages compute, and producers therefore do not send: the status shown for a truss (Clean, Findings, Review required, Not measured) from its outcome and mode; family totals; importers of a unit; edge counts and maxima; occurrence counts per file, unit and group; and the Measurement gaps section. The gaps are the outcomes whose status is `not_run` grouped by their `detail`, and the exclusions grouped by their `reason`, each in first-seen order with every code linked to its truss row. The section appears only when there is a gap, and a preview marks its truss row as an uncurated preview. A producer therefore sends no grouping, and a page prints no language's advice except what `not_run_hint` carries.

## The shared pages

The pages become static files under `truss/pages/`, embedded by each binary the way `truss/llms.txt` is today. The entry page holds one slot, `<script type="application/json" id="overtruss-map">`, that a producer fills by text substitution. No producer needs a template engine. A producer must escape `<` as `<` inside the slot so bundle text cannot close the script element.

The manual's worked examples are HTML and stay outside the bundle. The page takes them through a second slot.

## Language adapters and package boundaries

The map has a language-neutral core and one adapter per language. The core never names a Go type; an adapter never renders, records or compares.

| Package | Owns | May import |
| --- | --- | --- |
| `internal/trussmap` | The bundle types, `Adapter`, `Assemble`, the run profile, family selection, run history and comparison, and filling the page's slots | `internal/engine` (the truss code, mode and result types, which are already language-neutral) and `truss` (the embedded page) |
| `cmd/overtruss` | The Go adapter: units from `go list`, files and their uses from the typed load, coverage from a Go profile, the Go vocabulary, and the `map` command | `internal/trussmap` and the Go analyzers |
| `rust/` | The Rust producer, which writes a conforming bundle natively | Nothing from Go |

An adapter answers what only its language knows:

```go
type Adapter interface {
	Language() Language        // the first segment of every truss code: "go", "rust", "java"
	Vocabulary() Vocabulary    // the nouns the page prints
	Project() string           // a Go module path, a Cargo workspace, a Maven artifact
	Totals() Totals            // source files and physical lines measured
	Units() []Unit             // each unit with its files, depends_on edges and coverage
	Coverage() Coverage        // why coverage is absent or partial, and where a generated profile came from
}
```

The audit half of a bundle, its catalog, `truss-result/v1` result, occurrences and previews, comes from the gate and is the same for every language. `trussmap.Assemble(adapter, audit)` joins the two halves. Everything after that, `ForFamily`, `ProfileOf`, the run store and `Render`, reads only the bundle.

A language plugs in one of two ways:

1. **In process.** A Go implementation of `Adapter`, for a language whose units the Go CLI can enumerate itself. The Go adapter is the reference.
2. **By bundle.** The language's own CLI writes a conforming bundle, as `overtruss-rust map` does, and `overtruss map --bundle FILE` renders, records and compares it with no Go module present. A Java or TypeScript frontend needs only to write the bundle: units for its packages or modules, `depends_on` for its imports, occurrence and result rows keyed by its truss codes, and its vocabulary. `node site/test/contract.mjs` tells it when it conforms.

Nothing in the core is tied to one repository's layout. Units, groups and edges come from the adapter, families come from the truss codes, and runs are named after the commit, so history and comparison work for any project in any language.

## Runs, profiles and comparison

Each map run is kept as a directory under `.overtruss/maps/`, named after the commit it counted, not the clock: `<commit date>-<short head>`, with `-<family>` when one family was chosen and `-dirty` when the tree had changes. A tree outside git keeps one `unversioned` run, with the family suffix when one was chosen. Running the map again at one commit replaces that run. The directory holds the page, `index.html`, and the run's record, `profile.json`. `--runs DIR` names another directory; `--runs ''` keeps no history. `--out` still writes the page to `.overtruss/map.html`.

`profile.json` is `overtruss/map-profile/v1` (`truss/schema/map-profile-v1.schema.json`): the language, project, registry label and digest, family, head, commit date, dirty flag, the lines measured, and for each family the trusses it has, how many were measured, found clean, and the findings they sum to, then one row per truss with its mode, outcome status and total. It holds counts, not ratios, so a reader derives any rate. A truss's total is its existing and new counts; recorded occurrences are approved and not counted.

The bundle gains two optional fields, so a v1 page or checker that predates them still reads a bundle without them:

| Field | Contents |
| --- | --- |
| `run` | The family the run was limited to, and the head commit's date |
| `overlays` | Other runs' profiles, each with the label the page shows |

The overlays are, in order: the latest earlier run of the same project, language and family under the runs directory, without being asked; then each `--compare PATH`, which names a run directory, a directory of runs, or a repository where the map has run, whose latest run is taken. A run counted under a different registry digest is labelled as such, because its families may hold different rules. Families compare across languages by name, so a Go run and a Rust run can be laid over each other.

`--family NAME` limits the run to one family: the Go adapter audits only that family's trusses, and `ForFamily` limits a bundle read with `--bundle` the same way.

The page draws the overlays on the family radar, by clean share of measured checks or by findings per 1,000 lines. One overlay is the baseline, chosen in the legend; a table states each family's difference from it in words, and the Audit profile section lists each truss whose count changed. A family that no run measured has no value: the radar leaves a gap and the table a dash. The heatmap's **Findings shown** control limits its shading to one family or one truss, and each family and truss row can open the heatmap that way.

## Requirements Coverage

There is no parent PRD. The requirements are stated here.

| Source requirement | Acceptance criterion | Disposition | Design section | Verification |
|--------------------|----------------------|-------------|----------------|--------------|
| FR-1 one contract | A schema and join rules define the bundle | Covered | The bundle, Joins | `site/test/contract.test.mjs` |
| FR-2 language-neutral result | `truss-result/v1` has a schema both CLIs' output satisfies | Covered | Result | `just contract-test` |
| FR-3 producer conformance | Each CLI's bundle passes the checker | Covered | Migration Strategy | `just contract-test` on this repository's Go and Rust bundles |
| FR-4 shared pages | One set of page files renders any conforming bundle | Covered for Go; the Rust CLI does not write the page yet | The shared pages | `site/test/map.test.mjs` renders both sample bundles; Go embeds the page and `overtruss map` fills it |
| FR-5 no cross-language packages | A producer needs only the schema and the page files | Covered | The shared pages | Review |
| FR-6 language adapters | The map core builds, records and compares a bundle with no Go types; a language plugs in by an `Adapter` or by writing a bundle | Covered for Go in process and Rust by bundle | Language adapters and package boundaries | `internal/trussmap` tests with a fake Java adapter and the Rust sample bundle; `overtruss map --bundle` in `cmd/overtruss` tests |
| FR-7 run history and comparison | Each run is kept by commit with a profile; the page lays the previous run and any compared run over this one | Covered | Runs, profiles and comparison | `internal/trussmap` run-store tests; `site/test/map.test.mjs` overlay and lens tests |

## Data Model Changes

New: `overtruss/map/v1`, a schema for the existing `truss-result/v1`, and `overtruss/map-profile/v1` for a kept run. The bundle's optional `run` and `overlays` fields are additive. The Go page's `map-data`, `package-coverage` and server-rendered rows are replaced by the bundle when the Go producer migrates. `truss-result/v1` is unchanged.

## Migration Strategy

1. Land the schemas, sample bundles and checker. Done.
2. Both CLIs emit the bundle and `just contract-test` checks them: `overtruss map --data FILE` and `overtruss-rust map`. Rust also gains `audit` and `truss-result/v1`. Done. The Go page still renders from the template.
3. The page moves to `truss/pages/` and renders from the bundle alone. The Go map output is compared before and after. Done: `truss/pages/map.html` is one self-contained file with a slot for the bundle and one for the manual, `overtruss map` fills them, and the old template is gone.
4. `overtruss-rust map` writes the page as well as the bundle. Meanwhile `overtruss map --bundle .overtruss/map.json` renders and records a Rust bundle.
5. The bundle types move from `cmd/overtruss` into `internal/trussmap` behind the `Adapter` interface, and the map keeps runs and profiles and draws overlays. Done.

Each step leaves `just ci` passing.

## Technical Acceptance Criteria

### Technical contract for FR-1

- Given a bundle with a field the schema does not name, when checked, then the checker reports the path of the field.
- Given a bundle whose site label, edge target or truss code does not resolve, when checked, then the checker names each one.
- Verification: `site/test/contract.test.mjs`, which mutates the sample bundles.

### Technical contract for FR-3

- Given a repository, when a CLI writes its bundle, then `node site/test/contract.mjs BUNDLE` exits 0.
- On failure: exit 1 with one line per violation; the lane fails.
- Verification: `just contract-test`, which runs both CLIs on this repository.

### Technical contract for FR-4

- Given either sample bundle, when the entry page loads with it in the slot, then every section renders using the bundle's vocabulary and no Go or Rust term appears from the page itself.
- Verification: `site/test/map.test.mjs` in the site lane renders both sample bundles.

## Verification Plan

The contract tests run in the site lane with the existing Node toolchain, so neither Go nor Rust gains a schema-validation dependency. Producer lanes call the checker as a command. The sample bundles under `truss/schema/testdata/` are the fixtures for page rendering.

## Evidence and Review

Verified: the two sample bundles conform; the mutation tests fail as intended; the bundles both CLIs write for this repository conform. The Go bundle carried 19 result sites across 14 trusses with findings, and each label was a unit id.

The static viewer is built and the Go map uses it. Rendered against the bundle this repository's Go map wrote before the change, it shows the same header counts, scope numbers, truss statuses and results, per-unit edge counts, files and finding links as the old template page; only the wording of two scope labels and of graph tooltips changed to come from the vocabulary. Planned and not built: `overtruss-rust map` writing the page (step 4).

Limits: a Go unit lists files only when the typed load of its package succeeds, as the map does today. Rust sends no coverage, modes or enforcement points, because the native tool has no gate yet; every Rust truss reports as `observe`. Rust `totals` count each module file once, tests included; Go counts scanned files in graph directories.

# Drawbacks

The Go map must move its rendering from a template into JavaScript before Rust benefits, and Go users see no gain from that step. The checker lives in the site lane, so a producer lane that wants to check its bundle needs Node. A strict schema makes every additive field a two-file change.

# Alternatives

## Re-implement the pages per language

Each CLI keeps its own templates and the project reviews them into agreement. This needs no contract and no migration, and it is how drift starts: nothing fails when one side adds a column.

## Share a rendering library

One language renders for all. This breaks the rule that no language's users consume another's packages, and it puts one toolchain in every release path.

## Generate types from the schema in each language

The schema could drive code generation for Go and Rust structs. That tightens the producer side but adds a generator to both builds. Checking real output against the schema catches the same drift with less machinery; generation can come later if hand-written types prove error-prone.

# Adoption Strategy

Existing Go users see the same `overtruss map` output throughout. The bundle becomes available as a file for other consumers once step 2 lands. `truss/llms.txt` gains the bundle and the Rust commands when they exist.

# Unresolved Questions

| Question | Owner | Blocking impact | Resolution or next step |
|----------|-------|-----------------|-------------------------|
| How does a published Rust crate carry files from `truss/`? | Rust maintainers | Only if the crate is published to crates.io | Copy at package time; not needed while `publish = false` |
| Does the manual get its own contract? | Maintainers | FR-4 rendering of examples | Decide during step 3 |
| Is `totals` measured the same way in both languages? | Maintainers | Scope numbers on the map | Define which files count before step 4 |
