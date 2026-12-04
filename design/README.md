# OverTruss design

This directory is the source for how OverTruss looks: the colours, the marks, the type and the rules for using them. The static site and every page the CLI writes (the Truss Map, the audit and check reports, the manual) take their colours and their mark from here. Start here before any design work.

| File | Holds |
|---|---|
| [tokens.json](tokens.json) | Every colour and the typefaces, named by job |
| [marks/](marks/) | The drawn marks as SVG, and the script that draws them |
| [../scripts/design.py](../scripts/design.py) | Writes the tokens and the mark into the pages, and checks them |

The decisions and the alternatives that were rejected are recorded in [ADR-002](../docs-cms/adr/adr-002-brand-palette-and-marks.md). The build controls are described in [RFC-004](../docs-cms/rfcs/rfc-004-design-data-and-publication-controls.md).

## Changing something

1. Edit `tokens.json`, or `marks/generate.mjs` for the drawing.
2. Run `just design`. It redraws the marks and rewrites the generated regions.
3. Run `just truss-manual`, because the manual embeds the shared styles.
4. Run `just design-check`. It is also a lane of `just ci`.

`just design-check` fails when a generated region differs from the tokens, when a colour that is not in `tokens.json` appears in the pages, the site source or the marks, or when the palette falls below the legibility floors described under Colour. To use a new colour, add it to `tokens.json` with a job first.

Generated regions sit between `design:tokens` and `design:brand` marker comments in cmd/overtruss/pages/report.css, cmd/overtruss/pages/manual.html and truss/pages/map.html. The file site/src/styles/tokens.css is generated whole. Do not edit these by hand.

## Colour

Four hues, each with a step for light grounds and a step for dark grounds. A hue has one job everywhere.

| Hue | Light | Dark | Job |
|---|---|---|---|
| Violet | `#6e34b3` | `#9c61e9` | Interactive: links, focus, selection, and the heat ramp |
| Teal | `#059488` | `#07b0a2` | Added, clean, passing |
| Crimson | `#c81e48` | `#ec3d5f` | Removed, finding, failing |
| Amber | `#bf8105` | `#d28f09` | One panel of the mark, highlight, warning or stale |

Ink is `#152e3c` on paper `#f4f8fa`. The site's one inverted band is the same ink as its ground.

- Only violet is dark enough to be text on a light ground. Use the other three as fills.
- Amber never appears alone on a light ground and is never text.
- Crimson is a status colour, not a brand colour.
- A status colour comes with a label or a sign. Colour is never the only signal.
- Do not give a hue a second meaning in a chart. Where a chart has no status or magnitude to show, draw it in ink.
- Amber is not drawn on a panel ground. It falls below 3:1 there.

`just design-check` measures the palette and fails when it is not legible. `python3 scripts/design.py --legibility` prints every measurement. The floors are in `tokens.json` under `legibility`:

| Measure | Floor |
|---|---|
| Contrast of each hue against each ground it is drawn on | 3:1 |
| Contrast of each text colour against its ground, including link text | 4.5:1 |
| Distance between any two hues in full colour vision | 15 |
| Distance between any two hues under simulated protanopia and deuteranopia | 8 |

Distances are OKLab distance times 100. Teal and crimson are the closest pair under deuteranopia, at about 9.5, which is why a status colour always comes with a label.

## Marks

The mark is a camelback truss with three filled panels: violet, amber, teal.

| File | Use |
|---|---|
| `overtruss-mark-light.svg`, `overtruss-mark-dark.svg` | The truss alone. The default, for headers and beside the name |
| `overtruss-hero-light.svg`, `overtruss-hero-dark.svg` | The word above a detailed truss with plates. For a large standalone placement such as a README banner or a social card |
| `overtruss-tile.svg` | The mark on an ink tile. For the favicon and anywhere the mark needs its own ground |

- Show the name once per view. A page has one lockup, not a header logo and a hero logo.
- The lockup is the word OverTruss above or beside the mark. The word is Big Shoulders Display 700 in mixed case.
- Never enclose the word or the mark in a frame, ring, shield or badge, and never set the word in spaced capitals.
- Keep the three panel colours and their order. Do not fill more panels.
- Use the light files on light grounds and the dark files on dark grounds. Do not recolour them by hand.

## Type

| Where | Display | Text |
|---|---|---|
| Static site | Big Shoulders Display 700 and 900 | DM Sans 400 and 600 |
| Map, report and manual pages | The system sans face at weight 800 | The system sans and monospace faces |

The CLI's pages are single files that open offline, so they load no fonts.

Headings are mixed case, heavy and tight. Small labels may be capitals at a small size; headings and the name may not. Keep heading sizes in order at every width: a sub-heading is never larger than its section heading.

## Layout

- Few elements, large type, plain grounds. No cards, shadows, gradients as decoration, or rounded corners beyond 2px.
- The only ornament is a thick ink rule. Sections are separated by a rule or by a change of ground.
- One grid per page. Blocks share left and right edges.
- Lead with the product. The first screen of a page shows real output, not an illustration.
- Commands sit in ink blocks in a monospace face and must fit without wrapping at desktop width.
- A figure's text must stay readable on a phone. Below about 46rem, replace a chart that cannot shrink with a list or bars.
- Every page has no sideways scroll at 390px wide and visible keyboard focus.

## Words

- Say what the tool does in plain terms. No slogans, no superlatives, no exclamation marks.
- The line under the name is: "OverTruss automates lint, type checks and structural validation across projects."
- The headline is: "Validate the load-bearing parts of your code."
- The three things OverTruss does, in order: Validate, Map, Refactor.
- A rule is a "truss" and has a "truss code". Go has "rules"; Rust has "checks" and is labelled experimental until it is not.
- Numbers shown on the site come from the CLI run on this repository. Refresh them with `just site-snapshot`; do not type them in.

## What was rejected

These were tried and dropped. Do not bring them back without a new decision.

- Blue and rust accents.
- A monogram of a bar over a ring with a V: it resembled a rune used as a hate symbol.
- The name in heavy spaced capitals inside a frame: it read as an insignia.
- A truss with every panel coloured, or with round joints: noisy and cartoon-like.
- Amber or yellow alone on a white ground.
- A large illustration of the logo on a page that already shows the logo.
