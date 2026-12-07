import { readFile, writeFile } from "node:fs/promises";
import { pathToFileURL } from "node:url";
import { isMap, isSeq, parseDocument } from "yaml";

const catalog = new URL("../../truss/shared-policies.yml", import.meta.url);
const compare = (a, b) => (a < b ? -1 : a > b ? 1 : 0);

// Keep the schema's fields in reading order. IDs in open-ended maps sort
// lexically, independent of the machine's locale.
const fields = new Map([
  ["", ["schema", "languages", "rules"]],
  ["rules.*", ["usage", "applies_to", "config", "implementations", "performance"]],
  ["rules.*.config.*", ["type", "minimum", "maximum", "default"]],
  ["rules.*.implementations.*", ["code", "scope"]],
  ["rules.*.performance", ["workload", "files", "max_seconds"]],
]);

function order(node, path) {
  if (isSeq(node) && (path === "languages" || path === "rules.*.applies_to")) {
    node.flow = false;
    node.items.sort((a, b) => compare(a.value, b.value));
  }
  if (!isMap(node)) return;
  node.flow = node.items.length === 0;
  const keys = fields.get(path);
  const rank = (key) => {
    const i = keys?.indexOf(key) ?? -1;
    return i < 0 ? Infinity : i;
  };
  node.items.sort(({ key: a }, { key: b }) =>
    rank(a.value) - rank(b.value) || compare(a.value, b.value));
  for (const { key, value } of node.items) {
    const segment = keys ? key.value : "*";
    order(value, path ? path + "." + segment : segment);
  }
}

export function formatCatalog(source) {
  const doc = parseDocument(source);
  if (doc.errors.length) throw doc.errors[0];
  order(doc.contents, "");
  return doc.toString({ lineWidth: 0 });
}

if (process.argv[1] && pathToFileURL(process.argv[1]).href === import.meta.url) {
  const source = await readFile(catalog, "utf8");
  const formatted = formatCatalog(source);
  if (source !== formatted) await writeFile(catalog, formatted);
}
