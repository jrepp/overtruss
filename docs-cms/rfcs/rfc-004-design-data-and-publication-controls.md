---
id: rfc-004
project_id: overtruss
doc_uuid: 2eb9cfde-8162-4f03-9d4f-a5237a72de71
title: Keep design data in one place and gate what the site and reports publish
status: Accepted
author: OverTruss contributors
created: 2026-12-04T21:12:48Z
tags: [brand, design, publication]
---

# Motivation

[ADR-002](../adr/adr-002-brand-palette-and-marks.md) proposes a four-hue palette and a set of brand marks. Nothing yet makes the static site, the map viewer and the report pages use them, and nothing would notice if one page drifted from the others. Colours are typed by hand in three places today.

# Current behavior

These facts were read from the repository on 2026-12-04, before the change this document describes.

- **Report and manual pages.** cmd/overtruss/pages/report.css declares the colour custom properties. cmd/overtruss/pages/layout.html inlines it into each page. `just truss-manual` regenerates truss/manual.html from those templates.
- **Map viewer.** truss/pages/map.html is one self-contained file with its own copy of the same custom-property block. truss/embed.go embeds it and truss/manual.html into the Go CLI. [RFC-003](./rfc-003-map-data-contract.md) makes this the one viewer for every language.
- **Static site.** The site held its colours as literals in an inline style block and read the marks from docs/brand.
- **Publication.** In .github/workflows/test.yml the publish job needs the `go`, `rust`, `site` and `contract` jobs and then calls .github/workflows/pages.yml.
- **Existing drift control.** `just self-check` and `just rust-test` compare each CLI's `llms` output with truss/llms.txt using `cmp`.

# Proposed design

The design data, the build and the drift, stray-colour and legibility controls are built. The published-marks assertions are planned.

## Design data

One directory holds everything a page may take its appearance from.

```text
design/
  README.md      the rules for using the palette, the marks, type, layout and words
  tokens.json    the four hues, the neutral inks and grounds per surface, the typefaces
  marks/         each mark as SVG, the script that draws them, the outlined lettering
```

`tokens.json` records the four hues with a light and a dark step and a job, the custom properties of the generated pages, the grounds of the site, and the inks of the marks.

## Typography

| Where | Text | Why |
|---|---|---|
| Lettering inside a mark | Big Shoulders Display 700, outlined to SVG paths | The mark must look the same in a single offline file, a favicon and a README. |
| Static site headings | Big Shoulders Display 700 and 900, bundled | Matches the lettering in the marks. The site is built and hosted, so it can ship font files. |
| Static site body | DM Sans 400 and 600, bundled | Already in use. |
| Map, report and manual pages | System stacks only | Each page is one file a user opens from disk. Embedding a font would add its weight to every report. |

Big Shoulders Display is under the SIL Open Font License, which permits outlining its letters into the marks.

## Build

`just design` runs two steps.

- design/marks/generate.mjs draws the five mark files from the tokens.
- scripts/design.py rewrites the custom-property block in cmd/overtruss/pages/report.css and truss/pages/map.html between `design:tokens` marker comments, writes the mark into truss/pages/map.html and cmd/overtruss/pages/manual.html between `design:brand` marker comments, and writes site/src/styles/tokens.css. Each generated page stays self-contained.

The site imports the marks directly from design/marks. After `just design` changes report.css or the manual template, `just truss-manual` regenerates truss/manual.html.

`just site-snapshot` runs both CLIs on this repository and writes the figures the landing page draws, so its numbers and charts are the tool's own output.

## Controls

`just design-check` is a lane of `just ci` and of the Go matrix in test.yml, so the publish job cannot run without it.

1. **Drift.** Built. The check generates each consumer in memory and compares it with the committed file. A hand edit inside a marker block fails.
2. **Stray colour.** Built. The check scans the page templates, the map viewer, the site source and the marks for hexadecimal colour literals. Each one must be a value in tokens.json.
3. **Legibility.** Built. The check computes the WCAG contrast of every hue against each ground it is drawn on and of every text colour against its ground, and the OKLab distance between every pair of hues in full colour vision and under simulated protanopia and deuteranopia. The floors are in tokens.json: 3:1 for marks, 4.5:1 for text, a distance of 15 in full colour vision and 8 under simulation. `python3 scripts/design.py --legibility` prints each measurement.
4. **Published marks.** Planned. A site test asserts that the built site contains the favicon and the mark. A map viewer test asserts that the viewer carries the generated block.

# Drawbacks

- The generator is one more script to maintain, and contributors must run `just design` instead of editing a colour in place.
- Marker comments add noise to report.css and map.html.

# Alternatives

## Share one stylesheet at run time

The pages would link a common CSS file. Rejected because the map and report pages must work as single offline files.

## Keep hand-typed colours and add only the stray-colour scan

Cheaper, and it would catch a wrong literal. Rejected because it cannot tell which of two disagreeing files is right.

# Unresolved Questions

- Whether the stray-colour scan should also cover `rgb()` and named colours. It reads hexadecimal literals only, and the pages use `rgba()` for two shadow values.
- Whether redrawing the marks should be part of the check. The check does not run Node, so a change to the tokens that is not followed by `just design` leaves the old mark files in place; the stray-colour scan catches a removed colour but not a changed drawing.
