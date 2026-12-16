---
title: Security review feedback for native checks and future evidence workers
author: OverTruss contributors
created: 2026-12-15T10:00:00Z
tags: [dependencies, investigation, memo, security]
id: memo-004
project_id: overtruss
doc_uuid: d37f9b86-dc5c-4c38-95b0-3686a1a173e7
---

# Overview

A downstream review provided useful security counterexamples for OverTruss.
This memo and its fixtures use synthetic examples and public upstream references;
they include no downstream repository URLs, credential values or internal
infrastructure settings.

The contribution fixes two false-negative shapes in an existing native check
and adds regression evidence across three existing trusses. The other controls
below are proposals, not registered rules or released capabilities. Reuse
[RFC-005's external-worker design](../rfcs/rfc-005-jvm-and-web-analysis.md)
for dependency/security evidence rather than embedding a second advisory database
or creating one truss per CVE.

# Native feedback implemented in this contribution

| Truss | Named regression | Expected negative / positive measurement |
| --- | --- | --- |
| `go.resources.http-client-timeouts` | `nonpositive-explicit-timeout` | 4 / 0 |
| `go.resources.http-client-timeouts` | `aliased-client` | 2 / 0 |
| `go.resources.bounded-http-reads` | `login-broker-response` | 1 / 0 |
| `go.concurrency.owned-goroutines` | `cache-expiration-owner` | 1 / 0 |

## Explicit non-positive timeouts and aliases

The previous worker only checked for the presence of a Timeout field and a
directly named HTTP client type. Both new negative timeout cases measured zero
before the fix. However, an explicit zero or negative `http.Client.Timeout`
does not bound total request time. A type alias does not change that property.

The worker now reports absent Timeout and compile-time non-positive values,
including constant conversions, positional fields, aliases and elided pointer
literals. A unit test also covers positive constants and unrelated lookalike
structs. It follows actual typed field order rather than assuming a particular
`net/http.Client` layout.

**Limit:** unknown dynamic durations are not proven safe. Runtime configuration
still needs validation at its boundary. This change is not a general value-flow
proof over every client, request deadline or injected transport.

## Bounded login-broker responses

The broker fixture pairs `json.NewDecoder(resp.Body)` with a decoder over an
explicitly limited reader. It contains only authenticated/subject metadata, not
credential values. Both examples leave response-body closure with the caller.
The positive case proves bounded consumption, not complete-payload validation,
authentication correctness or rejection of every oversized valid JSON prefix.

## Cache cleaner ownership

The cache fixture models a constructor that starts a TTL cleaner and keeps a
private done channel that is never closed. Its counterpart registers the worker
with an explicitly documented lifecycle owner and honors the provided context.

The public GORM sources at
[`internal/lru/lru.go`](https://github.com/go-gorm/gorm/blob/v1.31.2/internal/lru/lru.go)
and [`internal/stmt_store/stmt_store.go`](https://github.com/go-gorm/gorm/blob/v1.31.2/internal/stmt_store/stmt_store.go)
illustrate why cache workers need lifetime review. This is a structural signal,
not proof that any particular application activates those workers.

**Limit:** this scan rule counts bare go statements in the selected source. The
positive fixture proves registration rather than a bare statement; it does not
prove an arbitrary Owner implementation actually cancels and joins its work.
No new lifetime-analysis capability is claimed.

# Further controls worth prototyping

## Diagnostic SQL must not become executable SQL

Public advisory [CVE-2026-142187 / GHSA-4wgc-ch5v-g36c](https://github.com/advisories/GHSA-4wgc-ch5v-g36c)
describes GORM view creation that executes the result of diagnostic rendering.
The upstream counterexample is
[`migrator/migrator.go:680`](https://github.com/go-gorm/gorm/blob/v1.31.2/migrator/migrator.go#L660-L681):

```go
return m.DB.Exec(m.Explain(sql.String(), m.DB.Statement.Vars...)).Error
```

A candidate typed rule could report a SQL execution/preparation sink whose
query depends on a known diagnostic renderer such as GORM's Explain or
logger.ExplainSQL. It must resolve actual receiver identity, local aliases,
method expressions and helper-return scope. Safe logging, normal bound
parameters, unrelated Explain methods and overwritten values need clean
counterparts. One finding should count a sink argument with renderer provenance.
A string-concatenation-only rule would miss this source pattern.

This contribution does not register that rule. A source-boundary check also
cannot certify an unpatched third-party dependency as fixed.

## Input-sized synchronous callback recursion

[jsdiff CVE-2026-147505 / GHSA-4hrq-3948-m6r5](https://github.com/advisories/GHSA-4hrq-3948-m6r5)
shows why callbacks do not inherently create an asynchronous boundary. A
multi-file patch pump can recurse once per input section when callbacks complete
synchronously. Many sections can exhaust the stack.

A future JavaScript/TypeScript control needs callback/call-graph evidence, not
a syntax ban on all recursion or callbacks. Pair synchronous and asynchronous
callbacks with iterative, trampolined and explicitly bounded implementations.
A `done` callback's name alone cannot establish scheduling semantics.

## Glob filters used as security boundaries

[Picomatch CVE-2026-138148](https://api.github.com/advisories?cve_id=CVE-2026-138148)
concerns line terminators bypassing some globstar deny filters. A future control
must distinguish an authorization/publication boundary from ordinary build-file
selection. Test LF, CR, U+2028/U+2029, negation, dotfiles, platform separators,
archive entries and positive allowlists. Requiring dotAll on every regular
expression would be incorrect. Dependency/version matching still belongs to
an advisory worker.

## Effective CI authority and complete gate evidence

A workflow described as build-only may still hold cloud/OIDC authority or persist
credentials while running untrusted PR code. A repository worker needs event
reachability, effective job permissions, reusable-workflow resolution and
credential lifetime evidence. Legitimate approved publishers need distinct
counterparts; a blanket ban on every secret reference is not sufficient.

Producer identity and completion matter too. A missing scanner license, queued
job, truncated report or still-running scan is not a clean result. A future
adapter should retain source revision, expected producer, tool/database version,
scope and completion status. Repository protection/environment settings may need
an external snapshot; unavailable settings must stay unmeasured rather than
silently inferred. Do not hard-code one installation's app IDs into a generic
rule. RFC-005 already proposes the relevant incomplete-worker semantics.

Source-regex tests for a particular workflow can hold that workflow to a known
contract, but are not a general YAML/dataflow analyzer. Likewise, a changed
package version label is not evidence that a local backport contains the fix:
resolve actual Go replacements/npm overrides, preserve provenance and licenses,
and run the reproducer against the loaded runtime. A broken nested file override
may fall back to another installed major and make a weak test falsely pass.

## Credential-bearing redirects

A broker client that POSTs renewable credentials or approval verifiers needs an
explicit redirect/origin policy. A future typed control needs a declared sensitive
request boundary and receiver identity, not just a field named token. Acceptance
should cover rejected/cross-origin redirects, HTTPS and userinfo boundaries,
redaction, injected clients and normal same-origin behavior. This is proposed
scope, not enforcement added by this patch.

# Verification and ownership

The four fixture pairs are registered in `go/acceptance.yml` and replayed through
the production workers. Replay them with:

```sh
just regression go.resources.http-client-timeouts
just regression go.resources.bounded-http-reads
just regression go.concurrency.owned-goroutines
```

Existing truss codes, modes and evidence points remain stable. The HTTP-timeout
rule's wording now states its actual constant-value/alias coverage and dynamic
value limitation. No baseline is expanded and no new shared/native binding is
claimed. Borrowed dependency code and its suppressions still need an explicit
ownership decision; this feedback does not recommend moving files to hide their
findings or treating an incomplete security audit as a pass.
