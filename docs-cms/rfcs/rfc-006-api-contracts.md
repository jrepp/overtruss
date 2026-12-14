---
id: rfc-006
project_id: overtruss
doc_uuid: 1e61c4d2-a21e-4230-bb4c-e4c6dc1bcac3
title: Enforce API contracts and front-door boundaries within and across languages
status: Draft
author: OverTruss contributors
created: 2026-12-13T10:15:00Z
tags: [api, architecture, contracts, go, java, openapi, smithy, typescript]
---

# Summary

OverTruss checks package and module boundaries inside one language, but service APIs also cross process and language boundaries. A TypeScript frontend calls a Go or Java HTTP service, and internal packages pass decoded request payloads across layers. This RFC introduces a hybrid API contract model built around a canonical intermediate representation (`overtruss/api-contract/v1`) and a boundary policy file (`truss/contracts.yml`). Multiple IDLs—starting with OpenAPI 3.x / Swagger 2.0 and Smithy 2.0 JSON AST, with Protobuf next—compile into the same IR alongside source-extracted observations. OverTruss then enforces four contract families: cross-language route and shape parity, front-door caller restrictions, runtime boundary validation guards, and Go intra-language API contracts.

# Motivation

Real multi-language repositories drift at service boundaries even when each language has strong local lint rules. A typical example is a web frontend calling a Go or Java agent service:

1. **Front-door bypass.** Product UI code calls raw `fetch('/api/...')` directly instead of going through a sanctioned client package (such as `packages/platform-api` or `packages/agent-runtime`). Auth headers, error envelopes, and retry policy get bypassed.
2. **Unrestricted caller areas.** Admin, debug, or mutating endpoints should only be called from designated areas of the frontend or from specific backend adapters, not from general UI components.
3. **Route and shape drift.** The frontend calls a path or HTTP method that the Go or Java service renamed or removed, or the service exposes shadow routes absent from its declared spec.
4. **Unvalidated boundary decoding.** A Go HTTP handler decodes JSON from `r.Body` and hands the struct straight to a service layer without calling a validator. A TypeScript client casts `await res.json() as SessionResponse` without runtime parsing. A Java controller accepts `@RequestBody` without `@Valid`.

Teams are also moving from annotation-generated Swagger/OpenAPI specs toward IDL-first workflows such as Smithy and Protobuf. OverTruss should not lock checks to one spec format. By normalizing every IDL and source extractor into one small contract IR, every check works across OpenAPI, Smithy, Protobuf, and hybrid codebases.

# Detailed Design

## Canonical Contract IR (`overtruss/api-contract/v1`)

The contract IR is a JSON document governed by [api-contract-v1.schema.json](../../truss/schema/api-contract-v1.schema.json). It represents two complementary views:

1. **Declared service contracts** loaded from an IDL or spec (OpenAPI 3.x, Swagger 2.0, Smithy JSON AST 2.0, or Protobuf descriptors) or extracted from a provider's router.
2. **Observed boundary calls** extracted from a consumer (TypeScript, Go, or Java) or provider routes extracted from source code.

Each declared `Service` contains:

- `id`: Stable service name (for example `agent` or `billing`).
- `source`: Provenance record (`format`: `openapi-3`, `swagger-2`, `smithy-ast-2`, `protobuf`, or `extracted`; `path`; optional `digest`).
- `operations`: List of canonical `Operation` records:
  - `id`: Stable operation identifier (`operationId` in OpenAPI, shape ID in Smithy, `Service.Method` in Protobuf).
  - `protocol`: `http` or `rpc`.
  - `method`: Uppercase HTTP verb (`GET`, `POST`, `PUT`, `PATCH`, `DELETE`) or RPC kind.
  - `path`: Normalized path template with parameter placeholders canonicalized to `{param}` (for example `/api/sessions/{id}`).
  - `tags`: Operation tags or Smithy `@tags` used for caller-area policy matching.
  - `input_shape` / `output_shape`: Optional shape names referencing `shapes`.
  - `auth`: Required security scheme names when declared.

Each `CallerObservation` records one static call site:

- `language`: `typescript`, `go`, `java`, or `rust`.
- `file` and `line`: Source location relative to the consumer root.
- `service`: Optional target service ID when known.
- `transport`: Call primitive used (for example `fetch`, `apiFetch`, `http.Client.Do`, `RestClient`).
- `method`: HTTP verb when statically resolved, or `UNKNOWN`.
- `path`: Normalized path template (converting template literals like `` `/api/sessions/${id}` `` and `:id` segments into `/api/sessions/{param}`).
- `validated`: Whether the response was passed through a recognized runtime validator before use.

### Multi-spec IDL normalization

| Spec / IDL | Input artifact | Mapping to `overtruss/api-contract/v1` |
| --- | --- | --- |
| OpenAPI 3.x / Swagger 2.0 | `openapi.json`, `openapi.yaml`, `swagger.json`, `swagger.yaml` | `paths[path][method]` -> `Operation`; `operationId` -> `id`; `tags` -> `tags`; `$ref` -> `input_shape` / `output_shape`. |
| Smithy 2.0 | Smithy JSON AST (`smithy: "2.0"`) built by `smithy build` or checked in | `service` shapes -> `Service`; bound `operation` shapes with `@http(method, uri)` -> `Operation`; `@tags` -> `tags`; `input`/`output` target shape IDs -> `input_shape`/`output_shape`. |
| Protobuf / gRPC | `.proto` service definitions with optional `google.api.http` options | `service` -> `Service`; `rpc` -> `Operation` (`protocol: rpc`, or `http` when `google.api.http` is present). |

Path normalization compares templates structurally: `/api/sessions/{sessionId}`, `/api/sessions/:id`, and `` `/api/sessions/${id}` `` all normalize to `/api/sessions/{*}` for matching while keeping original parameter names in diagnostics.

## Front-door and caller-area policy (`truss/contracts.yml`)

A repository declares its service boundaries and allowed interaction scopes in `truss/contracts.yml` using schema `overtruss/api-policy/v1`. Just as `truss/architecture.yml` maps packages to layers and `may_import` rules in [RFC-002](rfc-002-architecture-target.md), `truss/contracts.yml` maps portions of the codebase to named `scopes`, slices each service into named `surfaces`, and declares which scopes `may_call` which contracts:

```yaml
schema: overtruss/api-policy/v1
scopes:
  front_door:
    paths:
      - packages/platform-api/**
      - packages/agent-runtime/**
  debugger_api:
    paths:
      - packages/agent-runtime/src/debug/**
      - apps/agent-debugger/**
  design_system:
    paths:
      - packages/design-system/**
services:
  agent:
    specs:
      - format: smithy-ast-2
        path: agent/build/smithy/model.json
      - format: openapi-3
        path: agent/openapi.json
    surfaces:
      public:
        tags: [sessions, health]
      debug:
        path_prefix: /api/debug/
        tags: [debug]
      admin:
        tags: [admin]
    front_door:
      allowed_scopes: [front_door, debugger_api]
      sanctioned_transports:
        - apiFetch
interactions:
  front_door:
    may_call:
      - service: agent
        surfaces: [public]
  debugger_api:
    may_call:
      - service: agent
        surfaces: [public, debug]
  design_system:
    may_call: []
```

Each policy rule is deterministic, validated for soundness (`overtruss contract validate`), and reviewable in a pull request diff.

## Four enforcement families and truss codes

| Family | Truss code | Scope | What one finding counts |
| --- | --- | --- | --- |
| Route & shape parity | `contract.api.route-parity` | Cross-language | One consumer call targeting a method and path not declared in the service contract. |
| Shadow routes | `contract.api.shadow-routes` | Go / provider | One provider-implemented route absent from the service's declared contract specs. |
| Front-door boundary | `contract.api.front-door-only` | Consumer (TS / Go / Java) | One direct transport call (`fetch`, `axios`, `http.Client`) outside the declared `front_door.allowed_scopes` or `allowed_paths`. |
| Interaction scope | `contract.api.interaction-scope` | Cross-language | One call from a file in a declared code `scope` to a service or surface not granted in its `interactions.may_call` list. |
| Caller-area access | `contract.api.allowed-callers` | Cross-language | One call to an operation matching an `access_rules` entry from a file outside `allow_scopes` or `allow_callers`. |
| Runtime validation (Go) | `go.contract.validated-boundary-decode` | Go (`go/typed`) | One HTTP handler that decodes a request body into a struct without validating that struct before passing it onward. |
| Runtime validation (TS) | `typescript.contract.validated-response-parse` | TypeScript | One `.json()` response cast with `as T` without a runtime schema parser. |
| Runtime validation (Java) | `java.contract.validated-request-body` | Java (`java/JavaChecks.java`) | One `@RequestBody` controller parameter missing `@Valid` or `@Validated`. |

Intra-language Go API contracts compose `go.contract.validated-boundary-decode` with existing Go trusses: `go.architecture.owned-api-types`, `go.architecture.declared-import-edges`, `go.architecture.layer-edges`, `go.errors.wrap-at-boundaries`, and `go.resources.bounded-http-reads`.

## CLI and artifact integration

Add an `overtruss contract` subcommand group:

- `overtruss contract inspect --spec FILE [--format FORMAT]`: Parse an OpenAPI, Swagger, or Smithy JSON AST file and print the normalized `overtruss/api-contract/v1` JSON.
- `overtruss contract validate --policy FILE`: Check that `scopes`, `services`, `surfaces`, and `interactions` references are sound.
- `overtruss contract check --policy FILE [--observations FILE...] [--json]`: Load declared service specs and consumer/provider observations, evaluate `contract.api.route-parity`, `contract.api.front-door-only`, `contract.api.interaction-scope`, and `contract.api.allowed-callers`, and emit a `truss-result/v1` artifact compatible with `overtruss report`.

Add a TypeScript consumer extractor command:

- `node typescript/cli.mjs contract-extract DIR [--service NAME]`: Walk TypeScript/JavaScript source files (skipping tests, stories, and `node_modules`), extract static `fetch` / `apiFetch` / client HTTP call sites, and emit `overtruss/api-contract/v1` observations JSON.

## Requirements Coverage

| Requirement | Disposition | Design section | Verification |
| --- | --- | --- | --- |
| Multi-spec IDL support (OpenAPI, Smithy, Protobuf) | Covered | Canonical Contract IR | Unit tests and worked fixtures loading OpenAPI 3, Swagger 2, Smithy 2.0 JSON AST, and `.proto` |
| Cross-language route & shadow-route parity | Covered | Four enforcement families | Worked acceptance fixtures (`internal/apicontract/testdata/acceptance/{bad,good}`) |
| Front-door, interaction scopes, and caller-area enforcement | Covered | Front-door and caller-area policy | Unit and worked CLI acceptance tests verifying `front-door-only`, `interaction-scope`, and `allowed-callers` |
| Go intra-language boundary validation | Covered | Runtime validation (Go) | `go/typed` unit test + `go/testdata/acceptance/go.contract.validated-boundary-decode` |
| TS response validation & Java `@Valid` guards | Covered | Four enforcement families | Worked fixtures in `internal/apicontract/testdata/acceptance` and `java/tests/fixtures/java.contract.validated-request-body` |
| Shape field-level compatibility checks | Deferred | Canonical Contract IR | Planned schema comparison tests |

## Verification Plan

1. **Contract IR & loaders (`internal/apicontract`)**: Unit tests covering OpenAPI 3.x JSON/YAML, Swagger 2.0 JSON/YAML, Smithy 2.0 JSON AST, path template normalization, route parity, front-door enforcement, and caller-area rules.
2. **Go boundary validation (`go/typed`)**: Unit test and acceptance fixtures (`bad` and `good`) for `go.contract.validated-boundary-decode` covering `net/http` handlers with `json.NewDecoder` / `json.Unmarshal`, verified via `TestTrussAcceptance`.
3. **TypeScript extractor (`typescript/cli.mjs`)**: Automated test extracting `fetch` and `apiFetch` calls (including template literals and method options) and piping the output into `overtruss contract check`.
4. **CLI end-to-end (`cmd/overtruss`)**: Tests for `overtruss contract inspect` and `overtruss contract check --json`, verifying `truss-result/v1` output and exit codes (0 clean, 1 findings, 2 input error).
5. **Repository gates**: `just self-check`, `just truss-manual`, `go test ./...`, and `uvx docuchango validate`.

# Drawbacks

- Static call extraction cannot resolve dynamically computed URLs (for example paths assembled from runtime variables). Unresolvable paths must be reported explicitly as dynamic/unverified rather than silently passing.
- Smithy `.smithy` IDL text files require the Smithy CLI to emit JSON AST (`smithy build`) unless a native `.smithy` parser is added later. Starting with Smithy JSON AST keeps OverTruss zero-dependency while matching Smithy's official interchange format.

# Alternatives

## Alternative 1: OpenAPI-only checks

Building checks directly against OpenAPI JSON would avoid an IR, but would block Smithy and Protobuf adoption and force duplicate policy logic for every IDL.

## Alternative 2: ESLint-only front-door rules

ESLint `no-restricted-globals` can ban raw `fetch` in one TypeScript repo, but it cannot verify that called routes exist in a Go or Java service, cannot enforce cross-repo caller-area rules against service tags, and does not produce unified `truss-result/v1` evidence.

# Adoption Strategy

1. Start in `observe` mode: add `truss/contracts.yml` pointing at existing OpenAPI or Smithy AST artifacts and run `overtruss contract check` in CI alongside `overtruss report`.
2. Enable `go.contract.validated-boundary-decode` in `observe` mode and baseline existing handlers with `overtruss baseline go.contract.validated-boundary-decode`.
3. Promote front-door and route-parity checks to `block` once sanctioned client packages own all transport calls.

# Unresolved Questions

| Question | Owner | Blocking impact | Resolution or next step |
| --- | --- | --- | --- |
| Should dynamic/non-literal URLs in `fetch(varUrl)` fail `route-parity` or emit a separate `unverified` diagnostic? | OverTruss maintainers | Non-blocking for slice 1 (flagged as finding outside sanctioned front door, skipped or noted inside) | Decide after pilot on `meridian-release` `./web` and `./agent` |
| Native `.smithy` text parser vs Smithy JSON AST input | OverTruss maintainers | Non-blocking (JSON AST is official Smithy output) | Evaluate native parser if repos lack `smithy build` in CI |

# Future Possibilities

- Protobuf / gRPC descriptor loader (`FileDescriptorSet` + `google.api.http` annotations).
- Go (`net/http`, `gin`, `chi`) and Java (Spring MVC, JAX-RS) provider route extractors for spec-free or shadow-route detection.
- Shape-level structural compatibility checks (required fields, enum drift, breaking response changes).
- Visualizing cross-service contract edges in the OverTruss Map (`overtruss map`).
