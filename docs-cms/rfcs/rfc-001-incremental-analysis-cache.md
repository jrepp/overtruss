---
id: rfc-001
project_id: overtruss
doc_uuid: 1052328d-e2cb-4590-91d5-80570a7223cc
title: Memoize whole-codebase analysis at million-line scale
status: Draft
author: OverTruss contributors
created: 2026-12-01T21:00:00Z
tags: [cache, extensions, performance]
---

# Motivation

An edit to one package should let a developer ask for its structural impact without redoing a million lines of unchanged work. Whole-program analyses still need evidence from outside the edited directory. A fast result that omits an affected importer gives the wrong answer.

# Current behavior

The Go scanner reads the selected files and computes SHA-256 digests on every run. Its versioned, repository-local JSON cache reuses per-content syntax facts. It writes a replacement cache by rename. The CLI shares a scan across workers within one invocation. The graph export reuses these facts but rebuilds the package graph. Typed analysis, Rust workspace metadata and external check results have no persistent memoization contract today.

# Proposed design

1. **File facts.** Keep a content-addressed store keyed by language, extractor version, relevant parse settings and content digest. Include path identity when path, package, build tags or generated-source policy affect interpretation. Separate immutable blobs from a per-workspace manifest of active paths and digests. A rename can reuse syntax while changing package membership.
2. **Package and workspace facts.** Fingerprint the sorted member set, selected toolchain and build target, manifests, dependency resolution and analyzer flags. For Go include build constraints and module replacements. For Rust include features, target, lockfile, build-script inputs and workspace membership. An undeclared environment or generated input forces recomputation for the affected stage.
3. **Graph queries.** Store forward and reverse edges together with snapshot provenance. Compute affected nodes from both the previous and current graph so deletions and removed edges invalidate old dependents. Key a whole-graph analysis by the full graph digest until it supplies a tested incremental algorithm. Reachability also depends on roots and test inclusion. A package fingerprint alone cannot identify a whole-program result.
4. **Extension results.** An extension should declare its identity, implementation digest, input schema, configuration and scope. Combine these with the fingerprints of its input facts. Cache evidence separately from gate decisions, which depend on the registry, baseline, review head and evidence points. External tools with undeclared filesystem, time or network inputs should run uncached.
5. **Storage and recovery.** Start with local immutable blobs and a transactional manifest. Publish a new snapshot only after required analyses succeed. Concurrent readers should see one complete snapshot; independent writers may produce the same blob. Verify checksums on read. On corruption or eviction, reconstruct evidence from source. Bound storage with size-based garbage collection. Remote sharing requires a separate provenance and trust design.

# Validation and investment sequence

The checked-in baseline benchmark generates 1,000,000 Go source lines across 2,000 files and 200 packages. Run it independently of normal CI:

```sh
go test ./go/scan -run '^$' -bench '^BenchmarkMillionLineGraph$' -benchtime=1x -benchmem
```

It measures cold syntax scan plus graph assembly and the same query with warmed syntax facts. It deliberately keeps warm file reading and hashing in the measured path. It exercises one synthetic graph shape; benchmark a real million-line repository before choosing a storage backend or promising a latency target.

An initial single iteration on an Apple M5 Max (darwin/arm64, 18 logical CPUs, Go 1.27.3) took 244 ms cold and 35 ms warm. The warm run reused all 2,000 files. Total measured allocations were 496 MB cold and 29 MB warm. This run measures the generated Go syntax workload and graph assembly; typed analysis and extension execution need separate measurements.

First measure cold, no-change, leaf edit, shared dependency edit, rename, delete, toolchain change and configuration change. For each scenario record wall time, peak RSS, bytes read/written, cache size, parsed/reused files and recomputed packages. Repeat on a clean machine and report medians and tail latency with hardware, filesystem, toolchain and revision.

Then instrument the dominant stage, prototype one cache layer, and compare every incremental finding, graph and exit status with an uncached run on the same snapshot. Add interrupted writes, concurrent readers and corrupt entries to that parity suite. Expand to another analysis or language only when the prototype saves measurable work while retaining parity. The initial benchmark and public graph input ship independently of this proposed storage design.
