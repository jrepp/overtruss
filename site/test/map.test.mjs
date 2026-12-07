import { readFile } from "node:fs/promises";
import assert from "node:assert/strict";
import test from "node:test";
import { JSDOM, VirtualConsole } from "jsdom";
import { violations } from "./contract.mjs";

const read = (path) => readFile(new URL(path, import.meta.url), "utf8");
const sample = async (language) =>
  JSON.parse(await read(`../../truss/schema/testdata/map-v1.${language}.json`));
const viewer = await read("../../truss/pages/map.html");

const bundleSlot = '<script type="application/json" id="overtruss-map">';
const manualSlot = '<script type="application/json" id="overtruss-manual">';
const closeSlot = "</script>";

// Fill the slots the way a producer does: by text substitution, with "<"
// escaped so no bundle text can close the script element.
const escaped = (value) => JSON.stringify(value).replaceAll("<", "\\u003c");
const fill = (bundle, manual = "") =>
  viewer
    .replace(bundleSlot + closeSlot, bundleSlot + escaped(bundle) + closeSlot)
    .replace(manualSlot + closeSlot, manualSlot + escaped(manual) + closeSlot);

// render loads the viewer with a bundle. A script error fails the test.
function render(bundle, manual = "", beforeParse) {
  assert.deepEqual(violations(bundle), [], "the bundle under test must conform");
  const errors = [];
  const virtualConsole = new VirtualConsole();
  virtualConsole.on("jsdomError", (error) => errors.push(error.stack ?? String(error)));
  const dom = new JSDOM(fill(bundle, manual), {
    runScripts: "dangerously",
    url: "https://example.test/map.html",
    virtualConsole,
    beforeParse,
  });
  assert.deepEqual(errors, []);
  return dom.window.document;
}

const text = (node) => node.textContent.replace(/\s+/g, " ").trim();
const row = (document, code) => document.getElementById(code);
const statusOf = (document, code) => row(document, code).dataset.status;
const capital = (word) => word[0].toUpperCase() + word.slice(1);

test("theme buttons restore a saved choice and can return to the system setting", async () => {
  const document = render(await sample("go"), "", window => window.localStorage.setItem("overtruss-theme", "dark"));
  const controls = document.querySelector('[role="group"][aria-label="Color theme"]');
  const selected = () => [...controls.querySelectorAll('[aria-pressed="true"]')].map(b => b.dataset.mode);
  assert.deepEqual(selected(), ["dark"]);
  for (const mode of ["light", "dark", "system"]) {
    const button = controls.querySelector(`button[aria-label="Use ${mode} theme"]`);
    assert.ok(button.querySelector('svg[aria-hidden="true"]'));
    button.click();
    assert.deepEqual(selected(), [mode]);
    assert.equal(document.defaultView.localStorage.getItem("overtruss-theme"), mode);
    assert.equal(document.documentElement.dataset.theme, mode === "system" ? undefined : mode);
  }
});

// The page's own words: the visible text of the page with the scripts and
// styles removed and every text the bundle supplies replaced by a neutral one.
function pageWords(bundle) {
  const neutral = structuredClone(bundle);
  neutral.project = "project";
  neutral.registry = "registry";
  neutral.coverage_note = "note";
  if (neutral.coverage_source) neutral.coverage_source = "source";
  if (neutral.vocabulary.not_run_hint) neutral.vocabulary.not_run_hint = "hint";
  for (const preview of neutral.previews ?? []) {
    preview.label = preview.detail = "text";
    preview.lines = preview.lines.map(() => "text");
  }
  for (const excluded of neutral.result.excluded ?? []) excluded.reason = "text";
  for (const truss of neutral.catalog) {
    truss.title = truss.rule = truss.control = "text";
    if (truss.fix) truss.fix = "text";
    if (truss.allowance) truss.allowance.path = "text";
  }
  for (const occurrence of neutral.occurrences) occurrence.text = "text";
  for (const outcome of neutral.result.outcomes) delete outcome.detail;
  const body = render(neutral).body.cloneNode(true);
  body.querySelectorAll("script, style").forEach((node) => node.remove());
  // Truss codes are the bundle's own words, not the page's.
  return text(body).replace(/[a-z]+\.[a-z]+\.[a-z-]+/g, "code");
}

for (const language of ["go", "rust"]) {
  test(`${language} dependency layers handle cycles, drill down and show direct connections`, async () => {
    const bundle = await sample(language);
    bundle.units = [
      { id: "app/a", group: "app", depends_on: ["app/b", "base/c"], files: [] },
      { id: "app/b", group: "app", depends_on: ["app/a"], files: [] },
      { id: "base/c", group: "base", depends_on: [], files: [] },
    ];
    for (const outcome of bundle.result.outcomes) delete outcome.sites;
    const document = render(bundle);
    const rows = () => [...document.querySelectorAll("#layer-rows .layer-row")];
    assert.deepEqual(rows().map((row) => row.querySelector("button").textContent), ["app", "base"]);
    assert.equal(document.querySelectorAll(".layer-wires path").length, 1);
    assert.equal(rows()[0].querySelector("button").dataset.size, "2 " + bundle.vocabulary.unit.plural);
    rows()[0].querySelector("button").focus();
    assert.equal(document.querySelectorAll(".layer-wires .traced").length, 1);
    rows()[0].querySelector("button").click();
    assert.match(text(document.querySelector("#layer-detail")), /base/);
    document.querySelector("#layer-detail .flow-center button").click();
    assert.equal(rows().length, 1);
    const members = [...rows()[0].querySelectorAll("button")];
    assert.deepEqual(members.map(button => button.textContent), ["a ↔", "b ↔"]);
    assert.equal(members[0].getAttribute("aria-label"), "app/a (part of a cycle)");
    const jump = document.querySelector("#layer-overview button");
    assert.equal(jump.title, "Layer 1 · 2 " + bundle.vocabulary.unit.plural);
    jump.click();
    assert.equal(document.activeElement, rows()[0].querySelector("h3"));
    rows()[0].querySelector("button").click();
    const detail = document.querySelector("#layer-detail");
    assert.equal(detail.hidden, false);
    const toggle = document.querySelector("#layer-index-toggle");
    assert.equal(detail.parentElement.firstElementChild, detail);
    assert.equal(toggle.getAttribute("aria-expanded"), "false");
    toggle.click();
    assert.deepEqual([...detail.querySelectorAll(".flow-side h4")].map(node => node.textContent),
      [bundle.vocabulary.edge.incoming + "1", bundle.vocabulary.edge.outgoing + "2"]);
    assert.match(text(detail), /app\/b/);
    assert.match(text(detail), /base\/c/);
    [...detail.querySelectorAll("button")].find((button) => button.textContent === "base/c").click();
    assert.equal(document.querySelector("#layer-detail h3").textContent, "base/c");
    assert.match(text(document.querySelector("#layer-detail")), /app\/a/);
    document.querySelector("#layer-previous").click();
    assert.equal(document.querySelector("#layer-detail h3").textContent, "app/a");
    assert.equal(toggle.getAttribute("aria-expanded"), "true");
    assert.equal(document.querySelector("#layer-rows [aria-pressed=true]").title, "app/a");
    document.querySelector("#layer-back").click();
    assert.equal(rows().length, 2);
    const filter = document.querySelector("#layer-filter");
    filter.value = "base";
    filter.dispatchEvent(new document.defaultView.Event("input"));
    assert.equal(rows().length, 1);
    assert.equal(rows()[0].querySelector("button").textContent, "base");
  });

  test(`${language} diagnostics and large graphs stay readable using the shared contract`, async () => {
    const bundle = await sample(language);
    const diagnostic = "Coverage could not be measured\n" + "successful output\n".repeat(30) + "failure details <unsafe>";
    const outcome = bundle.result.outcomes.pop();
    bundle.result.excluded = [...(bundle.result.excluded ?? []), { truss_code: outcome.truss_code, reason: diagnostic }];
    bundle.coverage_note = diagnostic;
    for (let i = 0; i < 200; i++) {
      const neighbors = [1, 2, 3, 4].map(offset => "extra" + ((i + offset) % 200));
      bundle.units.push({ id: `extra${i}`, group: "extra", depends_on: neighbors, files: [] });
    }
    const document = render(bundle);
    const section = document.querySelector("#measurement-gaps");
    const details = [...section.querySelectorAll("details")].find((entry) => entry.querySelector("pre")?.textContent === diagnostic);
    assert.ok(details);
    const coverageGap = details.closest(".measurement-coverage-gap");
    assert.ok(coverageGap);
    assert.equal(coverageGap.querySelector("strong").textContent, "Coverage unavailable");
    assert.equal(details.open, false);
    assert.equal(details.querySelector("summary").textContent, "Coverage could not be measured");
    assert.ok(section.querySelector(`a[href="#${outcome.truss_code}"]`));
    assert.equal(document.querySelectorAll("unsafe").length, 0);
    assert.equal(document.querySelector("#graph-zoom").value, "group");
    const zoom = document.querySelector("#graph-zoom");
    zoom.value = "unit";
    zoom.dispatchEvent(new document.defaultView.Event("change"));
    assert.equal(document.querySelectorAll("#graph-results a").length, 20);
    assert.equal(document.querySelectorAll("#import-network line").length, 0);
    const query = document.querySelector("#graph-query");
    query.value = "extra199";
    query.dispatchEvent(new document.defaultView.Event("input"));
    document.querySelector("#graph-results a").click();
    assert.equal(document.querySelector("#layer-detail h3").textContent, "extra199");
    assert.match(text(document.querySelector("#layer-detail")), /extra0/);
    const lens = document.querySelector("#heat-lens");
    lens.value = "coverage";
    lens.dispatchEvent(new document.defaultView.Event("change"));
    assert.equal(document.querySelector("#heat-coverage-note details").open, false);
    assert.equal(document.querySelector("#heat-coverage-note pre").textContent, diagnostic);
    assert.equal(section.querySelectorAll(".measurement-coverage-gap").length, 1);
  });

  test(`the ${language} sample renders its units, statuses and vocabulary`, async () => {
    const bundle = await sample(language);
    const { vocabulary: vocab } = bundle;
    const document = render(bundle);

    const names = [...document.querySelectorAll("#unit-list > details > summary > strong")].map((node) => node.textContent);
    assert.deepEqual(names, bundle.units.map((unit) => unit.id));
    assert.equal(document.title, bundle.project + " · OverTruss");
    assert.equal(document.querySelector("h1").textContent, bundle.project);
    assert.equal(text(document.querySelector("#units-title")), `${capital(vocab.unit.plural)} and ${vocab.edge.plural}`);
    assert.match(text(document.querySelector("#sections")), new RegExp(`${capital(vocab.unit.plural)} \\(${bundle.units.length}\\)`));
    assert.match(text(document.querySelector("#scope-metrics")), new RegExp(`${vocab.language} lines \\(LOC\\)\\s*${bundle.totals.lines}`));
    assert.match(text(document.querySelector("#graph-caption")), new RegExp(capital(vocab.edge.singular) + " graph"));
    assert.deepEqual(
      [...document.querySelectorAll("#heat-zoom option")].map((option) => option.textContent),
      [capital(vocab.group.singular), capital(vocab.unit.singular), "File"],
    );
    assert.match(text(document.querySelector("#unit-list > details > summary")), new RegExp(`${vocab.edge.outgoing} \\d+\\s*↙ ${vocab.edge.incoming} \\d+`));

    // A truss with a violation outcome is Findings; one that passed is Clean.
    const [violated, passed] = bundle.result.outcomes.map((outcome) => outcome.truss_code);
    assert.equal(statusOf(document, violated), "Findings");
    assert.equal(statusOf(document, passed), "Clean");
    const clean = bundle.result.outcomes.filter((outcome) => outcome.status === "pass").length;
    assert.equal(text(document.querySelector("#stats")), `1 with findings${clean} clean${bundle.catalog.length - 1 - clean} review or unmeasured`);
    assert.match(text(row(document, violated).querySelector(".result")), /^Findings \((\d+ new|\d+)\)$/);
    assert.match(text(row(document, violated)), /Measured occurrences \(1\)/);

    // The unit named by the result site lists a link to the truss and its count.
    const site = bundle.result.outcomes[0].sites[0];
    const unit = document.getElementById("unit-" + site.label);
    assert.ok(unit.querySelector(`a[href="#${violated}"]`));
    assert.match(text(unit), new RegExp(`· ${site.count}$`));

    // Importers are derived from the other units' edges.
    for (const entry of bundle.units) {
      const incoming = bundle.units.filter((other) => other.depends_on.includes(entry.id)).length;
      const summary = document.getElementById("unit-" + entry.id).querySelector(".edge-count.incoming b");
      assert.equal(summary.textContent, String(incoming));
    }
  });
}

test("a catalog entry with no outcome is not measured, or review required in review mode", async () => {
  const bundle = await sample("go");
  const document = render(bundle);
  assert.equal(statusOf(document, "go.review.design-intent"), "Review required");

  const rust = await sample("rust");
  const [, observed, other] = rust.result.outcomes;
  rust.result.outcomes = rust.result.outcomes.filter((outcome) => outcome !== observed && outcome !== other);
  rust.result.excluded = [{ truss_code: other.truss_code, reason: "needs a nightly toolchain" }];
  const rendered = render(rust);
  assert.equal(statusOf(rendered, observed.truss_code), "Not measured");
  assert.equal(statusOf(rendered, other.truss_code), "Not measured");
  assert.match(text(row(rendered, other.truss_code)), /needs a nightly toolchain/);
  assert.doesNotMatch(text(row(rendered, observed.truss_code)), /needs a nightly toolchain/);
  assert.equal(text(rendered.querySelector("#stats")), "1 with findings0 clean2 review or unmeasured");
  assert.equal(row(rendered, observed.truss_code).querySelector(".result").textContent, "Not measured");
});

test("deep dependency chains are grouped into bounded, expandable layers", async () => {
  const bundle = await sample("go");
  bundle.units = Array.from({ length: 1200 }, (_, i) => ({
    id: `pkg${i}`, group: "all", depends_on: i ? [`pkg${i - 1}`] : [], files: [],
  }));
  for (const outcome of bundle.result.outcomes) delete outcome.sites;
  const document = render(bundle);
  document.querySelector("#layer-rows button").click();
  document.querySelector("#layer-detail button").click();
  const rows = document.querySelectorAll("#layer-rows .layer-row");
  assert.ok(rows.length <= 12);
  assert.match(rows[0].querySelector("h3").textContent, /Layers 1200–1101/);
  assert.equal(rows[0].querySelectorAll("button").length, 21);
  rows[0].querySelector("button:last-child").click();
  assert.equal(document.querySelector("#layer-rows .layer-row").querySelectorAll("button").length, 41);
});

test("measurement gaps group reasons, link each code and carry the producer's hint", async () => {
  const bundle = await sample("go");
  bundle.result.outcomes.push({
    truss_code: "go.types.named-map-keys",
    status: "not_run",
    detail: "load packages:  missing go.sum entry for module providing package example.invalid/missing",
  });
  bundle.catalog.push({ ...bundle.catalog.find((truss) => truss.code === "go.types.named-identifiers"), code: "go.types.named-map-keys" });
  const document = render(bundle);
  const section = document.querySelector("#measurement-gaps");
  assert.equal(section.hidden, false);
  assert.equal(section.firstElementChild.textContent, "Measurement gaps");
  const content = text(section);
  assert.match(content, /Checks that did not run/);
  assert.match(content, /Checks excluded from this audit/);
  assert.match(content, /Some gaps have uncurated previews below/);
  assert.match(content, /go list -deps \.\/\.\.\./);
  assert.equal(section.querySelector("code").textContent, "go list -deps ./...");
  // One reason, two codes: the whitespace-normalised detail groups them.
  const grouped = [...section.querySelectorAll("p")].find((p) => p.textContent.includes("missing go.sum entry"));
  assert.deepEqual([...grouped.querySelectorAll("a")].map((a) => a.getAttribute("href")), ["#go.types.named-identifiers", "#go.types.named-map-keys"]);
  assert.equal(section.querySelector('a[href="#go.architecture.owned-api"]').closest("p").textContent.startsWith("missing allowlist"), true);
  for (const anchor of section.querySelectorAll("a")) {
    assert.ok(document.getElementById(anchor.getAttribute("href").slice(1)), "each code links to its truss row");
  }
});

test("a preview is labelled on its truss, listed, and the coverage source is shown", async () => {
  const bundle = await sample("go");
  const document = render(bundle);
  const [preview] = bundle.previews;
  assert.equal(text(row(document, preview.truss_code).querySelector(".result")), "Not measured · uncurated preview");
  const detail = text(row(document, preview.truss_code).querySelector(".rule-detail"));
  assert.match(detail, new RegExp(`${preview.label} · ${preview.count} observed — ${preview.detail}`));
  assert.match(detail, new RegExp(`Observed occurrences \\(${preview.lines.length}\\)`));
  for (const line of preview.lines) assert.ok(detail.includes(line));
  assert.equal(text(document.querySelector("#coverage-source")), bundle.coverage_source);
  assert.equal(document.querySelector("#coverage-source").hidden, false);
  assert.doesNotMatch(text(row(document, "go.types.named-identifiers")), /uncurated preview/);
});

test("bundle text in gaps and previews is inserted as text, never markup", async () => {
  const bundle = await sample("go");
  const hostile = "<img src=x onerror=alert(1)>";
  bundle.previews[0].detail = hostile;
  bundle.previews[0].lines = [hostile];
  bundle.result.excluded[0].reason = hostile;
  bundle.coverage_source = hostile;
  bundle.vocabulary.not_run_hint = hostile;
  const document = render(bundle);
  assert.equal(document.querySelectorAll("img").length, 0);
  assert.ok(text(document.querySelector("#measurement-gaps")).includes(hostile));
});

test("a bundle with no gaps, previews or coverage source renders none of them", async () => {
  const bundle = await sample("go");
  bundle.result.outcomes = bundle.result.outcomes.filter((outcome) => outcome.status !== "not_run");
  delete bundle.result.excluded;
  delete bundle.previews;
  delete bundle.coverage_source;
  const document = render(bundle);
  assert.equal(document.querySelector("#measurement-gaps").hidden, true);
  assert.equal(document.querySelector("#measurement-gaps").children.length, 0);
  assert.equal(document.querySelector("#coverage-source").hidden, true);
  const body = document.body.cloneNode(true);
  body.querySelectorAll("script").forEach((node) => node.remove());
  assert.doesNotMatch(text(body), /uncurated preview|Measurement gaps/);

  const rust = render(await sample("rust"));
  assert.equal(rust.querySelector("#measurement-gaps").hidden, true);
});

test("the status filter and the family table work from the derived statuses", async () => {
  const document = render(await sample("go"));
  const status = document.querySelector("#status");
  status.value = "Findings";
  status.dispatchEvent(new document.defaultView.Event("change"));
  assert.equal(text(document.querySelector("#matches")), "1 of 5 trusses");
  const family = [...document.querySelectorAll("#familyRows tr")].map((tr) => [...tr.cells].map((cell) => cell.textContent));
  assert.deepEqual(family, [
    ["architecture", "1", "1", "1", "Show"],
    ["review", "0", "0", "1", ""],
    ["types", "0", "0", "1", ""],
  ]);
});

test("the heatmap zooms from group to unit to file and counts occurrences by file", async () => {
  const bundle = await sample("go");
  const document = render(bundle);
  const zoom = document.querySelector("#heat-zoom");
  const tiles = () => [...document.querySelectorAll("#file-tiles a title")].map((title) => title.textContent);
  assert.equal(tiles().length, bundle.units.length);
  zoom.value = "group";
  zoom.dispatchEvent(new document.defaultView.Event("change"));
  assert.deepEqual(tiles().map((tile) => tile.split(" · ")[0]).sort(), ["cmd", "internal"]);
  zoom.value = "file";
  zoom.dispatchEvent(new document.defaultView.Event("change"));
  const files = tiles();
  assert.equal(files.length, bundle.units.flatMap((unit) => unit.files).length);
  assert.ok(files.some((tile) => tile.startsWith("internal/domain/order.go") && tile.endsWith("1 reported occurrences")));
  assert.match(text(document.querySelector("#heat-key")), /Area shows files by lines/);
});

test("a manual section becomes the truss's built-in example", async () => {
  const bundle = await sample("go");
  const manual = '<html><body><section id="go.architecture.layered-imports"><h2>t</h2><p>Worked example</p></section></body></html>';
  const document = render(bundle, manual);
  assert.equal(row(document, "go.architecture.layered-imports").querySelector(".example").hidden, false);
  assert.equal(row(document, "go.review.design-intent").querySelector(".example").hidden, true);
});

test("the Go render holds no Rust terms and the Rust render no Go terms from the page itself", async () => {
  const go = pageWords(await sample("go"));
  const rust = pageWords(await sample("rust"));
  assert.match(go, /Packages and imports/);
  assert.match(rust, /Modules and uses/);
  assert.doesNotMatch(go, /module|crate|\buses\b/i);
  assert.doesNotMatch(rust, /package|\bGo\b|import/i, rust.match(/.{30}(package|\bGo\b|import).{30}/i)?.[0]);
});

// overlay builds a kept run's profile over the Go sample's families.
const overlay = (label, families, lines = 260) => ({
  label,
  profile: {
    schema: "overtruss/map-profile/v1", language: "go", project: "example.test/shop", registry: "truss/registry.yml",
    lines, families: families.map(([family, measured, clean, findings]) => ({ family, trusses: measured, measured, clean, findings })),
    trusses: [{ code: "go.architecture.layered-imports", family: "architecture", mode: "block", status: "violation", total: 3 }],
  },
});

test("other runs are drawn over this one, with one chosen as the baseline", async () => {
  const bundle = await sample("go");
  bundle.run = { committed: "2026-12-02T10:00:00Z" };
  bundle.overlays = [
    overlay("previous: shop 1111111", [["architecture", 2, 0, 4], ["types", 1, 1, 0], ["review", 1, 0, 2]]),
    overlay("other repo", [["architecture", 3, 3, 0], ["types", 1, 0, 5]], 1000),
  ];
  const document = render(bundle);
  assert.match(text(document.querySelector("#run-meta")), /Committed 2026-12-02/);
  const polygons = () => [...document.querySelectorAll("#family-radar polygon")].map((p) => [p.getAttribute("class"), p.dataset.run]);
  assert.deepEqual(polygons(), [
    ["overlay", "other repo"],
    ["overlay baseline", "previous: shop 1111111"],
    ["current", "This run"],
  ]);
  const compare = () => [...document.querySelectorAll("#family-compare tbody tr")].map((tr) => [...tr.cells].map((cell) => cell.textContent));
  assert.equal(document.querySelector("#family-change").hidden, false);
  assert.deepEqual(compare(), [
    ["architecture", "1 of 2 clean", "0 of 2 clean", "1 more clean"],
    ["review", "—", "0 of 1 clean", "—"],
    ["types", "—", "1 of 1 clean", "—"],
  ]);
  assert.equal(text(document.querySelector("#baseline-comparison")), "Against previous: shop 1111111: 1 comparable checks · 1 changed counts");
  assert.equal(text(document.querySelector("#baseline-changes")), "go.architecture.layered-imports · -2");

  const metric = document.querySelector("#family-metric");
  metric.value = "density";
  metric.dispatchEvent(new document.defaultView.Event("change"));
  assert.match(text(document.querySelector("#family-caption")), /findings per 1,000 lines/);
  assert.deepEqual(compare()[0], ["architecture", "3.8 per 1,000 lines", "15.4 per 1,000 lines", "11.5 fewer per 1,000 lines"]);

  const other = document.querySelector('#run-legend input[value="2"]');
  other.checked = true;
  other.dispatchEvent(new document.defaultView.Event("change"));
  assert.deepEqual(polygons()[1], ["overlay baseline", "other repo"]);
  assert.deepEqual(compare()[0], ["architecture", "3.8 per 1,000 lines", "0.0 per 1,000 lines", "3.8 more per 1,000 lines"]);
});

test("a run without overlays hides the comparison", async () => {
  const document = render(await sample("rust"));
  assert.equal(document.querySelector("#run-legend").hidden, true);
  assert.equal(document.querySelector("#family-change").hidden, true);
  assert.equal(document.querySelector("#baseline-comparison").hidden, true);
});

test("a run limited to one family says so", async () => {
  const bundle = await sample("go");
  bundle.catalog = bundle.catalog.filter((truss) => truss.family === "architecture");
  const kept = new Set(bundle.catalog.map((truss) => truss.code));
  bundle.result.outcomes = bundle.result.outcomes.filter((outcome) => kept.has(outcome.truss_code));
  delete bundle.previews;
  bundle.run = { family: "architecture" };
  assert.match(text(render(bundle).querySelector("#run-meta")), /Family architecture only/);
});

test("the heatmap counts only the findings shown, and a truss opens it that way", async () => {
  const bundle = await sample("go");
  bundle.units[0].files.push({ path: "cmd/shop/extra.go", lines: 10 });
  bundle.occurrences.push({ truss_code: "go.architecture.declared-import-edges", path: "cmd/shop/extra.go", text: "x" });
  const clean = render(bundle);
  clean.querySelector("#heat-zoom").value = "file";
  clean.querySelector("#heat-zoom").dispatchEvent(new clean.defaultView.Event("change"));
  assert.ok(![...clean.querySelectorAll("#file-tiles a title")].some((title) => title.textContent.startsWith("cmd/shop/extra.go") && !title.textContent.includes(" 0 reported")),
    "a clean truss's occurrences are never counted");
  const edges = bundle.result.outcomes.find((outcome) => outcome.truss_code === "go.architecture.declared-import-edges");
  Object.assign(edges, { status: "violation", new_count: 1 });
  const document = render(bundle);
  const zoom = document.querySelector("#heat-zoom");
  zoom.value = "file";
  zoom.dispatchEvent(new document.defaultView.Event("change"));
  const counted = () => [...document.querySelectorAll("#file-tiles a title")].map((title) => title.textContent)
    .filter((tile) => !tile.includes(" 0 reported")).map((tile) => tile.split(" · ")[0]);
  assert.deepEqual(counted(), ["cmd/shop/extra.go", "internal/domain/order.go"]);
  const options = [...document.querySelectorAll("#heat-findings option")].map((option) => option.value);
  assert.deepEqual(options, ["", "family:architecture", "truss:go.architecture.layered-imports", "truss:go.architecture.declared-import-edges"]);

  const select = document.querySelector("#heat-findings");
  select.value = "truss:go.architecture.declared-import-edges";
  select.dispatchEvent(new document.defaultView.Event("change"));
  assert.deepEqual(counted(), ["cmd/shop/extra.go"]);

  row(document, "go.architecture.layered-imports").querySelector(".show-heat").click();
  assert.equal(select.value, "truss:go.architecture.layered-imports");
  assert.equal(document.defaultView.location.hash, "#heatmap");
  assert.deepEqual(counted(), ["internal/domain/order.go"]);
  assert.match(text(document.querySelector("#heat-key")), /per line of go.architecture.layered-imports/);
});

test("a density change too small to show as a rate is told in findings", async () => {
  const bundle = await sample("go");
  bundle.totals.lines = 1000000;
  bundle.overlays = [overlay("previous", [["architecture", 2, 1, 3]], 1000000)];
  const document = render(bundle);
  const metric = document.querySelector("#family-metric");
  metric.value = "density";
  metric.dispatchEvent(new document.defaultView.Event("change"));
  const first = [...document.querySelector("#family-compare tbody tr").cells].map((cell) => cell.textContent);
  assert.deepEqual(first, ["architecture", "0.0 per 1,000 lines", "0.0 per 1,000 lines", "2 fewer findings, under 0.1 per 1,000 lines"]);
});

test("families of different sizes compare by clean share", async () => {
  const bundle = await sample("go");
  bundle.overlays = [overlay("rust workspace", [["architecture", 4, 4, 0]])];
  const document = render(bundle);
  const first = [...document.querySelector("#family-compare tbody tr").cells].map((cell) => cell.textContent);
  assert.deepEqual(first, ["architecture", "1 of 2 clean", "4 of 4 clean", "50 points less clean"]);
});
