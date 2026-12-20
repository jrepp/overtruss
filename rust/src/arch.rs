//! The declared architecture of a workspace: its layers, the modules each
//! layer owns, and the effects a layer must not reach.
//!
//! The declaration lives in the root manifest under
//! `[workspace.metadata.overtruss.architecture]`, so Cargo carries it and no
//! second configuration file is needed.

use serde::Deserialize;
use std::collections::{BTreeMap, HashSet};
use std::fmt;

/// An observable interaction with the world outside the process's own memory.
#[derive(Copy, Clone, Debug, PartialEq, Eq, PartialOrd, Ord, Hash, Deserialize)]
#[serde(rename_all = "kebab-case")]
pub(crate) enum Effect {
    Clock,
    Env,
    Fs,
    Net,
    Process,
    Terminal,
}

impl Effect {
    /// Classifies a resolved function path outside the workspace.
    pub(crate) fn of(path: &str) -> Option<Self> {
        const PREFIXES: [(&str, Effect); 15] = [
            ("std::time::Instant::now", Effect::Clock),
            ("std::time::SystemTime::now", Effect::Clock),
            ("tokio::time::", Effect::Clock),
            ("std::env::", Effect::Env),
            ("std::fs::", Effect::Fs),
            ("tokio::fs::", Effect::Fs),
            ("std::net::", Effect::Net),
            ("tokio::net::", Effect::Net),
            ("std::process::Command::", Effect::Process),
            ("std::process::Child::", Effect::Process),
            ("std::process::exit", Effect::Process),
            ("std::process::abort", Effect::Process),
            ("tokio::process::", Effect::Process),
            ("std::io::stdio::", Effect::Terminal),
            ("std::path::Path::", Effect::Fs),
        ];
        const PATH_QUERIES: [&str; 9] = [
            "canonicalize",
            "exists",
            "is_dir",
            "is_file",
            "metadata",
            "read_dir",
            "read_link",
            "symlink_metadata",
            "try_exists",
        ];
        if path.starts_with("chrono::") && path.ends_with("::now") {
            return Some(Self::Clock);
        }
        if fs_accessor(path) {
            return None;
        }
        let (prefix, effect) = PREFIXES
            .iter()
            .find(|(prefix, _)| path.starts_with(prefix))?;
        if *prefix == "std::path::Path::" && !PATH_QUERIES.contains(&&path[prefix.len()..]) {
            return None;
        }
        Some(*effect)
    }
}

impl fmt::Display for Effect {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.write_str(match self {
            Self::Clock => "clock",
            Self::Env => "env",
            Self::Fs => "fs",
            Self::Net => "net",
            Self::Process => "process",
            Self::Terminal => "terminal",
        })
    }
}

/// The position of a layer in the declaration; a smaller rank is further out.
#[derive(Copy, Clone, PartialEq, Eq, PartialOrd, Ord)]
pub(crate) struct Rank(usize);

#[derive(Deserialize)]
#[serde(deny_unknown_fields, rename_all = "kebab-case")]
pub(crate) struct Layer {
    pub(crate) name: String,
    /// Module paths the layer owns; a path owns every module beneath it.
    units: Vec<String>,
    #[serde(default)]
    forbid_effects: Vec<Effect>,
    /// Modules of this layer may hold `unsafe` code. Once any layer says so,
    /// every other layer may not.
    #[serde(default)]
    allow_unsafe: bool,
}

impl Layer {
    pub(crate) fn allows_unsafe(&self) -> bool {
        self.allow_unsafe
    }

    pub(crate) fn forbids(&self, effect: Effect) -> bool {
        self.forbid_effects.contains(&effect)
    }

    pub(crate) fn forbidden(&self) -> &[Effect] {
        &self.forbid_effects
    }
}

#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
pub(crate) struct Architecture {
    /// Ordered from the outermost layer to the innermost.
    layers: Vec<Layer>,
    /// Path prefixes a project declares for each effect, beyond the built-in
    /// table.
    #[serde(default)]
    effects: BTreeMap<Effect, Vec<String>>,
}

impl Architecture {
    /// Whether the root manifest declares an architecture at all, valid or not.
    pub(crate) fn declared(workspace_metadata: &serde_json::Value) -> bool {
        workspace_metadata
            .pointer("/overtruss/architecture")
            .is_some()
    }

    /// Reads the declaration from the workspace metadata of `cargo metadata`.
    pub(crate) fn parse(workspace_metadata: &serde_json::Value) -> Result<Self, String> {
        const KEY: &str = "[workspace.metadata.overtruss.architecture]";
        let declared = workspace_metadata
            .pointer("/overtruss/architecture")
            .ok_or_else(|| {
                format!("no architecture is declared; add {KEY} to the root manifest")
            })?;
        let architecture: Self =
            serde_json::from_value(declared.clone()).map_err(|error| format!("{KEY}: {error}"))?;
        if architecture.layers.is_empty() {
            return Err(format!("{KEY}: declare at least one layer"));
        }
        for (effect, prefixes) in &architecture.effects {
            if prefixes.iter().any(String::is_empty) {
                return Err(format!("{KEY}: effects.{effect} has an empty path prefix"));
            }
        }
        let mut names = HashSet::new();
        let mut units = HashSet::new();
        for layer in &architecture.layers {
            if layer.name.is_empty() || !names.insert(&layer.name) {
                return Err(format!(
                    "{KEY}: layer name `{}` is empty or repeated",
                    layer.name
                ));
            }
            for unit in &layer.units {
                if unit.is_empty() || !units.insert(unit) {
                    return Err(format!("{KEY}: unit `{unit}` is empty or claimed twice"));
                }
            }
        }
        Ok(architecture)
    }

    /// Whether a resolved function path outside the workspace performs
    /// `effect`, by the built-in table or by a prefix the project declared.
    pub(crate) fn performs(&self, path: &str, effect: Effect) -> bool {
        Effect::of(path) == Some(effect)
            || self
                .effects
                .get(&effect)
                .is_some_and(|prefixes| prefixes.iter().any(|prefix| path.starts_with(prefix)))
    }

    /// Whether some layer declares `allow-unsafe`, which confines unsafe code.
    pub(crate) fn confines_unsafe(&self) -> bool {
        self.layers.iter().any(Layer::allows_unsafe)
    }

    /// Every declared unit, for checking that each names a real module.
    pub(crate) fn units(&self) -> impl Iterator<Item = &str> {
        self.layers
            .iter()
            .flat_map(|layer| layer.units.iter().map(String::as_str))
    }

    /// The layer owning a module: the one with the longest unit that is the
    /// module's path or an ancestor of it.
    pub(crate) fn layer_of(&self, module: &str) -> Option<(Rank, &Layer)> {
        self.layers
            .iter()
            .enumerate()
            .flat_map(|(rank, layer)| layer.units.iter().map(move |unit| (rank, layer, unit)))
            .filter(|(_, _, unit)| owns(unit, module))
            .max_by_key(|(_, _, unit)| unit.len())
            .map(|(rank, layer, _)| (Rank(rank), layer))
    }
}

/// Types of `std::fs` whose methods read only the value in hand: what a
/// `Metadata`, `FileType` or `Permissions` already holds, and the options a
/// `FileTimes` or `OpenOptions` collects before `OpenOptions::open` runs.
const FS_VALUES: [&str; 5] = [
    "std::fs::Metadata::",
    "std::fs::FileType::",
    "std::fs::Permissions::",
    "std::fs::FileTimes::",
    "std::fs::OpenOptions::",
];

/// Methods of `std::fs::DirEntry` that return what the directory listing
/// already read. `DirEntry::metadata` and `DirEntry::file_type` may ask the
/// file system again, so they are not listed.
const FS_ENTRY_ACCESSORS: [&str; 2] = ["std::fs::DirEntry::path", "std::fs::DirEntry::file_name"];

/// Whether a resolved `std::fs` path performs no file I/O, though the
/// module's other functions do.
fn fs_accessor(path: &str) -> bool {
    FS_ENTRY_ACCESSORS.contains(&path)
        || (path != "std::fs::OpenOptions::open"
            && FS_VALUES.iter().any(|prefix| path.starts_with(prefix)))
}

/// Resolved path prefixes of calls that block the calling thread on the
/// operating system: file, process and terminal I/O, sleeping, joining and
/// receiving. Standard library items are listed both where they are defined
/// and where they are re-exported.
const BLOCKING: [&str; 16] = [
    "std::fs::",
    "std::thread::sleep",
    "std::thread::functions::sleep",
    "std::thread::JoinHandle::join",
    "std::thread::join_handle::JoinHandle::join",
    "std::process::Command::output",
    "std::process::Command::status",
    "std::process::Child::wait",
    "std::sync::mpsc::Receiver::recv",
    "std::sync::mpsc::SyncSender::send",
    "std::sync::mpmc::Receiver::recv",
    "std::sync::mpmc::Sender::send",
    "std::io::stdio::Stdin::",
    "std::io::stdio::StdinLock::",
    "std::io::stdin",
    "std::io::stdio::stdin",
];

/// Socket types whose connecting, accepting, reading and writing methods
/// block; their other methods, such as `peer_addr`, do not.
const SOCKETS: [&str; 6] = [
    "std::net::TcpStream::",
    "std::net::tcp::TcpStream::",
    "std::net::TcpListener::",
    "std::net::tcp::TcpListener::",
    "std::net::UdpSocket::",
    "std::net::udp::UdpSocket::",
];

/// Method name prefixes of a socket that block: `connect_timeout`,
/// `read_exact`, `write_all`, `recv_from` and `send_to` among them.
const SOCKET_IO: [&str; 8] = [
    "connect", "accept", "incoming", "read", "write", "flush", "peek", "recv",
];

/// Calls that run a closure or function they receive away from the async
/// executor's threads, so a blocking call inside it is offloaded.
const OFFLOAD: [&str; 13] = [
    "tokio::task::spawn_blocking",
    "tokio::task::blocking::spawn_blocking",
    "tokio::task::block_in_place",
    "tokio::task::blocking::block_in_place",
    "tokio::runtime::Handle::spawn_blocking",
    "tokio::runtime::handle::Handle::spawn_blocking",
    "tokio::runtime::Runtime::spawn_blocking",
    "tokio::runtime::runtime::Runtime::spawn_blocking",
    "std::thread::spawn",
    "std::thread::functions::spawn",
    "std::thread::Builder::spawn",
    "std::thread::builder::Builder::spawn",
    "std::thread::scoped::Scope::spawn",
];

/// Calls that start a task or thread and return the handle that owns it.
const SPAWN: [&str; 16] = [
    "tokio::spawn",
    "tokio::task::spawn",
    "tokio::task::spawn_blocking",
    "tokio::task::blocking::spawn_blocking",
    "tokio::task::spawn_local",
    "tokio::task::local::spawn_local",
    "tokio::runtime::Handle::spawn",
    "tokio::runtime::Handle::spawn_blocking",
    "tokio::runtime::handle::Handle::spawn",
    "tokio::runtime::handle::Handle::spawn_blocking",
    "tokio::runtime::Runtime::spawn",
    "tokio::runtime::runtime::Runtime::spawn",
    "std::thread::spawn",
    "std::thread::functions::spawn",
    "std::thread::Builder::spawn",
    "std::thread::builder::Builder::spawn",
];

/// Lock types whose `lock`, `read`, `write` and `try_*` methods return a
/// guard that excludes other holders until it drops, by the path at which
/// their methods resolve: the module that defines the type, followed by its
/// name. `parking_lot`'s locks are `lock_api` types, so they resolve there.
/// Standard library items are listed both where they are defined and where
/// they are re-exported.
const LOCKS: [&str; 16] = [
    "std::sync::Mutex",
    "std::sync::RwLock",
    "std::sync::poison::mutex::Mutex",
    "std::sync::poison::rwlock::RwLock",
    "std::sync::mutex::Mutex",
    "std::sync::rwlock::RwLock",
    "std::sync::nonpoison::mutex::Mutex",
    "std::sync::nonpoison::rwlock::RwLock",
    "std::sync::reentrant_lock::ReentrantLock",
    "tokio::sync::Mutex",
    "tokio::sync::RwLock",
    "tokio::sync::mutex::Mutex",
    "tokio::sync::rwlock::RwLock",
    "lock_api::mutex::Mutex",
    "lock_api::rwlock::RwLock",
    "lock_api::remutex::ReentrantMutex",
];

/// How a call of a lock's method takes it.
#[derive(Copy, Clone, PartialEq, Eq)]
pub(crate) enum Acquire {
    /// Waits until the lock is free: `lock`, `read`, `write`, their
    /// `blocking_` and `_owned` forms, and `upgradable_read`.
    Waits,
    /// Returns at once when the lock is taken: `try_lock`, `try_read`,
    /// `try_write` and their variants. It cannot wait for another holder, so
    /// it never closes a cycle, though the guard it returns is held.
    Tries,
}

/// The calls a project adds to the built-in concurrency tables, declared in
/// the root manifest under `[workspace.metadata.overtruss.concurrency]`.
#[derive(Deserialize, Default)]
#[serde(deny_unknown_fields)]
pub(crate) struct Concurrency {
    /// Path prefixes of calls that block.
    #[serde(default)]
    blocking: Vec<String>,
    /// Calls, or modules owning them, that run a closure off the executor.
    #[serde(default)]
    offload: Vec<String>,
    /// Calls, or modules owning them, that return a task or thread handle.
    #[serde(default)]
    spawn: Vec<String>,
    /// Lock types, or modules owning them, beyond the built-in table.
    #[serde(default)]
    locks: Vec<String>,
}

impl Concurrency {
    /// Reads the optional declaration; an absent table adds nothing.
    pub(crate) fn parse(workspace_metadata: &serde_json::Value) -> Result<Self, String> {
        const KEY: &str = "[workspace.metadata.overtruss.concurrency]";
        let Some(declared) = workspace_metadata.pointer("/overtruss/concurrency") else {
            return Ok(Self::default());
        };
        let tables: Self =
            serde_json::from_value(declared.clone()).map_err(|error| format!("{KEY}: {error}"))?;
        for (name, entries) in [
            ("blocking", &tables.blocking),
            ("offload", &tables.offload),
            ("spawn", &tables.spawn),
            ("locks", &tables.locks),
        ] {
            if entries.iter().any(String::is_empty) {
                return Err(format!("{KEY}: {name} has an empty path"));
            }
        }
        Ok(tables)
    }

    /// Whether a call to the function at `path` blocks its thread.
    pub(crate) fn blocks(&self, path: &str) -> bool {
        let socket_io = SOCKETS.iter().any(|socket| {
            path.strip_prefix(socket).is_some_and(|method| {
                SOCKET_IO.iter().any(|io| method.starts_with(io))
                    || method == "send"
                    || method.starts_with("send_")
            })
        });
        let listed = |prefix: &str| path.starts_with(prefix);
        socket_io
            || (!fs_accessor(path) && BLOCKING.iter().copied().any(listed))
            || self.blocking.iter().map(String::as_str).any(listed)
    }

    /// Whether the function at `path` runs the closure it receives off the
    /// async executor.
    pub(crate) fn offloads(&self, path: &str) -> bool {
        listed(&OFFLOAD, &self.offload, path)
    }

    /// Whether the function at `path` starts a task or thread and returns its handle.
    pub(crate) fn spawns(&self, path: &str) -> bool {
        listed(&SPAWN, &self.spawn, path)
    }

    /// How a call of the method at `path` takes a lock, when its type is a
    /// lock of the built-in or declared table and the method acquires it.
    pub(crate) fn acquires(&self, path: &str) -> Option<Acquire> {
        let (owner, method) = path.rsplit_once("::")?;
        if !listed(&LOCKS, &self.locks, owner) {
            return None;
        }
        let waits = matches!(
            method,
            "lock"
                | "read"
                | "write"
                | "blocking_lock"
                | "blocking_read"
                | "blocking_write"
                | "lock_owned"
                | "read_owned"
                | "write_owned"
                | "upgradable_read"
        );
        if waits {
            Some(Acquire::Waits)
        } else if method.starts_with("try_") {
            Some(Acquire::Tries)
        } else {
            None
        }
    }
}

/// Whether a built-in or declared entry is `path` or a module that owns it.
fn listed(built_in: &[&str], declared: &[String], path: &str) -> bool {
    built_in
        .iter()
        .copied()
        .chain(declared.iter().map(String::as_str))
        .any(|entry| owns(entry, path))
}

/// Foreign items a project exposes on purpose, declared in the root manifest
/// under `[workspace.metadata.overtruss.owned-api-types]`.
#[derive(Deserialize, Default)]
#[serde(deny_unknown_fields)]
pub(crate) struct OwnedApi {
    /// Item paths, or crate or module paths that own items.
    allow: Vec<String>,
}

impl OwnedApi {
    /// Reads the optional declaration; an absent table allows nothing.
    pub(crate) fn parse(workspace_metadata: &serde_json::Value) -> Result<Self, String> {
        const KEY: &str = "[workspace.metadata.overtruss.owned-api-types]";
        let Some(declared) = workspace_metadata.pointer("/overtruss/owned-api-types") else {
            return Ok(Self::default());
        };
        let api: Self =
            serde_json::from_value(declared.clone()).map_err(|error| format!("{KEY}: {error}"))?;
        let mut seen = HashSet::new();
        for entry in &api.allow {
            if entry.is_empty() || !seen.insert(entry) {
                return Err(format!("{KEY}: allow entry `{entry}` is empty or repeated"));
            }
        }
        Ok(api)
    }

    /// Whether an allow entry is `item` or a module that owns it.
    pub(crate) fn allows(&self, item: &str) -> bool {
        self.allow.iter().any(|entry| owns(entry, item))
    }
}

/// Built-in procedural-macro dispatch attributes that mark the annotated
/// function as live without per-project configuration (such as rmcp's
/// `#[tool]` and `#[tool_router]`).
const DISPATCH_ATTRIBUTES: &[&str] = &["tool", "tool_router"];

/// Functions a project declares live for reachability, in the root manifest
/// under `[workspace.metadata.overtruss.reachability]`: either explicit
/// function/module/type paths under `allow` or procedural-macro dispatch
/// attributes under `attributes` (extending the built-in `tool` and
/// `tool_router` markers).
#[derive(Deserialize, Default)]
#[serde(deny_unknown_fields)]
pub(crate) struct Reachability {
    /// Function paths, or the module or type paths that own them.
    #[serde(default)]
    allow: Vec<String>,
    /// Additional attribute names or paths that mark an annotated function live.
    #[serde(default)]
    attributes: Vec<String>,
}

impl Reachability {
    /// Reads the optional declaration; an absent table keeps only the built-ins.
    pub(crate) fn parse(workspace_metadata: &serde_json::Value) -> Result<Self, String> {
        const KEY: &str = "[workspace.metadata.overtruss.reachability]";
        let Some(declared) = workspace_metadata.pointer("/overtruss/reachability") else {
            return Ok(Self::default());
        };
        let reachability: Self =
            serde_json::from_value(declared.clone()).map_err(|error| format!("{KEY}: {error}"))?;
        let mut seen_allow = HashSet::new();
        for entry in &reachability.allow {
            if entry.is_empty() || !seen_allow.insert(entry) {
                return Err(format!("{KEY}: allow entry `{entry}` is empty or repeated"));
            }
        }
        let mut seen_attrs = HashSet::new();
        for entry in &reachability.attributes {
            let invalid = entry.is_empty()
                || entry.chars().any(char::is_whitespace)
                || entry.split("::").any(str::is_empty);
            if invalid || !seen_attrs.insert(entry) {
                return Err(format!(
                    "{KEY}: attributes entry `{entry}` is empty, malformed or repeated"
                ));
            }
        }
        Ok(reachability)
    }

    /// Whether an allow entry is `function` or a module or type that owns it.
    pub(crate) fn allows(&self, function: &str) -> bool {
        self.allow.iter().any(|entry| owns(entry, function))
    }

    /// Whether any attribute written on a function matches a built-in or
    /// workspace-configured dispatch attribute.
    pub(crate) fn dispatches(&self, attributes: &[String]) -> bool {
        attributes.iter().any(|attr| {
            DISPATCH_ATTRIBUTES
                .iter()
                .copied()
                .chain(self.attributes.iter().map(String::as_str))
                .any(|pattern| attribute_matches(pattern, attr))
        })
    }
}

/// Whether `pattern` matches `attribute`: a bare name such as `tool` matches
/// `tool` or any `...::tool`; a qualified path such as `tauri::command` matches
/// `tauri::command` or `...::tauri::command`.
fn attribute_matches(pattern: &str, attribute: &str) -> bool {
    if pattern.contains("::") {
        attribute == pattern
            || attribute
                .strip_suffix(pattern)
                .is_some_and(|prefix| prefix.ends_with("::"))
    } else {
        attribute.rsplit("::").next() == Some(pattern)
    }
}

/// Whether `unit` is `module` or one of its ancestors.
pub(crate) fn owns(unit: &str, module: &str) -> bool {
    module
        .strip_prefix(unit)
        .is_some_and(|rest| rest.is_empty() || rest.starts_with("::"))
}
