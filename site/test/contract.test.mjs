import { readFile } from "node:fs/promises";
import assert from "node:assert/strict";
import test from "node:test";
import { violations } from "./contract.mjs";

const sample = async (language) =>
  JSON.parse(
    await readFile(
      new URL(`../../truss/schema/testdata/map-v1.${language}.json`, import.meta.url),
      "utf8",
    ),
  );

for (const language of ["go", "rust"]) {
  test(`the ${language} sample bundle conforms to overtruss/map/v1`, async () => {
    assert.deepEqual(violations(await sample(language)), []);
  });
}

test("a field outside the contract is refused", async () => {
  const bundle = await sample("rust");
  bundle.units[0].crate = "shop";
  assert.deepEqual(violations(bundle), ["/units/0 must NOT have additional properties"]);
});

test("a join the pages rely on is refused when it dangles", async () => {
  const bundle = await sample("go");
  bundle.units[0].depends_on = ["internal/missing"];
  bundle.result.outcomes[0].sites[0].label = "internal/domain/order.go";
  bundle.occurrences[0].truss_code = "go.architecture.unknown-rule";
  bundle.catalog[2].code = "rust.review.design-intent";
  assert.deepEqual(violations(bundle), [
    "rust.review.design-intent is not a go code",
    "cmd/shop depends on unknown unit internal/missing",
    "go.architecture.layered-imports site internal/domain/order.go is not a unit id",
    "occurrence of go.architecture.unknown-rule is not in the catalog",
  ]);
});

test("a preview must name a catalog code and appear once", async () => {
  const bundle = await sample("go");
  const [preview] = bundle.previews;
  bundle.previews = [preview, preview, { ...preview, truss_code: "go.architecture.unknown-rule" }];
  assert.deepEqual(violations(bundle), [
    `previews repeat ${preview.truss_code}`,
    "preview of go.architecture.unknown-rule is not in the catalog",
  ]);
});

test("a preview with a field outside the contract is refused", async () => {
  const bundle = await sample("go");
  bundle.previews[0].lines = "one";
  bundle.previews[0].extra = true;
  assert.equal(violations(bundle).length, 2);
});

// A kept run's profile, as `overtruss map` lays it over a later run.
const profile = (language) => ({
  schema: "overtruss/map-profile/v1",
  language,
  project: "shop",
  registry: "truss/registry.yml",
  head: "0123456789abcdef",
  committed: "2026-12-01T10:00:00Z",
  lines: 137,
  families: [{ family: "architecture", trusses: 2, measured: 2, clean: 1, findings: 1 }],
  trusses: [{ code: `${language}.architecture.layered-imports`, family: "architecture", mode: "block", status: "violation", total: 1 }],
});

test("a run limited to a family, with overlays from any language, conforms", async () => {
  const bundle = await sample("rust");
  bundle.catalog = bundle.catalog.filter((truss) => truss.family === "architecture");
  const kept = new Set(bundle.catalog.map((truss) => truss.code));
  bundle.result.outcomes = bundle.result.outcomes.filter((outcome) => kept.has(outcome.truss_code));
  bundle.occurrences = bundle.occurrences.filter((item) => kept.has(item.truss_code));
  bundle.run = { family: "architecture", committed: "2026-12-02T10:00:00Z" };
  bundle.overlays = [{ label: "previous", profile: profile("rust") }, { label: "go service", profile: profile("go") }];
  assert.deepEqual(violations(bundle), []);
});

test("a profile outside its contract and a catalog outside the run's family are refused", async () => {
  const bundle = await sample("rust");
  bundle.run = { family: "architecture" };
  bundle.overlays = [{ label: "previous", profile: { ...profile("rust"), ratio: 0.5 } }];
  assert.deepEqual(violations(bundle), ["/overlays/0/profile must NOT have additional properties"]);
  bundle.overlays = [];
  assert.deepEqual(violations(bundle), ["rust.workspace.path-dependencies-are-members is outside the run's family architecture"]);
});
