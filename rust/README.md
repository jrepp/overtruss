# Native Rust checker

From the repository root, run `cargo run --locked -p overtruss-rust -- list` to see implemented trusses. The first, rust.workspace.path-dependencies-are-members, checks whether each local path dependency of a workspace member resolves to another member. This is an architectural convention that a project may choose to enforce. Cargo itself permits path dependencies outside a workspace.

Run `overtruss-rust check rust.workspace.path-dependencies-are-members --manifest-path path/to/Cargo.toml`. It uses offline Cargo metadata and reports the importing member and dependency. Exit 0 means clean, 1 means findings, and 2 means invalid input or unavailable evidence.

`check` takes one or more codes, or `--all` for every truss: `overtruss-rust check CODE [CODE...]`. It loads Cargo metadata once, loads program facts once and only when a requested truss reads them, and prints findings grouped in the order the codes were given. An unknown code, or a truss that cannot run, exits 2 before anything prints. Every declaration a requested truss reads from the root manifest is validated as soon as Cargo metadata arrives, so an invalid one exits 2 without waiting for the program to load; only whether a declared unit names a real module waits for the load. With `--all`, a layer check in a workspace that declares no architecture does not apply: it is left out with a note on stderr, such as `rust.architecture.layered-imports excluded: no architecture is declared; ...`, and the other trusses run. Named explicitly, the same check exits 2.

A run forks one worker per kind of evidence and joins them: `cargo metadata` and the program load overlap, and name resolution runs ahead on `--jobs N` threads (default 2; `--jobs 1` resolves on demand). The findings do not depend on the job count. `audit --json` records each worker's time under `metrics`, in the same shape as the Go result.

The root Cargo.toml owns the tooling workspace. Sample projects under tests/fixtures own separate workspaces.

## Acceptance

`rust/acceptance.yml` is the acceptance matrix, in the `truss-acceptance/v1` schema the Go matrix uses: one case per truss, naming a negative workspace the truss must reject and a positive one it must accept. The negative workspace records its exact diagnostics in `findings.txt`. `acceptance_index_covers_every_truss` fails when a truss has no case or a regression directory has no record, and `truss_acceptance` runs every pair through the executable.

Add a named regression under `tests/fixtures/CODE/regressions/NAME/` with the same good and bad workspaces, and record it under the truss with the exact count of findings the bad workspace contributes. Run `just regression CODE` from the repository root for one truss, or `cargo test --locked --workspace` for everything.

The rules also have tests that run on a workspace held in memory. `facts::fixture` builds one from text in rust-analyzer's fixture syntax, with no Cargo project and no standard library on disk, and `cargo::decode` reads `cargo metadata` JSON from a string. These tests take milliseconds and cover the edge cases of each rule; they use a small stand-in for the standard library, so the acceptance workspaces remain the proof against the real one.

Two further checks inspect the effective dependency declarations of each workspace member, including inherited, build, dev and target-specific dependencies.

- `rust.workspace.registry-dependencies-have-version-constraints` reports registry dependencies whose Cargo requirement is `*`. A partial wildcard such as `1.*` constrains the version and passes.
- `rust.workspace.git-dependencies-pin-commits` requires Git dependencies to declare a 40-hex-digit commit in `rev`. A branch, tag, short revision or default branch produces a finding even when Cargo.lock records a resolved commit.

## Program evidence

The remaining checks read facts about the whole program. `src/facts.rs` loads every workspace crate, its dependencies and the standard library through rust-analyzer's library crates, resolves names, types and macro expansions, and returns plain records: modules, functions, use edges between modules, call edges between functions, and foreign types in public signatures. It is the only module that names an `ra_ap_*` type. Those crates have no stable API, so they are pinned to one exact version.

Loading needs the standard library's sources: run `rustup component add rust-src`. Without them the tool exits 2. Procedural macros and build scripts are not run, so code they generate is absent from the facts. `overtruss-rust graph` prints the facts as `overtruss/rust-item-graph/v1` JSON; `unresolved_calls` counts method calls whose receiver type could not be inferred.

## Declaring an architecture

Layers are declared in the root manifest, outermost first. A unit is a module path that starts with the crate name; it owns every module beneath it, and the longest matching unit wins.

```toml
[[workspace.metadata.overtruss.architecture.layers]]
name = "shell"
units = ["shop"]

[[workspace.metadata.overtruss.architecture.layers]]
name = "domain"
units = ["shop::domain"]
forbid-effects = ["clock", "env", "fs", "net", "process", "terminal"]
```

A project may add path prefixes to the built-in table of effects, which covers `std`, `tokio` and `chrono`. A function whose resolved path starts with a declared prefix performs that effect, in addition to any the table finds. Keys are the six effect names; a value is a list of non-empty path prefixes.

```toml
[workspace.metadata.overtruss.architecture.effects]
net = ["reqwest::", "sqlx::"]
fs = ["tempfile::"]
```

A layer may declare `allow-unsafe = true`. Once any layer does, `unsafe` code belongs only in modules of layers that declare it; while none does, the unsafe-layer check reports nothing. The flag is a boolean.

```toml
[[workspace.metadata.overtruss.architecture.layers]]
name = "ffi"
units = ["shop::ffi"]
allow-unsafe = true
```

A unit that names no module, a repeated layer, an unknown effect, a non-string or empty prefix, or a non-boolean `allow-unsafe` is invalid input and exits 2. This repository declares its own layers in the root `Cargo.toml`.

- `rust.architecture.declared-layers` reports each production module that no unit owns.
- `rust.architecture.layered-imports` reports a module that names an item of an outer layer. It shares its goal with `go.architecture.layered-imports`. A reference compiled only for tests, such as a `#[cfg(test)] use` or a call inside a test function, does not count.
- `rust.architecture.effect-free-layers` reports a function in a layer that forbids an effect when it performs the effect or calls a function outside such layers that reaches it, and prints the call chain. A call to a trait method stops the search, so an inner layer can declare a `Clock` trait that an outer layer implements. Methods that read a `std::fs` value already in hand touch no file and are not `fs`: every method of `Metadata`, `FileType`, `Permissions` and `FileTimes`, the `OpenOptions` builder up to `OpenOptions::open`, and `DirEntry::path` and `DirEntry::file_name`. `DirEntry::metadata` and `DirEntry::file_type` stay `fs`. The blocking check reads the same exception.
- `rust.architecture.acyclic-modules` reports one shortest cycle for each group of mutually dependent modules of a crate. A module naming its own descendants is containment and does not count, and neither does a reference compiled only for tests, such as a `#[cfg(test)] use`. An item is test-only when its `cfg` holds in some test build and in no production build. A production build has `test` off, and the flags only testing tools set, `loom`, `miri`, `fuzzing`, `kani` and `shuttle`, off too; features and other flags may be anything. A test build has `test` on and anything else. So `cfg(test)`, `cfg(all(test, not(loom)))`, `cfg(all(test, feature = "x"))` and `cfg(any(test, fuzzing))` are test-only, while `cfg(not(test))`, `cfg(not(all(test, loom)))`, `cfg(any(test, feature = "x"))` and `cfg(feature = "x")` are production code. Every check reads test-only code this way.
- `rust.architecture.owned-api-types` reports a public function signature or public field of a library that names a type owned by a package outside the workspace, and a `pub use` of another package's item. A finding says what the foreign item is: a type (or trait), function, module, macro or other item. Public means part of the exported API, as `rust.reachability.unreachable-code` defines it. Standard library types pass. A project that exposes a vocabulary type on purpose declares it in the root manifest. An entry is an item path or a crate or module path that owns the item, so `http` allows `http::StatusCode` and not `httpx::X`. A finding names the path where the owner defines the item, such as `http::status::StatusCode` or `bytes::bytes::Bytes`; an entry matches that path or any path through which the owning package exports the item, found by walking its public modules and `pub use` re-exports from its root. So `http::StatusCode` and `http::status::StatusCode` both allow the type, and so does `http`. A non-string, empty or repeated entry exits 2.

  ```toml
  [workspace.metadata.overtruss.owned-api-types]
  allow = ["bytes::Bytes", "http"]
  ```
- `rust.reachability.unreachable-code` reports a function that no binary `main` and no public API of a publishable library reaches. A crate with `publish = false` has no outside callers, so its public functions need a caller in the workspace. A function reached only by tests is reported as such. An implementation of a workspace trait method is live when the method is called; an implementation of an outside trait is always live. A trait method is live when a call reaches one of its implementations, as `Trait::method(value)` on a concrete type does, without making its other implementations live.

  The public API is what another crate can name. The tool walks each crate from its root through public modules and `pub use` re-exports, renames and globs included, so `mod inner { pub struct Cart; } pub use inner::Cart;` exports `Cart`. A free function is exported when it is reached that way; a `pub` inherent method when its type is exported (also through a `pub type` alias); a trait method when its trait is; and a trait implementation method when its type or its trait is. A type callers receive without naming it is exported too: one in a parameter or the result of an exported function, in a public field of an exported struct or a field of an exported enum, or bound to an associated type of an exported trait implementation, such as `StreamExt::throttle` returning `Throttle<Self>` from a private module, or `type Error = NoMatch` in `impl TryFrom<u8> for Filter`. A `pub(crate)` or `pub(super)` re-export exports nothing. An item marked `#[doc(hidden)]` is still exported: callers can name it, and the macros a crate exports commonly expand to such calls.

  Entry points beside `main` are functions with `#[no_mangle]`, `#[export_name]` or an `extern` ABI, and procedural macros. Procedural macros do not run, so the calls a derive generates from attributes are absent. Instead, a path an attribute names, as a string (`deserialize_with = "parse"`, `default = "path::to::f"`) or as the value of a `key = value` pair (`value_parser = parse`, `default_value_t = f()`), makes live each function of the same crate whose path ends with it; `with = "module"` makes the module's `serialize` and `deserialize` live. A wrong match only keeps a function live. A `use` that imports a function is not a reference to it; a call through the imported name is.

  A macro that dispatches to the function it is written on names no path inside its arguments. Built-in dispatch markers (`tool` and `tool_router`, matching `#[tool]`, `#[rmcp::tool]`, `#[tool_router]` and `#[rmcp::tool_router]`) keep the annotated function and everything it reaches live automatically. A project can extend those attribute markers with `attributes` (bare names match the final path segment; `::`-qualified paths match exact or trailing module suffixes) or declare specific functions, modules or types under `allow`:

  ```toml
  [workspace.metadata.overtruss.reachability]
  allow = ["shop::tools::Toolkit::discover", "shop::tools"]
  attributes = ["tauri::command"]
  ```

  An `allow` entry is a function path, or a module or type path that owns it. An empty, malformed or repeated `allow` or `attributes` entry exits 2; an entry that matches nothing does nothing.
- `rust.errors.typed-api-errors` reports a public function of a publishable library that returns `Result` with an erased error: `Box<dyn Error>` with or without `Send + Sync`, `anyhow::Error`, `eyre::Report`, `String` or `&str`. A type alias to such a `Result` is read through. A binary, an unpublished package, a private function, a trait implementation and a test are out of scope.
- `rust.reachability.public-items-have-outside-users` reports a public function of a library with `publish = false` that product code reaches but that no other crate of the workspace names, because it could be `pub(crate)`. A function nothing reaches is left to `rust.reachability.unreachable-code`, and trait methods and trait implementations are exempt. A reference from another crate's test code does not count as a user.
- `rust.security.unsafe-budget` reports each `unsafe` block, `unsafe fn`, `unsafe impl` and `unsafe trait` in production code of a workspace member, keyed by its crate, so a [baseline](#baselines) can allow a count per crate. An `unsafe impl` names its trait, as in `unsafe impl Send for Buffer`. Test functions and items compiled only for tests are out of scope.
- `rust.architecture.unsafe-in-declared-layers` reports such an occurrence in a module whose layer does not declare `allow-unsafe = true`, once some layer declares it. A module no layer owns is left to `rust.architecture.declared-layers`.
- `rust.concurrency.no-blocking-in-async` reports an `async fn`, or a function holding an `async` block or closure, whose async code reaches a blocking call through synchronous workspace functions, and prints the shortest call chain. Calls inside a closure, or a function passed by name, handed to `spawn_blocking`, `block_in_place` or a thread are offloaded and do not count. The search does not enter another `async fn`: that function is reported itself, so one blocking call is reported at the async function nearest to it.
- `rust.concurrency.owned-tasks` reports a call that spawns a task or thread whose handle is discarded: an expression statement, `let _ =` or `_ =`. A handle that is awaited, joined, stored, pushed, returned, passed on or bound to a name passes. It shares its goal with `go.concurrency.owned-goroutines`.
- `rust.concurrency.consistent-lock-order` reports two locks that production code takes in both orders: one while holding the other on one path, and the other way round on another, which can deadlock. No Go rule shares its goal. A lock is identified by its declaration, not its value: a struct or union field, reached through any number of field accesses and an `Arc` (`self.a.lock()`, `state.inner.a.lock()`), is `Type::field`, and a `static` is its path. A call of `lock`, `read`, `write` or their `try_`, `blocking_` and `_owned` forms with no arguments takes it when the method resolves to a lock of the table below. Each finding names both locks and one witness for each order, at the first acquisition of the smaller witness. A lock taken while the holder's function itself holds a guard of the same declaration is reported alone: that is the transfer that deadlocks when two threads lock two instances in opposite orders, or one instance at once.

  A guard bound by `let` through `.unwrap()`, `.expect()`, `.unwrap_or_else()`, `.map_err()`, `.ok()`, `?` or `.await` is held to the end of its block or to a `drop(name);` statement in that block, and a `drop(name);` in a nested block releases it for the rest of that block only; `let _ =` drops it at once; a temporary is held to the end of its statement, of an `if` or `while` condition without `let`, of a match arm or guard, or of a block's tail expression. While a guard is held, a lock taken directly, or by a workspace function called directly or up to six calls deep, makes an ordered edge. A call of a trait method, a `dyn` value or a generic parameter is not followed, and neither is code handed to a spawn call of the table above, a nested item, or an `async` block or closure. A `try_` acquisition cannot wait, so it never closes a cycle, but the guard it returns is held, except in the `Err` or `None` arms of a `match` on it and the `else` branch of an `if` that tests it. `overtruss-rust graph` lists every acquisition under `acquisitions`; one whose receiver no declaration identifies, such as a local, a parameter or an index, has no `lock` and is skipped.

  The check is observe-only and its precision is unproven. On tokio, uv, axum and ripgrep it identified 172 production acquisitions and skipped 31 it could not tie to a declaration. It reported one finding, and that finding is false: tokio-util's cancellation tree locks a parent's `TreeNode::inner` and then a child's, an order its invariant fixes. That is 0 true findings out of 1, so the check has no measured true positive. tokio wraps its locks in its own `loom` types; declaring them under `locks` raised tokio's identified acquisitions from 39 to 135 and found no further pair.

The concurrency checks read built-in tables of resolved paths, kept beside the effect table in `src/arch.rs`. Standard library items are listed both where they are defined, such as `std::thread::functions::sleep`, and where they are re-exported.

- Blocking: `std::fs::`, `std::thread::sleep`, `JoinHandle::join`, `std::process::Command::{output,status}`, `Child::wait`, `std::sync::mpsc::Receiver::recv` and `SyncSender::send`, `std::io::stdin` and the methods of `Stdin`, and the connecting, accepting, reading and writing methods of `TcpStream`, `TcpListener` and `UdpSocket`. An entry is a path prefix.
- Offload: `tokio::task::spawn_blocking`, `tokio::task::block_in_place`, `Handle::spawn_blocking` and `Runtime::spawn_blocking`, `std::thread::spawn`, `thread::Builder::spawn` and `thread::Scope::spawn`.
- Spawn: `tokio::spawn`, `tokio::task::{spawn, spawn_blocking, spawn_local}`, `Handle::{spawn, spawn_blocking}`, `Runtime::spawn`, `std::thread::spawn` and `thread::Builder::spawn`. A scoped thread is joined by its scope, so `Scope::spawn` is not listed.

- Locks: `std::sync::Mutex` and `RwLock`, as defined in `std::sync::poison` and `std::sync::nonpoison`, `std::sync::ReentrantLock`, `tokio::sync::Mutex` and `RwLock`, and `lock_api`'s `Mutex`, `RwLock` and `ReentrantMutex`, which are `parking_lot`'s. An entry is the path at which the type's methods resolve: the module that defines it and its name, such as `tokio::sync::mutex::Mutex`.

A project extends the tables in the root manifest. A `blocking` entry is a path prefix; an `offload`, `spawn` or `locks` entry is an exact function or type path or a module path that owns it. A workspace function may be listed, such as a project's own spawn wrapper. An unknown key, or a non-string or empty entry, exits 2.

```toml
[workspace.metadata.overtruss.concurrency]
blocking = ["postgres::", "reqwest::blocking::"]
offload = ["rayon::spawn"]
spawn = ["shop::runtime::spawn_detached"]
locks = ["shop::sync::TrackedMutex"]
```

## Baselines

A baseline records how many findings of a truss each key may keep, and only shrinks. It lives at `truss/baselines/CODE.txt` under the workspace root, in the Go CLI's format, so the repository's allowance tooling reads both: header lines start with `#`, then one `<count> <key>` row per key, sorted by key. A key with surrounding spaces or a line break is written `quoted <count> "<key>"` with JSON escapes. Every truss takes a baseline: each finding is counted under a stable key — the module it belongs to, the crate for `rust.security.unsafe-budget`, or the workspace member for the manifest checks.

```text
# rust.security.unsafe-budget: Unsafe code stays within each crate's recorded budget
# ...
2 ffi
4 shop
```

`overtruss-rust baseline CODE` measures the whole workspace and writes the file, leaving out keys at zero. A first baseline records any count. Afterwards a key may only fall: when a key would rise above its row, or a new key appear, the command exits 2 and writes nothing, unless `--grow-reason TEXT` says why and who decided. The reason is kept in a `# Grown at TIME: REASON (KEY: N, allowed M)` header line that later recordings preserve. The Go CLI writes the commit in that line and in the `Recorded at` line; this tool runs no Git, so it writes the UTC time in the grow note and omits the commit.

`check CODE` holds a truss with a baseline to it. It exits 0 when every key is at or below its row. Otherwise it exits 1 and prints only the findings of the keys over their rows, followed by one line per such key, such as `shop: 4 measured, 3 allowed by truss/baselines/rust.security.unsafe-budget.txt`. A key measured below its row is stale: `check` notes it on stderr, asking you to rerun `baseline` to lower it, and still exits 0. A malformed row or a repeated key exits 2 before anything prints. At enforcing points (`ci` by default, `pre-commit`, `review`), a truss without a baseline reports every finding and exits 1 on them; record the debt with `baseline` to hold a ratchet. At advisory points (`--point editor|hook|nightly`, or `$OVERTRUSS_POINT` when `--point` is omitted), findings print, an advisory note goes to stderr, and `check` exits 0 unless `--strict` (`-strict`) is passed. An unknown point exits 2.

`audit` and `map` count all of a ratchet's findings as existing debt, as the Go audit does. In the bundle the truss's catalog `mode` becomes `ratchet` and its `allowance` records the path, the allowed total and the grown and stale keys, or the error that made the file unreadable; the result outcome records `ratchet_baseline` with the number of rows.

## Audit and map

`overtruss-rust audit` runs every check over one load of the workspace and prints an inventory laid out like the Go CLI's. `--json` prints the `truss-result/v1` artifact instead. Findings are the expected content of an inventory, so the exit code is 1 only when a check could not run, such as a layer check whose declaration is invalid. A layer check in a workspace that declares no layers does not apply: it has no outcome, is listed under `excluded` with its reason in the JSON and under NOT AVAILABLE HERE in the text, and does not change the exit code. The map bundle keeps it in the catalog.

`overtruss-rust map` writes the `overtruss/map/v1` bundle to `.overtruss/map.json`, or to `--data FILE`. The bundle holds the catalog, the result, each occurrence and the module graph. A unit is a module that is the root of a file; a module declared inline belongs to the nearest such ancestor. The Go CLI writes the same shape, and `just contract-test` holds both to [the schema](../truss/schema/map-v1.schema.json). The interactive page will read this bundle once the shared pages land ([RFC-003](../docs-cms/rfcs/rfc-003-map-data-contract.md)).

## Limits

- Reachability starts from the exported API and follows resolved calls only. A call through a `dyn` value or a generic parameter reaches the trait method, which makes every implementation live; a call that resolves to one implementation makes that implementation and the trait method live, not the method's other implementations. Code a procedural macro or a build script would generate is absent, and the attribute paths above are matched by name, not resolved.
- A crate's exported surface is read from its own source. Items a build script writes and the crate `include!`s, as serde does for its `__private` module, are absent, so functions reached only through them are reported.
- A method is listed under the name of its implementation's self type: a struct, enum or union by name, a primitive such as `u8` by its own name, `dyn Trait` by the trait, any other type as rust-analyzer displays it, such as `[T]` or a generic parameter `T`, and a type the analysis cannot resolve, such as one a derive would generate (`ArchivedCachePolicy` from `#[derive(rkyv::Archive)]`), as the implementation writes it. This holds for implementations a `macro_rules!` macro writes, which name the type the macro was given.

- `unsafe` written inside a macro's input counts; `unsafe` that a `macro_rules!` body supplies does not, even when the macro is the workspace's own. Two occurrences of the same kind in the same item on one line count once. `unsafe extern` blocks and `unsafe` attributes such as `#[unsafe(no_mangle)]` are not counted.
- The blocking check follows only calls the analysis resolves. A call through a trait method, a `dyn` value or a generic parameter stops the search, and a provided trait method resolves to the trait: `stream.write_all(..)` on a `TcpStream` reads as `Write::write_all` and is missed. Code a procedural macro generates, such as `#[tokio::main]` or `#[async_trait]` bodies, is absent. `async` blocks written inside a macro's input, as with `tokio::select!`, do not make the function async. `std::sync::Mutex::lock` and `Path::exists` are deliberately not in the table.
- A blocking call in a closure that some other function later runs off the executor is reported unless that function is listed as an offload. A blocking call in the synchronous part of a function that holds an `async` block is not reported at that function; it is reported at an async function that calls it.
- The owned-tasks check reads the statement around a call. A handle bound to a name and never used, or dropped with `drop(handle)`, passes. A wrapper that spawns and returns the handle is checked at its callers only once it is listed under `spawn`.
- The lock-order check over-approximates identity and under-approximates guard lifetimes. Two instances of one type share a lock identity, so two different accounts' `balance` fields read as one lock, and a pair can be reported for instances that never contend. Guards stored in a struct, returned from a function, passed to another function or moved into a closure are followed only to the end of their syntactic scope, or not at all when assigned to a place; a guard dropped in one branch is still held after the branches join; a `match` that binds the guard out of `lock()` is a temporary. A lock reached through an index (`shards[i].lock()`), a local variable, a parameter, a method that returns a reference to it, or a `Deref` wrapper the analysis cannot resolve is not identified. Locks taken inside macros that procedural macros expand are absent. Condition variables, holding a guard across `.await`, and read guards that only deadlock with a queued writer are not modelled. A function that takes a lock somewhere in its body counts as taking it at every call, whatever branch the call takes.
- A baseline does not recognize a move: unsafe code moved to another crate is a new key and needs `--grow-reason`, where the Go CLI credits some moves between keys.

## Versions and releases

`overtruss-rust version` prints the Cargo package version, which the workspace sets in the root `Cargo.toml`. Releases use the repository's `vX.Y.Z` and `vX.Y.Z-rc.N` tags and publish one archive per target triple. See [Releasing](../docs/releasing.md).
