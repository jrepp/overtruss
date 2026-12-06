# Java, Kotlin and TypeScript import checks

These experimental frontends run from an OverTruss checkout. Each supports
`list` and `check`. A clean check exits 0, findings exit 1, and an input or
parse error exits 2. Each finding names the source file, line and truss code.

## Java

Use a JDK 17 or newer that understands the project's Java syntax.

```sh
java java/OverTruss.java list
java java/OverTruss.java check java.hygiene.internal-jdk-imports /path/to/src/main/java
```

The checker parses Java import declarations without resolving a classpath.
It reports one finding for each ordinary or static import of `sun.misc.Unsafe`,
its members, or anything inside `jdk.internal`. It does not infer uses from
`sun.misc.*`, fully qualified expressions or reflection.
Choose a source directory to control whether tests and examples are included.
The walker skips symlinks and directories named `.git`, `.gradle`, `.idea`,
`build`, `out`, `target`, or `node_modules`.

### Java audit policies

Run `just jvm-tools`, then `java/overtruss-jvm audit --json PROJECT` for the
Java and Kotlin inventory. Use `java/overtruss-jvm check CODE PROJECT` to
enforce a single policy. The source-launchable `OverTruss.java` command above
covers the internal JDK import rule.

The JVM frontend parses the Java sources once for these syntax checks.
Each row names the unit a reviewer will see in the finding count.

| Java rule (prefix each with `java.`) | One finding counts |
| --- | --- |
| `architecture.forbidden-imports` | One explicit import from a forbidden package by the configured source package or a subpackage. Static and wildcard imports count. Fully qualified uses in method bodies are outside its scope. |
| `architecture.file-size-limit` | One source file over the physical line limit, including comments and blank lines. Default 1000. |
| `complexity.parameter-limit` | One method or constructor declaring more parameters than the limit. Default 7. |
| `errors.empty-catch` | One catch block containing zero statements. A comment alone leaves the block empty. |
| `state.mutable-static-fields` | One explicitly static, reassignable field. Final references to mutable objects are outside its scope. |
| `concurrency.string-literal-lock` | One synchronized block whose monitor expression is a string literal, including a parenthesized literal. |
| `hygiene.internal-jdk-imports` | One explicit import of a restricted JDK name. |
| `types.javac-generic-warnings` | One raw type or unchecked diagnostic from javac attribution for the configured compilation. Compiler errors leave this check incomplete. |

Place optional settings in `overtruss-java.properties` at the audit root.
Both limits accept positive integers. Values exactly at the limit pass.

```properties
file_lines=450
max-parameters=5
forbid-imports.example.ui=example.storage.internal,example.transport.internal
javac.sources=src/main/java
javac.classpath=build/classes/kotlin/main,lib/api.jar
```

Each `forbid-imports.` key names one source package. Its value lists forbidden
target packages. Both match whole package segments. The audit excludes this
rule until a boundary is declared.

`javac.sources` opts one source subtree into compiler lint. Supply its
classpath as a comma-separated list of existing directories or jars. A
JDK-only compilation can omit the classpath. The worker uses the running JDK,
disables annotation processing, and writes no classes. Use it on a compilation
whose dependencies and generated types are available locally. Separate release
targets, Gradle variants and Error Prone configuration need build-aware workers.
The JSON outcome records the compilation subtree. The syntax checks cover the
entire audit root even when compiler attribution fails.

## TypeScript and JavaScript

Use Node 24 or newer. Install the parser once in the OverTruss checkout.

```sh
npm --prefix typescript ci
node typescript/cli.mjs list
node typescript/cli.mjs check typescript.architecture.restricted-named-imports /path/to/project /path/to/import-policy.json
```

For example, this policy reserves access to a storage API for its adapter:

```json
{
  "files": ["src/**/*.{ts,tsx,js,jsx}"],
  "except": ["src/storage/adapter.ts"],
  "module": "storage-driver",
  "name": "open",
  "reason": "Use the storage adapter so callers share its lifecycle."
}
```

Patterns are relative to the supplied project root. The parser checks top-level
static ES imports and re-exports in TS, TSX, JS, JSX, MTS, CTS, MJS and CJS
files. It compares the literal module specifier and the upstream export name,
including aliases and type-only declarations. Namespace access and re-exports
that expose the restricted name also count. Each declaration produces at most
one finding. Dynamic imports, CommonJS `require`, and module resolution are
outside this check. The walker skips symlinks and directories named `.git`,
`node_modules`, `dist`, `build`, `coverage`, or `.next`.

### Audit existing ESLint rules

An audit can read the project's ESLint 10 configuration. List the same files,
directories or globs as the project's lint command. Map each rule you want
in the report to a distinct truss code.

```json
{
  "files": ["src", "tests"],
  "eslint": {
    "no-debugger": "javascript.hygiene.debugger",
    "@typescript-eslint/no-floating-promises": "typescript.async.floating-promises"
  }
}
```

```sh
node typescript/cli.mjs audit --json /path/to/project eslint-policy.json > web.json
```

The worker runs the project's installed ESLint once with fixes and cache
disabled. The project supplies plugins, type information, ignores and file
overrides. Each reported warning or error for a mapped rule counts as one
finding. Inline suppressions appear in the rule detail. A rule switched off
across the selected files appears under exclusions. A mapping with no matching
configuration yields `not_run`, as does a parser failure in a file where the
rule applies. Findings from successfully parsed files remain visible.

## Kotlin and mixed JVM source trees

Run `just import-tools` in the checkout to build the JVM frontend with Maven
and install the TypeScript parser. The JVM frontend uses the Kotlin compiler's
syntax tree for `.kt` and `.kts` files. Aliases and wildcard imports are
checked against the original imported name. No project classpath is required.

```sh
java/overtruss-jvm list
java/overtruss-jvm check kotlin.hygiene.internal-jdk-imports /path/to/src
java/overtruss-jvm audit --json /path/to/project > jvm.json
```

A mixed JVM audit records a separate outcome for each language. An absent
language appears under exclusions. A syntax error marks that language's
outcome `not_run` and diagnostics include the affected file. Findings from
the other language are retained.

## One report across languages

After `just import-tools`, run a mixed project's JVM and TypeScript checks
together. Add `--json` for the machine-readable combined report.

```sh
just audit-imports /path/to/project /path/to/import-policy.json
```

When the inputs come from different CI jobs or roots, save each producer's
`truss-result/v1` audit and pass them to one report command:

```sh
node typescript/cli.mjs audit --json /path/to/web import-policy.json > web.json
go run ./cmd/overtruss report jvm.json web.json
go run ./cmd/overtruss report --json jvm.json web.json > report.json
```

Go and Rust `audit --json` artifacts can be added to the same command. The
`overtruss/audit-report/v1` JSON lists each input filename and its original
audit, including its producer, scope, revision when supplied, findings and
exclusions. File paths in each audit are relative to its own source root.
The report exits 0 for a completed inventory including findings, 1 when an
input contains a `not_run` outcome or no outcomes, and 2 for unreadable or
invalid input.
