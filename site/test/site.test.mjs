import { readFile } from "node:fs/promises";
import assert from "node:assert/strict";
import test from "node:test";

const read = (path) => readFile(new URL(path, import.meta.url), "utf8");

test("published evidence and bootstrap match the binary inputs", async () => {
  for (const file of ["manual.html", "llms.txt"]) {
    assert.equal(await read("../dist/" + file), await read("../../truss/" + file));
  }
});

test("the project page links to a real worked example under the Pages base", async () => {
  const page = await read("../dist/index.html");
  const manual = await read("../dist/manual.html");
  const example = page.match(/href="\/overtruss\/manual\.html#([^"]+)"/);
  assert.ok(example);
  assert.ok(manual.includes('id="' + example[1] + '"'));
  assert.ok(page.includes('href="/overtruss/llms.txt"'));
});
