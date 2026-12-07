# Web and CSS checks

These checks run from an OverTruss checkout through the native web frontend
`overtruss-web`, one static binary with no runtime dependency on Node, npm or
a browser. It supports `list`, `check`, `audit` and `baseline`. A clean check
exits 0, findings exit 1, and an input or parse error exits 2. Each finding
names the source file, line and truss code.

```sh
cargo build --locked -p overtruss-web
target/debug/overtruss-web list
target/debug/overtruss-web check css.design.type-scale /path/to/site
```

The walkers read every `.css`, `.ts`, `.tsx`, `.js` and `.jsx` file under the
audit root, plus every `.astro` component and `.html` document, whose
`<style>` and `<script>` blocks are read as the host file's stylesheet and
scripts. Directories whose names start with `.` and `node_modules` are
skipped. Module specifiers and imports are not resolved — names are read as
written.

## The checks

Each row names the unit a reviewer will see in the finding count. The two
font checks are ratchets; the token check is structural.

| Truss code | One finding counts |
| --- | --- |
| `css.design.type-scale` | One font size the declared scale does not list: a `font-size` longhand or the size slot of the `font` shorthand, including a shorthand whose size is a `var()` with a single-value fallback. A size in any unit other than px or rem is outside the scale. A constant `calc()` is judged as its simplified value; a `calc()` over a variable is judged as written. |
| `css.design.type-weight-set` | One font weight the declared set does not list: a `font-weight` longhand or the weight slot of the `font` shorthand, where `bold` and `normal` carry their numeric weights (700 and 400). `bolder` and `lighter` are outside any numeric set. |
| `css.design.tokens-defined` | One custom-property reference that resolves to no definition: a `var()` in a stylesheet declaration value, or `var(--name)` written inside a TypeScript, JavaScript or JSX string or a JSX attribute value. Two unresolved references to one name are two findings. |

A token reference resolves against every audited file, so a token can be
declared in a stylesheet and used in a component, or the reverse. Aliases and
computed names are never resolved; the literal counts wherever it is written.
Custom property definitions (`--x: 21px`) are not font values and are not
read.

## Configuration

The checks read `overtruss-web.json` at the audit root. The file declares the
type scale and the weight set; without it there is nothing to hold the styles
to, so `check` exits 2.

```json
{
  "font-sizes": ["0.75rem", "0.875rem", "1rem", "16px", "18px"],
  "font-weights": [400, 500, 600, 700],
  "token-prefixes": ["--scale", "--space"],
  "exclude": ["dist", "tests/fixtures"]
}
```

- `font-sizes` is a list of px or rem sizes, such as `"16px"` or
  `"0.9375rem"`. Two entries with the same value and unit are one token:
  `"16px"` and `"16.0px"` are the same size.
- `font-weights` is a list of weights from 1 to 1000, or the keywords
  `"normal"` (400) and `"bold"` (700).
- `token-prefixes` is optional and narrows `css.design.tokens-defined` to the
  references whose name carries one of these prefixes; without it every
  `--name` is checked. Every entry starts with `--`.
- `exclude` is an optional list of root-relative path prefixes the audit does
  not read: built output, the checker's own fixtures, or a file whose tokens
  are written dynamically. A path is excluded when it equals a prefix or sits
  beneath one. Excluding a file is a scope declaration in the config, where
  it is reviewed; it is never a silent skip.

An unknown key, a size in another unit, a weight outside the range, or a
prefix without its dashes is invalid config and exits 2; it is never a
finding and never a panic.

## Embedded components and documents

A real site tree keeps its styles inside its components, so the walk also
reads `.astro` components and `.html` documents. Every `<style>` block in one
is parsed as that host file's stylesheet, and every executable `<script>`
block — `type` absent, `module` or `text/javascript` — is parsed as that host
file's script. A `<script lang="ts">` or an Astro component script with no
attributes is read as TSX. A `src` attribute names a file outside this tree,
and any other `type`, such as `application/json`, is a data block the
scanners do not read. Astro frontmatter — the `---` fenced block above a
component's markup — is not a `<script>` block and is not read.

A finding or a parse error of a block names the host file, and its line is
the line in the host file, so moving a rule between a component and its
stylesheet never moves a baseline key; only the displayed line does. A block
left open at the end of its file is invalid input: the run names the host
file and exits 2, because the block's real end is unknown.

A name assembled at run time cannot be pinned to a declared token, and the
checks never guess: a template literal built from parts
(`` `--space-${n}` ``) defines nothing, and a `var(--` whose name runs past
an expression is skipped. Declare a file whose tokens are written dynamically
in `exclude` instead.

## Baselines

The two font checks are ratchets. Record a check's current counts with
`overtruss-web baseline CODE ROOT`, adding `--grow-reason "<why, and who
decided>"` when the count would rise. The baseline lives at
`truss/baselines/CODE.txt` under the audit root. `check` then holds the check
to it: every key at or below its row passes, a key above its row — including
a key with no row — fails with the key named, and a key below its row is
stale: noted on stderr, still passing, until the row is lowered. Recorded
debt can shrink but never grow. Recording refuses a scan where any sheet
failed to parse, so a partial count can never lower the ratchet.

`css.design.tokens-defined` takes no baseline: every unresolved reference
counts, so there is nothing to record, and a baseline file for it is invalid
input that exits 2.

## One report across producers

Run `overtruss-web audit [--json] ROOT` for the inventory of all three checks
over one walk of the audit root. The audit exits 1 only when a check could
not run — a missing or invalid config, or a file that does not parse; a file
that fails to parse marks that outcome `not run` with the file named in the
diagnostics, while the findings of the files that parsed stay visible. The
`--json` artifact is the same `truss-result/v1` result every producer emits.

Save each producer's audit and pass them to one report command, as the
[JVM, Kotlin and TypeScript checks](./java-and-typescript.md) describe:

```sh
target/debug/overtruss-web audit --json /path/to/site > web.json
go run ./cmd/overtruss report jvm.json web.json
go run ./cmd/overtruss report --json jvm.json web.json > report.json
```

Go and Rust `audit --json` artifacts join the same command. The report lists
each input filename and its original audit; file paths in each audit are
relative to its own source root.
