//! The project's declared design values: the type scale and the weight set a
//! locked system allows. Read from `overtruss-web.json` at the audit root,
//! parsed once here into the typed form the scanner compares against. An
//! invalid file is an input error, never a panic.

use serde::Deserialize;

/// The config file's name at the audit root, following the producers'
/// `overtruss-TOOL` naming.
pub const CONFIG_NAME: &str = "overtruss-web.json";

/// One declared size, as `"<number>px"` or `"<number>rem"`. Compared to a
/// stylesheet value by unit and magnitude, never by text, so `"16.0px"` and
/// `"16px"` are one token.
#[derive(Debug, Clone, PartialEq)]
pub struct TypeSize {
    pub value: f32,
    pub unit: SizeUnit,
    /// The value as the config wrote it, for reader-facing rows.
    pub raw: String,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum SizeUnit {
    Px,
    Rem,
}

/// One declared weight: `1..=1000`, or the keyword `"normal"` (`400`) or
/// `"bold"` (`700`). Stored as its numeric weight.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub struct TypeWeight(u16);

impl TypeWeight {
    pub fn value(self) -> u16 {
        self.0
    }
}

/// The declared values a project locks its web styles to.
#[derive(Debug, Default, PartialEq)]
pub struct Config {
    pub font_sizes: Vec<TypeSize>,
    pub font_weights: Vec<TypeWeight>,
}

#[derive(Deserialize, Debug)]
#[serde(deny_unknown_fields, rename_all = "kebab-case")]
struct RawConfig {
    font_sizes: Vec<serde_json::Value>,
    font_weights: Vec<serde_json::Value>,
}

impl Config {
    /// Parses the config text. Errors name the file and the offending entry.
    pub fn parse(text: &str) -> Result<Self, String> {
        let raw: RawConfig =
            serde_json::from_str(text).map_err(|error| format!("{CONFIG_NAME}: {error}"))?;
        let font_sizes = raw
            .font_sizes
            .iter()
            .enumerate()
            .map(|(index, value)| {
                parse_size(value)
                    .map_err(|error| format!("{CONFIG_NAME}: font-sizes[{index}]: {error}"))
            })
            .collect::<Result<_, _>>()?;
        let font_weights = raw
            .font_weights
            .iter()
            .enumerate()
            .map(|(index, value)| {
                parse_weight(value)
                    .map_err(|error| format!("{CONFIG_NAME}: font-weights[{index}]: {error}"))
            })
            .collect::<Result<_, _>>()?;
        Ok(Config {
            font_sizes,
            font_weights,
        })
    }

    /// Whether a numeric weight is declared.
    pub fn allows_weight(&self, weight: f32) -> bool {
        self.font_weights
            .iter()
            .any(|declared| (f32::from(declared.value()) - weight).abs() < 1e-3)
    }

    /// Whether a px/rem size is declared.
    pub fn allows_size(&self, value: f32, unit: SizeUnit) -> bool {
        self.font_sizes
            .iter()
            .any(|declared| declared.unit == unit && (declared.value - value).abs() < 1e-4)
    }
}

/// Formats a number the way CSS writes it: `16.0` as `16`, `1.5` as `1.5`.
pub(crate) fn number(value: f32) -> String {
    if value.fract() == 0.0 && value.abs() < 1e15 {
        format!("{}", value as i64)
    } else {
        format!("{value}")
    }
}

fn parse_size(value: &serde_json::Value) -> Result<TypeSize, String> {
    let Some(text) = value.as_str() else {
        return Err(format!(
            "expected a px or rem size such as \"16px\", got {value}"
        ));
    };
    let trimmed = text.trim();
    let invalid = || format!("expected a px or rem size such as \"16px\", got \"{text}\"");
    // The unit starts after the last digit or dot of the number part.
    let split = trimmed
        .rfind(|c: char| c.is_ascii_digit() || c == '.')
        .map(|end| end + 1)
        .ok_or_else(invalid)?;
    let (value_part, unit_part) = trimmed.split_at(split);
    let unit = match unit_part {
        "px" => SizeUnit::Px,
        "rem" => SizeUnit::Rem,
        _ => return Err(invalid()),
    };
    let parsed = value_part.parse::<f32>().map_err(|_| invalid())?;
    if !parsed.is_finite() || parsed < 0.0 {
        return Err(format!("expected a non-negative size, got \"{text}\""));
    }
    Ok(TypeSize {
        value: parsed,
        unit,
        raw: text.to_owned(),
    })
}

fn parse_weight(value: &serde_json::Value) -> Result<TypeWeight, String> {
    if let Some(number) = value.as_u64() {
        return u16::try_from(number)
            .ok()
            .filter(|weight| (1..=1000).contains(weight))
            .map(TypeWeight)
            .ok_or_else(|| format!("expected a weight from 1 to 1000, got {number}"));
    }
    if let Some(text) = value.as_str() {
        return match text {
            "normal" => Ok(TypeWeight(400)),
            "bold" => Ok(TypeWeight(700)),
            _ => Err(format!(
                "expected a weight from 1 to 1000, or \"normal\" or \"bold\", got \"{text}\""
            )),
        };
    }
    Err(format!(
        "expected a weight from 1 to 1000, or \"normal\" or \"bold\", got {value}"
    ))
}

#[cfg(test)]
mod tests {
    use super::*;

    fn parse(text: &str) -> Config {
        Config::parse(text).unwrap()
    }

    #[test]
    fn a_valid_config_declares_the_scale_and_the_set() {
        let config = parse(
            r#"{"font-sizes": ["16px", "0.9375rem"], "font-weights": [400, "bold", "normal"]}"#,
        );
        assert_eq!(
            config.font_sizes,
            [
                TypeSize {
                    value: 16.0,
                    unit: SizeUnit::Px,
                    raw: "16px".to_owned()
                },
                TypeSize {
                    value: 0.9375,
                    unit: SizeUnit::Rem,
                    raw: "0.9375rem".to_owned()
                },
            ]
        );
        // The keywords carry their numeric weights.
        assert_eq!(
            config
                .font_weights
                .iter()
                .map(|weight| weight.value())
                .collect::<Vec<_>>(),
            [400, 700, 400]
        );
    }

    #[test]
    fn equal_sizes_in_either_unit_are_declared() {
        let config = parse(r#"{"font-sizes": ["16px", "1rem"], "font-weights": [400]}"#);
        assert!(config.allows_size(16.0, SizeUnit::Px));
        assert!(config.allows_size(1.0, SizeUnit::Rem));
        // `"16.0px"` and `"16px"` are one token.
        assert!(
            parse(r#"{"font-sizes": ["16.0px"], "font-weights": [400]}"#)
                .allows_size(16.0, SizeUnit::Px)
        );
        assert!(!config.allows_size(16.0, SizeUnit::Rem));
        assert!(!config.allows_size(17.0, SizeUnit::Px));
    }

    #[test]
    fn numeric_weights_compare_by_value() {
        let config = parse(r#"{"font-sizes": ["16px"], "font-weights": [600]}"#);
        assert!(config.allows_weight(600.0));
        assert!(!config.allows_weight(550.0));
    }

    #[test]
    fn a_missing_section_is_invalid() {
        for text in [r#"{"font-sizes": ["16px"]}"#, r#"{"font-weights": [400]}"#] {
            let error = Config::parse(text).unwrap_err();
            assert!(error.starts_with(CONFIG_NAME), "{error}");
            assert!(error.contains("missing field"), "{error}");
        }
    }

    #[test]
    fn an_unknown_key_is_invalid() {
        let error =
            Config::parse(r#"{"font-sizes": ["16px"], "font-weights": [400], "colors": []}"#)
                .unwrap_err();
        assert!(error.contains("unknown field `colors`"), "{error}");
    }

    #[test]
    fn a_size_outside_px_and_rem_is_invalid() {
        for text in ["1.2em", "12pt", "16", "PX", ""] {
            let error = Config::parse(&format!(
                r#"{{"font-sizes": ["{text}"], "font-weights": [400]}}"#
            ))
            .unwrap_err();
            assert!(error.contains("font-sizes[0]"), "{text}: {error}");
        }
    }

    #[test]
    fn a_size_outside_the_range_is_invalid() {
        let error =
            Config::parse(r#"{"font-sizes": ["-2px"], "font-weights": [400]}"#).unwrap_err();
        assert!(error.contains("non-negative"), "{error}");
    }

    #[test]
    fn a_non_string_size_is_invalid() {
        let error = Config::parse(r#"{"font-sizes": [16], "font-weights": [400]}"#).unwrap_err();
        assert!(error.contains("font-sizes[0]"), "{error}");
    }

    #[test]
    fn weights_outside_1_to_1000_are_invalid() {
        for weight in ["0", "1001", "1.5", "-400", "\"semibold\"", "true"] {
            let error = Config::parse(&format!(
                r#"{{"font-sizes": ["16px"], "font-weights": [{weight}]}}"#
            ))
            .unwrap_err();
            assert!(error.contains("font-weights[0]"), "{weight}: {error}");
        }
    }

    #[test]
    fn empty_declarations_allow_nothing() {
        let config = parse(r#"{"font-sizes": [], "font-weights": []}"#);
        assert!(!config.allows_size(16.0, SizeUnit::Px));
        assert!(!config.allows_weight(400.0));
    }

    #[test]
    fn numbers_render_as_css_writes_them() {
        assert_eq!(number(16.0), "16");
        assert_eq!(number(1.5), "1.5");
        assert_eq!(number(0.9375), "0.9375");
    }
}
