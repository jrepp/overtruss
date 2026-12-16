# Native web checker

`overtruss-web` is the native checker for web frontends: CSS, TypeScript and
JavaScript, in standalone files and in the `<style>` and `<script>` blocks
embedded in `.astro` components and `.html` documents. It shares the domain
model with `overtruss-rust` through `overtruss-core`, so its findings flow
through the same pipeline as every other producer's: the `truss-result/v1`
artifact, the ratchet baselines and the `overtruss/map/v1` bundle, with no
adapter code.

## Commands

- `overtruss-web version` prints the Cargo package version, which the
  workspace sets in the root `Cargo.toml`.
- `overtruss-web list` prints the implemented checks, one per line: the
  truss code, two spaces, the title.
- `overtruss-web check CODE ROOT` runs one check over the audit root.
  Exit 0 is clean, 1 is findings, 2 is invalid input: a missing or invalid
  config, a source file that does not parse, or a malformed baseline.
- `overtruss-web audit [--json] ROOT` inventories every implemented check
  over the audit root. It prints the text inventory, or `--json` prints the
  `truss-result/v1` artifact. Debt is the expected content of an inventory,
  so the audit exits 1 only when a check could not run.

## The checks

The checks hold the styles a project writes to the system it declares, so
a locked design system can be enforced rather than suggested.

- `css.design.type-scale` reports a font size that is not one of the sizes
  the project declares. It reads `font-size` longhands and the size slot of
  the `font` shorthand, whether the size is written, carried by a `var()`
  fallback, or resolved through the token the `var()` names.
- `css.design.type-weight-set` reports a font weight that is not one of the
  weights the project declares. It reads `font-weight` longhands and the
  weight slot of the `font` shorthand, where `bold` and `normal` carry
  their numeric weights (700 and 400), `bolder` and `lighter` are outside
  any numeric set, and a `var()` weight slot judges the same way.
- `css.design.tokens-defined` reports a custom-property reference that
  names no token the audited tree defines: a `var()` in CSS, or a
  `var(--name)` written inside a TypeScript, JavaScript or JSX string or a
  JSX attribute value. A reference resolves against every audited file, so
  a token can be declared in CSS and used in a component, or the reverse.

- The sixteen `a11y` trusses check screen-reader structure: `html.a11y.*`
  over the final rendered documents `a11y-documents` names, and
  `css.a11y.focus-visible`, `css.a11y.reduced-motion` and `css.a11y.contrast`
  over the stylesheets. They are structural and take no baseline. See
  [Screen readers and accessibility](../../docs/web-and-css.md#screen-readers-and-accessibility)
  for each rule, the accessible-name simplification and what static checks
  cannot prove.

The two font checks are ratchets: both key their findings and both take a
baseline. The token check is structural — every unresolved reference
counts, there is no baseline, and a recorded one is invalid input.

Record a ratchet's current counts with `overtruss-web baseline CODE ROOT`
(adding `--grow-reason "<why, and who decided>"` when the count would
rise). Recording refuses a scan where any sheet failed to parse, so a
partial count can never lower the ratchet.

## Configuration

The checks read `overtruss-web.json` at the audit root. The file declares
the type scale and the weight set; without it there is nothing to hold the
styles to, so `check` exits 2.

```json
{
  "font-sizes": [
    "0.75rem", "0.875rem", "1rem", "16px", "18px",
    "0.9em", "clamp(1.8rem, 3vw, 2.5rem)"
  ],
  "font-weights": [400, 500, 600, 700],
  "token-prefixes": ["--scale", "--space"]
}
```

- `font-sizes` is a list of px, rem and em sizes, such as `"16px"`,
  `"0.9375rem"` or `"0.9em"`, and of `clamp()` literals such as
  `"clamp(1.8rem, 3vw, 2.5rem)"`. A size in any other unit is outside the
  declared scale. Two px/rem/em entries with the same value and unit are
  one token: `"16px"` and `"16.0px"` are the same size. An `em` entry
  matches the written em value only, never an absolute size, because `em`
  is cascade-relative and carries no absolute value to compare. A
  `clamp()` entry matches a stylesheet `clamp()` whose text, trimmed and
  with runs of inner whitespace collapsed to one space, is identical — a
  fluid size is judged as authored, not evaluated — and a `clamp()` entry
  never matches a px, rem or em member, or the reverse.
- `font-weights` is a list of weights from 1 to 1000, or the keywords
  `"normal"` (400) and `"bold"` (700).
- `token-prefixes` is optional and narrows `css.design.tokens-defined` to
  the references whose name carries one of these prefixes; without it every
  `--name` is checked. Every entry starts with `--`.
- `exclude` is an optional list of root-relative path prefixes the audit
  does not read: built output, the checker's own fixtures, or a file
  whose tokens are written dynamically (a template expression the render
  fills in). A path is excluded when it equals a prefix or sits beneath
  one. Excluding a file is a scope declaration in the config, where it
  is reviewed; it is never a silent skip.
- An unknown key, a size in another unit, a `clamp()` literal without
  balanced parentheses, a weight outside the range, or a prefix without
  its dashes is invalid config and exits 2; it is never a finding and
  never a panic.

## What the scanner reads

Stylesheets are parsed with lightningcss (compile-time only; the binary
needs no Node, no npm install and no browser). Every style rule under the
root is read, including rules inside `@media`, `@supports`, `@layer`,
`@container`, `@scope`, `@starting-style`, nesting and `@keyframes`. A
declaration the parser types fully — such as `font: 600 16px/1.5 system-ui`
— is read through its typed slots. A declaration that carries a `var()` —
such as `font: 600 var(--scale-label)/1.5 var(--mono)` — arrives as a token
list, and each `var()` slot — a longhand's single slot, or a positional slot
the `font` shorthand's grammar locates — resolves through the
custom-property definitions the tree's stylesheets declare, in one
pre-pass, and then judges exactly like a written value. The precedence is:

1. If the referenced name resolves to one value — defined in its own sheet
   or another — that value is judged, and a fallback written on the
   reference is dead code.
2. If no stylesheet values the name, a single-value fallback on the
   reference stands for the slot, as it always has.
3. Otherwise the slot stays unverifiable and passes silently.

Resolution follows `--a: var(--b)` chains to the plain tokens they end in,
with a cycle guard and a depth cap of eight links. A definition whose value
never becomes one readable value leaves every slot naming it unverifiable,
its written fallback included — only an undefined name reads a fallback:
a chain that breaks, a cycle, a value of several tokens, a value carrying
a token the check cannot render (a string, a color, an `env()`), and a
name two sheets define with different values.

A constant `calc()` is simplified by the parser, so `calc(12px + 4px)` is
judged as `16px`; a `calc()` over a variable is judged as written. The
same holds for a definition: a constant `calc()` in a token resolves to
its value, and a `calc()` over an unresolvable `var()` resolves to
nothing.

Custom property definitions are read for resolution, never judged in
place: `--x: 21px` is no finding; every `var(--x)` slot that resolves
through it is.

Definitions are collected from stylesheets only. A token defined in
TypeScript or JavaScript — a quoted `'--name'` literal — is name-only: the
value it carries is not readable, so it never resolves a `var()` slot, and
the slot judges its written fallback or passes silently. A name built from
parts (`\`--fs-${n}\``) is likewise never in the map. Unresolved references
themselves are the token check's finding, not the font checks'.

## Embedded blocks

A real site tree keeps its styles inside its components, so the walk also
reads `.astro` components and `.html` documents: every `<style>` block in
one is parsed as that host file's stylesheet, and every executable
`<script>` block is parsed as that host file's script. Extraction is a
small balanced scan — tags match case-insensitively, an open tag may carry
any attributes, and the first closing tag of a block closes it, the way
such documents are authored. The scan reads no markup grammar: HTML
comments are document content, so a block inside one is extracted exactly
as if it were not commented, and markup a script quotes in its strings is
not this scan's problem — the script ends at its own first closing tag.

A `<script>` block is parsed when its `type` names executable script —
absent, `module` or `text/javascript` — and it is written in the file: a
`src` attribute names a file outside this tree, and every other `type`,
such as `application/json`, is a data block the scanners do not read.
A `<script lang="ts">` or an Astro component script with no attributes is
read as TSX, the form plain scripts, TypeScript component scripts and JSX
scripts all parse as.

A finding or a parse error of a block names the host file, and its line is
the line in the host file: a block's text is padded above with newlines so
every line the scanners read is already the host file's absolute line.
The keys stay line-free, so moving a rule between a component and its
stylesheet never moves a key; only the displayed line does.

## What the token check reads

Stylesheets contribute both sides: every `--name:` declaration defines its
name, and every `var(--name)` in a declaration value — longhand,
shorthand, custom-property value, nested in a function or a fallback — is
a reference at its rule's line.

Scripts (`.ts`, `.tsx`, `.js`, `.jsx`, and the executable `<script>` blocks
of `.astro` components and `.html` documents) are parsed with oxc
(compile-time only; the binary needs no Node, no npm install). Every
string the AST holds is read literally, wherever it sits: a quoted object
key in an inline style object, a `style.setProperty` argument, a JSX
attribute value, or any other string. A string that is exactly a `--name`
defines the token; a string containing `var(--name)` is a reference at
its line. Aliases are never resolved — the literal counts wherever it is
written.

A template literal without expressions (`\`--space-4\``) names its token
like any string. A template built from parts (`\`--space-${n}\``) is
acknowledged but never resolved: its quasis define nothing, and a
`var(--` whose name runs past the quasi — its `)` lives behind an
expression — is a template-built reference and is skipped. The same skip
covers the empty name of a bare `var()`. These skips are by design: a
name assembled at run time cannot be pinned to a declared token, and the
check never guesses.

## Findings and keys

A finding is a core `Finding`: the file relative to the audit root, a line,
the text, and the key a baseline counts by. The key is
`<relative-file> <property>:<value>`, with the value written the way CSS
writes it, and it is line-free: moving a rule does not churn a baseline.

A slot whose value was resolved, not written, keys by its reference
instead: `<relative-file> <property>:var(--name)`. The key stays
site-stable while the definition changes — a token moving from 13px to
15px keeps every violating site's row, and fixing the token shrinks the
rows away. The text names both ends:
`font-size var(--label) resolves to 21px, which is not in the declared
type scale`, reported at the referencing rule's line, in the file that
writes the reference.

The line is the rule's first line, not the declaration's: the parser keeps
positions per rule only. The finding text names the property and value, so
a row is findable in the rule; no per-declaration line is fabricated.

The token check's finding is one unresolved reference: the text is
`<relative-file> var(--name) resolves to no definition`, and the key is
`<relative-file> var(--name)`, line-free. Two unresolved references to the
same name are two findings: the check is structural, so every occurrence
counts. A reference in a script carries the line its string is written on;
a reference in a stylesheet carries its rule's line.

## Files that do not parse

The font checks read stylesheets only, and a stylesheet that does not
parse is invalid input: `check` exits 2 and the audit reports the reason.
A `<style>` or `<script>` block left open at the end of its file is the
same invalid input: the block's content up to the end of the file is still
parsed, but the run names the host file and exits 2, because the block's
real end — and with it the rest of the document — is unknown.
The token check reads the scripts too, and one file failing there cannot
silently shrink the answer — its definitions might have resolved another
file's reference. So a file that fails to parse makes the token outcome
`not run`, with the file named in the diagnostics, while the findings of
the files that parsed stay visible — the same partial shape the JVM and
TypeScript frontends report. `check` prints the retained findings, names
the file on stderr and exits 2; the audit keeps the retained findings in
the outcome and exits 1.

## Baselines

The font checks are ratchets in the shared format: a baseline lives at
`truss/baselines/CODE.txt` under the audit root, with `#` comment lines and
one `<count> <key>` row per key, sorted. `check` holds the check to it:
every key at or below its row passes, a key above its row — including a key
with no row — fails with the key named, and a key below its row is stale:
noted on stderr, still passing, until the row is lowered. The recording
semantics are the core crate's: a rise needs a grow reason, which is kept
in the file's header.

`css.design.tokens-defined` takes no baseline. Every unresolved reference
counts, so there is nothing to record, and a baseline file for it is
invalid input: `check` exits 2.

## Audit

`audit` runs every check over one walk of the audit root. The JSON
artifact clusters each truss's findings by directory under `sites`, keeps
those sites when an outcome is `not run` by a partial parse, reports the
`ratchet_baseline` entries for the ratchets when the root records one, and
records the css worker's time under `metrics` — the same shape the gate,
`overtruss report` and the map bundles read from every other producer.

## Scope

`check` and `audit` read every `.css`, `.ts`, `.tsx`, `.js` and `.jsx`
file under the audit root, plus every `.astro` component and `.html`
document, whose `<style>` and `<script>` blocks are read as the host
file's stylesheet and scripts, in path order. Directories whose names
start with `.` and `node_modules` are skipped; they are not project
sources. Astro frontmatter — the `---` fenced block above a component's
markup — is not a `<script>` block and is not read. Module specifiers and
imports are not resolved — names are read as written — and minified
scripts are read like any other parse.

## Distribution

The checker is one static binary: the CSS engine compiles in, and there is
no runtime dependency on Node, npm or a browser.

## Map

`overtruss-web map [--data FILE] ROOT` writes the `overtruss/map/v1`
bundle the shared pages read, from the same one walk and runs the audit
assembles: the bundle's result, occurrences and catalog carry exactly the
audit's findings, statuses and recorded baselines, so the gate, the
report and the map read web audits without an adapter. The default
destination is `.overtruss/map.json` under the audit root; `--data FILE`
names the file instead, as given. Like the audit, the map exits 1 only
when a check could not run; debt writes anyway.

The bundle speaks the audit's own words: the audited file is the unit and
its directory the group, totals count the measured files and their
physical lines, and every truss appears in the catalog with its rule,
fix, control, points and mode — ratchet where the root records its
baseline, observe otherwise, each ratchet beside its recorded allowance.
The scanners resolve no imports, so the units hold no edges, and the
vocabulary's edge nouns say so.

The shared pages consume any producer's bundle through the Go CLI, which
reads a bundle file unchanged. Verified from this repository against a
bundle `overtruss-web map` wrote:

    go run ./cmd/overtruss map --bundle site/.overtruss/map.json \
        --data site/web-map.json --out site/web-map.html --runs ""
    # overtruss: Truss Map written to site/web-map.html
    # (exit 0; the page lists css.design.type-scale,
    # css.design.type-weight-set and css.design.tokens-defined)
