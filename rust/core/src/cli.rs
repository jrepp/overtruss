//! Pure CLI formatting and flag-parsing helpers shared by the native producers.
//! Kept free of filesystem, environment, clock, and terminal effects so
//! `overtruss-core` remains in the effect-free `model` layer.

use crate::catalog::TrussSpec;
use std::ffi::OsString;
use std::fmt::Write;

/// Formats the `list` subcommand rows (`CODE  TITLE`) for a producer's catalog.
pub fn format_list<T: TrussSpec>(all: &[T]) -> String {
    let mut out = String::new();
    for truss in all {
        let _ = writeln!(out, "{}  {}", truss.code(), truss.title());
    }
    out
}

/// Parses interspersed positional arguments and an optional `--grow-reason TEXT`
/// flag for a producer's `baseline` subcommand.
pub fn parse_baseline_args(
    args: &[OsString],
    usage: &'static str,
) -> Result<(Vec<String>, Option<String>), String> {
    let mut grow_reason: Option<String> = None;
    let mut positional: Vec<String> = Vec::new();
    let mut iter = args.iter();
    while let Some(arg) = iter.next() {
        let word = arg.to_str().ok_or(usage)?;
        if word == "--grow-reason" {
            let reason = iter.next().and_then(|v| v.to_str()).ok_or(usage)?;
            grow_reason = Some(reason.to_owned());
        } else if !word.starts_with('-') {
            positional.push(word.to_owned());
        } else {
            return Err(usage.to_owned());
        }
    }
    Ok((positional, grow_reason))
}
