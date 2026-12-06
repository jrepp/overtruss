---
id: rfc-005
project_id: overtruss
doc_uuid: d6e4c9ac-b608-4647-bdb4-fe476343f746
title: Share type evidence and external checks across JVM and web audits
status: Draft
author: OverTruss contributors
created: 2026-12-06T22:00:00Z
tags: [architecture, audit, java, kotlin, typescript]
---

# Decision proposed

Give each language a native project loader and group checks by the evidence they consume. Give the user one audit command and one report. For the first typed workers, use javac attribution, Kotlin's K2 Analysis API, and the TypeScript compiler API appropriate to the project's compiler generation. For the first external workers, ingest existing Error Prone and ESLint results. Both already have meaningful rule IDs, configured scope and repository-specific exceptions.

## What exists

The Go planner groups selected trusses by worker kind. Its scanner, type checker and linter each serve several rules. Linter claims assign findings to a truss, and the gate evaluates the result separately. Rust gathers Cargo metadata and optional resolved workspace facts once, then runs the applicable catalog entries against those facts. A rule without an applicable declaration is excluded with a reason. Failure to gather required evidence produces an incomplete audit. These are the implementation templates. [Go planner](../../internal/engine/check.go), [Go lint claims](../../internal/engine/claims.go), [Go type loading](../../go/typed/load.go), [Rust audit](../../rust/src/main.rs), [Rust workspace facts](../../rust/src/facts.rs)

The JVM and web frontends currently check explicit imports from syntax. Their audits emit `truss-result/v1`. The combined report retains the separate producers, scopes and results. The workers and integrations below are proposals. Their outputs still need acceptance cases before they can become enforceable trusses. [Current commands](../../docs/java-and-typescript.md), [result contract](../../truss/schema/truss-result-v1.schema.json), [RFC-003](rfc-003-map-data-contract.md)

# Which API owns type resolution?

| Language | Primary API and inputs | First question to prove |
| --- | --- | --- |
| Java | Use `JavacTask.analyze()` once per compilation. Traverse with `Trees.getElement` and `getTypeMirror`. Load the actual JDK release, classpath, module path and generated source directories for each production or test source set. Gradle's tooling model and Maven's resolved project supply build inputs. Eclipse JDT with binding resolution is an alternative for Eclipse-native projects. | Which overload and declaring type did a call resolve to, including an inherited member from another module? [javac](https://docs.oracle.com/en/java/javase/25/docs/api/jdk.compiler/com/sun/source/util/JavacTask.html), [JDT](https://help.eclipse.org/latest/topic/org.eclipse.jdt.doc.isv/reference/api/org/eclipse/jdt/core/dom/ASTParser.html), [Gradle](https://docs.gradle.org/current/userguide/tooling_api.html), [Maven Resolver](https://maven.apache.org/resolver/) |
| Kotlin | Use PSI for syntax and Analysis API Standalone with K2 for semantic queries. Build the module graph with source roots, language settings, stdlib, Java sources, dependencies and friend modules. Read symbols, expression types and resolved calls inside the analysis session. Export stable ownership and location facts before leaving it. Pin compiler and Analysis API artifacts as a tested pair. | Does an aliased call to a Java overload resolve to the same owner as the Java caller? Also test extension functions, nullable receivers, scripts and missing generated declarations. [Analysis API](https://analysis-api.kotlinlang.org/), [KaSession](https://kotlin.github.io/analysis-api/api/analysis-api/org.jetbrains.kotlin.analysis.api/), [API evolution](https://github.com/JetBrains/kotlin/blob/master/analysis/docs/contribution-guide/api-evolution.md) |
| TypeScript and JavaScript | For the pinned TS 6 frontend, parse the actual tsconfig and its references. Reuse a `Program` and `TypeChecker` per configured project. When a rule runs inside ESLint, reuse the parser service's program and node maps. Honor module resolution, package exports, JSX, `allowJs` and `checkJs`. Classify JS outside a typed project as syntax-only. | Resolve a path-mapped, renamed re-export to its declaration across a project reference. Exercise both TS and JS callers. [Compiler API](https://github.com/microsoft/TypeScript/wiki/Using-the-Compiler-API), [typed ESLint](https://typescript-eslint.io/blog/project-service/), [custom typed rules](https://typescript-eslint.io/developers/custom-rules/) |

TypeScript needs an explicit compatibility boundary. The 7.0 release moved the compiler to Go. The 7.1 release candidate adds synchronous and asynchronous client APIs. Keep the compiler-specific operations behind a small adapter and run a parity fixture before supporting a second generation. A repo's `tsc --build` can supply diagnostics even when OverTruss lacks a compatible custom symbol adapter. ts-morph is a convenience wrapper around the TypeScript API and would add another version boundary. [TypeScript 7.0](https://devblogs.microsoft.com/typescript/announcing-typescript-7-0/), [7.1 RC API](https://devblogs.microsoft.com/typescript/announcing-typescript-7-1-rc/), [ts-morph](https://ts-morph.com/)

## Evidence from local probes

With a pair of Java overloads, javac attribution resolved the integer call to `pick(int)` and reported expression type `int`. TS 6 resolved a renamed import back to its exported function and inferred a numeric return type. K2 compilation diagnosed a function declared to return `Int` whose body returned a string. The Kotlin probe exercised compiler diagnostics. A standalone Analysis API project model with mixed Java and Kotlin symbol resolution still needs a prototype.

# Candidate checks for a single run

Each row describes a unit of execution. A project's existing configuration determines which rules ran. The linked rule catalogs are the inventory of individual upstream checks; copying those catalogs into OverTruss would lose version and configuration information.

| Evidence and candidate tools | Checks to bring into the report | Integration decision |
| --- | --- | --- |
| Java compilation, Error Prone, NullAway, Checker Framework | Compiler errors and warnings, incorrect equality, invalid API use, ignored results, null contracts, resource obligations and optional/index checks. | Capture diagnostic codes and spans during the project's normal compilation. Start with enabled Error Prone patterns. Add NullAway for annotated code or chosen Checker Framework processors when the project enables them. Record JDK, plugin versions, annotation scope and disabled checks. [Error Prone catalog](https://errorprone.info/bugpatterns), [NullAway compatibility](https://github.com/uber/NullAway/wiki/Compatibility), [Checker Framework manual](https://checkerframework.org/manual/) |
| Kotlin compiler, detekt, ktlint, Android Lint | Compiler diagnostics, coroutine misuse, complexity, exceptions, formatting, Android API compatibility, resource and lifecycle checks. | Import compiler diagnostics by compilation, detekt results by rule ID, and formatting separately. Typed detekt requires a compatible toolchain and classpath. Android Lint applies to Android variants. [detekt resolution](https://detekt.dev/docs/gettingstarted/type-resolution/), [Kotlin tooling](https://kotlinlang.org/docs/jvm-code-analysis.html), [Android Lint](https://developer.android.com/studio/write/lint) |
| JVM class files, SpotBugs, FindSecBugs and ArchUnit | Bug patterns, concurrency mistakes, security-sensitive API flows, layer violations and cycles across compiled Java/Kotlin classes. | Consume built classes and auxiliary classpaths once per variant. Map bytecode locations back to source when debug information permits. Aggregate the security plugin with its host scan. Preserve existing ArchUnit test identities. [SpotBugs execution](https://spotbugs.readthedocs.io/en/stable/running.html), [FindSecBugs](https://find-sec-bugs.github.io/), [ArchUnit](https://www.archunit.org/userguide/html/000_Index.html) |
| Java source, PMD/CPD and Checkstyle | Maintainability, complexity, duplication, API conventions and configured style. | Import the configured reports. Assign each enforced rule one owner when a compiler or linter also detects it. Compare source level and classpath on rules requiring resolution. [PMD Java catalog](https://docs.pmd-code.org/latest/pmd_rules_java.html), [Checkstyle catalog](https://checkstyle.org/checks.html) |
| TypeScript compiler, ESLint and plugins | Compiler diagnostics, unsafe assignments, unhandled promises, incorrect async callbacks, import restrictions, hooks and JSX accessibility. | Read structured results from the project-installed ESLint instance, once per config. Preserve rule ID, severity, file, suppression and fatal parser diagnostics. Collect compiler diagnostics once per references graph. Check JS project membership before marking a typed rule clean. [ESLint API](https://eslint.org/docs/latest/integrate/nodejs-api), [TS rules](https://typescript-eslint.io/rules/), [React hooks](https://react.dev/reference/eslint-plugin-react-hooks), [JSX accessibility](https://github.com/jsx-eslint/eslint-plugin-jsx-a11y) |
| JS/TS alternatives and graph tools | Biome or Oxlint for configured lint rules, SonarJS for additional bug patterns, dependency-cruiser for boundaries and cycles, Knip for unused exports, files and dependencies. | Prefer the tool already present in the workspace. Confirm resolver parity on aliases, package exports and entry points before promoting graph findings. Framework-generated entry points matter for reachability. [Biome](https://biomejs.dev/linter/), [Oxlint](https://oxc.rs/docs/guide/usage/linter.html), [SonarJS](https://github.com/SonarSource/SonarJS/tree/master/packages/analysis/src/jsts/rules), [dependency-cruiser](https://github.com/sverweij/dependency-cruiser), [Knip](https://knip.dev/) |
| Security queries, Semgrep and CodeQL | Selected source patterns and dataflow findings across JVM and JS/TS. | Run as optional workers or ingest CI-produced SARIF. Record rule pack, engine edition, build coverage and scan completion. Kotlin requires a build for CodeQL extraction. Java's no-build mode does not cover Kotlin. Confirm licensing and availability on the target repository before scheduling either service. [Semgrep language support](https://semgrep.dev/docs/supported-languages), [CodeQL build modes and eligibility](https://docs.github.com/en/code-security/how-tos/find-and-fix-code-vulnerabilities/manage-your-configuration/codeql-for-compiled-languages) |
| Dependency, license and secret inventory | Known vulnerabilities in resolved dependencies, license-policy exceptions, and detected secrets. | Choose OSV-Scanner, npm audit or OWASP Dependency-Check according to available lockfiles and resolved JVM dependencies. Capture package version, advisory ID, database timestamp and resolution failures. Evaluate ORT for license inventory. For Gitleaks retain the rule and redacted location only. Run each repository-wide worker once across languages. [OSV supported inputs](https://google.github.io/osv-scanner/supported-languages-and-lockfiles/), [npm audit](https://docs.npmjs.com/cli/v11/commands/npm-audit), [Dependency-Check](https://owasp.org/www-project-dependency-check/), [ORT](https://github.com/oss-review-toolkit/ort), [Gitleaks](https://github.com/gitleaks/gitleaks) |
| Existing test and coverage reports | Test failures and coverage gaps by module or package. | Consume JaCoCo/Kover XML and JS coverage from the existing test job. Require matching source revisions and flag uncovered modules explicitly. Separate missing reports from measured zero coverage. [JaCoCo](https://www.jacoco.org/jacoco/trunk/doc/), [Kover](https://kotlinlang.org/docs/jvm-code-analysis.html), [Vitest coverage](https://vitest.dev/guide/coverage.html) |

# Execution and review

Two existing configurations illustrate the migration order. A JVM build can
enable different Error Prone rules for each subproject. Record the effective
rules per compile task before granting a project-wide pass. A web workspace
can enforce a restricted import everywhere except one adapter and run its own
design-system checks. Reuse the existing ESLint policy first. Keep custom
design checks under their own rule identities, with their own fixtures.

For example, an ESLint result with a restricted-import rule ID and an original
import location is a candidate for the project's import-boundary truss. An
ESLint fatal parsing diagnostic has no such rule ID. It is evidence of a gap
for that file and must survive alongside findings from the rest of the run.
For Error Prone, preserve the bracketed bug-pattern identifier attached to the
compiler diagnostic. A truncated compilation log or a compiler invocation
that never reached analysis cannot establish a pass for the remaining files.
[ESLint results](https://eslint.org/docs/latest/integrate/nodejs-api), [Error Prone diagnostic example](https://errorprone.info/docs/patching)

1. Discover build units and the tools configured for each. Select trusses by point and mode. Record source roots, project references, targets and variants. Let ordinary syntax checks run when type resolution is unavailable.
2. Group selected checks by worker, compilation, config and toolchain. Load syntax once, load typed evidence once per compatible project, schedule bytecode rules after compilation, and reuse supplied test or security reports. Bound parallel workers and time each group. Cache invalidation follows [RFC-001](rfc-001-incremental-analysis-cache.md).
3. Map each claimed upstream rule to one stable truss code. Retain upstream identity and severity. Define whether a finding counts an import, diagnostic site, dependency pair or advisory/package pair. Normalize paths against the producer's root. Two tools reporting on the same line alone is insufficient evidence of a duplicate.
4. Preserve audit and gate semantics. Findings are expected in an inventory. An enabled worker that failed, timed out, or missed required classpath inputs yields `not_run` with a reason. An inapplicable Android variant or absent language is excluded. A successful empty SARIF file only establishes a pass when the run completed and the rule was enabled. A gate may apply block or ratchet policy after it has compatible evidence.
5. Start new mappings in observe mode. Require a passing and failing fixture, a partial-input fixture and a test comparing the native tool with the imported evidence. Record measured scope and runtime on a real workspace. Promote the specific rule in a reviewable registry diff once the measured unit and false positives are understood.

# Implementation sequence

| Increment | Acceptance evidence |
| --- | --- |
| Import Error Prone and ESLint results | One configured invocation feeds multiple trusses. Positive, negative, disabled-rule, suppressed and incomplete-parser cases map correctly. Existing repository exceptions survive. |
| Add native typed workers | Java overloads, Kotlin aliases and Java interop, and TS aliases/project references resolve to expected owners. Removing a required dependency marks only the affected checks incomplete. Two rules over a compilation incur one typed load. |
| Add build and security workers | A mixed JVM build supplies both language outputs to bytecode checks. A failed extractor, unsupported lockfile, stale output or unavailable advisory database cannot produce a clean result. Verify SARIF/tool-native output against rule identity and counts. |
| Reach Go/Rust engine parity | Registry-driven selection, structured sites, worker timing, cache fingerprints, stable baseline keys and reviewed growth all have acceptance cases. A combined report retains the evidence behind every gate verdict. |

The first integrations should answer two questions in review: which new dependency or behavior does the change permit, and which analyzer can demonstrate that it occurred? Listing thousands of upstream diagnostics as independently enforced policies would obscure both decisions.
