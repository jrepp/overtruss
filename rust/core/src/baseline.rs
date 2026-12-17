//! Shrink-only baselines: the count of findings per key that a truss allows.
//!
//! A baseline lives at `truss/baselines/CODE.txt` under the workspace root,
//! in the Go CLI's format, so the repository's allowance tooling reads both:
//! comment lines start with `#`, and each row is `<count> <key>`, sorted by
//! key. A key that a plain row cannot carry is written `quoted <count> "<key>"`
//! with JSON escapes, which Go's string unquoting also reads. Reading and
//! writing the file is the caller's; everything here is pure.

use crate::catalog::{Finding, TrussSpec};
use std::collections::BTreeMap;
use std::fmt::Write;

/// Findings counted by key.
pub type Counts = BTreeMap<String, usize>;

/// The truss's public words: the code a finding names, the title the
/// inventory prints and the rule it holds the tree to. One bundle, so
/// every caller hands the catalog's row exactly once.
pub struct Words<'a> {
    pub code: &'a str,
    pub title: &'a str,
    pub rule: &'a str,
}

/// Builds the [`Words`] header bundle from any [`TrussSpec`].
pub fn words<T: TrussSpec>(truss: T) -> Words<'static> {
    Words {
        code: truss.code(),
        title: truss.title(),
        rule: truss.rule(),
    }
}

/// Starts the header line that records a decision to let a baseline grow.
/// The lines are kept when the baseline is recorded again.
const GROWN: &str = "Grown at ";

/// Keeps a grow note, which quotes a reason, out of the secret scanner's way,
/// as the Go CLI does.
const ALLOWLIST_PRAGMA: &str = " # pragma: allowlist secret";

/// How many grown keys a note or refusal names before counting the rest.
const SHOWN: usize = 5;

/// A baseline's path relative to the workspace root. Every producer stores
/// its baselines at the same relative path, so the repository's allowance
/// tooling reads them all.
pub fn path(code: &str) -> String {
    format!("truss/baselines/{code}.txt")
}

/// Counts the findings that carry a key.
pub fn counts(findings: &[Finding]) -> Counts {
    let mut counts = Counts::new();
    for key in findings.iter().filter_map(|finding| finding.key.as_ref()) {
        *counts.entry(key.clone()).or_default() += 1;
    }
    counts
}

/// A recorded baseline: the allowance of each key and the grow notes of its header.
#[derive(Debug, Default, PartialEq, Eq)]
pub struct Baseline {
    allowed: Counts,
    notes: Vec<String>,
}

/// A truss's baseline as a run found it: where it is and what it holds.
pub struct Allowance {
    pub path: String,
    /// Why the file could not be read or parsed, when it could not.
    pub baseline: Result<Baseline, String>,
}

impl Baseline {
    pub fn parse(text: &str) -> Result<Self, String> {
        let mut baseline = Self::default();
        for (index, line) in text.lines().enumerate() {
            let number = index + 1;
            let line = line.trim();
            if line.is_empty() {
                continue;
            }
            if let Some(comment) = line.strip_prefix('#') {
                let comment = comment.strip_prefix(' ').unwrap_or(comment);
                if comment.starts_with(GROWN) {
                    baseline.notes.push(comment.to_owned());
                }
                continue;
            }
            let (row, quoted) = match line.strip_prefix("quoted ") {
                Some(row) => (row, true),
                None => (line, false),
            };
            let malformed = || {
                format!("line {number}: malformed row `{line}` (want \"<positive count> <key>\")")
            };
            let (count, key) = row.split_once(' ').ok_or_else(malformed)?;
            let count: usize = count
                .parse()
                .ok()
                .filter(|count| *count > 0)
                .ok_or_else(malformed)?;
            let key = key.trim();
            let key = if quoted {
                serde_json::from_str::<String>(key)
                    .map_err(|error| format!("line {number}: invalid quoted key: {error}"))?
            } else {
                key.to_owned()
            };
            if baseline.allowed.contains_key(&key) {
                return Err(format!("line {number}: duplicate key `{key}`"));
            }
            baseline.allowed.insert(key, count);
        }
        Ok(baseline)
    }

    /// The recorded debt.
    pub(crate) fn total(&self) -> usize {
        self.allowed.values().sum()
    }

    /// How many keys carry an allowance.
    pub(crate) fn entries(&self) -> usize {
        self.allowed.len()
    }

    fn allowed(&self, key: &str) -> usize {
        self.allowed.get(key).copied().unwrap_or(0)
    }

    /// The keys holding more than their allowance, as `key: N, allowed M`.
    pub(crate) fn grown(&self, counts: &Counts) -> Vec<String> {
        counts
            .iter()
            .filter(|(key, count)| **count > self.allowed(key))
            .map(|(key, count)| format!("{key}: {count}, allowed {}", self.allowed(key)))
            .collect()
    }

    /// The keys holding fewer than their allowance, as
    /// `key: now N, baseline says M`. Lowering them stops the slack being
    /// spent again.
    pub(crate) fn stale(&self, counts: &Counts) -> Vec<String> {
        self.allowed
            .iter()
            .filter(|(key, allowed)| counts.get(*key).copied().unwrap_or(0) < **allowed)
            .map(|(key, allowed)| {
                let now = counts.get(key).copied().unwrap_or(0);
                format!("{key}: now {now}, baseline says {allowed}")
            })
            .collect()
    }

    /// What `check` reports against this baseline: the findings of each key
    /// over its allowance followed by one line per such key, and the stale
    /// rows. A finding without a key has no allowance and is always reported.
    pub fn judge(&self, findings: &[Finding], path: &str) -> Verdict {
        let counts = counts(findings);
        let over: BTreeMap<&str, usize> = counts
            .iter()
            .filter(|(key, count)| **count > self.allowed(key))
            .map(|(key, count)| (key.as_str(), *count))
            .collect();
        let mut rows: Vec<String> = findings
            .iter()
            .filter(|finding| {
                finding
                    .key
                    .as_deref()
                    .is_none_or(|key| over.contains_key(key))
            })
            .map(|finding| finding.text.clone())
            .collect();
        for (key, count) in &over {
            rows.push(format!(
                "{key}: {count} measured, {} allowed by {path}",
                self.allowed(key)
            ));
        }
        Verdict {
            rows,
            stale: self.stale(&counts),
        }
    }
}

/// What a check concludes against a baseline.
pub struct Verdict {
    /// The lines to print; any line fails the check.
    pub rows: Vec<String>,
    /// Keys whose allowance is above what was measured.
    pub stale: Vec<String>,
}

/// Renders the baseline that records `counts` for the truss named by `code`,
/// `title` and `rule`. Against a previous baseline a key may only shrink: a
/// rise is refused unless `grow_reason` explains it, and the explanation is
/// kept in the header with the time `at`. A first baseline grows nothing.
/// Keys measured at zero are left out.
pub fn record(
    producer: &str,
    words: &Words,
    counts: &Counts,
    previous: Option<&Baseline>,
    grow_reason: Option<&str>,
    at: &str,
) -> Result<String, String> {
    let Words { code, title, rule } = *words;
    let mut notes = previous
        .map(|baseline| baseline.notes.clone())
        .unwrap_or_default();
    let grown = previous
        .map(|baseline| baseline.grown(counts))
        .unwrap_or_default();
    if !grown.is_empty() {
        let reason = grow_reason
            .map(|reason| reason.split_whitespace().collect::<Vec<_>>().join(" "))
            .filter(|reason| !reason.is_empty());
        let Some(reason) = reason else {
            return Err(format!(
                "baseline recording only accepts shrinkage unless growth is explained; nothing was written:\n  {code} would grow at {} keys: {}\nChange the code so the count does not rise (each truss's fix says how). If the owner decided to take the debt, rerun with --grow-reason \"<why, and who decided>\"; the reason is written into the baseline for review",
                grown.len(),
                summarize(&grown)
            ));
        };
        notes.push(format!(
            "{GROWN}{at}: {reason} ({}){ALLOWLIST_PRAGMA}",
            summarize(&grown)
        ));
    }
    let mut text = String::new();
    let mut header = vec![
        format!("{code}: {title}"),
        rule.to_owned(),
        format!(
            "Recorded by `{producer} baseline {}`. This list may only shrink.",
            words.code
        ),
        "Format: <count> <key> or quoted <count> <JSON double-quoted key>".to_owned(),
    ];
    header.extend(notes);
    for line in header {
        let _ = writeln!(text, "# {line}");
    }
    for (key, count) in counts.iter().filter(|(_, count)| **count > 0) {
        if key.is_empty() || key.trim() != key || key.contains(['\r', '\n']) {
            let quoted = serde_json::to_string(key).unwrap_or_default();
            let _ = writeln!(text, "quoted {count} {quoted}");
        } else {
            let _ = writeln!(text, "{count} {key}");
        }
    }
    Ok(text)
}

/// Names the first few keys and counts the rest.
fn summarize(keys: &[String]) -> String {
    if keys.len() <= SHOWN {
        return keys.join("; ");
    }
    format!(
        "{}; and {} more",
        keys[..SHOWN].join("; "),
        keys.len() - SHOWN
    )
}

#[cfg(test)]
mod tests {
    use super::*;

    const WORDS: Words = Words {
        code: CODE,
        title: TITLE,
        rule: RULE,
    };

    fn finding(key: &str, line: u32) -> Finding {
        Finding {
            file: Some("lib.rs".to_owned()),
            line,
            text: format!("lib.rs:{line} unsafe block in {key}::f (unsafe code in crate {key})"),
            module: Some(key.to_owned()),
            key: Some(key.to_owned()),
        }
    }

    fn baseline(rows: &str) -> Baseline {
        Baseline::parse(&format!("# header\n{rows}")).unwrap()
    }

    const PATH: &str = "truss/baselines/rust.security.unsafe-budget.txt";
    const CODE: &str = "rust.security.unsafe-budget";
    const TITLE: &str = "Unsafe code stays within each crate's recorded budget";
    const RULE: &str = "Production code writes no unsafe beyond the budget.";

    #[test]
    fn a_count_at_its_allowance_passes() {
        let findings = [finding("shop", 1), finding("shop", 2)];
        let verdict = baseline("2 shop\n").judge(&findings, PATH);
        assert!(verdict.rows.is_empty());
        assert!(verdict.stale.is_empty());
    }

    #[test]
    fn a_rise_reports_the_key_s_findings_and_its_measure() {
        let findings = [finding("cart", 1), finding("shop", 2), finding("shop", 3)];
        let verdict = baseline("1 cart\n1 shop\n").judge(&findings, PATH);
        assert_eq!(
            verdict.rows,
            [
                "lib.rs:2 unsafe block in shop::f (unsafe code in crate shop)",
                "lib.rs:3 unsafe block in shop::f (unsafe code in crate shop)",
                "shop: 2 measured, 1 allowed by truss/baselines/rust.security.unsafe-budget.txt",
            ]
        );
    }

    #[test]
    fn a_new_key_has_no_allowance() {
        let verdict = baseline("1 shop\n").judge(&[finding("cart", 4)], PATH);
        assert_eq!(verdict.rows.len(), 2);
        assert!(verdict.rows[1].starts_with("cart: 1 measured, 0 allowed"));
        assert_eq!(verdict.stale, ["shop: now 0, baseline says 1"]);
    }

    #[test]
    fn a_shrunken_key_is_stale_and_passes() {
        let verdict = baseline("3 shop\n").judge(&[finding("shop", 1)], PATH);
        assert!(verdict.rows.is_empty());
        assert_eq!(verdict.stale, ["shop: now 1, baseline says 3"]);
    }

    #[test]
    fn a_malformed_row_is_rejected() {
        for rows in [
            "shop\n",
            "0 shop\n",
            "-1 shop\n",
            "two shop\n",
            "1 shop\n2 shop\n",
            "quoted 1 shop\n",
        ] {
            assert!(Baseline::parse(rows).is_err(), "{rows:?}");
        }
        let quoted = Baseline::parse("quoted 2 \" odd key\"\n").unwrap();
        assert_eq!(quoted.allowed(" odd key"), 2);
    }

    #[test]
    fn recording_writes_sorted_rows_and_drops_zero_counts() {
        let counts = Counts::from([
            ("shop".to_owned(), 2),
            ("cart".to_owned(), 1),
            ("empty".to_owned(), 0),
            (" padded".to_owned(), 1),
        ]);
        let text = record("overtruss-rust", &WORDS, &counts, None, None, "now").unwrap();
        let rows: Vec<_> = text.lines().filter(|line| !line.starts_with('#')).collect();
        assert_eq!(rows, ["quoted 1 \" padded\"", "1 cart", "2 shop"]);
        assert!(text.starts_with("# rust.security.unsafe-budget: "));
        let reread = Baseline::parse(&text).unwrap();
        assert_eq!(reread.total(), 4);
        assert_eq!(reread.entries(), 3);
    }

    #[test]
    fn recording_refuses_growth_without_a_reason() {
        let previous = baseline("1 shop\n");
        let counts = Counts::from([("shop".to_owned(), 2)]);
        let refused = record(
            "overtruss-rust",
            &WORDS,
            &counts,
            Some(&previous),
            None,
            "now",
        );
        let error = refused.unwrap_err();
        assert!(error.contains("nothing was written"), "{error}");
        assert!(error.contains("shop: 2, allowed 1"), "{error}");
        assert!(
            record(
                "overtruss-rust",
                &WORDS,
                &counts,
                Some(&previous),
                Some("  "),
                "now"
            )
            .is_err()
        );
    }

    #[test]
    fn explained_growth_is_noted_and_kept() {
        let previous = baseline("1 shop\n");
        let counts = Counts::from([("shop".to_owned(), 2), ("cart".to_owned(), 1)]);
        let text = record(
            "overtruss-rust",
            &WORDS,
            &counts,
            Some(&previous),
            Some("FFI to the\n allocator; owner decided"),
            "2026-12-03T00:00:00Z",
        )
        .unwrap();
        let note = "# Grown at 2026-12-03T00:00:00Z: FFI to the allocator; owner decided (cart: 1, allowed 0; shop: 2, allowed 1) # pragma: allowlist secret";
        assert!(text.lines().any(|line| line == note), "{text}");
        let shrunk = Counts::from([("shop".to_owned(), 1)]);
        let again = Baseline::parse(&text).unwrap();
        let text = record(
            "overtruss-rust",
            &WORDS,
            &shrunk,
            Some(&again),
            None,
            "later",
        )
        .unwrap();
        assert!(text.lines().any(|line| line == note), "{text}");
        assert!(text.ends_with("\n1 shop\n"), "{text}");
    }

    #[test]
    fn a_first_baseline_records_any_count() {
        let counts = Counts::from([("shop".to_owned(), 9)]);
        assert!(record("overtruss-rust", &WORDS, &counts, None, None, "now").is_ok());
    }
}
