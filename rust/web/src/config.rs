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

/// One declared radius unit (`px`, `rem`, `em`, `%`, or unitless `0`).
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum RadiusUnit {
    Px,
    Rem,
    Em,
    Percent,
}

/// One declared border-radius member.
#[derive(Debug, Clone, PartialEq)]
pub struct RadiusValue {
    pub value: f32,
    pub unit: RadiusUnit,
    pub raw: String,
}

/// What a contrast pair holds its two colors to: the ratio WCAG 2.2 asks
/// of text (4.5:1) or of a user interface component (3:1).
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum ContrastKind {
    Text,
    Ui,
}

/// One declared pair of custom properties: the foreground drawn over the
/// background.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct ContrastPair {
    pub foreground: String,
    pub background: String,
    pub kind: ContrastKind,
}

/// The contrast declaration: the pairs and the themes to measure them in.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Contrast {
    pub pairs: Vec<ContrastPair>,
    pub themes: Vec<String>,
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
    /// Base spacing unit for `css.design.spacing-scale` (e.g. `"4px"` or
    /// `"0.25rem"`). When omitted, `css.design.spacing-scale` reports no
    /// findings.
    pub spacing_unit: Option<TypeSize>,
    /// Optional micro-step spacing exceptions allowed alongside exact
    /// multiples of `spacing-unit` (e.g. `["1px", "2px"]`).
    pub spacing_allow: Vec<TypeSize>,
    /// Optional normalized color palette for `css.design.color-palette`.
    /// When `Some`, raw color literals outside this set are findings
    /// (`var()` references always pass). When `None`, the check reports no
    /// findings.
    pub color_palette: Option<Vec<String>>,
    /// Optional declared border-radius scale for `css.design.border-radius`.
    pub border_radii: Option<Vec<RadiusValue>>,
    /// Optional declared `fr` track ratios for `css.design.grid-ratio`
    /// (e.g. `[1, 1.618]`).
    pub grid_ratios: Option<Vec<f32>>,
    /// Root-relative path prefixes whose `.html` files are final rendered
    /// documents, the input of the `html.a11y` checks. When `None`, those
    /// checks do not run.
    pub a11y_documents: Option<Vec<String>>,
    /// The pairs and themes of `css.a11y.contrast`. When `None`, that
    /// check does not run.
    pub contrast: Option<Contrast>,
}

#[derive(Deserialize, Debug)]
#[serde(deny_unknown_fields, rename_all = "kebab-case")]
struct RawPair {
    foreground: String,
    background: String,
    kind: String,
}

#[derive(Deserialize, Debug)]
#[serde(deny_unknown_fields, rename_all = "kebab-case")]
struct RawConfig {
    #[serde(alias = "font_sizes")]
    font_sizes: Vec<serde_json::Value>,
    #[serde(alias = "font_weights")]
    font_weights: Vec<serde_json::Value>,
    #[serde(alias = "token_prefixes")]
    token_prefixes: Option<Vec<String>>,
    exclude: Option<Vec<String>>,
    #[serde(alias = "spacing_unit")]
    spacing_unit: Option<serde_json::Value>,
    #[serde(alias = "spacing_allow")]
    spacing_allow: Option<Vec<serde_json::Value>>,
    #[serde(alias = "color_palette")]
    color_palette: Option<Vec<String>>,
    #[serde(alias = "border_radii")]
    border_radii: Option<Vec<serde_json::Value>>,
    #[serde(alias = "grid_ratios")]
    grid_ratios: Option<Vec<serde_json::Value>>,
    #[serde(alias = "a11y_documents")]
    a11y_documents: Option<Vec<String>>,
    #[serde(alias = "contrast_pairs")]
    contrast_pairs: Option<Vec<RawPair>>,
    #[serde(alias = "contrast_themes")]
    contrast_themes: Option<Vec<String>>,
}

/// A root-relative path as `exclude` and `a11y-documents` write it.
fn relative_path(key: &str, index: usize, path: &str) -> Result<(), String> {
    if path.is_empty() || path.starts_with('/') || path.contains("//") {
        return Err(format!(
            "{CONFIG_NAME}: {key}[{index}]: expected a root-relative path such as \"site/dist\", got \"{path}\""
        ));
    }
    Ok(())
}

fn parse_contrast(
    pairs: Option<Vec<RawPair>>,
    themes: Option<Vec<String>>,
) -> Result<Option<Contrast>, String> {
    let (pairs, themes) = match (pairs, themes) {
        (None, None) => return Ok(None),
        (Some(_), None) => {
            return Err(format!(
                "{CONFIG_NAME}: contrast-pairs needs contrast-themes, the selectors whose custom properties it resolves"
            ));
        }
        (None, Some(_)) => {
            return Err(format!(
                "{CONFIG_NAME}: contrast-themes needs contrast-pairs, the colors it measures"
            ));
        }
        (Some(pairs), Some(themes)) => (pairs, themes),
    };
    if pairs.is_empty() || themes.is_empty() {
        return Err(format!(
            "{CONFIG_NAME}: contrast-pairs and contrast-themes each need at least one entry"
        ));
    }
    let mut declared = Vec::with_capacity(pairs.len());
    for (index, raw) in pairs.into_iter().enumerate() {
        for (field, name) in [
            ("foreground", &raw.foreground),
            ("background", &raw.background),
        ] {
            if !name.starts_with("--") || name.len() < 3 {
                return Err(format!(
                    "{CONFIG_NAME}: contrast-pairs[{index}].{field}: expected a custom property such as \"--text\", got \"{name}\""
                ));
            }
        }
        let kind = match raw.kind.as_str() {
            "text" => ContrastKind::Text,
            "ui" => ContrastKind::Ui,
            other => {
                return Err(format!(
                    "{CONFIG_NAME}: contrast-pairs[{index}].kind: expected \"text\" or \"ui\", got \"{other}\""
                ));
            }
        };
        declared.push(ContrastPair {
            foreground: raw.foreground,
            background: raw.background,
            kind,
        });
    }
    for (index, theme) in themes.iter().enumerate() {
        if theme.trim().is_empty() {
            return Err(format!(
                "{CONFIG_NAME}: contrast-themes[{index}]: expected a selector such as \":root\" or \"[data-theme=dark]\""
            ));
        }
    }
    Ok(Some(Contrast {
        pairs: declared,
        themes,
    }))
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
                relative_path("exclude", index, &path)?;
                exclude.push(path);
            }
        }
        let a11y_documents = match raw.a11y_documents {
            Some(paths) => {
                if paths.is_empty() {
                    return Err(format!(
                        "{CONFIG_NAME}: a11y-documents needs at least one path prefix"
                    ));
                }
                for (index, path) in paths.iter().enumerate() {
                    relative_path("a11y-documents", index, path)?;
                }
                Some(paths)
            }
            None => None,
        };
        let contrast = parse_contrast(raw.contrast_pairs, raw.contrast_themes)?;
        let spacing_unit = match raw.spacing_unit {
            Some(value) => {
                let parsed = parse_spacing_unit(&value)
                    .map_err(|error| format!("{CONFIG_NAME}: spacing-unit: {error}"))?;
                Some(parsed)
            }
            None => None,
        };
        let mut spacing_allow = Vec::new();
        if let Some(entries) = raw.spacing_allow {
            for (index, value) in entries.iter().enumerate() {
                let text = value.as_str().ok_or_else(|| {
                    format!(
                        "{CONFIG_NAME}: spacing-allow[{index}]: expected a size such as \"2px\", got {value}"
                    )
                })?;
                let parsed = parse_dimension(text, text.trim())
                    .map_err(|error| format!("{CONFIG_NAME}: spacing-allow[{index}]: {error}"))?;
                spacing_allow.push(parsed);
            }
        }
        let color_palette = match raw.color_palette {
            Some(entries) => {
                let mut normalized = Vec::with_capacity(entries.len());
                for (index, entry) in entries.into_iter().enumerate() {
                    let norm = normalize_color(&entry);
                    if norm.is_empty() {
                        return Err(format!(
                            "{CONFIG_NAME}: color-palette[{index}]: expected a non-empty color literal"
                        ));
                    }
                    normalized.push(norm);
                }
                Some(normalized)
            }
            None => None,
        };
        let border_radii = match raw.border_radii {
            Some(entries) => {
                let mut parsed = Vec::with_capacity(entries.len());
                for (index, value) in entries.iter().enumerate() {
                    let radius = parse_radius(value).map_err(|error| {
                        format!("{CONFIG_NAME}: border-radii[{index}]: {error}")
                    })?;
                    parsed.push(radius);
                }
                Some(parsed)
            }
            None => None,
        };
        let grid_ratios = match raw.grid_ratios {
            Some(entries) => {
                let mut parsed = Vec::with_capacity(entries.len());
                for (index, value) in entries.iter().enumerate() {
                    let ratio = parse_grid_ratio(value)
                        .map_err(|error| format!("{CONFIG_NAME}: grid-ratios[{index}]: {error}"))?;
                    parsed.push(ratio);
                }
                Some(parsed)
            }
            None => None,
        };
        Ok(Config {
            font_sizes,
            font_weights,
            token_prefixes,
            exclude,
            spacing_unit,
            spacing_allow,
            color_palette,
            border_radii,
            grid_ratios,
            a11y_documents,
            contrast,
        })
    }

    /// Whether a root-relative path is a final document the `html.a11y`
    /// checks read: an `.html` file that equals an `a11y-documents` prefix
    /// or sits beneath one.
    pub fn is_document(&self, relative: &str) -> bool {
        relative.ends_with(".html")
            && self.a11y_documents.iter().flatten().any(|prefix| {
                relative == prefix
                    || relative.starts_with(&format!("{}/", prefix.trim_end_matches('/')))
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

    /// Whether a padding, margin, or gap length satisfies `spacing-unit` and
    /// `spacing-allow`. Zero always passes; negative margins are judged by
    /// magnitude. When `spacing-unit` is `None`, every length passes.
    pub fn allows_spacing(&self, value: f32, unit: SizeUnit) -> bool {
        let Some(base) = &self.spacing_unit else {
            return true;
        };
        let mag = value.abs();
        if mag < 1e-4 {
            return true;
        }
        if self
            .spacing_allow
            .iter()
            .any(|allowed| allowed.unit == unit && (allowed.value - mag).abs() < 1e-4)
        {
            return true;
        }
        let Some((cand_px, base_px)) = to_px_pair(mag, unit, base.value, base.unit) else {
            return false;
        };
        if base_px <= 0.0 {
            return false;
        }
        let ratio = cand_px / base_px;
        (ratio - ratio.round()).abs() < 1e-3
    }

    /// Whether a raw color literal is permitted by `color-palette`. When
    /// `color-palette` is `None`, every color passes.
    pub fn allows_color(&self, raw: &str) -> bool {
        let Some(palette) = &self.color_palette else {
            return true;
        };
        let norm = normalize_color(raw);
        if matches!(
            norm.as_str(),
            "transparent"
                | "#00000000"
                | "currentcolor"
                | "inherit"
                | "initial"
                | "unset"
                | "revert"
                | "none"
        ) {
            return true;
        }
        palette.iter().any(|entry| entry == &norm)
    }

    /// Whether a border-radius dimension or percentage is declared in
    /// `border-radii`. Zero in any unit matches a declared `0` radius.
    pub fn allows_radius(&self, value: f32, unit: RadiusUnit) -> bool {
        let Some(radii) = &self.border_radii else {
            return true;
        };
        radii.iter().any(|declared| {
            if value.abs() < 1e-4 && declared.value.abs() < 1e-4 {
                true
            } else {
                declared.unit == unit && (declared.value - value).abs() < 1e-4
            }
        })
    }

    /// Whether an `fr` track factor is declared in `grid-ratios`.
    pub fn allows_grid_ratio(&self, ratio: f32) -> bool {
        let Some(ratios) = &self.grid_ratios else {
            return true;
        };
        ratios
            .iter()
            .any(|declared| (declared - ratio).abs() < 1e-3)
    }
}

/// Converts two px/rem lengths into comparable pixel magnitudes using the
/// standard 16px root base; `em` only matches `em` directly.
fn to_px_pair(a: f32, a_unit: SizeUnit, b: f32, b_unit: SizeUnit) -> Option<(f32, f32)> {
    match (a_unit, b_unit) {
        (SizeUnit::Px, SizeUnit::Px) => Some((a, b)),
        (SizeUnit::Rem, SizeUnit::Rem) => Some((a, b)),
        (SizeUnit::Em, SizeUnit::Em) => Some((a, b)),
        (SizeUnit::Px, SizeUnit::Rem) => Some((a, b * 16.0)),
        (SizeUnit::Rem, SizeUnit::Px) => Some((a * 16.0, b)),
        _ => None,
    }
}

/// Normalizes CSS color literals for palette comparison: lowercases, collapses
/// whitespace, and expands 3/4-digit hex shorthand (`#fff` → `#ffffff`).
pub fn normalize_color(raw: &str) -> String {
    let compact: String = raw
        .trim()
        .to_ascii_lowercase()
        .split_whitespace()
        .collect::<Vec<_>>()
        .join(" ");
    if let Some(hex) = compact.strip_prefix('#') {
        if hex.len() == 3 && hex.chars().all(|c| c.is_ascii_hexdigit()) {
            let mut out = String::with_capacity(7);
            out.push('#');
            for ch in hex.chars() {
                out.push(ch);
                out.push(ch);
            }
            return out;
        }
        if hex.len() == 4 && hex.chars().all(|c| c.is_ascii_hexdigit()) {
            let mut out = String::with_capacity(9);
            out.push('#');
            for ch in hex.chars() {
                out.push(ch);
                out.push(ch);
            }
            return out;
        }
    }
    compact
}

fn parse_spacing_unit(value: &serde_json::Value) -> Result<TypeSize, String> {
    let Some(text) = value.as_str() else {
        return Err(format!(
            "expected a positive px or rem unit such as \"4px\" or \"0.25rem\", got {value}"
        ));
    };
    let parsed = parse_dimension(text, text.trim())?;
    if !matches!(parsed.unit, SizeUnit::Px | SizeUnit::Rem) || parsed.value <= 0.0 {
        return Err(format!(
            "expected a positive px or rem spacing unit, got \"{text}\""
        ));
    }
    Ok(parsed)
}

fn parse_radius(value: &serde_json::Value) -> Result<RadiusValue, String> {
    let Some(text) = value.as_str() else {
        return Err(format!(
            "expected a radius such as \"0\", \"4px\", \"0.5rem\" or \"50%\", got {value}"
        ));
    };
    let trimmed = text.trim();
    if trimmed == "0" {
        return Ok(RadiusValue {
            value: 0.0,
            unit: RadiusUnit::Px,
            raw: text.to_owned(),
        });
    }
    let invalid = || {
        format!("expected a radius such as \"0\", \"4px\", \"0.5rem\" or \"50%\", got \"{text}\"")
    };
    let split = trimmed
        .rfind(|c: char| c.is_ascii_digit() || c == '.')
        .map(|end| end + 1)
        .ok_or_else(invalid)?;
    let (value_part, unit_part) = trimmed.split_at(split);
    let unit = match unit_part {
        "px" => RadiusUnit::Px,
        "rem" => RadiusUnit::Rem,
        "em" => RadiusUnit::Em,
        "%" => RadiusUnit::Percent,
        _ => return Err(invalid()),
    };
    let parsed = value_part.parse::<f32>().map_err(|_| invalid())?;
    if !parsed.is_finite() || parsed < 0.0 {
        return Err(format!("expected a non-negative radius, got \"{text}\""));
    }
    Ok(RadiusValue {
        value: parsed,
        unit,
        raw: text.to_owned(),
    })
}

fn parse_grid_ratio(value: &serde_json::Value) -> Result<f32, String> {
    if let Some(num) = value.as_f64() {
        let parsed = num as f32;
        if parsed.is_finite() && parsed > 0.0 {
            return Ok(parsed);
        }
        return Err(format!(
            "expected a positive ratio such as 1 or 1.618, got {num}"
        ));
    }
    if let Some(text) = value.as_str() {
        let trimmed = text.trim();
        let num_str = trimmed.strip_suffix("fr").unwrap_or(trimmed);
        if let Ok(parsed) = num_str.parse::<f32>()
            && parsed.is_finite()
            && parsed > 0.0
        {
            return Ok(parsed);
        }
        return Err(format!(
            "expected a positive ratio such as 1, 1.618 or \"1.618fr\", got \"{text}\""
        ));
    }
    Err(format!(
        "expected a positive ratio such as 1 or 1.618, got {value}"
    ))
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

    const BASE: &str = r#""font-sizes": ["16px"], "font-weights": [400]"#;

    fn with(extra: &str) -> Result<Config, String> {
        Config::parse(&format!("{{{BASE}, {extra}}}"))
    }

    #[test]
    fn a11y_documents_are_path_prefixes_for_html_files() {
        let config = with(r#""a11y-documents": ["snapshots", "site/index.html"]"#).unwrap();
        assert!(config.is_document("snapshots/home.html"));
        assert!(config.is_document("snapshots/deep/page.html"));
        assert!(config.is_document("site/index.html"));
        assert!(!config.is_document("snapshots/home.css"));
        assert!(!config.is_document("snapshots-old/home.html"));
        assert!(!config.is_document("site/other.html"));
        assert!(!parse(&format!("{{{BASE}}}")).is_document("snapshots/home.html"));
        for bad in [r#"[]"#, r#"[""]"#, r#"["/abs"]"#, r#"["a//b"]"#] {
            let error = with(&format!(r#""a11y-documents": {bad}"#)).unwrap_err();
            assert!(error.contains("a11y-documents"), "{bad}: {error}");
        }
    }

    #[test]
    fn contrast_pairs_and_themes_come_together_and_are_validated() {
        let config = with(
            r#""contrast-pairs": [{"foreground": "--text", "background": "--bg", "kind": "text"},
                                  {"foreground": "--line", "background": "--bg", "kind": "ui"}],
               "contrast-themes": [":root", "[data-theme=dark]"]"#,
        )
        .unwrap();
        let contrast = config.contrast.unwrap();
        assert_eq!(contrast.pairs.len(), 2);
        assert_eq!(contrast.pairs[1].kind, ContrastKind::Ui);
        assert_eq!(contrast.themes, [":root", "[data-theme=dark]"]);
        assert!(
            with(r#""contrast-themes": [":root"]"#)
                .unwrap_err()
                .contains("needs contrast-pairs")
        );
        assert!(
            with(
                r#""contrast-pairs": [{"foreground": "--a", "background": "--b", "kind": "text"}]"#
            )
            .unwrap_err()
            .contains("needs contrast-themes")
        );
        for (pair, expected) in [
            (
                r#"{"foreground": "text", "background": "--b", "kind": "text"}"#,
                "foreground",
            ),
            (
                r#"{"foreground": "--a", "background": "--b", "kind": "large"}"#,
                "kind",
            ),
            (
                r#"{"foreground": "--a", "background": "--b"}"#,
                "missing field",
            ),
            (
                r#"{"foreground": "--a", "background": "--b", "kind": "ui", "ratio": 3}"#,
                "unknown field",
            ),
        ] {
            let error = with(&format!(
                r#""contrast-pairs": [{pair}], "contrast-themes": [":root"]"#
            ))
            .unwrap_err();
            assert!(error.contains(expected), "{pair}: {error}");
        }
    }

    #[test]
    fn numbers_render_as_css_writes_them() {
        assert_eq!(number(16.0), "16");
        assert_eq!(number(1.5), "1.5");
        assert_eq!(number(0.9375), "0.9375");
    }
}
