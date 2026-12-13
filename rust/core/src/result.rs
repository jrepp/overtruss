//! The `truss-result/v1` artifact: the evidence handoff of one audit run.
//! Its shape is fixed by `truss/schema/truss-result-v1.schema.json`.

use serde::{Deserialize, Serialize};

#[derive(Debug, PartialEq, Serialize, Deserialize)]
pub struct TrussResult {
    pub schema: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub registry_digest: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub head_commit: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub tree_dirty: Option<bool>,
    pub point: Point,
    pub kind: Kind,
    pub scope: Scope,
    pub producer: Producer,
    pub outcomes: Vec<Outcome>,
    /// Trusses left out of the run because they do not apply here.
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub excluded: Vec<Exclusion>,
    pub metrics: Metrics,
}

/// A truss the run left out, and why.
#[derive(Debug, PartialEq, Serialize, Deserialize)]
pub struct Exclusion {
    pub truss_code: String,
    pub reason: String,
}

/// What the run cost, so its speed is measured and not guessed.
#[derive(Clone, Debug, PartialEq, Serialize, Deserialize)]
pub struct Metrics {
    /// When the run began, in UTC as RFC 3339.
    pub started_at: String,
    pub total_ms: u64,
    pub workers: Vec<Worker>,
}

/// One evidence worker's share of a run. Workers run side by side, so their
/// times may sum to more than the total.
#[derive(Clone, Debug, PartialEq, Serialize, Deserialize)]
pub struct Worker {
    pub kind: String,
    pub ms: u64,
    /// How many trusses read this worker's evidence.
    pub trusses: usize,
}

/// Seconds since the Unix epoch as an RFC 3339 UTC timestamp.
pub fn timestamp(seconds: u64) -> String {
    const DAY: u64 = 86_400;
    // Days-to-civil conversion over 400-year eras that begin on 1 March.
    let days = seconds / DAY + 719_468;
    let (era, day_of_era) = (days / 146_097, days % 146_097);
    let year_of_era =
        (day_of_era - day_of_era / 1_460 + day_of_era / 36_524 - day_of_era / 146_096) / 365;
    let day_of_year = day_of_era - (365 * year_of_era + year_of_era / 4 - year_of_era / 100);
    let shifted_month = (5 * day_of_year + 2) / 153;
    let day = day_of_year - (153 * shifted_month + 2) / 5 + 1;
    let month = if shifted_month < 10 {
        shifted_month + 3
    } else {
        shifted_month - 9
    };
    let year = year_of_era + era * 400 + u64::from(month <= 2);
    let clock = seconds % DAY;
    format!(
        "{year:04}-{month:02}-{day:02}T{:02}:{:02}:{:02}Z",
        clock / 3_600,
        clock % 3_600 / 60,
        clock % 60
    )
}

#[cfg(test)]
mod tests {
    use super::timestamp;

    #[test]
    fn a_timestamp_is_the_utc_calendar_time() {
        for (seconds, expected) in [
            (0, "1970-01-01T00:00:00Z"),
            (951_782_399, "2000-02-28T23:59:59Z"),
            (951_782_400, "2000-02-29T00:00:00Z"),
            (1_709_251_199, "2024-02-29T23:59:59Z"),
            (1_796_327_495, "2026-12-03T19:51:35Z"),
            (4_102_444_800, "2100-01-01T00:00:00Z"),
        ] {
            assert_eq!(timestamp(seconds), expected);
        }
    }
}

impl TrussResult {
    pub const SCHEMA: &'static str = "truss-result/v1";
}

/// Where a run happens. An audit is the deep inventory.
#[derive(Copy, Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "kebab-case")]
pub enum Point {
    Nightly,
}

#[derive(Copy, Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "kebab-case")]
pub enum Kind {
    Audit,
}

#[derive(Copy, Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
pub struct Scope {
    pub whole: bool,
}

#[derive(Debug, PartialEq, Eq, Serialize, Deserialize)]
pub struct Producer {
    pub tool: String,
    pub version: String,
}

#[derive(Copy, Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "snake_case")]
pub enum Status {
    Pass,
    Violation,
    NotRun,
}

#[derive(Debug, PartialEq, Serialize, Deserialize)]
pub struct Outcome {
    pub truss_code: String,
    pub status: Status,
    pub existing_count: usize,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub sites: Vec<Site>,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub detail: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub ratchet_baseline: Option<RatchetBaseline>,
}

/// The baseline a ratchet's audit read, or why it could not.
#[derive(Debug, PartialEq, Serialize, Deserialize)]
pub struct RatchetBaseline {
    #[serde(skip_serializing_if = "Option::is_none")]
    pub entries: Option<usize>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub error: Option<String>,
}

/// Findings of one truss clustered by the unit that holds them.
#[derive(Debug, PartialEq, Serialize, Deserialize)]
pub struct Site {
    pub label: String,
    pub count: usize,
    pub files: Vec<String>,
}
