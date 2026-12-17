// The consumer-side contract for overtruss/map/v1: the JSON Schema plus the
// joins the pages rely on. Each language's CLI is held to the same check.
//
// Usage: node site/test/contract.mjs BUNDLE.json [...]
import { readFile } from "node:fs/promises";
import { pathToFileURL } from "node:url";
import Ajv from "ajv/dist/2020.js";

const schema = async (name) =>
  JSON.parse(await readFile(new URL("../../truss/schema/" + name, import.meta.url), "utf8"));

const ajv = new Ajv({ allErrors: true });
ajv.addSchema(await schema("truss-result-v1.schema.json"));
ajv.addSchema(await schema("map-profile-v1.schema.json"));
const shape = ajv.compile(await schema("map-v1.schema.json"));
export const resultShape = ajv.getSchema(
  "https://jrepp.github.io/overtruss/schema/truss-result-v1.schema.json",
);

const repeated = (values) => values.filter((value, at) => values.indexOf(value) !== at);

const ecosystemPrefixes = {
  css: ["css", "html"],
  java: ["java", "kotlin"],
  javascript: ["javascript", "typescript"],
};

// violations returns one sentence per broken rule; an empty list conforms.
export function violations(bundle) {
  if (!shape(bundle)) {
    return shape.errors.map((error) => `${error.instancePath || "/"} ${error.message}`);
  }
  const found = [];
  const codes = bundle.catalog.map((truss) => truss.code);
  const units = bundle.units.map((unit) => unit.id);
  const files = bundle.units.flatMap((unit) => unit.files.map((file) => file.path));
  const allowedLanguages = ecosystemPrefixes[bundle.language] ?? [bundle.language];
  for (const code of repeated(codes)) found.push(`catalog repeats ${code}`);
  for (const id of repeated(units)) found.push(`units repeat ${id}`);
  for (const path of repeated(files)) found.push(`file ${path} belongs to more than one unit`);
  for (const truss of bundle.catalog) {
    const [language, family] = truss.code.split(".");
    if (!allowedLanguages.includes(language)) {
      found.push(`${truss.code} is not a ${bundle.language} code`);
    }
    if (family !== truss.family) found.push(`${truss.code} is filed under family ${truss.family}`);
  }
  for (const unit of bundle.units) {
    for (const target of unit.depends_on) {
      if (!units.includes(target)) found.push(`${unit.id} depends on unknown unit ${target}`);
    }
    for (const file of unit.files) {
      for (const used of file.uses ?? []) {
        if (!unit.files.some((other) => other.path === used)) {
          found.push(`${file.path} uses ${used}, which is not in unit ${unit.id}`);
        }
      }
    }
  }
  const outcomes = bundle.result.outcomes.map((outcome) => outcome.truss_code);
  for (const code of repeated(outcomes)) found.push(`result repeats outcome ${code}`);
  for (const outcome of bundle.result.outcomes) {
    if (!codes.includes(outcome.truss_code)) {
      found.push(`outcome ${outcome.truss_code} is not in the catalog`);
    }
    for (const site of outcome.sites ?? []) {
      if (!units.includes(site.label)) {
        found.push(`${outcome.truss_code} site ${site.label} is not a unit id`);
      }
    }
  }
  for (const excluded of bundle.result.excluded ?? []) {
    if (!codes.includes(excluded.truss_code)) {
      found.push(`excluded ${excluded.truss_code} is not in the catalog`);
    }
  }
  for (const occurrence of bundle.occurrences) {
    if (!codes.includes(occurrence.truss_code)) {
      found.push(`occurrence of ${occurrence.truss_code} is not in the catalog`);
    }
  }
  const previews = (bundle.previews ?? []).map((preview) => preview.truss_code);
  for (const code of repeated(previews)) found.push(`previews repeat ${code}`);
  for (const code of previews) {
    if (!codes.includes(code)) found.push(`preview of ${code} is not in the catalog`);
  }
  const family = bundle.run?.family;
  for (const truss of family ? bundle.catalog : []) {
    if (truss.family !== family) found.push(`${truss.code} is outside the run's family ${family}`);
  }
  if (bundle.totals.files < files.length) {
    found.push(`totals count ${bundle.totals.files} files but units list ${files.length}`);
  }
  return found;
}

if (import.meta.url === pathToFileURL(process.argv[1] ?? "").href) {
  let failed = false;
  for (const path of process.argv.slice(2)) {
    for (const violation of violations(JSON.parse(await readFile(path, "utf8")))) {
      console.error(`${path}: ${violation}`);
      failed = true;
    }
  }
  process.exit(failed ? 1 : 0);
}
