//! The derive calls the functions its field attributes name.
use derive_stub::Settings;

#[derive(Settings)]
pub struct Config {
    #[settings(parse_with = "parse_level")]
    pub level: u32,
    #[settings(with = "millis")]
    pub wait: u64,
    #[settings(default = crate::jobs::default_jobs)]
    pub jobs: u32,
}

fn parse_level(text: &str) -> u32 {
    text.len() as u32
}

mod millis {
    pub fn serialize(value: u64) -> u64 {
        value
    }

    pub fn deserialize(value: u64) -> u64 {
        value
    }
}

mod jobs {
    pub fn default_jobs() -> u32 {
        1
    }
}

/// The derive formats the message with `describe`.
#[derive(derive_stub::Error)]
#[error("failed: {}", describe(.0))]
pub struct Failure(pub u32);

fn describe(code: &u32) -> u32 {
    *code
}

/// The macro's input calls `Config::summary`.
pub fn render(config: &Config) -> u32 {
    derive_stub::formatdoc!("{}", config.summary())
}

impl Config {
    fn summary(&self) -> u32 {
        self.level
    }
}

/// Handed to C code as a callback.
extern "C" fn on_signal(code: i32) -> i32 {
    code
}

/// Nothing names it, in code or in an attribute.
fn stale() -> u32 {
    0
}
