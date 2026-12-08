import snap from "../data/map-snapshot.json";

export { snap };
export const num = (n: number) => n.toLocaleString("en-US");
export const repo = "https://github.com/jrepp/overtruss";
export const base = import.meta.env.BASE_URL.replace(/\/$/, "");

// Dependency graph: one column per directory, one dot per package, sized by lines.
export const groups = ["cmd", "internal", "go", "truss"];
const colX: Record<string, number> = { cmd: 30, internal: 250, go: 490, truss: 670 };
export const GRAPH = { w: 760, h: 430 };
export const nodes = groups.flatMap((g) => {
  const members = snap.units.filter((u) => u.group === g);
  return members.map((u, i) => ({
    ...u,
    name: u.id.split("/").pop() as string,
    x: colX[g],
    y: 24 + ((GRAPH.h - 34) * (i + 0.5)) / members.length,
    r: Math.max(5, Math.sqrt(u.lines) / 4.4),
  }));
});
const at = Object.fromEntries(nodes.map((n) => [n.id, n]));
export const edges = nodes.flatMap((n) =>
  n.depends_on
    .filter((d) => at[d])
    .map((d) => {
      const t = at[d];
      const mx = (n.x + t.x) / 2 + (n.x === t.x ? 50 : 0);
      return { d: `M${n.x} ${n.y.toFixed(1)}C${mx} ${n.y.toFixed(1)} ${mx} ${t.y.toFixed(1)} ${t.x} ${t.y.toFixed(1)}`, label: `${n.id} imports ${d}` };
    }),
);
export const columns = groups.map((g) => ({ name: g, x: colX[g] }));

// Heatmap: packages sized by lines, shaded by reported findings. Two rows, largest first.
const sorted = [...snap.units].sort((a, b) => b.lines - a.lines);
const maxFind = Math.max(...snap.units.map((u) => u.findings));
const shade = (u: (typeof sorted)[number], rowLines: number) => ({ ...u, mix: Math.round(10 + (90 * u.findings) / maxFind), share: u.lines / rowLines });
const rowOf = (row: typeof sorted) => {
  const lines = row.reduce((s, u) => s + u.lines, 0);
  return { lines, tiles: row.map((u) => shade(u, lines)) };
};
export const heatRows = [rowOf(sorted.slice(0, 3)), rowOf(sorted.slice(3))];
export const worst = [...snap.units].sort((a, b) => b.findings - a.findings).slice(0, 5).map((u) => ({ ...u, pct: Math.round((100 * u.findings) / maxFind) }));

// Rule families: one square per check.
const big = snap.families.filter((f) => f.checks.length >= 3);
const small = snap.families.filter((f) => f.checks.length < 3);
export const famRows = [...big, { name: `${small.length} smaller families`, checks: small.flatMap((f) => f.checks) }];
export const statusLabel: Record<string, string> = { pass: "clean", violation: "has findings", "not-run": "not run" };

export const stats = [
  { label: `Checks run of ${snap.checks.catalog}`, value: String(snap.checks.run) },
  { label: "Clean", value: String(snap.checks.clean) },
  { label: "With findings", value: String(snap.checks.findings) },
  { label: "Packages", value: String(snap.units.length) },
  { label: "Lines", value: num(snap.totals.lines) },
];
export const steps = [
  { verb: "Declare", text: "Snapshot the import graph and seed a target you edit.", cmd: "overtruss architecture init" },
  { verb: "Plan", text: "Validate the target and get an ordered list of moves.", cmd: "overtruss architecture plan" },
  { verb: "Move", text: "Automate package moves, same-name merges and import rewrites.", cmd: "gomove PLAN.json" },
  { verb: "Check", text: "Run tests, rescan dependencies and check the declared boundaries.", cmd: "overtruss check" },
];
export const languages = [
  { name: "Go", note: `${snap.checks.catalog} rules`, href: base + "/manual.html#integrate" },
  { name: "Rust", note: `${snap.rust.checks} checks · experimental`, href: repo + "/tree/main/rust" },
];
