---
id: adr-001
project_id: overtruss
doc_uuid: 3ce8045c-d860-42a8-954a-ff12f01c8d7e
title: Give structural checks a stable truss code
status: Accepted
created: 2026-12-01T20:00:00Z
deciders: OverTruss maintainers
tags: [acceptance, architecture]
---

# Context

A structural check can span an entire codebase. Go package import edges and reachability already describe relationships between declarations or packages. Rust checks read Cargo workspace metadata and use native acceptance workspaces.

# Decision

A truss code identifies a language implementation of a structural claim. Use a language, a family and a readable rule name, for example go.architecture.declared-import-edges. Keep each language's implementation and its positive and negative acceptance evidence in the repository. Reuse the family and rule name when another language establishes the same claim. Its language segment distinguishes its evidence in reports and baselines.

# Consequences

A Go example proves Go behavior. A Rust implementation needs its own executable cases before the project advertises that truss for Rust. The Go registry and acceptance index cover the Go catalog. The Rust CLI lists its native catalog and checks each entry against its own workspace pair.
