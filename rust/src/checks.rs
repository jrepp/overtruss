//! Architecture and reachability rules over the facts of a whole workspace.

use crate::arch::{Acquire, Architecture, Concurrency, Effect, OwnedApi, Reachability};
use crate::catalog::{Finding, Truss};
use crate::facts::{
    Acquisition, Call, Callee, Dispatch, Facts, FunctionId, Holding, ItemKind, ModuleId, Shape,
    Site, TargetKind, Unsafe, UnsafeKind,
};
use std::collections::{BTreeMap, BTreeSet, HashMap, HashSet, VecDeque};

/// Runs one truss and returns its findings, sorted and unique.
pub(crate) fn findings(
    truss: Truss,
    facts: &Facts,
    workspace_metadata: &serde_json::Value,
) -> Result<Vec<Finding>, String> {
    let declared = || -> Result<Architecture, String> {
        let architecture = Architecture::parse(workspace_metadata)?;
        for unit in architecture.units() {
            if !facts.modules.iter().any(|module| module.path == unit) {
                return Err(format!(
                    "declared unit `{unit}` names no module of the workspace"
                ));
            }
        }
        Ok(architecture)
    };
    let mut findings = match truss {
        Truss::DeclaredLayers => declared_layers(facts, &declared()?),
        Truss::LayeredImports => layered_imports(facts, &declared()?),
        Truss::EffectFreeLayers => effect_free_layers(facts, &declared()?),
        Truss::AcyclicModules => acyclic_modules(facts),
        Truss::OwnedApiTypes => owned_api_types(facts, &OwnedApi::parse(workspace_metadata)?),
        Truss::UnreachableCode => {
            unreachable_code(facts, &Reachability::parse(workspace_metadata)?)
        }
        Truss::TypedApiErrors => typed_api_errors(facts),
        Truss::PublicItemsHaveOutsideUsers => {
            public_items_have_outside_users(facts, &Reachability::parse(workspace_metadata)?)
        }
        Truss::UnsafeBudget => unsafe_budget(facts),
        Truss::UnsafeInDeclaredLayers => unsafe_in_declared_layers(facts, &declared()?),
        Truss::BlockingInAsync => {
            blocking_in_async(facts, &Concurrency::parse(workspace_metadata)?)
        }
        Truss::OwnedTasks => owned_tasks(facts, &Concurrency::parse(workspace_metadata)?),
        Truss::ConsistentLockOrder => {
            consistent_lock_order(facts, &Concurrency::parse(workspace_metadata)?)
        }
        _ => return Err(format!("{} does not read program facts", truss.code())),
    };
    findings.sort();
    findings.dedup();
    Ok(findings)
}

/// Why a truss does not apply to a workspace, when it does not: a layer
/// check where no architecture is declared. A run over every truss leaves it
/// out with this reason; naming it explicitly is still invalid input.
pub(crate) fn exclusion(truss: Truss, workspace_metadata: &serde_json::Value) -> Option<String> {
    (truss.needs_architecture() && !Architecture::declared(workspace_metadata)).then(|| {
        "no architecture is declared; add [workspace.metadata.overtruss.architecture] to the root manifest"
            .to_owned()
    })
}

/// Checks every declaration the trusses read from the root manifest before
/// the program is loaded, so invalid input fails fast. Whether a declared
/// unit names a module is known only once the program is loaded.
pub(crate) fn validate(
    trusses: &[Truss],
    workspace_metadata: &serde_json::Value,
) -> Result<(), String> {
    for truss in trusses {
        if truss.needs_architecture() {
            Architecture::parse(workspace_metadata)?;
        }
        match truss {
            Truss::OwnedApiTypes => {
                OwnedApi::parse(workspace_metadata)?;
            }
            Truss::UnreachableCode | Truss::PublicItemsHaveOutsideUsers => {
                Reachability::parse(workspace_metadata)?;
            }
            Truss::BlockingInAsync | Truss::OwnedTasks | Truss::ConsistentLockOrder => {
                Concurrency::parse(workspace_metadata)?;
            }
            _ => {}
        }
    }
    Ok(())
}

/// A finding at a source position inside `module`. The baseline counts it
/// under the module, so a truss takes a baseline like any other.
fn found_at(site: &Site, module: &str, what: String) -> Finding {
    Finding {
        text: format!("{site} {what}"),
        file: Some(site.file.clone()),
        line: site.line,
        module: Some(module.to_owned()),
        key: Some(module.to_owned()),
    }
}

fn declared_layers(facts: &Facts, architecture: &Architecture) -> Vec<Finding> {
    facts
        .modules
        .iter()
        .filter(|module| !module.test_only && architecture.layer_of(&module.path).is_none())
        .map(|module| Finding {
            text: format!("{} (module belongs to no declared layer)", module.path),
            // A module has no line of its own; the map places it by its unit.
            file: None,
            line: 0,
            module: Some(module.path.clone()),
            key: Some(module.path.clone()),
        })
        .collect()
}

fn layered_imports(facts: &Facts, architecture: &Architecture) -> Vec<Finding> {
    let mut findings = Vec::new();
    for edge in facts.uses.iter().filter(|edge| !edge.test) {
        let (from, to) = (facts.module(edge.from), facts.module(edge.to));
        if from.test_only || to.test_only {
            continue;
        }
        let (Some((inner, layer)), Some((outer, owner))) = (
            architecture.layer_of(&from.path),
            architecture.layer_of(&to.path),
        ) else {
            continue;
        };
        if inner > outer {
            findings.push(found_at(
                &edge.site,
                &from.path,
                format!(
                    "{} -> {} (layer {} depends outward on layer {})",
                    from.path, edge.item, layer.name, owner.name
                ),
            ));
        }
    }
    findings
}

/// Reports one shortest cycle for each group of mutually dependent modules.
/// A module naming its own descendants is containment, not a dependency.
fn acyclic_modules(facts: &Facts) -> Vec<Finding> {
    let mut edges: BTreeMap<ModuleId, BTreeMap<ModuleId, &Site>> = BTreeMap::new();
    for edge in facts.uses.iter().filter(|edge| !edge.test) {
        let (from, to) = (facts.module(edge.from), facts.module(edge.to));
        if from.krate != to.krate
            || from.test_only
            || to.test_only
            || facts.encloses(edge.from, edge.to)
        {
            continue;
        }
        edges
            .entry(edge.from)
            .or_default()
            .entry(edge.to)
            .or_insert(&edge.site);
    }
    let mut ordered: Vec<_> = edges.keys().copied().collect();
    ordered.sort_by_key(|id| &facts.module(*id).path);
    let mut reported: HashSet<ModuleId> = HashSet::new();
    let mut findings = Vec::new();
    for start in ordered {
        if reported.contains(&start) {
            continue;
        }
        let Some(cycle) = shortest_cycle(&edges, start) else {
            continue;
        };
        reported.extend(reachable_both_ways(&edges, start));
        let site = edges[&cycle[0]][&cycle[1]];
        let names: Vec<_> = cycle
            .iter()
            .map(|id| facts.module(*id).path.as_str())
            .collect();
        findings.push(found_at(
            site,
            names[0],
            format!("{} (module cycle)", names.join(" -> ")),
        ));
    }
    findings
}

type ModuleEdges<'a> = BTreeMap<ModuleId, BTreeMap<ModuleId, &'a Site>>;

/// The shortest path from `start` back to itself, with `start` at both ends.
fn shortest_cycle(edges: &ModuleEdges<'_>, start: ModuleId) -> Option<Vec<ModuleId>> {
    let mut previous: HashMap<ModuleId, ModuleId> = HashMap::new();
    let mut queue = VecDeque::from([start]);
    while let Some(module) = queue.pop_front() {
        for next in edges.get(&module).into_iter().flat_map(BTreeMap::keys) {
            if *next == start {
                let mut cycle = vec![start, module];
                let mut current = module;
                while current != start {
                    current = previous[&current];
                    cycle.push(current);
                }
                cycle.reverse();
                return Some(cycle);
            }
            if !previous.contains_key(next) {
                previous.insert(*next, module);
                queue.push_back(*next);
            }
        }
    }
    None
}

/// The modules that reach `start` and that `start` reaches: its cycle group.
fn reachable_both_ways(edges: &ModuleEdges<'_>, start: ModuleId) -> HashSet<ModuleId> {
    let forward = |from: ModuleId| -> HashSet<ModuleId> {
        let mut seen = HashSet::from([from]);
        let mut queue = VecDeque::from([from]);
        while let Some(module) = queue.pop_front() {
            for next in edges.get(&module).into_iter().flat_map(BTreeMap::keys) {
                if seen.insert(*next) {
                    queue.push_back(*next);
                }
            }
        }
        seen
    };
    let ahead = forward(start);
    ahead
        .iter()
        .copied()
        .filter(|module| forward(*module).contains(&start))
        .collect()
}

fn calls_by_caller(facts: &Facts) -> HashMap<FunctionId, Vec<&Callee>> {
    let mut calls: HashMap<FunctionId, Vec<&Callee>> = HashMap::new();
    for call in &facts.calls {
        if let Some(from) = call.from {
            calls.entry(from).or_default().push(&call.to);
        }
    }
    calls
}

/// A function in a layer that forbids an effect is reported when it calls the
/// effect itself, or calls a function outside such layers that reaches it.
/// A call to a trait method stops there: the implementation an outer layer
/// supplies is the intended way to perform the effect.
fn effect_free_layers(facts: &Facts, architecture: &Architecture) -> Vec<Finding> {
    let calls = calls_by_caller(facts);
    let performs = |path: &str, effect: Effect| architecture.performs(path, effect);
    let forbids = |function: FunctionId, effect: Effect| {
        let module = facts.module(facts.function(function).module);
        architecture
            .layer_of(&module.path)
            .is_some_and(|(_, layer)| layer.forbids(effect))
    };
    let mut findings = Vec::new();
    for (index, function) in facts.functions.iter().enumerate() {
        let id = FunctionId(index);
        let module = facts.module(function.module);
        let (Some(site), Some((_, layer)), false) = (
            &function.site,
            architecture.layer_of(&module.path),
            function.test,
        ) else {
            continue;
        };
        for effect in layer.forbidden() {
            let mut chains = BTreeSet::new();
            for callee in calls.get(&id).into_iter().flatten() {
                match callee {
                    Callee::External(path) if performs(path, *effect) => {
                        chains.insert(vec![path.clone()]);
                    }
                    Callee::Local(next) if !forbids(*next, *effect) => {
                        chains.extend(witness(facts, &calls, *next, *effect, &forbids, &performs));
                    }
                    _ => {}
                }
            }
            if let Some(chain) = chains
                .into_iter()
                .min_by_key(|chain| (chain.len(), chain.clone()))
            {
                findings.push(found_at(
                    site,
                    &module.path,
                    format!(
                        "{} reaches {effect} through {} (layer {} forbids {effect})",
                        function.path,
                        chain.join(" -> "),
                        layer.name
                    ),
                ));
            }
        }
    }
    // A `static` or `const` initializer runs no function of its own, yet the
    // closure or function it names performs the effect when the item is used.
    // A function compiled out by an inactive `cfg` is read the same way.
    for call in facts.calls.iter().filter(|call| call.from.is_none()) {
        let module = facts.module(call.module);
        let Some((_, layer)) = architecture.layer_of(&module.path) else {
            continue;
        };
        if module.test_only {
            continue;
        }
        for effect in layer.forbidden() {
            let chain = match &call.to {
                Callee::External(path) if performs(path, *effect) => Some(vec![path.clone()]),
                Callee::Local(next) if !forbids(*next, *effect) => {
                    witness(facts, &calls, *next, *effect, &forbids, &performs)
                }
                _ => None,
            };
            if let Some(chain) = chain {
                findings.push(found_at(
                    &call.site,
                    &module.path,
                    format!(
                        "{} reaches {effect} through {} in an item initializer or under an inactive cfg (layer {} forbids {effect})",
                        module.path,
                        chain.join(" -> "),
                        layer.name
                    ),
                ));
            }
        }
    }
    findings
}

/// The shortest call chain from `start` to a function with the effect.
fn witness(
    facts: &Facts,
    calls: &HashMap<FunctionId, Vec<&Callee>>,
    start: FunctionId,
    effect: Effect,
    forbids: &dyn Fn(FunctionId, Effect) -> bool,
    performs: &dyn Fn(&str, Effect) -> bool,
) -> Option<Vec<String>> {
    let mut previous: HashMap<FunctionId, FunctionId> = HashMap::new();
    let mut queue = VecDeque::from([start]);
    let mut seen = HashSet::from([start]);
    while let Some(function) = queue.pop_front() {
        let mut callees: Vec<_> = calls.get(&function).into_iter().flatten().collect();
        callees.sort_by_key(|callee| match callee {
            Callee::External(path) => path.clone(),
            Callee::Local(id) => facts.function(*id).path.clone(),
        });
        for callee in callees {
            match callee {
                Callee::External(path) if performs(path, effect) => {
                    let mut chain = vec![path.clone(), facts.function(function).path.clone()];
                    let mut current = function;
                    while current != start {
                        current = previous[&current];
                        chain.push(facts.function(current).path.clone());
                    }
                    chain.reverse();
                    return Some(chain);
                }
                Callee::Local(next) if !forbids(*next, effect) && seen.insert(*next) => {
                    previous.insert(*next, function);
                    queue.push_back(*next);
                }
                _ => {}
            }
        }
    }
    None
}

fn owned_api_types(facts: &Facts, allowed: &OwnedApi) -> Vec<Finding> {
    facts
        .exposures
        .iter()
        .filter(|exposure| {
            !std::iter::once(&exposure.foreign)
                .chain(&exposure.aliases)
                .any(|path| allowed.allows(path))
        })
        .map(|exposure| {
            let noun = match exposure.kind {
                ItemKind::Type => "type",
                ItemKind::Function => "function",
                ItemKind::Module => "module",
                ItemKind::Macro => "macro",
                ItemKind::Item => "item",
            };
            found_at(
                &exposure.site,
                &facts.module(exposure.module).path,
                format!(
                    "{} exposes {} ({noun} owned by another package)",
                    exposure.item, exposure.foreign
                ),
            )
        })
        .collect()
}

/// The functions reached from `roots`. An implementation of a workspace trait
/// method is reached when that method is; an implementation of an outside
/// trait is reached by code this analysis cannot see, so it is always live.
/// A trait method is reached when one of its implementations is, as a call
/// that resolves to the implementation calls the method; that does not make
/// the method's other implementations live.
fn reached(
    facts: &Facts,
    roots: impl Iterator<Item = FunctionId>,
    tests: bool,
) -> HashSet<FunctionId> {
    let calls = calls_by_caller(facts);
    let mut implementations: HashMap<FunctionId, Vec<FunctionId>> = HashMap::new();
    // Each entry says whether reaching it also reaches the implementations.
    let mut queue = VecDeque::new();
    let follow = |id: FunctionId| tests || !facts.function(id).test;
    for (index, function) in facts.functions.iter().enumerate() {
        let id = FunctionId(index);
        match function.dispatch {
            Some(Dispatch::Local(method)) => implementations.entry(method).or_default().push(id),
            Some(Dispatch::External) if follow(id) => queue.push_back((id, true)),
            _ => {}
        }
    }
    queue.extend(roots.map(|id| (id, true)));
    let mut live = HashSet::new();
    let mut dispatched = HashSet::new();
    while let Some((function, dispatches)) = queue.pop_front() {
        if !follow(function) {
            continue;
        }
        if dispatches && dispatched.insert(function) {
            let implementing = implementations.get(&function).into_iter().flatten();
            queue.extend(implementing.map(|id| (*id, true)));
        }
        if !live.insert(function) {
            continue;
        }
        if let Some(Dispatch::Local(method)) = facts.function(function).dispatch {
            queue.push_back((method, false));
        }
        for callee in calls.get(&function).into_iter().flatten() {
            if let Callee::Local(next) = callee {
                queue.push_back((*next, true));
            }
        }
    }
    live
}

/// The workspace functions that attributes name for a procedural macro,
/// such as serde's `deserialize_with = "parse"`. A path matches a function
/// of the same crate whose path ends with it; `with = "module"` names the
/// module's `serialize` and `deserialize`. A wrong match only keeps a
/// function live.
fn named_by_attributes(facts: &Facts) -> Vec<FunctionId> {
    let mut by_name: HashMap<&str, Vec<FunctionId>> = HashMap::new();
    for (index, function) in facts.functions.iter().enumerate() {
        let name = function.path.rsplit("::").next().unwrap_or_default();
        by_name.entry(name).or_default().push(FunctionId(index));
    }
    let mut named = BTreeSet::new();
    for reference in &facts.attribute_paths {
        let module = facts.module(reference.module);
        if module.test_only {
            continue;
        }
        let last = reference.path.rsplit("::").next().unwrap_or_default();
        let candidates = [
            (last, format!("::{}", reference.path)),
            ("serialize", format!("::{}::serialize", reference.path)),
            ("deserialize", format!("::{}::deserialize", reference.path)),
        ];
        for (name, suffix) in &candidates {
            for id in by_name.get(name).into_iter().flatten() {
                let function = facts.function(*id);
                if facts.module(function.module).krate == module.krate
                    && function.path.ends_with(suffix.as_str())
                {
                    named.insert(*id);
                }
            }
        }
    }
    named.into_iter().collect()
}

/// The functions product code reaches. Roots are binary entry points, the
/// public API of a publishable library or procedural macro, anything named
/// outside a function body, functions attributes name, and the functions a
/// project declares live.
fn product_live(facts: &Facts, allowed: &Reachability) -> HashSet<FunctionId> {
    let ids = (0..facts.functions.len()).map(FunctionId);
    let named_by_items = facts
        .calls
        .iter()
        .filter(|call| call.from.is_none())
        .filter_map(|call| match call.to {
            Callee::Local(id) => Some(id),
            Callee::External(_) => None,
        });
    let product = ids.filter(|id| {
        let function = facts.function(*id);
        let module = facts.module(function.module);
        let api = function.public
            && module.publishable
            && matches!(module.target, TargetKind::Lib | TargetKind::ProcMacro);
        !function.test && (function.entry || api)
    });
    let roots = product
        .chain(named_by_items)
        .chain(named_by_attributes(facts))
        .chain(declared_live(facts, allowed));
    reached(facts, roots, false)
}

/// The functions a project or dispatch attribute marks live: procedural-macro
/// dispatch attributes (built-in `tool` / `tool_router` plus
/// `[workspace.metadata.overtruss.reachability] attributes`) and explicit
/// `allow` paths.
fn declared_live(facts: &Facts, allowed: &Reachability) -> Vec<FunctionId> {
    (0..facts.functions.len())
        .map(FunctionId)
        .filter(|id| {
            let function = facts.function(*id);
            !function.test
                && (allowed.allows(&function.path) || allowed.dispatches(&function.attributes))
        })
        .collect()
}

fn unreachable_code(facts: &Facts, allowed: &Reachability) -> Vec<Finding> {
    let ids = || (0..facts.functions.len()).map(FunctionId);
    let live = product_live(facts, allowed);
    let tested = reached(facts, ids().filter(|id| facts.function(*id).test), true);
    let mut findings = Vec::new();
    for id in ids() {
        let function = facts.function(id);
        let Some(site) = &function.site else {
            continue;
        };
        if function.test || live.contains(&id) {
            continue;
        }
        let reason = if tested.contains(&id) {
            "only tests reach it"
        } else {
            "no binary or published API reaches it"
        };
        findings.push(found_at(
            site,
            &facts.module(function.module).path,
            format!("{} ({reason})", function.path),
        ));
    }
    findings
}

/// The crates the language ships; their paths name the standard vocabulary.
const STANDARD_CRATES: [&str; 3] = ["core", "alloc", "std"];

/// Whether `path` names `item` as the standard library defines it.
fn is_standard(path: &str, item: &str) -> bool {
    let mut parts = path.split("::");
    parts
        .next()
        .is_some_and(|krate| STANDARD_CRATES.contains(&krate))
        && path.rsplit("::").next() == Some(item)
}

/// The error type of a returned `Result`, when it is erased so that a caller
/// cannot match on it. Aliases are already resolved by the time a type is read.
fn erased_error(returned: &Shape) -> Option<String> {
    let Shape::Adt { path, args } = returned else {
        return None;
    };
    if !is_standard(path, "Result") {
        return None;
    }
    let error = args.get(1)?;
    let erased = match error {
        Shape::Adt { path, args } if is_standard(path, "Box") => {
            matches!(args.first(), Some(Shape::Dyn(object)) if is_standard(object, "Error"))
        }
        Shape::Adt { path, .. } => {
            is_standard(path, "String") || path == "anyhow::Error" || path == "eyre::Report"
        }
        Shape::Ref(inner) => matches!(**inner, Shape::Str),
        Shape::Dyn(_) | Shape::Str | Shape::Other => false,
    };
    erased.then(|| render(error))
}

/// A type as a reader writes it: standard items by name, others by path.
fn render(shape: &Shape) -> String {
    let name = |path: &str| {
        if is_standard(path, path.rsplit("::").next().unwrap_or_default()) {
            path.rsplit("::").next().unwrap_or_default().to_owned()
        } else {
            path.to_owned()
        }
    };
    match shape {
        Shape::Adt { path, args } if is_standard(path, "Box") => {
            format!(
                "{}<{}>",
                name(path),
                args.first().map_or_else(String::new, render)
            )
        }
        Shape::Adt { path, .. } => name(path),
        Shape::Dyn(path) => format!("dyn {}", name(path)),
        Shape::Str => "str".to_owned(),
        Shape::Ref(inner) => format!("&{}", render(inner)),
        Shape::Other => "_".to_owned(),
    }
}

/// A public function of a publishable library returns `Result` with an error
/// a caller cannot match on.
fn typed_api_errors(facts: &Facts) -> Vec<Finding> {
    facts
        .returns
        .iter()
        .filter_map(|returned| {
            let function = facts.function(returned.function);
            let module = facts.module(function.module);
            if !function.public
                || function.test
                || function.dispatch.is_some()
                || !module.publishable
                || module.target != TargetKind::Lib
                || module.test_only
            {
                return None;
            }
            let error = erased_error(&returned.shape)?;
            Some(found_at(
                function.site.as_ref()?,
                &module.path,
                format!(
                    "{} returns Result<_, {error}> (callers cannot match an erased error)",
                    function.path
                ),
            ))
        })
        .collect()
}

/// A public function of a library that cannot have outside callers, which
/// product code reaches, but which no other crate of the workspace names.
/// A function nothing reaches is `unreachable-code`'s to report.
fn public_items_have_outside_users(facts: &Facts, allowed: &Reachability) -> Vec<Finding> {
    let live = product_live(facts, allowed);
    let mut outside: HashSet<FunctionId> = HashSet::new();
    for call in &facts.calls {
        let Callee::Local(callee) = call.to else {
            continue;
        };
        let (from, to) = (
            facts.module(call.module),
            facts.module(facts.function(callee).module),
        );
        if from.krate != to.krate && !from.test_only {
            outside.insert(callee);
        }
    }
    live.iter()
        .filter_map(|id| {
            let function = facts.function(*id);
            let module = facts.module(function.module);
            if !function.public
                || function.test
                || function.entry
                || function.trait_item
                || function.dispatch.is_some()
                || module.publishable
                || module.target != TargetKind::Lib
                || module.test_only
                || outside.contains(id)
            {
                return None;
            }
            Some(found_at(
                function.site.as_ref()?,
                &module.path,
                format!("{} (public, used only inside its own crate)", function.path),
            ))
        })
        .collect()
}

/// The `unsafe` code of production modules; tests are out of scope.
fn production_unsafe(facts: &Facts) -> impl Iterator<Item = &Unsafe> {
    facts.unsafety.iter().filter(|found| {
        !found.test
            && !facts.module(found.module).test_only
            && found
                .function
                .is_none_or(|function| !facts.function(function).test)
    })
}

/// An `unsafe` occurrence as a reader names it.
fn describe(found: &Unsafe, module: &str) -> String {
    match found.kind {
        UnsafeKind::Block => format!("unsafe block in {}", found.item),
        UnsafeKind::Fn => format!("unsafe fn {}", found.item),
        UnsafeKind::Impl => format!("unsafe impl {} in {module}", found.item),
        UnsafeKind::Trait => format!("unsafe trait {}", found.item),
    }
}

/// Each `unsafe` block, function, implementation and trait, keyed by the crate
/// that holds it so a baseline can allow a count per crate.
fn unsafe_budget(facts: &Facts) -> Vec<Finding> {
    production_unsafe(facts)
        .map(|found| {
            let module = &facts.module(found.module).path;
            let krate = module.split("::").next().unwrap_or_default();
            let mut finding = found_at(
                &found.site,
                module,
                format!(
                    "{} (unsafe code counts against crate {krate}'s budget)",
                    describe(found, module)
                ),
            );
            finding.key = Some(krate.to_owned());
            finding
        })
        .collect()
}

/// Once a layer declares `allow-unsafe`, `unsafe` code in a module of any
/// other layer is reported. A module no layer owns is `declared-layers`' concern.
fn unsafe_in_declared_layers(facts: &Facts, architecture: &Architecture) -> Vec<Finding> {
    if !architecture.confines_unsafe() {
        return Vec::new();
    }
    production_unsafe(facts)
        .filter_map(|found| {
            let module = &facts.module(found.module).path;
            let (_, layer) = architecture.layer_of(module)?;
            (!layer.allows_unsafe()).then(|| {
                found_at(
                    &found.site,
                    module,
                    format!(
                        "{} (layer {} does not allow unsafe)",
                        describe(found, module),
                        layer.name
                    ),
                )
            })
        })
        .collect()
}

/// The path a callee is known by.
fn callee_path<'a>(facts: &'a Facts, callee: &'a Callee) -> &'a str {
    match callee {
        Callee::Local(id) => &facts.function(*id).path,
        Callee::External(path) => path,
    }
}

/// An async function, or a function holding an `async` block, from which a
/// blocking call is reachable through synchronous workspace functions, unless
/// a closure handed to an offloading call makes it. The search does not enter
/// another `async fn`: that function is checked, and reported, on its own.
fn blocking_in_async(facts: &Facts, concurrency: &Concurrency) -> Vec<Finding> {
    let mut calls: HashMap<FunctionId, Vec<&Call>> = HashMap::new();
    for call in &facts.calls {
        if let Some(from) = call.from
            && !call.within.iter().any(|path| concurrency.offloads(path))
        {
            calls.entry(from).or_default().push(call);
        }
    }
    for edges in calls.values_mut() {
        edges.sort_by(|a, b| callee_path(facts, &a.to).cmp(callee_path(facts, &b.to)));
    }
    let mut findings = Vec::new();
    for (index, function) in facts.functions.iter().enumerate() {
        let root = FunctionId(index);
        let module = facts.module(function.module);
        let (Some(site), true, false, false) = (
            &function.site,
            function.is_async,
            function.test,
            module.test_only,
        ) else {
            continue;
        };
        // The root's async code runs on the executor; a synchronous callee
        // runs all of its own synchronous code there too.
        let mut previous: HashMap<FunctionId, FunctionId> = HashMap::new();
        let mut seen = HashSet::from([root]);
        let mut queue = VecDeque::from([root]);
        let mut chain = None;
        'search: while let Some(current) = queue.pop_front() {
            let edges = calls.get(&current).into_iter().flatten();
            for call in edges.filter(|call| call.asynchronous == (current == root)) {
                let path = callee_path(facts, &call.to);
                if concurrency.blocks(path) {
                    let mut found = vec![path.to_owned()];
                    let mut at = current;
                    while at != root {
                        found.push(facts.function(at).path.clone());
                        at = previous[&at];
                    }
                    found.reverse();
                    chain = Some(found);
                    break 'search;
                }
                if let Callee::Local(next) = call.to
                    && !facts.function(next).async_fn
                    && seen.insert(next)
                {
                    previous.insert(next, current);
                    queue.push_back(next);
                }
            }
        }
        if let Some(chain) = chain {
            findings.push(found_at(
                site,
                &module.path,
                format!(
                    "{} blocks through {} (async code reaches a blocking call without offloading it)",
                    function.path,
                    chain.join(" -> ")
                ),
            ));
        }
    }
    findings
}

/// A call that spawns a task or thread whose handle is thrown away.
fn owned_tasks(facts: &Facts, concurrency: &Concurrency) -> Vec<Finding> {
    facts
        .discards
        .iter()
        .filter_map(|discard| {
            let module = facts.module(discard.module);
            let caller = discard.from.map(|id| facts.function(id));
            if module.test_only || caller.is_some_and(|caller| caller.test) {
                return None;
            }
            let spawned = callee_path(facts, &discard.to);
            if !concurrency.spawns(spawned) {
                return None;
            }
            let owner = caller.map_or(&module.path, |caller| &caller.path);
            Some(found_at(
                &discard.site,
                &module.path,
                format!(
                    "{owner} drops the handle of {spawned} (nothing awaits, joins or aborts it)"
                ),
            ))
        })
        .collect()
}

/// How many calls deep the lock-order check looks for a lock a callee takes.
const LOCK_CALL_DEPTH: usize = 6;

/// How one lock came to be taken while another was held.
#[derive(Clone, PartialEq, Eq, PartialOrd, Ord)]
struct Witness {
    /// Where the held lock was taken.
    first: Site,
    /// Where the second lock was taken.
    second: Site,
    /// The function holding the first lock.
    function: String,
    /// The workspace functions called while holding it, down to the one
    /// that takes the second lock; empty when the holder takes it itself.
    via: Vec<String>,
}

impl Witness {
    fn describe(&self, held: &str, taken: &str) -> String {
        let through = if self.via.is_empty() {
            String::new()
        } else {
            format!(" through {}", self.via.join(" -> "))
        };
        format!(
            "{held} then {taken} in {}{through} ({} -> {})",
            self.function, self.first, self.second
        )
    }
}

/// Facts the lock-order search reads, indexed by function.
struct LockGraph<'a> {
    facts: &'a Facts,
    /// The locks each function takes, waiting for them, outside spawned code.
    takes: HashMap<FunctionId, Vec<(&'a str, &'a Site)>>,
    /// The workspace functions each function calls outside spawned code,
    /// sorted by path. Calls of trait methods are dispatched and not followed,
    /// and neither is a workspace lock type's own acquiring method: its call
    /// is the acquisition, and the lock inside it is an implementation detail.
    calls: HashMap<FunctionId, Vec<FunctionId>>,
}

impl<'a> LockGraph<'a> {
    fn new(facts: &'a Facts, concurrency: &'a Concurrency) -> Self {
        let spawned = |within: &[String]| within.iter().any(|path| concurrency.spawns(path));
        let mut takes: HashMap<FunctionId, Vec<(&str, &Site)>> = HashMap::new();
        for acquisition in production_locks(facts, concurrency) {
            if let (Some(function), Some(lock), Some(Acquire::Waits)) = (
                acquisition.function,
                &acquisition.lock,
                concurrency.acquires(&acquisition.method),
            ) && !spawned(&acquisition.within)
            {
                takes
                    .entry(function)
                    .or_default()
                    .push((lock, &acquisition.site));
            }
        }
        let mut calls: HashMap<FunctionId, Vec<FunctionId>> = HashMap::new();
        for call in &facts.calls {
            if let (Some(from), Callee::Local(to)) = (call.from, &call.to)
                && !spawned(&call.within)
                && !facts.function(*to).trait_item
                && !facts.function(*to).test
                && concurrency.acquires(&facts.function(*to).path).is_none()
            {
                calls.entry(from).or_default().push(*to);
            }
        }
        for callees in calls.values_mut() {
            callees.sort_by(|a, b| facts.function(*a).path.cmp(&facts.function(*b).path));
            callees.dedup();
        }
        Self {
            facts,
            takes,
            calls,
        }
    }

    /// The locks a call of `start` takes, each with the shortest chain of
    /// functions from `start` to the one that takes it and where.
    fn reached(&self, start: FunctionId) -> BTreeMap<&'a str, (Vec<String>, &'a Site)> {
        let mut found: BTreeMap<&str, (Vec<String>, &Site)> = BTreeMap::new();
        let mut previous: HashMap<FunctionId, FunctionId> = HashMap::new();
        let mut seen = HashSet::from([start]);
        let mut level = vec![start];
        for _ in 0..LOCK_CALL_DEPTH {
            let mut next = Vec::new();
            for function in level {
                let mut taken: Vec<_> = self.takes.get(&function).into_iter().flatten().collect();
                taken.sort();
                for (lock, site) in taken {
                    if found.contains_key(lock) {
                        continue;
                    }
                    let mut chain = vec![self.facts.function(function).path.clone()];
                    let mut at = function;
                    while at != start {
                        at = previous[&at];
                        chain.push(self.facts.function(at).path.clone());
                    }
                    chain.reverse();
                    found.insert(lock, (chain, site));
                }
                for callee in self.calls.get(&function).into_iter().flatten() {
                    if seen.insert(*callee) {
                        previous.insert(*callee, function);
                        next.push(*callee);
                    }
                }
            }
            level = next;
        }
        found
    }
}

/// Acquisitions in production code whose method takes a lock of the table.
fn production_locks<'a>(
    facts: &'a Facts,
    concurrency: &'a Concurrency,
) -> impl Iterator<Item = &'a Acquisition> {
    facts.acquisitions.iter().filter(move |acquisition| {
        !acquisition.test
            && acquisition.function.is_some()
            && concurrency.acquires(&acquisition.method).is_some()
    })
}

/// Keeps the smallest witness of each ordered pair of locks.
fn add_edge<'a>(
    edges: &mut BTreeMap<(&'a str, &'a str), (Witness, ModuleId)>,
    held: &'a str,
    taken: &'a str,
    witness: Witness,
    module: ModuleId,
) {
    let edge = edges
        .entry((held, taken))
        .or_insert_with(|| (witness.clone(), module));
    if witness < edge.0 {
        *edge = (witness, module);
    }
}

/// A pair of locks, each identified by the field or static that declares
/// it, taken in both orders: one while holding the other on one path, and
/// the other way round on another. A lock taken while a guard of the same
/// declaration is held in the same function is reported alone, since two
/// instances locked in opposite orders by two threads deadlock; through a
/// call it is not, since the callee may lock another instance.
fn consistent_lock_order(facts: &Facts, concurrency: &Concurrency) -> Vec<Finding> {
    let graph = LockGraph::new(facts, concurrency);
    let mut reach_cache: HashMap<FunctionId, BTreeMap<&str, (Vec<String>, &Site)>> = HashMap::new();
    let mut edges: BTreeMap<(&str, &str), (Witness, ModuleId)> = BTreeMap::new();
    for acquisition in production_locks(facts, concurrency) {
        let (Some(function), Some(held)) = (acquisition.function, &acquisition.lock) else {
            continue;
        };
        let holder = &facts.function(function).path;
        for inner in &acquisition.held {
            if inner.within.iter().any(|path| concurrency.spawns(path)) {
                continue;
            }
            match &inner.what {
                Holding::Acquire { method, lock } => {
                    if concurrency.acquires(method) == Some(Acquire::Waits) {
                        let witness = Witness {
                            first: acquisition.site.clone(),
                            second: inner.site.clone(),
                            function: holder.clone(),
                            via: Vec::new(),
                        };
                        add_edge(&mut edges, held, lock, witness, acquisition.module);
                    }
                }
                Holding::Call(Callee::Local(callee)) => {
                    let callee = *callee;
                    let target = facts.function(callee);
                    if target.trait_item || target.test {
                        continue;
                    }
                    let reached = reach_cache
                        .entry(callee)
                        .or_insert_with(|| graph.reached(callee));
                    for (lock, (chain, site)) in reached.iter() {
                        if *lock == held.as_str() {
                            continue;
                        }
                        let witness = Witness {
                            first: acquisition.site.clone(),
                            second: (*site).clone(),
                            function: holder.clone(),
                            via: chain.clone(),
                        };
                        add_edge(&mut edges, held, lock, witness, acquisition.module);
                    }
                }
                Holding::Call(Callee::External(_)) => {}
            }
        }
    }
    let mut findings = Vec::new();
    for ((held, taken), (witness, module)) in &edges {
        let module = &facts.module(*module).path;
        if held == taken {
            findings.push(found_at(
                &witness.first,
                module,
                format!(
                    "{held} is taken while a guard of it is held: {} (two threads locking two instances in opposite orders deadlock, and one instance deadlocks alone)",
                    witness.describe(held, taken)
                ),
            ));
            continue;
        }
        if held > taken {
            continue;
        }
        let Some((back, back_module)) = edges.get(&(*taken, *held)) else {
            continue;
        };
        let (forward, backward) = (witness.describe(held, taken), back.describe(taken, held));
        let (site, module) = if witness <= back {
            (&witness.first, module)
        } else {
            (&back.first, &facts.module(*back_module).path)
        };
        findings.push(found_at(
            site,
            module,
            format!(
                "{held} and {taken} are taken in both orders: {forward}; {backward} (two threads taking them in opposite orders can deadlock)"
            ),
        ));
    }
    findings
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::arch::owns;

    #[test]
    fn a_unit_owns_itself_and_its_descendants_only() {
        for (unit, module, expected) in [
            ("core", "core", true),
            ("core", "core::io", true),
            ("core", "core_lib", false),
            ("core::io", "core", false),
        ] {
            assert_eq!(owns(unit, module), expected, "{unit} owns {module}");
        }
    }

    #[test]
    fn effects_are_classified_by_resolved_path() {
        for (path, expected) in [
            ("std::time::Instant::now", Some(Effect::Clock)),
            ("std::time::Instant::elapsed", None),
            ("std::env::var", Some(Effect::Env)),
            ("std::io::stdio::_print", Some(Effect::Terminal)),
            ("std::path::Path::exists", Some(Effect::Fs)),
            ("std::path::Path::join", None),
            ("std::process::ExitCode::from", None),
            ("std::process::Command::new", Some(Effect::Process)),
            ("std::fs::read", Some(Effect::Fs)),
            ("std::fs::Metadata::len", None),
            ("std::fs::Metadata::modified", None),
            ("std::fs::FileType::is_dir", None),
            ("std::fs::Permissions::readonly", None),
            ("std::fs::DirEntry::path", None),
            ("std::fs::DirEntry::file_name", None),
            ("std::fs::DirEntry::metadata", Some(Effect::Fs)),
            ("std::fs::DirEntry::file_type", Some(Effect::Fs)),
            ("std::fs::OpenOptions::read", None),
            ("std::fs::OpenOptions::open", Some(Effect::Fs)),
        ] {
            assert_eq!(Effect::of(path), expected, "{path}");
        }
    }

    /// A stand-in for the parts of the standard library the programs below
    /// name. The acceptance workspaces prove the same rules against the real one.
    const STD: &str = r#"
//- /std.rs crate:std library
pub mod fs { pub fn read_to_string(_path: &str) -> u32 { 0 } }
pub mod env { pub fn var(_key: &str) -> u32 { 0 } }
pub mod time { pub struct Instant; impl Instant { pub fn now() -> Instant { Instant } } }
pub mod io { pub mod stdio { pub fn _print() {} } }
pub struct Box<T: ?Sized>(T);
pub struct String;
pub mod error { pub trait Error {} }
pub mod thread {
    pub struct JoinHandle;
    pub fn spawn<F>(_f: F) -> JoinHandle { JoinHandle }
    pub fn sleep(_ms: u32) {}
}
pub mod sync {
    pub struct Arc<T>(T);
    impl<T> core::ops::Deref for Arc<T> { type Target = T; fn deref(&self) -> &T { &self.0 } }
    pub struct LockResult<T>(T);
    impl<T> LockResult<T> { pub fn unwrap(self) -> T { self.0 } }
    pub struct Guard<'a, T>(&'a T);
    impl<'a, T> Guard<'a, T> { pub fn push(&self, _value: u32) {} }
    pub struct Mutex<T>(T);
    impl<T> Mutex<T> {
        pub fn lock(&self) -> LockResult<Guard<'_, T>> { loop {} }
        pub fn try_lock(&self) -> LockResult<Guard<'_, T>> { loop {} }
    }
    pub struct RwLock<T>(T);
    impl<T> RwLock<T> {
        pub fn read(&self) -> LockResult<Guard<'_, T>> { loop {} }
        pub fn write(&self) -> LockResult<Guard<'_, T>> { loop {} }
    }
}
pub mod mem { pub fn drop<T>(_value: T) {} }
pub struct Vec<T>(T);
impl<T> Vec<T> { pub fn new() -> Vec<T> { loop {} } pub fn push(&mut self, _value: T) {} }
#[macro_export]
macro_rules! println { ($($arg:tt)*) => { $crate::io::stdio::_print() }; }
//- /anyhow.rs crate:anyhow library
pub struct Error;
//- /money.rs crate:money library
pub struct Cents; pub trait Unit {} impl Unit for Cents {}
//- /tokio.rs crate:tokio library
pub struct JoinHandle;
pub fn spawn<F>(_future: F) -> JoinHandle { JoinHandle }
pub mod task {
    pub fn spawn_blocking<F>(_f: F) -> crate::JoinHandle { crate::JoinHandle }
    pub fn block_in_place<F>(_f: F) {}
}
"#;

    /// Runs one truss over a workspace held in memory, with `shop` as the
    /// outer layer and `shop::domain` as an inner layer free of effects.
    fn report(truss: Truss, program: &str) -> Vec<String> {
        report_with(truss, program, &serde_json::json!({}))
    }

    /// As `report`, with `extra` entries merged into the `overtruss` table.
    fn report_with(truss: Truss, program: &str, extra: &serde_json::Value) -> Vec<String> {
        let facts = crate::facts::fixture(&format!("{program}{STD}"), true).unwrap();
        assert_eq!(facts.unresolved_calls, 0);
        let mut overtruss = serde_json::json!({"architecture": {"layers": [
            {"name": "shell", "units": ["shop"]},
            {"name": "domain", "units": ["shop::domain"],
             "forbid-effects": ["clock", "env", "fs", "net", "terminal"]},
        ]}});
        for (key, value) in extra.as_object().unwrap() {
            if key == "architecture" {
                overtruss[key]
                    .as_object_mut()
                    .unwrap()
                    .extend(value.as_object().unwrap().clone());
            } else {
                overtruss[key] = value.clone();
            }
        }
        let metadata = serde_json::json!({ "overtruss": overtruss });
        findings(truss, &facts, &metadata)
            .unwrap()
            .into_iter()
            .map(|finding| finding.text)
            .collect()
    }

    /// As `report`, for packages with `publish = false`.
    fn report_unpublished(truss: Truss, program: &str) -> Vec<String> {
        let facts = crate::facts::fixture(&format!("{program}{STD}"), false).unwrap();
        assert_eq!(facts.unresolved_calls, 0);
        findings(truss, &facts, &serde_json::json!({}))
            .unwrap()
            .into_iter()
            .map(|finding| finding.text)
            .collect()
    }

    #[test]
    fn declared_prefixes_extend_the_built_in_effects() {
        let program = r#"
//- /lib.rs crate:shop deps:std,vendor
pub mod domain {
    pub fn fetch() -> u32 { vendor::http::get() }
    pub fn local() -> u32 { vendor::cache::get() }
}
//- /vendor.rs crate:vendor library
pub mod http { pub fn get() -> u32 { 0 } }
pub mod cache { pub fn get() -> u32 { 0 } }
"#;
        assert!(report(Truss::EffectFreeLayers, program).is_empty());
        assert_eq!(
            report_with(
                Truss::EffectFreeLayers,
                program,
                &serde_json::json!({"architecture": {"effects": {"net": ["vendor::http::"]}}})
            ),
            [
                "lib.rs:2 shop::domain::fetch reaches net through vendor::http::get (layer domain forbids net)"
            ]
        );
    }

    #[test]
    fn a_declared_effect_must_be_known_and_made_of_strings() {
        for effects in [
            serde_json::json!({"network": ["a::"]}),
            serde_json::json!({"net": [1]}),
            serde_json::json!({"net": "a::"}),
            serde_json::json!({"net": [""]}),
        ] {
            let metadata = serde_json::json!({"overtruss": {"architecture": {
                "layers": [{"name": "shell", "units": ["shop"]}], "effects": effects}}});
            assert!(Architecture::parse(&metadata).is_err(), "{effects}");
        }
    }

    #[test]
    fn declared_vocabulary_types_may_be_exposed() {
        let program = r#"
//- /lib.rs crate:shop deps:std,money
pub mod domain {
    pub fn price() -> money::Cents { money::Cents }
    pub fn unit() -> impl money::Unit { money::Cents }
}
"#;
        let allow = |entries: serde_json::Value| {
            report_with(
                Truss::OwnedApiTypes,
                program,
                &serde_json::json!({"owned-api-types": {"allow": entries}}),
            )
        };
        assert_eq!(report(Truss::OwnedApiTypes, program).len(), 2);
        assert_eq!(
            allow(serde_json::json!(["money::Cents"])),
            ["lib.rs:3 shop::domain::unit exposes money::Unit (type owned by another package)"]
        );
        assert!(allow(serde_json::json!(["money"])).is_empty());
        assert_eq!(allow(serde_json::json!(["mon"])).len(), 2);
    }

    #[test]
    fn an_allow_list_is_strings_without_duplicates() {
        for allow in [
            serde_json::json!([1]),
            serde_json::json!("money"),
            serde_json::json!(["money", "money"]),
            serde_json::json!([""]),
        ] {
            let metadata = serde_json::json!({"overtruss": {"owned-api-types": {"allow": allow}}});
            assert!(OwnedApi::parse(&metadata).is_err(), "{allow}");
        }
        assert!(OwnedApi::parse(&serde_json::json!({})).is_ok());
    }

    #[test]
    fn an_effect_is_found_however_the_layer_reaches_it() {
        let program = r#"
//- /lib.rs crate:shop deps:std
pub mod shell {
    pub fn load() -> u32 { std::fs::read_to_string("x") }
}
pub mod domain {
    pub trait Clock { fn now(&self) -> u32; }
    pub fn direct() -> u32 { std::fs::read_to_string("x") }
    pub fn pointer() -> u32 { let read = std::fs::read_to_string; read("x") }
    pub fn closure() -> u32 { let f = || std::env::var("x"); f() }
    pub fn through_shell() -> u32 { crate::shell::load() }
    pub fn through_trait(clock: &dyn Clock) -> u32 { clock.now() }
    pub fn printed() { std::println!("hi"); }
    pub static LAZY: fn() -> u32 = || std::env::var("x");
    pub struct Order;
    impl Order { pub fn stamp(&self) -> std::time::Instant { std::time::Instant::now() } }
    pub mod inner { pub fn deep() -> u32 { std::fs::read_to_string("y") } }
    pub fn generic<F: Fn() -> u32>(f: F) -> u32 { f() }
    pub fn passes() -> u32 { generic(crate::shell::load) }
}
"#;
        assert_eq!(
            report(Truss::EffectFreeLayers, program),
            [
                "lib.rs:6 shop::domain::direct reaches fs through std::fs::read_to_string (layer domain forbids fs)",
                "lib.rs:7 shop::domain::pointer reaches fs through std::fs::read_to_string (layer domain forbids fs)",
                "lib.rs:8 shop::domain::closure reaches env through std::env::var (layer domain forbids env)",
                "lib.rs:9 shop::domain::through_shell reaches fs through shop::shell::load -> std::fs::read_to_string (layer domain forbids fs)",
                "lib.rs:11 shop::domain::printed reaches terminal through std::io::stdio::_print (layer domain forbids terminal)",
                "lib.rs:12 shop::domain reaches env through std::env::var in an item initializer or under an inactive cfg (layer domain forbids env)",
                "lib.rs:14 shop::domain::Order::stamp reaches clock through std::time::Instant::now (layer domain forbids clock)",
                "lib.rs:15 shop::domain::inner::deep reaches fs through std::fs::read_to_string (layer domain forbids fs)",
                "lib.rs:17 shop::domain::passes reaches fs through shop::shell::load -> std::fs::read_to_string (layer domain forbids fs)",
            ]
        );
    }

    #[test]
    fn an_inner_layer_depends_outward_by_name_method_or_glob() {
        let program = r#"
//- /lib.rs crate:shop deps:std
pub mod shell {
    pub struct Db;
    impl Db { pub fn rows(&self) -> u32 { 1 } }
    pub fn make() -> Db { Db }
    pub type Alias = Db;
}
pub mod domain {
    pub fn by_method() -> u32 { crate::helper().rows() }
    pub fn by_field(holder: &crate::Holder) -> u32 { holder.db.rows() }
    pub fn glob() -> u32 { use crate::shell::*; make().rows() }
    pub fn aliased(_db: crate::shell::Alias) {}
    pub(crate) fn inward() {}
}
pub struct Holder { pub db: shell::Db }
pub fn helper() -> shell::Db { domain::inward(); shell::make() }
"#;
        assert_eq!(
            report(Truss::LayeredImports, program),
            [
                "lib.rs:8 shop::domain -> shop::helper (layer domain depends outward on layer shell)",
                "lib.rs:8 shop::domain -> shop::shell::Db::rows (layer domain depends outward on layer shell)",
                "lib.rs:9 shop::domain -> shop::Holder (layer domain depends outward on layer shell)",
                "lib.rs:10 shop::domain -> shop::shell (layer domain depends outward on layer shell)",
                "lib.rs:10 shop::domain -> shop::shell::make (layer domain depends outward on layer shell)",
                "lib.rs:11 shop::domain -> shop::shell::Alias (layer domain depends outward on layer shell)",
            ]
        );
    }

    #[test]
    fn a_public_api_exposes_a_foreign_type_in_any_position() {
        let program = r#"
//- minicore: option, sized
//- /lib.rs crate:shop deps:std,money
pub mod domain {
    pub struct Priced { pub amount: money::Cents, hidden: money::Cents }
    pub fn price() -> core::option::Option<money::Cents> { loop {} }
    pub fn boxed() -> std::Box<dyn money::Unit> { loop {} }
    pub fn opaque() -> impl money::Unit { money::Cents }
    pub use money::Cents as Reexported;
    pub use money::*;
    pub use money::{Unit};
    pub(crate) use money::Cents as Internal;
    pub(crate) fn inside(_cents: money::Cents) {}
    pub fn owned(_priced: &Priced) -> std::Box<u32> { loop {} }
}
"#;
        assert_eq!(
            report(Truss::OwnedApiTypes, program),
            [
                "lib.rs:2 shop::domain::Priced.amount exposes money::Cents (type owned by another package)",
                "lib.rs:3 shop::domain::price exposes money::Cents (type owned by another package)",
                "lib.rs:4 shop::domain::boxed exposes money::Unit (type owned by another package)",
                "lib.rs:5 shop::domain::opaque exposes money::Unit (type owned by another package)",
                "lib.rs:6 shop::domain::Reexported exposes money::Cents (type owned by another package)",
                "lib.rs:7 shop::domain::* exposes money (module owned by another package)",
                "lib.rs:8 shop::domain::Unit exposes money::Unit (type owned by another package)",
            ]
        );
    }

    #[test]
    fn a_function_is_live_only_when_product_code_reaches_it() {
        let program = r#"
//- minicore: drop, sized
//- /lib.rs crate:shop deps:std cfg:test
pub mod domain {
    pub trait Shape { fn area(&self) -> u32; }
    pub struct Square;
    impl Shape for Square { fn area(&self) -> u32 { side() } }
    impl core::ops::Drop for Square { fn drop(&mut self) {} }
    pub fn total(shape: &dyn Shape) -> u32 { shape.area() }
    fn side() -> u32 { 1 }
    fn unused() {}
    pub(crate) fn crate_unused() {}
    fn only_tested() {}
    #[cfg(test)]
    fn helper() { only_tested() }
    #[test]
    fn tested() { helper() }
    #[cfg(test)]
    impl Square { fn sample() -> Square { Square } }
}
"#;
        assert_eq!(
            report(Truss::UnreachableCode, program),
            [
                "lib.rs:8 shop::domain::unused (no binary or published API reaches it)",
                "lib.rs:9 shop::domain::crate_unused (no binary or published API reaches it)",
                "lib.rs:10 shop::domain::only_tested (only tests reach it)",
            ]
        );
    }

    #[test]
    fn program_findings_carry_their_module_as_the_baseline_key() {
        let program = r#"
//- /lib.rs crate:shop deps:std
pub mod domain {
    pub fn kept() {}
    fn unused() {}
}
pub fn entry() { domain::kept(); }
"#;
        let facts = crate::facts::fixture(&format!("{program}{STD}"), true).unwrap();
        let findings = findings(Truss::UnreachableCode, &facts, &serde_json::json!({})).unwrap();
        assert_eq!(
            findings
                .iter()
                .map(|finding| (finding.module.as_deref(), finding.key.as_deref()))
                .collect::<Vec<_>>(),
            [(Some("shop::domain"), Some("shop::domain"))]
        );
    }

    #[test]
    fn a_declared_function_and_what_it_reaches_are_live() {
        let program = r#"
//- /lib.rs crate:shop deps:std
pub mod tools {
    pub struct Toolkit;
    impl Toolkit {
        fn discover(&self) -> u32 { helper() }
    }
    fn helper() -> u32 { 1 }
}
"#;
        // Without a declaration both read as unreachable: the call a
        // procedural macro would make is absent from the facts.
        assert_eq!(
            report(Truss::UnreachableCode, program),
            [
                "lib.rs:4 shop::tools::Toolkit::discover (no binary or published API reaches it)",
                "lib.rs:6 shop::tools::helper (no binary or published API reaches it)",
            ]
        );
        // A declaration keeps the function live, and what it reaches with it.
        assert_eq!(
            report_with(
                Truss::UnreachableCode,
                program,
                &serde_json::json!({"reachability": {"allow": ["shop::tools::Toolkit::discover"]}})
            ),
            Vec::<String>::new()
        );
        // A module entry owns every function beneath it.
        assert_eq!(
            report_with(
                Truss::UnreachableCode,
                program,
                &serde_json::json!({"reachability": {"allow": ["shop::tools"]}})
            ),
            Vec::<String>::new()
        );
    }

    #[test]
    fn dispatch_attributes_keep_annotated_functions_and_callees_live() {
        let program = r#"
//- /lib.rs crate:shop deps:std
pub mod tools {
    pub struct Toolkit;
    #[tool_router]
    impl Toolkit {
        #[tool(description = "Search items")]
        fn search(&self) -> u32 { helper() }
        #[rmcp::tool]
        fn lookup(&self) -> u32 { 2 }
        fn unrouted(&self) -> u32 { 0 }
    }
    fn helper() -> u32 { 1 }
    #[tauri::command]
    fn custom_command() -> u32 { custom_helper() }
    fn custom_helper() -> u32 { 3 }
}
"#;
        // Built-in `tool` / `tool_router` markers keep `search`, `lookup`, and
        // `helper` live with no declaration, while leaving `unrouted` and
        // unconfigured `#[tauri::command]` reported.
        assert_eq!(
            report(Truss::UnreachableCode, program),
            [
                "lib.rs:9 shop::tools::Toolkit::unrouted (no binary or published API reaches it)",
                "lib.rs:13 shop::tools::custom_command (no binary or published API reaches it)",
                "lib.rs:14 shop::tools::custom_helper (no binary or published API reaches it)",
            ]
        );
        // Extending `attributes` keeps `#[tauri::command]` and its callees live,
        // while a non-matching qualified attribute does not.
        assert_eq!(
            report_with(
                Truss::UnreachableCode,
                program,
                &serde_json::json!({"reachability": {"attributes": ["other::command"]}})
            ),
            [
                "lib.rs:9 shop::tools::Toolkit::unrouted (no binary or published API reaches it)",
                "lib.rs:13 shop::tools::custom_command (no binary or published API reaches it)",
                "lib.rs:14 shop::tools::custom_helper (no binary or published API reaches it)",
            ]
        );
        assert_eq!(
            report_with(
                Truss::UnreachableCode,
                program,
                &serde_json::json!({"reachability": {"attributes": ["tauri::command"]}})
            ),
            ["lib.rs:9 shop::tools::Toolkit::unrouted (no binary or published API reaches it)"]
        );
    }

    #[test]
    fn a_reachability_declaration_is_validated() {
        let facts = crate::facts::fixture(
            &format!("//- /lib.rs crate:shop deps:std\npub fn kept() {{}}\n{STD}"),
            true,
        )
        .unwrap();
        for bad in [
            serde_json::json!({"overtruss": {"reachability": {"allow": [""]}}}),
            serde_json::json!({"overtruss": {"reachability": {"allow": ["a", "a"]}}}),
            serde_json::json!({"overtruss": {"reachability": {"attributes": [""]}}}),
            serde_json::json!({"overtruss": {"reachability": {"attributes": ["::tool"]}}}),
            serde_json::json!({"overtruss": {"reachability": {"attributes": ["tool::"]}}}),
            serde_json::json!({"overtruss": {"reachability": {"attributes": ["tool name"]}}}),
            serde_json::json!({"overtruss": {"reachability": {"attributes": ["cmd", "cmd"]}}}),
            serde_json::json!({"overtruss": {"reachability": {"allowlist": ["a"]}}}),
        ] {
            let error = findings(Truss::UnreachableCode, &facts, &bad).unwrap_err();
            assert!(
                error.contains("allow entry")
                    || error.contains("attributes entry")
                    || error.contains("unknown field"),
                "{error}"
            );
        }
    }

    #[test]
    fn mutually_dependent_modules_report_one_shortest_cycle() {
        let program = r#"
//- /lib.rs crate:shop deps:std
pub mod order { pub fn total() -> u32 { crate::invoice::tax() + crate::ledger::post() } }
pub mod invoice { pub fn tax() -> u32 { crate::order::total() } }
pub mod ledger { pub fn post() -> u32 { crate::invoice::tax() } }
pub mod parent { pub fn child() -> u32 { self::inner::leaf() } pub mod inner { pub fn leaf() -> u32 { 1 } } }
"#;
        assert_eq!(
            report(Truss::AcyclicModules, program),
            ["lib.rs:2 shop::invoice -> shop::order -> shop::invoice (module cycle)"]
        );
    }

    #[test]
    fn a_public_function_returns_an_error_a_caller_can_match() {
        let program = r#"
//- minicore: result, option, sized, send, sync
//- /lib.rs crate:shop deps:std,anyhow
use core::result::Result;
use std::error::Error;
pub struct Typed;
pub type Shorthand<T> = Result<T, std::Box<dyn Error>>;
pub fn boxed() -> Result<u32, std::Box<dyn Error>> { loop {} }
pub fn sendable() -> Result<u32, std::Box<dyn Error + Send + Sync>> { loop {} }
pub fn aliased() -> Shorthand<u32> { loop {} }
pub fn context() -> Result<u32, anyhow::Error> { loop {} }
pub fn text() -> Result<u32, std::String> { loop {} }
pub fn borrowed() -> Result<u32, &'static str> { loop {} }
pub fn typed() -> Result<u32, Typed> { loop {} }
pub fn nested() -> Result<Result<u32, Typed>, Typed> { loop {} }
pub fn option() -> core::option::Option<u32> { loop {} }
fn private() -> Result<u32, std::String> { loop {} }
pub(crate) fn internal() -> Result<u32, std::String> { loop {} }
pub struct Api;
impl Api { pub fn method(&self) -> Result<u32, std::Box<dyn Error>> { loop {} } }
pub trait Run { fn run(&self) -> Result<u32, std::String>; }
impl Run for Api { fn run(&self) -> Result<u32, std::String> { loop {} } }
#[test]
pub fn test_case() -> Result<u32, std::String> { loop {} }
mod hidden { pub fn unreachable() -> super::Result<u32, std::String> { loop {} } }
"#;
        assert_eq!(
            report(Truss::TypedApiErrors, program),
            [
                "lib.rs:5 shop::boxed returns Result<_, Box<dyn Error>> (callers cannot match an erased error)",
                "lib.rs:6 shop::sendable returns Result<_, Box<dyn Error>> (callers cannot match an erased error)",
                "lib.rs:7 shop::aliased returns Result<_, Box<dyn Error>> (callers cannot match an erased error)",
                "lib.rs:8 shop::context returns Result<_, anyhow::Error> (callers cannot match an erased error)",
                "lib.rs:9 shop::text returns Result<_, String> (callers cannot match an erased error)",
                "lib.rs:10 shop::borrowed returns Result<_, &str> (callers cannot match an erased error)",
                "lib.rs:17 shop::Api::method returns Result<_, Box<dyn Error>> (callers cannot match an erased error)",
                "lib.rs:18 shop::Run::run returns Result<_, String> (callers cannot match an erased error)",
            ]
        );
    }

    #[test]
    fn erased_errors_outside_a_published_library_are_not_the_rule_s_concern() {
        let binary = r#"
//- minicore: result, option, sized
//- /main.rs crate:shop deps:std
pub fn run() -> core::result::Result<u32, std::String> { loop {} }
fn main() { let _ = run(); }
"#;
        assert!(report(Truss::TypedApiErrors, binary).is_empty());
        let library = r#"
//- minicore: result, sized
//- /lib.rs crate:shop deps:std
pub fn run() -> core::result::Result<u32, std::String> { loop {} }
"#;
        assert!(report_unpublished(Truss::TypedApiErrors, library).is_empty());
        assert_eq!(report(Truss::TypedApiErrors, library).len(), 1);
    }

    const OUTSIDE_USERS: &str = r#"
//- minicore: sized
//- /main.rs crate:app deps:shop,std
fn main() { shop::entry(); let _ = shop::Engine.start(); }
//- /lib.rs crate:shop deps:std
pub fn entry() { helper(); shared(); }
pub fn helper() {}
pub fn shared() {}
pub fn leaf() {}
pub fn only_tested() { }
pub(crate) fn narrow() {}
pub struct Engine;
impl Engine { pub fn start(&self) { self.warm(); } pub fn warm(&self) {} }
pub trait Shape { fn area(&self) -> u32; }
impl Shape for Engine { fn area(&self) -> u32 { 1 } }
pub fn through_trait(shape: &dyn Shape) -> u32 { shape.area() }
pub mod hidden { pub fn nested() { super::helper() } }
mod private_mod { pub fn inside() {} }
pub fn calls_private() { private_mod::inside(); }
#[cfg(test)]
mod tests { #[test] fn t() { super::only_tested(); super::helper(); } }
"#;

    #[test]
    fn a_public_function_nobody_outside_the_crate_names_is_reported() {
        assert_eq!(
            report_unpublished(Truss::PublicItemsHaveOutsideUsers, OUTSIDE_USERS),
            [
                "lib.rs:2 shop::helper (public, used only inside its own crate)",
                "lib.rs:3 shop::shared (public, used only inside its own crate)",
                "lib.rs:8 shop::Engine::warm (public, used only inside its own crate)",
            ]
        );
        // `helper` is also called by the crate's own test, and stays reported.
        // `Engine::start` is named by `app` through a method call; `area` is a
        // trait implementation; `only_tested` belongs to the unreachable rule.
        let unreachable = report_unpublished(Truss::UnreachableCode, OUTSIDE_USERS);
        assert!(
            unreachable
                .iter()
                .any(|row| row.contains("shop::only_tested"))
        );
        assert!(!unreachable.iter().any(|row| row.contains("shop::helper")));
        assert!(report(Truss::PublicItemsHaveOutsideUsers, OUTSIDE_USERS).is_empty());
    }

    const UNSAFE: &str = r#"
//- /lib.rs crate:shop deps:std cfg:test
pub mod raw {
    pub unsafe fn peek(p: *const u8) -> u8 { unsafe { *p } }
    pub fn read(p: *const u8) -> u8 { unsafe { *p } }
    pub struct Handle(*const u8);
    unsafe impl Send for Handle {}
    pub unsafe trait Raw {}
}
pub mod domain { pub fn safe() -> u8 { 0 } pub static ZERO: u8 = unsafe { 0 }; }
#[cfg(test)]
mod tests { fn helper() { unsafe {} } }
#[test]
fn tested() { unsafe {} }
#[cfg(test)]
unsafe impl Sync for raw::Handle {}
"#;

    #[test]
    fn each_unsafe_keyword_of_production_code_is_one_finding_keyed_by_crate() {
        let facts = crate::facts::fixture(&format!("{UNSAFE}{STD}"), true).unwrap();
        let findings = findings(Truss::UnsafeBudget, &facts, &serde_json::json!({})).unwrap();
        let rows: Vec<_> = findings.iter().map(|f| f.text.as_str()).collect();
        assert_eq!(
            rows,
            [
                "lib.rs:2 unsafe block in shop::raw::peek (unsafe code counts against crate shop's budget)",
                "lib.rs:2 unsafe fn shop::raw::peek (unsafe code counts against crate shop's budget)",
                "lib.rs:3 unsafe block in shop::raw::read (unsafe code counts against crate shop's budget)",
                "lib.rs:5 unsafe impl Send for Handle in shop::raw (unsafe code counts against crate shop's budget)",
                "lib.rs:6 unsafe trait shop::raw::Raw (unsafe code counts against crate shop's budget)",
                "lib.rs:8 unsafe block in shop::domain (unsafe code counts against crate shop's budget)",
            ]
        );
        assert!(findings.iter().all(|f| f.key.as_deref() == Some("shop")));
    }

    #[test]
    fn unsafe_is_confined_only_once_a_layer_allows_it() {
        assert!(report(Truss::UnsafeInDeclaredLayers, UNSAFE).is_empty());
        let layers = |shell: serde_json::Value| {
            serde_json::json!({"architecture": {"layers": [
                {"name": "shell", "units": ["shop"]},
                {"name": "raw", "units": ["shop::raw"], "allow-unsafe": true},
                {"name": "domain", "units": ["shop::domain"], "allow-unsafe": shell},
            ]}})
        };
        assert_eq!(
            report_with(Truss::UnsafeInDeclaredLayers, UNSAFE, &layers(false.into())),
            ["lib.rs:8 unsafe block in shop::domain (layer domain does not allow unsafe)"]
        );
        assert!(
            report_with(Truss::UnsafeInDeclaredLayers, UNSAFE, &layers(true.into())).is_empty()
        );
        let metadata = serde_json::json!({"overtruss": layers("yes".into())});
        let error = Architecture::parse(&metadata).err().unwrap();
        assert!(
            error.contains("allow-unsafe") || error.contains("boolean"),
            "{error}"
        );
    }

    const ASYNC: &str = r#"
//- minicore: future, sized
//- /lib.rs crate:shop deps:std,tokio cfg:test
pub async fn offloaded() -> u32 { tokio::task::spawn_blocking(|| std::fs::read_to_string("x")).await; 0 }
pub async fn by_name() { tokio::task::spawn_blocking(second).await; }
pub async fn in_place() { tokio::task::block_in_place(|| std::thread::sleep(1)) }
pub async fn on_a_thread() { let _h = std::thread::spawn(|| std::thread::sleep(1)); }
pub async fn two_hops() -> u32 { first() }
fn first() -> u32 { second() }
fn second() -> u32 { std::fs::read_to_string("x") }
pub fn starts() { let _h = tokio::spawn(async { std::thread::sleep(1) }); }
pub fn sync_part() -> u32 { let _f = async { 1 }; std::fs::read_to_string("x") }
pub async fn calls_async() { nearest().await }
pub async fn nearest() { std::thread::sleep(1) }
pub async fn through_part() -> u32 { sync_part() }
#[test]
async fn tested() { std::thread::sleep(1) }
"#;

    #[test]
    fn async_code_is_reported_at_the_nearest_async_function_that_blocks() {
        assert_eq!(
            report(Truss::BlockingInAsync, ASYNC),
            [
                "lib.rs:5 shop::two_hops blocks through shop::first -> shop::second -> std::fs::read_to_string (async code reaches a blocking call without offloading it)",
                "lib.rs:8 shop::starts blocks through std::thread::sleep (async code reaches a blocking call without offloading it)",
                "lib.rs:11 shop::nearest blocks through std::thread::sleep (async code reaches a blocking call without offloading it)",
                "lib.rs:12 shop::through_part blocks through shop::sync_part -> std::fs::read_to_string (async code reaches a blocking call without offloading it)",
            ]
        );
    }

    #[test]
    fn declared_tables_extend_blocking_and_offloading_calls() {
        let program = r#"
//- minicore: future, sized
//- /lib.rs crate:shop deps:std,vendor
pub async fn query() -> u32 { vendor::db::get() }
pub async fn pooled() -> u32 { vendor::pool::run(|| std::fs::read_to_string("x")) }
//- /vendor.rs crate:vendor library
pub mod db { pub fn get() -> u32 { 0 } }
pub mod pool { pub fn run<F>(_f: F) -> u32 { 0 } }
"#;
        assert_eq!(report(Truss::BlockingInAsync, program).len(), 1);
        let declared = serde_json::json!({"concurrency": {
            "blocking": ["vendor::db::"], "offload": ["vendor::pool"]}});
        assert_eq!(
            report_with(Truss::BlockingInAsync, program, &declared),
            [
                "lib.rs:1 shop::query blocks through vendor::db::get (async code reaches a blocking call without offloading it)"
            ]
        );
        for invalid in [
            serde_json::json!({"blocking": [""]}),
            serde_json::json!({"spawn": "a::b"}),
            serde_json::json!({"spawns": ["a::b"]}),
        ] {
            let metadata = serde_json::json!({"overtruss": {"concurrency": invalid}});
            assert!(Concurrency::parse(&metadata).is_err(), "{invalid}");
        }
    }

    #[test]
    fn a_spawned_handle_must_not_be_discarded() {
        let program = r#"
//- minicore: future, sized
//- /lib.rs crate:shop deps:std,tokio cfg:test
pub async fn dropped() { tokio::spawn(async {}); }
pub async fn ignored() { let _ = tokio::spawn(async {}); }
pub fn assigned() { _ = tokio::task::spawn_blocking(|| 1); }
pub fn thread() { std::thread::spawn(|| {}); }
pub async fn awaited() { tokio::spawn(async {}).await; }
pub fn pushed() { let mut handles = std::Vec::new(); handles.push(tokio::spawn(async {})); }
pub fn named() { let _handle = std::thread::spawn(|| {}); }
pub fn returned() -> tokio::JoinHandle { tokio::spawn(async {}) }
pub fn passed() { keep(tokio::spawn(async {})); }
fn keep(_handle: tokio::JoinHandle) {}
#[test]
fn tested() { tokio::spawn(async {}); }
#[cfg(test)]
mod tests { fn helper() { std::thread::spawn(|| {}); } }
"#;
        assert_eq!(
            report(Truss::OwnedTasks, program),
            [
                "lib.rs:1 shop::dropped drops the handle of tokio::spawn (nothing awaits, joins or aborts it)",
                "lib.rs:2 shop::ignored drops the handle of tokio::spawn (nothing awaits, joins or aborts it)",
                "lib.rs:3 shop::assigned drops the handle of tokio::task::spawn_blocking (nothing awaits, joins or aborts it)",
                "lib.rs:4 shop::thread drops the handle of std::thread::spawn (nothing awaits, joins or aborts it)",
            ]
        );
    }

    #[test]
    fn a_re_exported_item_is_public_api() {
        let program = r#"
//- /lib.rs crate:shop deps:std,money
mod inner {
    pub struct Cart;
    impl Cart { pub fn total(&self) -> u32 { 1 } fn unused(&self) {} }
    pub fn free() {}
    pub fn hidden() {}
    pub fn price() -> money::Cents { money::Cents }
}
pub use inner::Cart;
pub use inner::{free as renamed, price};
mod globbed { pub fn everything() {} }
pub use globbed::*;
mod internal { pub fn narrowed() {} }
pub(crate) use internal::narrowed;
#[doc(hidden)]
pub mod support { pub fn for_macros() {} }
"#;
        assert_eq!(
            report(Truss::UnreachableCode, program),
            [
                "lib.rs:3 shop::inner::Cart::unused (no binary or published API reaches it)",
                "lib.rs:5 shop::inner::hidden (no binary or published API reaches it)",
                "lib.rs:12 shop::internal::narrowed (no binary or published API reaches it)",
            ]
        );
        assert_eq!(
            report(Truss::OwnedApiTypes, program),
            ["lib.rs:6 shop::inner::price exposes money::Cents (type owned by another package)"]
        );
    }

    #[test]
    fn a_type_a_caller_receives_without_naming_it_is_public_api() {
        let program = r#"
//- /lib.rs crate:shop deps:std
mod hidden {
    pub struct Throttle;
    impl Throttle { pub fn get_ref(&self) -> u32 { 1 } fn private(&self) {} }
    pub struct Failure;
    impl Failure { pub fn method(&self) -> u32 { 2 } }
    pub struct Inner;
    impl Inner { pub fn depth(&self) -> u32 { 3 } }
    pub struct Unused;
    impl Unused { pub fn never(&self) {} }
}
pub trait Ext { fn throttle(&self) -> hidden::Throttle { hidden::Throttle } }
pub trait Convert { type Error; fn convert(&self) -> u32; }
pub struct Filter { pub inner: hidden::Inner }
impl Convert for Filter { type Error = hidden::Failure; fn convert(&self) -> u32 { 0 } }
"#;
        assert_eq!(
            report(Truss::UnreachableCode, program),
            [
                "lib.rs:3 shop::hidden::Throttle::private (no binary or published API reaches it)",
                "lib.rs:9 shop::hidden::Unused::never (no binary or published API reaches it)",
            ]
        );
    }

    #[test]
    fn a_trait_method_is_live_when_a_call_reaches_its_implementation() {
        let program = r#"
//- /lib.rs crate:shop deps:std
trait Digits { fn count(self) -> u8; }
impl Digits for u8 { fn count(self) -> u8 { 3 } }
impl Digits for u16 { fn count(self) -> u8 { 5 } }
macro_rules! widen { ($t:ty) => { impl Digits for $t { fn count(self) -> u8 { 10 } } }; }
widen!(u32);
impl Generated { fn unused(&self) {} }
pub fn width(value: u8) -> u8 { Digits::count(value) }
pub fn wide(value: u32) -> u8 { value.count() }
"#;
        assert_eq!(
            report(Truss::UnreachableCode, program),
            [
                "lib.rs:3 shop::u16::count (no binary or published API reaches it)",
                "lib.rs:6 shop::Generated::unused (no binary or published API reaches it)",
            ]
        );
    }

    #[test]
    fn a_function_an_attribute_names_is_referenced() {
        let program = r#"
//- /lib.rs crate:shop deps:std
pub struct Config {
    #[serde(deserialize_with = "parse")]
    pub level: u32,
    #[serde(with = "millis")]
    pub wait: u32,
    #[arg(value_parser = crate::jobs::parse_jobs, default_value_t = default_jobs())]
    pub jobs: u32,
}
fn parse() {}
mod millis { pub fn serialize() {} pub fn deserialize() {} pub fn other() {} }
mod jobs { pub fn parse_jobs() {} }
fn default_jobs() -> u32 { 1 }
fn unused() {}
#[no_mangle]
fn exported_symbol() {}
extern "C" fn callback() {}
#[error("failed: {}", describe(.0))]
pub struct Failure(pub u32);
fn describe(_code: &u32) -> u32 { 0 }
pub fn render(config: &Config) -> u32 { formatdoc!("{}", config.backend_import()) }
impl Config { fn backend_import(&self) -> u32 { 0 } }
"#;
        assert_eq!(
            report(Truss::UnreachableCode, program),
            [
                "lib.rs:10 shop::millis::other (no binary or published API reaches it)",
                "lib.rs:13 shop::unused (no binary or published API reaches it)",
            ]
        );
    }

    #[test]
    fn an_import_compiled_only_for_tests_makes_no_cycle() {
        let program = r#"
//- /lib.rs crate:shop deps:std cfg:test
pub mod parse { pub fn low() -> u32 { crate::defs::flag() } }
pub mod defs {
    pub fn flag() -> u32 { 1 }
    #[cfg(test)]
    use crate::parse::low;
    #[cfg(test)]
    fn sample() -> u32 { low() }
    #[cfg(not(test))]
    fn production() -> u32 { crate::ledger::post() }
}
pub mod ledger { pub fn post() -> u32 { crate::defs::flag() } }
"#;
        assert_eq!(
            report(Truss::AcyclicModules, program),
            ["lib.rs:9 shop::defs -> shop::ledger -> shop::defs (module cycle)"]
        );
    }

    #[test]
    fn code_is_test_only_when_only_a_test_build_compiles_it() {
        let program = r#"
//- /lib.rs crate:shop deps:std cfg:test,feature=std
#[cfg(any(test, fuzzing))]
mod fuzz { pub(crate) fn harness() {} }
#[cfg(not(all(test, loom)))]
mod real { pub(crate) fn unused() {} }
#[cfg(all(test, not(loom)))]
mod mocks { pub(crate) fn mock() {} }
#[cfg(any(test, feature = "std"))]
mod either { pub(crate) fn optional() {} }
#[cfg(feature = "std")]
mod featured { pub(crate) fn gated() {} }
"#;
        assert_eq!(
            report(Truss::UnreachableCode, program),
            [
                "lib.rs:4 shop::real::unused (no binary or published API reaches it)",
                "lib.rs:8 shop::either::optional (no binary or published API reaches it)",
                "lib.rs:10 shop::featured::gated (no binary or published API reaches it)",
            ]
        );
    }

    #[test]
    fn an_allow_entry_matches_the_path_the_owner_exports() {
        let program = r#"
//- /lib.rs crate:shop deps:std,http
pub fn code() -> http::StatusCode { http::StatusCode }
pub use http::helper;
//- /http.rs crate:http library
mod status { pub struct StatusCode; }
pub use status::StatusCode;
pub fn helper() {}
"#;
        let allow = |entries: serde_json::Value| {
            report_with(
                Truss::OwnedApiTypes,
                program,
                &serde_json::json!({"owned-api-types": {"allow": entries}}),
            )
        };
        assert_eq!(
            report(Truss::OwnedApiTypes, program),
            [
                "lib.rs:1 shop::code exposes http::status::StatusCode (type owned by another package)",
                "lib.rs:2 shop::helper exposes http::helper (function owned by another package)",
            ]
        );
        let exported_path = allow(serde_json::json!(["http::StatusCode"]));
        assert_eq!(
            exported_path,
            ["lib.rs:2 shop::helper exposes http::helper (function owned by another package)"]
        );
        assert_eq!(
            allow(serde_json::json!(["http::status::StatusCode"])),
            exported_path
        );
        assert!(allow(serde_json::json!(["http"])).is_empty());
    }

    #[test]
    fn a_layer_check_without_a_declaration_does_not_apply() {
        let none = serde_json::json!({});
        assert!(exclusion(Truss::LayeredImports, &none).is_some());
        assert!(exclusion(Truss::AcyclicModules, &none).is_none());
        assert!(validate(&[Truss::AcyclicModules, Truss::OwnedApiTypes], &none).is_ok());
        let error = validate(&[Truss::LayeredImports], &none).unwrap_err();
        assert!(error.contains("no architecture is declared"), "{error}");
        let invalid = serde_json::json!({"overtruss": {"architecture": {"layers": []}}});
        assert!(exclusion(Truss::LayeredImports, &invalid).is_none());
        assert!(validate(&[Truss::LayeredImports], &invalid).is_err());
        let allow = serde_json::json!({"overtruss": {"owned-api-types": {"allow": [""]}}});
        assert!(validate(&[Truss::OwnedApiTypes], &allow).is_err());
    }

    /// A workspace whose crate `shop` has `std::sync` in scope, compiled for tests.
    fn with_locks(program: &str) -> String {
        format!(
            "//- minicore: deref\n//- /lib.rs crate:shop deps:std cfg:test\nuse std::sync::{{Arc, Mutex, RwLock}};\n{program}"
        )
    }

    /// The lock-order findings of a program, with `std::sync` in scope.
    fn lock_order(program: &str) -> Vec<String> {
        report(Truss::ConsistentLockOrder, &with_locks(program))
    }

    #[test]
    fn locks_taken_in_both_orders_are_reported_through_a_call() {
        let program = r#"pub struct Bank { a: Mutex<u32>, b: Mutex<u32> }
impl Bank {
    pub fn credit(&self) { let _a = self.a.lock().unwrap(); self.take_b(); }
    fn take_b(&self) { self.b.lock().unwrap().push(1); }
    pub fn debit(&self) { let _b = self.b.lock().unwrap(); let _a = self.a.lock().unwrap(); }
}
"#;
        assert_eq!(
            lock_order(program),
            [
                "lib.rs:4 shop::Bank::a and shop::Bank::b are taken in both orders: shop::Bank::a then shop::Bank::b in shop::Bank::credit through shop::Bank::take_b (lib.rs:4 -> lib.rs:5); shop::Bank::b then shop::Bank::a in shop::Bank::debit (lib.rs:6 -> lib.rs:6) (two threads taking them in opposite orders can deadlock)"
            ]
        );
    }

    #[test]
    fn a_guard_ends_with_its_statement_block_or_drop() {
        let program = r#"pub struct Bank { a: Mutex<u32>, b: Mutex<u32> }
impl Bank {
    pub fn forward(&self) { let _a = self.a.lock().unwrap(); self.b.lock().unwrap().push(1); }
    pub fn temporary(&self) { self.b.lock().unwrap().push(1); self.a.lock().unwrap().push(2); }
    pub fn dropped(&self) { let b = self.b.lock().unwrap(); std::mem::drop(b); let _a = self.a.lock().unwrap(); }
    pub fn scoped(&self) { { let _b = self.b.lock().unwrap(); } let _a = self.a.lock().unwrap(); }
    pub fn discarded(&self) { let _ = self.b.lock(); let _a = self.a.lock().unwrap(); }
    pub fn tried(&self) { let _b = self.b.lock().unwrap(); let _a = self.a.try_lock(); }
}
"#;
        assert!(lock_order(program).is_empty());
    }

    #[test]
    fn read_and_write_guards_statics_and_shared_fields_are_locks() {
        let program = r#"pub struct Cache { index: RwLock<u32>, shared: Arc<Mutex<u32>> }
static LOG: Mutex<u32> = loop {};
impl Cache {
    pub fn get(&self) { let _i = self.index.read().unwrap(); LOG.lock().unwrap().push(1); }
    pub fn put(&self) { let _l = LOG.lock().unwrap(); self.index.write().unwrap().push(1); }
    pub fn share(&self) { let _s = self.shared.lock().unwrap(); self.index.write().unwrap().push(2); }
    pub fn rebuild(&self) { let _i = self.index.write().unwrap(); self.shared.lock().unwrap().push(3); }
}
"#;
        assert_eq!(
            lock_order(program),
            [
                "lib.rs:5 shop::Cache::index and shop::LOG are taken in both orders: shop::Cache::index then shop::LOG in shop::Cache::get (lib.rs:5 -> lib.rs:5); shop::LOG then shop::Cache::index in shop::Cache::put (lib.rs:6 -> lib.rs:6) (two threads taking them in opposite orders can deadlock)",
                "lib.rs:7 shop::Cache::index and shop::Cache::shared are taken in both orders: shop::Cache::index then shop::Cache::shared in shop::Cache::rebuild (lib.rs:8 -> lib.rs:8); shop::Cache::shared then shop::Cache::index in shop::Cache::share (lib.rs:7 -> lib.rs:7) (two threads taking them in opposite orders can deadlock)",
            ]
        );
    }

    #[test]
    fn two_guards_of_one_field_in_one_function_are_reported() {
        let program = r#"pub struct Account { balance: Mutex<u32> }
pub fn transfer(from: &Account, to: &Account) { let _f = from.balance.lock().unwrap(); let _t = to.balance.lock().unwrap(); }
pub fn audit(account: &Account) { let _g = account.balance.lock().unwrap(); helper(account); }
fn helper(account: &Account) { account.balance.lock().unwrap().push(1); }
"#;
        assert_eq!(
            lock_order(program),
            [
                "lib.rs:3 shop::Account::balance is taken while a guard of it is held: shop::Account::balance then shop::Account::balance in shop::transfer (lib.rs:3 -> lib.rs:3) (two threads locking two instances in opposite orders deadlock, and one instance deadlocks alone)"
            ]
        );
    }

    #[test]
    fn a_declared_lock_type_takes_part_in_the_order() {
        let program = r#"pub mod sync {
    pub struct Tracked { inner: std::sync::Mutex<u32> }
    impl Tracked { pub fn lock(&self) -> u32 { self.inner.lock().unwrap().push(1); 1 } }
}
pub struct Pool { a: sync::Tracked, b: sync::Tracked }
pub fn one(pool: &Pool) { let _a = pool.a.lock(); let _b = pool.b.lock(); }
pub fn two(pool: &Pool) { let _b = pool.b.lock(); let _a = pool.a.lock(); }
"#;
        assert!(lock_order(program).is_empty());
        let declared = report_with(
            Truss::ConsistentLockOrder,
            &with_locks(program),
            &serde_json::json!({"concurrency": {"locks": ["shop::sync::Tracked"]}}),
        );
        assert_eq!(
            declared,
            [
                "lib.rs:7 shop::Pool::a and shop::Pool::b are taken in both orders: shop::Pool::a then shop::Pool::b in shop::one (lib.rs:7 -> lib.rs:7); shop::Pool::b then shop::Pool::a in shop::two (lib.rs:8 -> lib.rs:8) (two threads taking them in opposite orders can deadlock)"
            ]
        );
        let empty = serde_json::json!({"overtruss": {"concurrency": {"locks": [""]}}});
        assert!(validate(&[Truss::ConsistentLockOrder], &empty).is_err());
    }

    #[test]
    fn spawned_unidentified_and_test_code_add_no_order() {
        let program = r#"pub struct Bank { a: Mutex<u32>, b: Mutex<u32> }
impl Bank {
    pub fn forward(&self) { let _a = self.a.lock().unwrap(); self.b.lock().unwrap().push(1); }
    pub fn spawned(&'static self) { let _b = self.b.lock().unwrap(); std::thread::spawn(move || self.a.lock().unwrap().push(1)); }
    pub fn local(&self, a: &Mutex<u32>) { let _b = self.b.lock().unwrap(); a.lock().unwrap().push(1); }
    #[cfg(test)]
    fn tested(&self) { let _b = self.b.lock().unwrap(); self.a.lock().unwrap().push(1); }
}
#[test]
fn backwards() { let bank: Bank = loop {}; let _b = bank.b.lock().unwrap(); bank.a.lock().unwrap().push(1); }
"#;
        assert!(lock_order(program).is_empty());
        let facts = crate::facts::fixture(&format!("{}{STD}", with_locks(program)), true).unwrap();
        let unidentified: Vec<_> = facts
            .acquisitions
            .iter()
            .filter(|acquisition| acquisition.lock.is_none())
            .map(|acquisition| acquisition.site.to_string())
            .collect();
        assert_eq!(unidentified, ["lib.rs:6"]);
    }
}
