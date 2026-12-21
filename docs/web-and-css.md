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

- `a11y-documents` is an optional list of root-relative path prefixes whose
  `.html` files are final rendered documents; see
  [Screen readers and accessibility](#screen-readers-and-accessibility).
  Without it the `html.a11y` checks are not run.
- `contrast-pairs` and `contrast-themes` are optional and come together; they
  configure `css.a11y.contrast`.

An unknown key, a size in another unit, a weight outside the range, or a
prefix without its dashes is invalid config and exits 2; it is never a
finding and never a panic.

## Screen readers and accessibility

The `html.a11y` and `css.a11y` trusses hold a project's final markup and
styles to the parts of WCAG 2.2 level AA that a screen reader depends on and
a static read can decide, the way the design checks hold styles to tokens.
They are static and deterministic: no browser, no Node, no network. Every one
is structural: each finding counts, none takes a baseline, and a recorded
baseline is invalid input. Adopting them in a project with existing
violations means fixing them or scoping `a11y-documents` to the pages that
are ready; a count that may only shrink would let a document stay broken for
a screen reader indefinitely.

### Feeding rendered documents

Accessibility of markup is only meaningful on final documents, never on
template sources: a template's `<h1>{{ title }}</h1>` has no name until it is
rendered. The `html.a11y` trusses therefore read only the `.html` files under
the path prefixes `a11y-documents` lists, and those must be the output of the
project's own renderer: static pages it builds, or snapshots its tests write
after rendering each route with representative data.

```json
{
  "font-sizes": [],
  "font-weights": [],
  "a11y-documents": ["target/rendered-pages"]
}
```

A server-rendered app renders its pages in a test, writes each response body
under that directory and runs `overtruss-web check CODE ROOT` (or `audit`)
after the tests. A prefix equals a directory or an `.html` file and covers
everything beneath it. The `font-sizes` and `font-weights` keys remain
required in the file; empty lists declare nothing and affect only the design
checks, which an accessibility-only project does not run.

A document under an `a11y-documents` prefix that still holds a template
marker is invalid input, never a silent skip: `{{`, `{%`, `<%`, or a `{#`
closed by `#}`, found in an attribute value or in text outside `<script>`,
`<style>` and the preformatted elements `pre`, `code`, `samp` and `kbd`. A
marker inside preformatted content is displayed text — documentation that
*shows* template syntax — not an unrendered page. `check` exits 2 naming the
file and line, and `audit` marks every document check `not run`. Without `a11y-documents` the `html.a11y` trusses
are `not run` with the reason `needs a11y-documents in overtruss-web.json`;
`check` exits 2 and `audit` still succeeds, so adding the trusses to an
existing project does not fail its audit.

Documents are parsed with a WHATWG-conformant HTML parser, so the checks read
the tree a browser builds: implied `html`, `head` and `body` elements exist,
misnested markup is repaired, and entities are decoded. Content of a
`<template>` element is inert and is not read. A finding names the line the
parser finished reading the element's start tag on, which for a tag written
across lines is the last of them.

### The document checks

| Truss code | One finding counts |
| --- | --- |
| `html.a11y.document-language` | A document whose `html` element has no `lang` attribute or an empty one (WCAG 3.1.1). |
| `html.a11y.document-title` | A document with no `title` element, or one with only whitespace (2.4.2). |
| `html.a11y.landmarks` | A document with no visible `main` landmark, each visible `main` after the first, or a skip link that names no id: when the first focusable element is `<a href="#x">`, an element with `id="x"` or `<a name="x">` must exist; `#` and `#top` are exempt (1.3.1, 2.4.1). A `main` landmark is a `main` element or `role="main"`. |
| `html.a11y.heading-order` | A document with no level-1 heading, each level-1 heading after the first, a heading with no text, or a heading more than one level deeper than the heading before it. Headings are `h1`-`h6` and `role="heading"` with `aria-level`; hidden headings are not read (1.3.1, 2.4.6). |
| `html.a11y.accessible-name` | An interactive element with an empty accessible name: `a[href]`, `button`, `summary`, `input` other than `type=hidden`, `select`, `textarea`, an element whose role is an interactive ARIA role, or any element with `tabindex` of zero or more. Hidden elements are skipped (4.1.2). |
| `html.a11y.label-in-name` | A control whose name comes from `aria-label` or `aria-labelledby` and does not contain its visible label, ignoring case and whitespace. The visible label is the rendered text of the control, the text of its `<label>`, or the `value` of a button input; an icon-only control has none and passes (2.5.3). |
| `html.a11y.image-alternative` | An `img` with no `alt` attribute (an empty `alt` is decoration and passes, as do `role="presentation"` and `role="none"`), an outermost inline `svg` that is not `aria-hidden`, not presentational and not `role="img"` or `graphics-document` with a name (1.1.1). |
| `html.a11y.aria-references` | An id named by `aria-labelledby`, `aria-describedby`, `aria-controls`, `aria-owns`, `aria-activedescendant`, `aria-details`, `aria-errormessage` or `label[for]` that no element carries, or an id used by a second element (4.1.2). |
| `html.a11y.aria-roles` | A `role` token that is not a WAI-ARIA 1.2 role (abstract roles are not valid), or a role missing a state it requires: `aria-checked` for `checkbox`, `switch`, `radio`, `menuitemcheckbox` and `menuitemradio`; `aria-valuenow` for `slider` and `scrollbar`; `aria-expanded` for `combobox`; `aria-selected` for `option`; `aria-level` for `heading`. A native element that supplies the state (`input type=checkbox`, `input type=range`, `h1`-`h6`, `select`, `option`) is exempt. Role fallback lists are not supported: every token must be valid (4.1.2). |
| `html.a11y.focusable-hidden` | A natively focusable element, or one with `tabindex` of zero or more, inside an `aria-hidden="true"` subtree. A `tabindex` of `-1`, `disabled`, `inert`, `hidden` and `display: none` remove it (4.1.2). |
| `html.a11y.tabindex` | An element with a positive `tabindex`, which overrides the reading order (2.4.3). |
| `html.a11y.nested-interactive` | An interactive element inside an `a[href]`, a `button` or a `summary`. The parser itself splits an `a` in an `a` and a `button` in a `button`, so those never reach the check (4.1.2). |
| `html.a11y.table-headers` | A `table` not marked `role="presentation"` or `role="none"` that has no `th`, and each `th` outside a `thead` with no `scope` or one other than `col`, `row`, `colgroup` or `rowgroup` (1.3.1). |

A hidden element is one with the `hidden` attribute, an inline `style` of
`display: none` or `visibility: hidden`, or one inside an `aria-hidden="true"`
subtree. Style sheets are not consulted: an element a style sheet hides is
read as visible.

### The accessible name

`html.a11y.accessible-name` and `html.a11y.label-in-name` compute a name with
a simplified form of the W3C Accessible Name and Description Computation 1.2,
in this order, taking the first that is not empty:

1. `aria-labelledby`: the text of each element its ids name, in id order,
   joined by a space. A referenced element counts even when hidden. Ids that
   resolve to nothing are skipped, and the computation falls through.
2. `aria-label`, when it is not blank.
3. The native label: `alt` of `img` and `input type=image`; the `value` of a
   button input, or its default label (`Submit`, `Reset`); the `<label>`
   elements of a form control, by `for` or by wrapping; the `<title>` child
   of an `svg`.
4. The content of the element, for `a`, `button`, `summary`, headings, table
   cells and the roles that name from content: the text of its subtree, with
   hidden subtrees skipped, with each nested element read by the same rules,
   and block-level elements separated by a space.
5. The `title` attribute.

Known limits, each of which makes the computed name differ from a browser's
only on unusual markup:

- CSS is not read. Text from `::before` and `::after` content is invisible
  here, and an element a style sheet hides, or reveals, is misjudged.
- `placeholder` is never a name, though a browser uses it as a last resort,
  so a field named only by its placeholder is a finding. This is stricter on
  purpose: a placeholder disappears as soon as the user types.
- A control embedded in a label contributes nothing to the label's text.
- Tooltips, `aria-description` and `aria-describedby` are descriptions and
  never names. `area`, `fieldset` legends, table captions and figure captions
  are not computed because none is a control the checks name.
- Block and inline separation uses a fixed list of block elements, not the
  computed `display`.

### The style checks

`css.a11y.focus-visible` and `css.a11y.reduced-motion` need no configuration
and read every stylesheet and every `<style>` block of the audit root, not
only the final documents. Selectors are matched as canonical text, so a
match is exact where the same selector is written twice and silent where two
different selectors reach the same element.

| Truss code | One finding counts |
| --- | --- |
| `css.a11y.focus-visible` | One selector of a rule that removes the focus outline and is not covered (2.4.7). |
| `css.a11y.reduced-motion` | One rule, per kind, whose animation or transition is not neutralized under `prefers-reduced-motion: reduce` (2.3.3). |
| `css.a11y.contrast` | One pair that misses its ratio in one theme (1.4.3, 1.4.11). |

**Removing the focus outline.** A rule removes the focus indicator when it
sets an outline to `none` or `hidden`, sets `outline-style` to either, sets a
zero `outline-width`, or writes the `outline` shorthand without a drawn style,
and one of its selectors either names a focus state (`:focus`,
`:focus-within`, `:focus-visible`) on its last compound selector, or styles an
interactive subject: `a`, `button`, `input`, `select`, `textarea`, `summary`,
`*`, or a subject with `[href]`, `[tabindex]` or an interactive `[role]`. A
selector that excludes keyboard focus with `:not(:focus-visible)` removes
nothing, and neither does a pseudo-element. A class alone is not known to be
interactive, so `.card { outline: none }` is not read as a removal.

The removal is covered when its own rule declares a `box-shadow` other than
`none`, or when another rule has a selector with `:focus-visible` on its last
compound selector, whose declarations draw an outline (a drawn style and a
non-zero width) or a `box-shadow`, and whose remainder equals the removal's.
The remainder is the selector with the focus pseudo-classes taken off its last
compound, so `.btn:focus` is covered by `.btn:focus-visible` and
`.nav a:focus` by `.nav a:focus-visible`. A global `:focus-visible` rule
covers a bare `:focus` removal and nothing more specific, because the more
specific removal outranks it. `@media` context is ignored on both sides.

**Motion.** A rule is motion of a kind (`animation`, or `transition`) when it
declares it with a duration above one millisecond, or with a duration written
through `var()`, which cannot be read statically and counts. `animation: none`,
`animation-name: none`, `transition: none`, `transition-property: none` and a
duration of one millisecond or less are not motion, so the conventional
`0.01ms` reset is a neutralizer, not motion. Motion declared only under
`@media (prefers-reduced-motion: no-preference)` is exempt, and so is any
declaration under `reduce`, which is the author's own reduced-motion design.
Delays, `scroll-behavior` and JavaScript-driven motion are not read.

Motion is neutralized when a rule under `@media (prefers-reduced-motion:
reduce)` declares the same kind without motion and has a selector that covers
the motion rule's selector: the same selector text, or a universal last
compound selector with the same pseudo-element, optionally under `html`,
`:root` or `body`. So `*, *::before, *::after` and `html *` cover everything,
while `.btn` covers `.btn` but not `.btn:hover` or `.btn.on`. Every selector
of a motion rule must be covered, and one finding names the uncovered ones.

A duration may instead be neutralized through a token, the usual pattern in a
token system. A duration written as `var(--x)`, `var(--x, fallback)` or
`calc(var(--x) * n)` is not motion when a rule under
`@media (prefers-reduced-motion: reduce)` on `:root`, `html` or a selector
listed in `contrast-themes` sets `--x` to a duration of one millisecond or
less (`0`, `0s`, `0ms`), directly or through a `var()` chain that ends there.
A token never zeroed under `reduce` keeps the duration unknown, and an
unknown duration is motion. In a shorthand, a literal time is the duration;
otherwise the first token that reads a zeroed property is.
A property that holds a whole transition or animation value, as in
`transition: var(--motion-control)`, is replaced by its definition from the
root rules, following chains to a depth of eight, and each duration in it is
judged the same way; redefining it under `reduce` to `none` or to zero
durations neutralizes it too, and one that cannot be resolved stays a finding.

**Contrast.** The check runs when both keys are configured:

```json
{
  "contrast-themes": [":root", "[data-theme=dark]"],
  "contrast-pairs": [
    {"foreground": "--text", "background": "--surface", "kind": "text"},
    {"foreground": "--border", "background": "--surface", "kind": "ui"}
  ]
}
```

- `contrast-themes` lists selectors. A theme's definitions are the custom
  properties declared by the rules that carry exactly that selector, outside
  any `@media` or `@container`; later rules win. Quotes and whitespace in the
  selector do not matter. The first theme is the base: a property another
  theme does not define resolves through the base, as the cascade falls back
  to `:root`. A theme that no rule defines is invalid config.
- `contrast-pairs` names a foreground and a background custom property and a
  `kind`: `text` needs 4.5:1, `ui` needs 3:1. The ratio is the WCAG relative
  luminance ratio of the two sRGB colors, `(L1 + 0.05) / (L2 + 0.05)`, and
  must reach the minimum without rounding up.
- `var()` references resolve through the theme, including fallbacks, up to
  sixteen links deep. Hex, `rgb()`, `hsl()` and named colors resolve; so do
  the other CSS color functions the parser converts to sRGB. A foreground with
  an alpha channel is composited over its background. A value that cannot be
  resolved statically, such as `currentcolor`, a `var()` that is defined
  nowhere, a cycle, or a translucent background, is invalid input and exits
  2; it is never a pass.
- A finding names the file and line of the rule that defines the foreground in
  that theme, the theme, the pair, the measured ratio and the minimum.

Rules inside `@media (prefers-color-scheme: dark)` are not themes. Declare
the dark palette under a selector, such as `[data-theme=dark]`, and have the
page set it.

### What static checks cannot prove

Passing these trusses means the markup is structurally sound, not that the
page works with a screen reader. They cannot prove:

- that a live region announces the right thing at the right moment, or that
  `aria-live` politeness suits the update;
- that focus moves somewhere sensible after a dynamic update, a route change,
  a dialog opening or closing, or a deletion;
- that a name, a heading or alt text is meaningful and not merely present;
- that reading order matches visual order, or that a custom widget follows
  its keyboard pattern;
- that contrast holds for colors that are not custom properties, for text on
  images, or for states the stylesheets compute at run time;
- real screen-reader behavior, which differs between NVDA, JAWS, VoiceOver,
  TalkBack and Narrator and between browsers.

Run a manual pass with at least one real screen reader on each release that
changes interaction, and treat the trusses as the regression net under it.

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

`css.design.tokens-defined` and every accessibility check take no baseline:
every finding counts, so there is nothing to record, and a baseline file for
one is invalid input that exits 2.

## One report across producers

Run `overtruss-web audit [--json] ROOT` for the inventory of every check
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
