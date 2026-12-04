// Draws the OverTruss marks from design/tokens.json. Run with `just design`.
// The lettering is Big Shoulders Display 700 outlined to paths, so the marks need no font.
import { readFileSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
const tokens = JSON.parse(readFileSync(join(here, "..", "tokens.json"), "utf8"));
const d = JSON.parse(readFileSync(join(here, "lettering-big-shoulders-display-700.json"), "utf8"));
const w = (name, text) => writeFileSync(join(here, name), text);
const n1 = (v) => v.toFixed(1);
const pt = ([x, y]) => `${n1(x)} ${n1(y)}`;

const inset = (a, b, c, g) => {
  const la = Math.hypot(b[0] - c[0], b[1] - c[1]), lb = Math.hypot(a[0] - c[0], a[1] - c[1]), lc = Math.hypot(a[0] - b[0], a[1] - b[1]);
  const p = la + lb + lc;
  const ix = (la * a[0] + lb * b[0] + lc * c[0]) / p, iy = (la * a[1] + lb * b[1] + lc * c[1]) / p;
  const r = Math.abs((b[0] - a[0]) * (c[1] - a[1]) - (c[0] - a[0]) * (b[1] - a[1])) / p;
  return [a, b, c].map(([x, y]) => [ix + ((x - ix) * (r - g)) / r, iy + ((y - iy) * (r - g)) / r]);
};

const theme = (step) => ({ ink: tokens.marks.ink[step], ...Object.fromEntries(Object.entries(tokens.hues).map(([k, v]) => [k, v[step]])) });
const themes = { light: theme("light"), dark: theme("dark") };

// A camelback truss: x0..x1 wide, bottom chord at yb, shoulders at ys, peak at yp.
const truss = (x0, x1, yb, ys, yp) => {
  const p = (x1 - x0) / 4;
  return { b0: [x0, yb], b1: [x0 + p, yb], b2: [x0 + 2 * p, yb], b3: [x0 + 3 * p, yb], b4: [x1, yb], t1: [x0 + p, ys], t2: [x0 + 2 * p, yp], t3: [x0 + 3 * p, ys] };
};
const CHORDS = [["b0", "b4"], ["b0", "t1"], ["t1", "t2"], ["t2", "t3"], ["t3", "b4"]];
const WEB = [["b1", "t1"], ["b2", "t2"], ["b3", "t3"], ["t2", "b1"], ["t2", "b3"]];
const PANELS = [["b2", "b3", "t2"], ["b3", "t3", "t2"], ["b3", "b4", "t3"]];

// o: { cw, ww chord and web widths; g panel gap; pw, ph plate size (0 for none); flag crimson plate or null }
const body = (N, steel, cols, o) => {
  const line = ([a, b], sw) => `<path d="M${pt(N[a])}L${pt(N[b])}" stroke-width="${sw}"/>`;
  const members = `<g fill="none" stroke="${steel}" stroke-linecap="${o.pw ? "butt" : "round"}">${WEB.map((m) => line(m, o.ww)).join("")}${CHORDS.map((m) => line(m, o.cw)).join("")}</g>`;
  const panels = PANELS.map((t, i) => {
    const q = inset(N[t[0]], N[t[1]], N[t[2]], o.g);
    return `<path d="M${pt(q[0])}L${pt(q[1])}L${pt(q[2])}Z" fill="${cols[i]}" stroke="${cols[i]}" stroke-width="3" stroke-linejoin="round"/>`;
  }).join("");
  const plates = o.pw
    ? Object.entries(N).map(([k, [x, y]]) => `<rect x="${n1(x - o.pw / 2)}" y="${n1(y - o.ph / 2)}" width="${o.pw}" height="${o.ph}" fill="${k === "t2" && o.flag ? o.flag : steel}"/>`).join("")
    : "";
  return members + panels + plates;
};

for (const [name, c] of Object.entries(themes)) {
  const cols = [c.violet, c.amber, c.teal];
  const N = truss(60, 1020, 340, 224, 180);
  const bearing = (k) => `<path fill="${c.ink}" d="M${N[k][0] - 22} ${N[k][1] + 14}h44l10 20h-64Z"/>`;
  const cap = 112, s = cap / d.cap;
  w(
    `overtruss-hero-${name}.svg`,
    `<?xml version="1.0" encoding="UTF-8"?>
<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1080 400" role="img" aria-label="OverTruss">
  <g fill="${c.ink}" transform="translate(40 ${150 - cap}) scale(${s.toFixed(5)})">${d.glyphs.map((g) => `<path d="${g.d}"/>`).join("")}</g>
  ${body(N, c.ink, cols, { cw: 16, ww: 8, g: 15, pw: 50, ph: 28, flag: c.crimson })}
  ${bearing("b0")}${bearing("b4")}
</svg>
`,
  );
  // Mark: the same truss, no word, no plates, heavier members.
  w(
    `overtruss-mark-${name}.svg`,
    `<?xml version="1.0" encoding="UTF-8"?>
<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 512 256" role="img" aria-label="OverTruss">
  ${body(truss(26, 486, 220, 104, 44), c.ink, cols, { cw: 22, ww: 11, g: 15, pw: 0 })}
</svg>
`,
  );
}
const D = themes.dark;
w(
  "overtruss-tile.svg",
  `<?xml version="1.0" encoding="UTF-8"?>
<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 512 512" role="img" aria-label="OverTruss">
  <rect width="512" height="512" rx="104" fill="${tokens.marks.tile.ground}"/>
  ${body(truss(62, 450, 368, 232, 150), tokens.marks.tile.ink, [D.violet, D.amber, D.teal], { cw: 30, ww: 14, g: 17, pw: 0 })}
</svg>
`,
);
