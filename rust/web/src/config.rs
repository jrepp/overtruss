//! The project's declared design values: the type scale and the weight set a
//! locked system allows. Read from `overtruss-web.json` at the audit root,
//! parsed once here into the typed form the scanner compares against. An
//! invalid file is an input error, never a panic.

use serde::Deserialize;

/// The config file's name at the audit root, following the producers'
/// `overtruss-TOOL` naming.
pub const CONFIG_NAME: &str = "overtruss-web.json";

/// One declared px, rem or em size, as `"<number>px"`, `"<number>rem"` or
/// `"<number>em"`. Compared to a stylesheet value by unit and magnitude,
/// never by text, so `"16.0px"` and `"16px"` are one token. An `em` is
/// cascade-relative, so it matches the written value only and is never
/// converted to an absolute size.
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
    /// Relative to the parent font size: matched as written, never
    /// converted to an absolute size.
    Em,
}

/// One `font-sizes` member: a px, rem or em dimension judged by unit and
/// magnitude, or a `clamp()` literal judged by normalized text.
#[derive(Debug, Clone, PartialEq)]
pub enum DeclaredSize {
    Dimension(TypeSize),
    Clamp(ClampLiteral),
}

/// A declared `clamp()` literal: the entry as the config wrote it for
/// reader-facing rows, and the form matches run on — trimmed, with runs of
/// inner whitespace collapsed to one space.
#[derive(Debug, Clone, PartialEq)]
pub struct ClampLiteral {
    pub raw: String,
    pub normalized: String,
}

/// The prefix that marks a `font-sizes` entry as a clamp() literal.
pub const CLAMP_PREFIX: &str = "clamp(";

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
    pub font_sizes: Vec<DeclaredSize>,
    pub font_weights: Vec<TypeWeight>,
    /// The custom-property prefixes `css.design.tokens-defined` checks;
    /// empty checks every `--name`.
    pub token_prefixes: Vec<String>,
    /// Root-relative path prefixes the audit does not read: built output,
    /// the checker's own fixtures, or a file whose tokens are written
    /// dynamically. A path is excluded when it equals a prefix or sits
    /// beneath one.
    pub exclude: Vec<String>,
}

#[derive(Deserialize, Debug)]
#[serde(deny_unknown_fields, rename_all = "kebab-case")]
struct RawConfig {
    font_sizes: Vec<serde_json::Value>,
    font_weights: Vec<serde_json::Value>,
    token_prefixes: Option<Vec<String>>,
    exclude: Option<Vec<String>>,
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
        let mut token_prefixes = Vec::new();
        if let Some(prefixes) = raw.token_prefixes {
            for (index, prefix) in prefixes.into_iter().enumerate() {
                if !prefix.starts_with("--") {
                    return Err(format!(
                        "{CONFIG_NAME}: token-prefixes[{index}]: expected a custom-property prefix such as \"--fs\", got \"{prefix}\""
                    ));
                }
                token_prefixes.push(prefix);
            }
        }
        let mut exclude = Vec::new();
        if let Some(paths) = raw.exclude {
            for (index, path) in paths.into_iter().enumerate() {
                if path.is_empty() || path.starts_with('/') || path.contains("//") {
                    return Err(format!(
                        "{CONFIG_NAME}: exclude[{index}]: expected a root-relative path such as \"site/dist\", got \"{path}\""
                    ));
                }
                exclude.push(path);
            }
        }
        Ok(Config {
            font_sizes,
            font_weights,
            token_prefixes,
            exclude,
        })
    }

    /// Whether a root-relative path is read: not when it equals an exclude
    /// prefix or sits beneath one.
    pub fn reads(&self, relative: &str) -> bool {
        !self
            .exclude
            .iter()
            .any(|prefix| relative == prefix || relative.starts_with(&format!("{prefix}/")))
    }

    /// Whether a custom-property reference is checked: every `--name`
    /// unless `token-prefixes` narrows the check to names with those
    /// prefixes.
    pub fn checks_token(&self, name: &str) -> bool {
        self.token_prefixes.is_empty()
            || self
                .token_prefixes
                .iter()
                .any(|prefix| name.starts_with(prefix.as_str()))
    }

    /// Whether a numeric weight is declared.
    pub fn allows_weight(&self, weight: f32) -> bool {
        self.font_weights
            .iter()
            .any(|declared| (f32::from(declared.value()) - weight).abs() < 1e-3)
    }

    /// Whether a px, rem or em size is declared. A clamp() member matches
    /// no numeric size.
    pub fn allows_size(&self, value: f32, unit: SizeUnit) -> bool {
        self.font_sizes.iter().any(|declared| match declared {
            DeclaredSize::Dimension(size) => size.unit == unit && (size.value - value).abs() < 1e-4,
            DeclaredSize::Clamp(_) => false,
        })
    }

    /// Whether a normalized clamp() literal is declared. A dimension
    /// member matches no clamp() literal.
    pub fn allows_clamp(&self, normalized: &str) -> bool {
        self.font_sizes.iter().any(|declared| match declared {
            DeclaredSize::Clamp(clamp) => clamp.normalized == normalized,
            DeclaredSize::Dimension(_) => false,
        })
    }
}

/// The form clamp() matches run on: trimmed, with runs of inner whitespace
/// collapsed to one space, so how an author spaced the value does not
/// decide the match.
pub fn normalize_clamp(text: &str) -> String {
    text.split_whitespace().collect::<Vec<_>>().join(" ")
}

/// Formats a number the way CSS writes it: `16.0` as `16`, `1.5` as `1.5`.
pub(crate) fn number(value: f32) -> String {
    if value.fract() == 0.0 && value.abs() < 1e15 {
        format!("{}", value as i64)
    } else {
        format!("{value}")
    }
}

/// Parses one `font-sizes` entry: a clamp() literal when it names the
/// function, a px/rem/em dimension otherwise.
fn parse_size(value: &serde_json::Value) -> Result<DeclaredSize, String> {
    let Some(text) = value.as_str() else {
        return Err(format!(
            "expected a size such as \"16px\" or \"clamp(1rem, 2vw, 1.5rem)\", got {value}"
        ));
    };
    let trimmed = text.trim();
    if trimmed.starts_with(CLAMP_PREFIX) {
        return parse_clamp(text, trimmed);
    }
    parse_dimension(text, trimmed).map(DeclaredSize::Dimension)
}

fn parse_clamp(raw: &str, trimmed: &str) -> Result<DeclaredSize, String> {
    if !paren_balanced(trimmed) {
        return Err(format!(
            "expected a clamp() literal with balanced parentheses, got \"{raw}\""
        ));
    }
    Ok(DeclaredSize::Clamp(ClampLiteral {
        raw: raw.to_owned(),
        normalized: normalize_clamp(trimmed),
    }))
}

/// True when every `(` in the text has a later `)` to close it.
fn paren_balanced(text: &str) -> bool {
    let mut depth: usize = 0;
    for character in text.chars() {
        match character {
            '(' => depth += 1,
            ')' => {
                if depth == 0 {
                    return false;
                }
                depth -= 1;
            }
            _ => {}
        }
    }
    depth == 0
}

fn parse_dimension(text: &str, trimmed: &str) -> Result<TypeSize, String> {
    let invalid = || {
        format!(
            "expected a size such as \"16px\", \"0.9em\" or \"clamp(1rem, 2vw, 1.5rem)\", got \"{text}\""
        )
    };
    // The unit starts after the last digit or dot of the number part.
    let split = trimmed
        .rfind(|c: char| c.is_ascii_digit() || c == '.')
        .map(|end| end + 1)
        .ok_or_else(invalid)?;
    let (value_part, unit_part) = trimmed.split_at(split);
    let unit = match unit_part {
        "px" => SizeUnit::Px,
        "rem" => SizeUnit::Rem,
        "em" => SizeUnit::Em,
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
                DeclaredSize::Dimension(TypeSize {
                    value: 16.0,
                    unit: SizeUnit::Px,
                    raw: "16px".to_owned()
                }),
                DeclaredSize::Dimension(TypeSize {
                    value: 0.9375,
                    unit: SizeUnit::Rem,
                    raw: "0.9375rem".to_owned()
                }),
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
    fn em_sizes_are_declared_as_written() {
        let config = parse(r#"{"font-sizes": ["0.9em"], "font-weights": [400]}"#);
        assert_eq!(
            config.font_sizes,
            [DeclaredSize::Dimension(TypeSize {
                value: 0.9,
                unit: SizeUnit::Em,
                raw: "0.9em".to_owned()
            })]
        );
        assert!(config.allows_size(0.9, SizeUnit::Em));
        // An em is cascade-relative: it declares the written value only, so
        // it matches no absolute size, and no absolute member matches an em
        // candidate.
        assert!(!config.allows_size(0.9, SizeUnit::Rem));
        assert!(!config.allows_size(0.9, SizeUnit::Px));
        assert!(
            !parse(r#"{"font-sizes": ["14.4px"], "font-weights": [400]}"#)
                .allows_size(0.9, SizeUnit::Em)
        );
    }

    #[test]
    fn clamp_literals_are_declared_by_normalized_text() {
        let config = parse(
            r#"{"font-sizes": ["  clamp(.85rem, 1.6vw,   1.2rem)  "], "font-weights": [400]}"#,
        );
        assert_eq!(
            config.font_sizes,
            [DeclaredSize::Clamp(ClampLiteral {
                raw: "  clamp(.85rem, 1.6vw,   1.2rem)  ".to_owned(),
                normalized: "clamp(.85rem, 1.6vw, 1.2rem)".to_owned()
            })]
        );
        assert!(config.allows_clamp("clamp(.85rem, 1.6vw, 1.2rem)"));
        assert!(!config.allows_clamp("clamp(.9rem, 1.6vw, 1.2rem)"));
        // The kinds never cross: a clamp member matches no numeric size,
        // and a dimension member no clamp literal.
        assert!(!config.allows_size(0.85, SizeUnit::Rem));
        assert!(
            !parse(r#"{"font-sizes": ["16px"], "font-weights": [400]}"#)
                .allows_clamp("clamp(16px, 1.6vw, 1.2rem)")
        );
    }

    #[test]
    fn a_size_outside_px_rem_and_em_is_invalid() {
        for text in ["12pt", "16", "PX", "em", ""] {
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
    fn an_unbalanced_clamp_literal_is_invalid() {
        for text in ["clamp(1rem, 2vw, 1.5rem", "clamp(1rem))", "clamp("] {
            let error = Config::parse(&format!(
                r#"{{"font-sizes": ["{text}"], "font-weights": [400]}}"#
            ))
            .unwrap_err();
            assert!(error.contains("font-sizes[0]"), "{text}: {error}");
            assert!(error.contains("balanced parentheses"), "{text}: {error}");
        }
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
    fn token_prefixes_are_optional_and_must_name_custom_properties() {
        let config = parse(
            r#"{"font-sizes": ["16px"], "font-weights": [400], "token-prefixes": ["--fs", "--space"]}"#,
        );
        assert_eq!(config.token_prefixes, ["--fs", "--space"]);
        // Without the key every `--name` is checked.
        assert!(
            parse(r#"{"font-sizes": ["16px"], "font-weights": [400]}"#)
                .token_prefixes
                .is_empty()
        );
        let error = Config::parse(
            r#"{"font-sizes": ["16px"], "font-weights": [400], "token-prefixes": ["fs"]}"#,
        )
        .unwrap_err();
        assert!(error.contains("token-prefixes[0]"), "{error}");
    }

    #[test]
    fn a_prefix_list_narrows_the_checked_names() {
        let prefix_config =
            parse(r#"{"font-sizes": ["16px"], "font-weights": [400], "token-prefixes": ["--fs"]}"#);
        assert!(prefix_config.checks_token("--fs-body"));
        assert!(!prefix_config.checks_token("--space-4"));
        assert!(
            parse(r#"{"font-sizes": ["16px"], "font-weights": [400]}"#).checks_token("--space-4")
        );
    }

    #[test]
    fn an_excluded_prefix_covers_the_paths_beneath_it_only() {
        let config = parse(
            r#"{"font-sizes": ["16px"], "font-weights": [400], "exclude": ["site/dist", "a/b"]}"#,
        );
        assert!(!config.reads("site/dist"));
        assert!(!config.reads("site/dist/_astro/index.css"));
        assert!(config.reads("site/dist-prod/index.css"));
        assert!(!config.reads("a/b/file.ts"));
        assert!(config.reads("a/bc/file.ts"));
        assert!(config.reads("src/index.css"));
    }

    #[test]
    fn numbers_render_as_css_writes_them() {
        assert_eq!(number(16.0), "16");
        assert_eq!(number(1.5), "1.5");
        assert_eq!(number(0.9375), "0.9375");
    }
}
