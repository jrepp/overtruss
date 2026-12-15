# Native Node.js checker

`overtruss-node` checks the structure of a Node.js project: its JavaScript
and TypeScript modules (`.js`, `.mjs`, `.cjs`, `.jsx`, `.ts`, `.mts`, `.cts`,
`.tsx`). It is one static binary. It parses with the same pinned oxc crates as
`overtruss-web`, needs no Node, npm or `node_modules`, and runs no project
code.

```sh
cargo install --git https://github.com/jrepp/overtruss --locked overtruss-node
overtruss-node list
overtruss-node audit .
overtruss-node check --all .
overtruss-node check javascript.architecture.acyclic-modules .
overtruss-node map --data .overtruss/map.json .
```

Exit 0 is clean, 1 is findings, and 2 is invalid input: a bad config or
baseline, a source that does not parse, or a truss whose declaration is
missing. `audit --json` prints the `truss-result/v1` artifact the other
producers emit, so `overtruss report` combines it with them.

## The checks

| Truss code | One finding counts |
| --- | --- |
| `javascript.architecture.acyclic-modules` | One group of production modules that import each other in a cycle, shown as its shortest cycle. Static imports, re-exports and `require()` with a literal are edges; `import type`, `export type` and `import()` are not. Test files are left out. |
| `javascript.architecture.file-size-limit` | One file over `file-lines` physical lines (default 1000). |
| `javascript.architecture.layered-imports` | One import from a file under a `forbid-imports` source prefix to a target listed for it. |
| `javascript.complexity.parameter-limit` | One function, method or arrow declaring more than `max-parameters` parameters (default 7). A destructured or rest parameter counts once. TypeScript signatures are not functions. |
| `javascript.errors.empty-catch` | One `catch` block with no statement. A comment alone leaves it empty unless `catch-comment-explains` is set. |
| `javascript.configuration.read-at-entrypoints` | One `process.env`, `globalThis.process.env`, `import.meta.env`, or `import { env } from 'node:process'` read in a file outside the declared `entrypoints`. Test files are left out. |

The codes use the `javascript` language of the shared catalog; TypeScript
sources are read by the same rules. Module resolution covers relative specifiers
(Node/TypeScript bundler rules, including `.js` → `.ts`), `tsconfig.json` /
`jsconfig.json` `compilerOptions.paths` and `baseUrl`, and internal workspace
packages declared in `package.json` `workspaces` or `pnpm-workspace.yaml`.
External package specifiers resolve to nothing; `layered-imports` matches them
by name, so `react` covers `react/jsx-runtime` but not `react-dom`, and
`node:fs` covers `fs`. Set `"forbid-type-imports": true` to also enforce
`forbid-imports` on `import type` / `export type`.

The walker skips `.git`, `node_modules`, `dist`, `build`, `coverage`,
`.next`, `.overtruss`, `vendor`, `target` and `.d.ts` files. A test file is a
`.test.` or `.spec.` file, or one under `test`, `tests` or `__tests__`.

## Configuration

`overtruss-node.json` at the audit root is optional. Every key is optional:

```json
{
  "file-lines": 800,
  "max-parameters": 5,
  "catch-comment-explains": true,
  "entrypoints": ["bin", "src/server.js"],
  "forbid-imports": {
    "src/server": ["src/web", "react"],
    "src/web": ["node:fs", "src/server", "!src/server/shared"]
  },
  "exclude": ["fixtures", "public/vendor"]
}
```

`layered-imports` and `read-at-entrypoints` need a declaration: without
`forbid-imports` or `entrypoints` an audit lists them as not applicable, and
`check` exits 2. Paths are root-relative prefixes matched by whole segments;
a `forbid-imports` target may also name a module without its extension, and a
target prefixed with `!` (such as `"!src/shared"` or `"!node:fs/promises"`)
carves out an exception to a broader forbidden prefix or package.

All source-prefix entries matching the importer contribute their targets;
matching exceptions take precedence over their denials. Whole-segment matching
still applies: `!src/shared` does not permit `src/shared-secret`, and an exception
from a non-matching source entry does not apply. Targets are literal prefixes,
not glob patterns. Empty, doubly-negated, absolute and parent-traversing targets
are invalid configuration (exit 2), not clean audit results.

## Baselines

Every truss takes a shrink-only baseline, counted by the directory that owns
each finding: `overtruss-node baseline CODE ROOT` records the counts at
`truss/baselines/CODE.txt`, and `check` then fails only when a directory's
count rises. Recording a rise needs `--grow-reason TEXT`.

## Acceptance

`acceptance.yml` is the matrix in the `truss-acceptance/v1` schema: one case
per truss, with a negative root under `tests/fixtures/CODE/bad` that records
its exact output in `findings.txt` and a positive root under `clean`.
`cargo test --locked -p overtruss-node` replays it through the built binary.
