---
id: adr-002
project_id: overtruss
doc_uuid: a58116db-6a49-40f7-acb6-712afc56ea78
title: Use a four-hue palette and a fixed set of brand marks
status: Accepted
created: 2026-12-04T21:06:53Z
deciders: OverTruss maintainers
tags: [brand, design]
---

# Context

The static site and the generated map and report pages use unrelated colours. The site page in site/src/pages/index.astro is light only, with teal-tinted ink `#152e3c` on `#f4f8fa`, a teal `#337080` band and rust `#a03918` and `#b84622` for hover and focus. The map and report styles in truss/pages/map.html and cmd/overtruss/pages/report.css switch between light and dark themes and use blue `#0b57d0` and `#8ab4f8` as the accent, with separate red and green pairs for removed and added lines.

The project had no logo. The site's hero band was a CSS pattern of crossed lines, and its headings used Barlow Condensed.

# Decision

## Palette

Use four hues, each with one step for light themes and one for dark themes. Neutral inks and page backgrounds are not part of the four and stay as each page defines them.

| Hue | OKLCH hue angle | Job | Light step | Dark step |
|---|---|---|---|---|
| Amber | 75° | One panel of the mark, highlight, warning or stale | `#bf8105` | `#d28f09` |
| Violet | 300° | Interactive: links, focus, selection, sequential heat ramp | `#6e34b3` | `#9c61e9` |
| Teal | 185° | Added, clean, passing | `#059488` | `#07b0a2` |
| Crimson | 15° | Removed, finding, failing | `#c81e48` | `#ec3d5f` |

Crimson and teal sit nearly opposite on the colour wheel and carry the bad and good polarity. Amber and violet fill the remaining gaps. Blue and rust are dropped.

Both sets are measured by `just design-check` across all pairs. Every hue has at least 3:1 contrast against each ground it is drawn on, every text colour has at least 4.5:1 against its ground, and every pair of hues stays distinguishable in full colour vision and under simulated protanopia and deuteranopia.

The dark step of violet was first `#9657e8`. As link text on the dark page background `#121417` it measured 4.24:1, so it was lightened to `#9c61e9`, which measures 4.66:1.

Rules for use:

- Only violet is dark enough to be link text on a light page. Use teal, amber and crimson as fills and marks. Where one of them tints text, mix it toward the page's text colour.
- Amber is used on a light background only as a panel between violet and teal, never as text or as the only colour.
- Crimson is not a brand colour. In the marks it appears once, as a single small plate.
- A status colour is paired with a label or a sign. Colour is never the only signal.

## Marks

The mark is a camelback truss: a bottom chord, a top chord that rises to a peak, three posts and two diagonals. Three of its six panels are filled violet, amber and teal. The files are in design/marks, drawn by design/marks/generate.mjs from design/tokens.json.

| Mark | File | Use |
|---|---|---|
| Mark | overtruss-mark-light.svg, overtruss-mark-dark.svg | The truss alone with heavier members and no plates. The default: page headers, beside or under the name. |
| Hero | overtruss-hero-light.svg, overtruss-hero-dark.svg | The word OverTruss standing above the truss, with gusset plates, bearing blocks and one crimson plate at the peak. For a large standalone placement such as a banner. |
| Tile | overtruss-tile.svg | The mark in off-white on a `#152e3c` tile. For the favicon and anywhere the mark needs its own background. |

The light files use ink `#152e3c` and the dark files use `#e3e6ea`.

## Lettering

The word is set in Big Shoulders Display 700 in mixed case and outlined to paths. It stands free above the truss and is never enclosed in a frame or set in tracked capitals.

## Adoption

The static site, the Truss Map, the report pages and the manual all use the palette and the mark. Their colours and the mark are written into them from design/tokens.json and design/marks by `just design`, and `just design-check` fails the build when one drifts. [RFC-004](../rfcs/rfc-004-design-data-and-publication-controls.md) describes those controls.

The site shows the name once, as the word above the mark at the top right, and uses Big Shoulders Display for headings. The generated pages show the mark beside the name in their header and keep system fonts. The rules for further design work are in design/README.md.

Reconsider the hue choices if the map needs more than four categories in one chart, or if a page background changes enough that a step falls below 3:1.

# Consequences

## Positive

- The site and the generated pages can share one set of colours with defined jobs.
- Removed and added no longer rely on a red and green pair, which is the hardest pair for colour-blind readers.

## Negative

- Violet replaces blue as the link colour, which is less conventional.
- The mark is about twice as wide as it is tall, so it is small inside a square tile. At 16 pixels the tile shows a peaked outline with specks of colour.
- The dark tile has little separation from the dark map background. Use the dark mark there.

## Neutral

- The lettering is drawn as paths, so the marks do not depend on a font being installed.

# Alternatives Considered

## Keep blue and rust

Each page would keep its current accent. Rejected because the two pages would continue to look unrelated, and rust falls to about 2.5:1 on dark backgrounds.

## A bar-over-ring monogram

A bar over a ring with a stem, for the letters T and O, at first with a V of struts rising from the stem. The V on a stem inside a ring is the shape of a rune used as a hate symbol, and the version in red and near-black made that worse. With the V and the red removed, three blind reviews still read the mark as an abstract sigil in the ringed-cross family. Rejected in favour of a mark that is a picture of a truss.

## The word inside a girder, in capitals

The word in heavy, widely spaced capitals enclosed by a thick trapezoidal girder. The same three reviews named the capitals and the sealed frame as the main sources of an authoritarian, insignia-like mood. Rejected.

## A row of many coloured triangles

A long truss with every panel filled in one of the four hues. Rejected as too busy. The mark keeps three filled panels.

## The hero mark on the landing page

The detailed hero was placed on the landing page under a header that already carried the mark and the name. Rejected because it repeated the name and added detail without showing the product. The landing page leads with the map figures instead.

## Other truss forms

Pratt, Fink, cantilever and flat Warren trusses were drawn with the same detailing. The camelback was chosen because its peaked outline stays recognisable at small sizes.

# References

- [Truss identity](./adr-001-truss-identity.md)
