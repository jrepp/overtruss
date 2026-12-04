//! The `truss-result/v1` artifact: the evidence handoff of one audit run.
//! Its shape is fixed by `truss/schema/truss-result-v1.schema.json`.

use serde::Serialize;

#[derive(Serialize)]
pub(crate) struct TrussResult {
    pub(crate) schema: &'static str,
    pub(crate) point: Point,
    pub(crate) kind: Kind,
    pub(crate) scope: Scope,
    pub(crate) producer: Producer,
    pub(crate) outcomes: Vec<Outcome>,
    /// Trusses left out of the run because they do not apply here.
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub(crate) excluded: Vec<Exclusion>,
    pub(crate) metrics: Metrics,
}

/// A truss the run left out, and why.
#[derive(Serialize)]
pub(crate) struct Exclusion {
    pub(crate) truss_code: &'static str,
    pub(crate) reason: String,
}

/// What the run cost, so its speed is measured and not guessed.
#[derive(Clone, Serialize)]
pub(crate) struct Metrics {
    /// When the run began, in UTC as RFC 3339.
    pub(crate) started_at: String,
    pub(crate) total_ms: u64,
    pub(crate) workers: Vec<Worker>,
}

/// One evidence worker's share of a run. Workers run side by side, so their
/// times may sum to more than the total.
#[derive(Clone, Serialize)]
pub(crate) struct Worker {
    pub(crate) kind: &'static str,
    pub(crate) ms: u64,
    /// How many trusses read this worker's evidence.
    pub(crate) trusses: usize,
}

/// Seconds since the Unix epoch as an RFC 3339 UTC timestamp.
pub(crate) fn timestamp(seconds: u64) -> String {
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
    pub(crate) const SCHEMA: &'static str = "truss-result/v1";
}

/// Where a run happens. An audit is the deep inventory.
#[derive(Copy, Clone, Serialize)]
#[serde(rename_all = "kebab-case")]
pub(crate) enum Point {
    Nightly,
}

#[derive(Copy, Clone, Serialize)]
#[serde(rename_all = "kebab-case")]
pub(crate) enum Kind {
    Audit,
}

#[derive(Serialize)]
pub(crate) struct Scope {
    pub(crate) whole: bool,
}

#[derive(Serialize)]
pub(crate) struct Producer {
    pub(crate) tool: &'static str,
    pub(crate) version: String,
}

#[derive(Copy, Clone, PartialEq, Eq, Serialize)]
#[serde(rename_all = "snake_case")]
pub(crate) enum Status {
    Pass,
    Violation,
    NotRun,
}

#[derive(Serialize)]
pub(crate) struct Outcome {
    pub(crate) truss_code: &'static str,
    pub(crate) status: Status,
    pub(crate) existing_count: usize,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub(crate) sites: Vec<Site>,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub(crate) detail: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub(crate) ratchet_baseline: Option<RatchetBaseline>,
}

/// The baseline a ratchet's audit read, or why it could not.
#[derive(Serialize)]
pub(crate) struct RatchetBaseline {
    #[serde(skip_serializing_if = "Option::is_none")]
    pub(crate) entries: Option<usize>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub(crate) error: Option<String>,
}

/// Findings of one truss clustered by the unit that holds them.
#[derive(Serialize)]
pub(crate) struct Site {
    pub(crate) label: String,
    pub(crate) count: usize,
    pub(crate) files: Vec<String>,
}
