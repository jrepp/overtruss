import { readFile } from "node:fs/promises";
import assert from "node:assert/strict";
import test from "node:test";
import Ajv from "ajv/dist/2020.js";
import { violations } from "./contract.mjs";

test("the shared policy catalog conforms to its published format", async () => {
  const load = async (path) => JSON.parse(await readFile(new URL(path, import.meta.url), "utf8"));
  const validate = new Ajv().compile(await load("../../truss/schema/shared-policies-v1.schema.json"));
  assert.ok(validate(await load("../../truss/shared-policies.json")), JSON.stringify(validate.errors));
});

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
