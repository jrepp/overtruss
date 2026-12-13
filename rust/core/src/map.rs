//! The `overtruss/map/v1` bundle the shared pages read, in the shape fixed
//! by `truss/schema/map-v1.schema.json`. A producer fills the vocabulary,
//! totals and unit graph in its own terms; the catalog entries, the
//! occurrences and the result carry the audit.

use crate::result::{Point, TrussResult};
use crate::run::Mode;
use serde::Serialize;
use std::collections::BTreeSet;

/// The terms the pages print for the parts of a workspace. No page
/// hard-codes a language's nouns.
#[derive(Serialize)]
pub struct Vocabulary {
    pub language: &'static str,
    pub unit: Noun,
    pub group: Noun,
    pub edge: Edge,
}

#[derive(Serialize)]
pub struct Noun {
    pub singular: &'static str,
    pub plural: &'static str,
}

#[derive(Serialize)]
pub struct Edge {
    pub singular: &'static str,
    pub plural: &'static str,
    pub outgoing: &'static str,
    pub incoming: &'static str,
}

#[derive(Serialize)]
pub struct Totals {
    pub files: usize,
    pub lines: usize,
}

/// One truss of the bundle's catalog, in display order.
#[derive(Serialize)]
pub struct Entry {
    pub code: &'static str,
    pub family: &'static str,
    pub title: &'static str,
    pub rule: &'static str,
    pub fix: &'static str,
    pub mode: Mode,
    pub points: [Point; 0],
    pub control: &'static str,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub allowance: Option<EntryAllowance>,
}

/// A truss's recorded baseline and how the measured keys differ from it.
#[derive(Serialize)]
pub struct EntryAllowance {
    pub path: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub allowed: Option<usize>,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub growth: Vec<String>,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub stale: Vec<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub error: Option<String>,
}

/// One row per measured occurrence, for the per-truss lists and the heatmap.
#[derive(Serialize)]
pub struct Occurrence {
    pub truss_code: &'static str,
    pub path: String,
    pub text: String,
}

#[derive(Serialize)]
pub struct File {
    pub path: String,
    pub lines: usize,
}

/// A module that is the root of a file. Modules declared inline belong to
/// the nearest ancestor that is one.
#[derive(Serialize)]
pub struct Unit {
    pub id: String,
    pub group: String,
    pub depends_on: BTreeSet<String>,
    pub files: Vec<File>,
}

#[derive(Serialize)]
pub struct MapRun {
    #[serde(skip_serializing_if = "Option::is_none")]
    pub family: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub committed: Option<String>,
}

#[derive(Serialize)]
pub struct Bundle {
    pub schema: &'static str,
    pub language: &'static str,
    pub project: String,
    pub registry: &'static str,
    pub vocabulary: Vocabulary,
    pub totals: Totals,
    pub catalog: Vec<Entry>,
    pub result: TrussResult,
    pub occurrences: Vec<Occurrence>,
    pub units: Vec<Unit>,
    pub coverage_note: &'static str,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub run: Option<MapRun>,
}

impl Bundle {
    pub const SCHEMA: &'static str = "overtruss/map/v1";
}
