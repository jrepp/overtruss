---
title: Where the Rust tool's time and memory go, and what was deferred
author: OverTruss contributors
created: 2026-12-03T22:28:05Z
tags: [memo, memory, performance, profiling, rust]
id: memo-002
project_id: overtruss
doc_uuid: 2bb8d687-5f63-4e9b-b21d-681b5a778b4a
---

# Overview

`overtruss-rust` spends nearly all of its time and memory inside rust-analyzer's database, not in its own data. On tokio the complete fact set is 11.8 MB of JSON while the process peaks at 2.1 GB. A 569,000-line workspace takes 30 seconds and 6.3 GB. That is acceptable for CI and too heavy for a check that runs after every edit of an agent on a large project.

This memo records what was measured, what changed as a result, and the options that were set aside. No further performance work is planned now. Improving rust-analyzer itself is a possible later project.

# Context

The Rust tool loads a whole Cargo workspace, its dependencies and the standard library through the rust-analyzer library crates, then extracts plain records ([memo-001](memo-001-rust-check-parity.md)). Three questions prompted the measurements:

- Can the load use more than one thread?
- Is the output the same from run to run?
- Is the tool fast and small enough to sit in an agent's edit loop?

# Details

## Method

The first three tables come from a release build on an Apple M5 Max with 18 cores and 128 GB of memory, using rustc 1.99.1 and `ra_ap_*` 0.0.369. Times are wall time. The stage timings came from temporary instrumentation in `rust/src/facts.rs` that was removed afterwards.

The outside-workspace table was measured by an evaluation agent on the same machine with a copied binary. Each configuration ran twice; both values are shown. Those numbers were not re-measured independently.

## Stages of one run

`check --all` on this repository, about 3,300 lines of Rust at the time, on one thread:

| Stage | Time |
|-------|------|
| `cargo metadata` | 0.01 s |
| Load workspace into the database | 0.35 to 0.40 s |
| Extract facts, which resolves names and infers types on demand | 3.5 s |
| Drop the database | 0.06 s |
| Rules over the facts | Not separately measured; under 0.2 s by subtraction |

Name resolution dominates. Overlapping `cargo metadata` with the load saves almost nothing.

## Parallel name resolution

rust-analyzer can resolve every crate ahead of use on several threads (`prefill_caches`). With that on, the load took 2.3 s and extraction fell from 3.5 s to 0.17 s.

| Threads | `check --all` on this repository |
|---------|----------------------------------|
| 1, resolve on demand | 4.0 to 5.2 s |
| 2 | 2.7 to 3.6 s |
| 4 | 2.8 to 3.8 s |
| 8 | 3.6 s |
| 16 | 3.5 s |

The ranges span two measurement sessions; the catalog grew from 9 to 11 trusses between them. On a small fixture workspace, priming was slightly slower than resolving on demand: 1.86 s against 1.69 s.

## Outside workspaces

| Workspace | Members / packages with dependencies | Lines | 1 thread | 2 threads | 8 threads | Peak memory |
|-----------|--------------------------------------|-------|----------|-----------|-----------|-------------|
| itoa | 1 / 53 | 568 | 2.87, 3.19 s | 2.16, 2.53 s | 2.17, 1.97 s | 0.98 GB |
| bytes | 1 / 41 | 9.7k | 2.12, 2.10 s | 1.82, 1.86 s | 1.79, 1.94 s | 0.69 GB |
| serde | 5 / 35 | 38.7k | 4.03, 4.04 s | 3.42, 4.11 s | 3.15, 3.20 s | 1.05 GB |
| axum | 5 / 224 | 40.8k | 8.99, 8.90 s | 8.20, 9.83 s | 7.14, 6.61 s | 2.13 GB |
| ripgrep | 10 / 62 | 50.9k | 4.15, 4.19 s | 3.41, 3.37 s | 3.33, 3.62 s | 1.16 GB |
| tokio | 10 / 206 | 140.6k | 16.25, 15.65 s | 10.93, 11.17 s | 10.58, 11.17 s | 2.18 GB |
| uv | 90 / 690 | 569k | 43.82, 44.40 s | 38.42, 35.46 s | 30.25, 30.14 s | 6.27 GB |

- Time and memory follow the number of packages loaded more than the lines in the workspace. axum has fewer lines than ripgrep and takes twice as long.
- There is a floor of about 2 seconds and 0.7 to 1.0 GB for the standard library and dependencies, even for a 568-line crate.
- Peak memory does not change with the thread count.
- Threads beyond 2 help only on the largest workspaces.
- No run crashed, panicked or hung.

## Facts against the database

| Workspace | Facts as JSON | Peak memory | Facts as a share |
|-----------|---------------|-------------|------------------|
| itoa | 46 KB | 0.99 GB | under 0.01% |
| tokio | 11.8 MB | 2.14 GB | about 0.6% |

The tool's own records are not where the memory goes. Reworking them would not change the peak.

## Output stability

With several threads, `graph` listed modules in a different order on each run, because the database returns modules in the order it interned them. Modules are now sorted by path, and functions by path and source position. After the change:

- Eight runs on this repository across 1, 2, 3, 4, 8 and 16 threads gave one identical output.
- All seven outside workspaces gave the same `graph` hash at 1 thread, 8 threads and 8 threads again.
- The map bundle is identical across thread counts apart from its `metrics` block, which holds a timestamp and durations.

## What changed as a result

- A run forks one worker per kind of evidence and joins them. `--jobs N` sets the threads for name resolution; the default is 2.
- `audit --json` records each worker's time under `metrics`, in the shape the Go result already used.
- The acceptance test `the_facts_do_not_depend_on_the_job_count` compares `graph` at `--jobs 1` with two runs at `--jobs 4`, byte for byte.

## What the numbers do not show

- `metrics` attributes all program time to one worker. It does not split the standard library, dependencies and workspace members.
- No memory profile was taken, so the share held by the standard library against dependencies is unknown.
- The cost of loading all targets and the test configuration was not isolated.
- Fact extraction and the rules run on one thread. They were not profiled on the large workspaces.
- All measurements are from one machine with ample memory. A CI runner with 7 GB would not load uv.

# Recommendations

## Decision: record and move on

No performance work follows from this memo now. The tool stays a CI and commit-time check for large workspaces. Improving rust-analyzer's memory use or adding persistence to its database is a possible later project.

## Options set aside

These were considered and not started. They are listed in the order they would be tried.

| Option | Expected gain | Cost or limit |
|--------|---------------|---------------|
| Profile memory and time by standard library, dependencies and members | Tells whether tuning is worth doing | About a day; no product change |
| Syntax-only evidence worker for checks that need no types | Fast, small runs for the unsafe budget, dropped handles and the manifest checks | Only some trusses qualify |
| Load only the crates a change touches | Proportional to how local the change is | Whole-workspace rules such as reachability cannot be scoped |
| Cache facts on disk by content hash | Repeat runs and `map` skip the load; rules run in megabytes | Any source edit invalidates it |
| Resident service in the style of a language server | Incremental recomputation after an edit | The database stays resident per workspace; lifecycle and staleness to manage |
| Tune rust-analyzer's caches and targets | Unknown | Needs the profile first; the standard-library floor remains |

## Open questions

| Question | Owner | Next step |
|----------|-------|-----------|
| Is 2 the right default for `--jobs` on other machines? | Rust maintainers | Measure on a CI runner |
| Should `check` refuse or warn when a workspace is likely to exceed available memory? | Rust maintainers | Decide when an adopter reports it |

# References

- [memo-001](memo-001-rust-check-parity.md): the backend choice and the original 1.6-second spike.
- [RFC-003](../rfcs/rfc-003-map-data-contract.md): the result and bundle contract that carries `metrics`.
- `rust/README.md`: the `--jobs` flag and the limits of the tool.
