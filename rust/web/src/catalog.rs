//! The web catalog: the implemented checks, each a truss code the whole
//! pipeline shares with the other producers. Findings carry keys, so both
//! count by site and take a shrink-only baseline where one applies.

use overtruss_core::catalog::TrussSpec;
use std::ffi::OsStr;

#[derive(Copy, Clone, Debug, PartialEq, Eq)]
pub enum Truss {
    /// `css.design.type-scale`: every raw font size is one of the sizes the
    /// project declares.
    TypeScale,
    /// `css.design.type-weight-set`: every raw font weight is one of the
    /// weights the project declares.
    TypeWeightSet,
    /// `css.design.tokens-defined`: every custom-property reference names a
    /// token defined somewhere in the audited tree.
    TokensDefined,
    /// `css.design.spacing-scale`: padding, margin, and gap lengths stay on
    /// multiples of the declared base spacing unit.
    SpacingScale,
    /// `css.design.color-palette`: color declarations use custom-property
    /// tokens or values in the declared palette.
    ColorPalette,
    /// `css.design.border-radius`: border-radius lengths and percentages stay
    /// within the declared radius scale.
    BorderRadius,
    /// `css.design.grid-ratio`: grid track `fr` factors stay within the
    /// declared ratio set.
    GridRatio,
    /// `html.a11y.document-language`: the document's html element declares its language.
    DocumentLanguage,
    /// `html.a11y.document-title`: the document has a title with text.
    DocumentTitle,
    /// `html.a11y.landmarks`: one main landmark, and a skip link that lands somewhere.
    Landmarks,
    /// `html.a11y.heading-order`: one h1, named headings, no skipped level.
    HeadingOrder,
    /// `html.a11y.accessible-name`: every interactive element has a name.
    AccessibleName,
    /// `html.a11y.label-in-name`: an aria name contains the visible label.
    LabelInName,
    /// `html.a11y.image-alternative`: images and svg have a text alternative.
    ImageAlternative,
    /// `html.a11y.aria-references`: ARIA and label ids resolve and are unique.
    AriaReferences,
    /// `html.a11y.aria-roles`: roles are valid and carry their required states.
    AriaRoles,
    /// `html.a11y.focusable-hidden`: nothing focusable inside aria-hidden.
    FocusableHidden,
    /// `html.a11y.tabindex`: no positive tabindex.
    Tabindex,
    /// `html.a11y.nested-interactive`: no control inside a link, button or summary.
    NestedInteractive,
    /// `html.a11y.table-headers`: data tables have scoped header cells.
    TableHeaders,
    /// `css.a11y.focus-visible`: a removed focus outline is replaced.
    FocusVisible,
    /// `css.a11y.reduced-motion`: motion is neutralized under prefers-reduced-motion.
    ReducedMotion,
    /// `css.a11y.contrast`: declared color pairs reach WCAG contrast in every theme.
    Contrast,
}

impl Truss {
    /// The truss's words for a baseline header: code, title and rule in
    /// one bundle, handed to the shared recorder exactly once.
    pub fn words(&self) -> overtruss_core::baseline::Words<'_> {
        overtruss_core::baseline::words(*self)
    }

    pub const ALL: [Self; 23] = [
        Self::TypeScale,
        Self::TypeWeightSet,
        Self::TokensDefined,
        Self::SpacingScale,
        Self::ColorPalette,
        Self::BorderRadius,
        Self::GridRatio,
        Self::DocumentLanguage,
        Self::DocumentTitle,
        Self::Landmarks,
        Self::HeadingOrder,
        Self::AccessibleName,
        Self::LabelInName,
        Self::ImageAlternative,
        Self::AriaReferences,
        Self::AriaRoles,
        Self::FocusableHidden,
        Self::Tabindex,
        Self::NestedInteractive,
        Self::TableHeaders,
        Self::FocusVisible,
        Self::ReducedMotion,
        Self::Contrast,
    ];

    pub fn parse(input: &OsStr) -> Option<Self> {
        Self::ALL.into_iter().find(|truss| input == truss.code())
    }

    pub fn code(self) -> &'static str {
        match self {
            Self::TypeScale => "css.design.type-scale",
            Self::TypeWeightSet => "css.design.type-weight-set",
            Self::TokensDefined => "css.design.tokens-defined",
            Self::SpacingScale => "css.design.spacing-scale",
            Self::ColorPalette => "css.design.color-palette",
            Self::BorderRadius => "css.design.border-radius",
            Self::GridRatio => "css.design.grid-ratio",
            Self::DocumentLanguage => "html.a11y.document-language",
            Self::DocumentTitle => "html.a11y.document-title",
            Self::Landmarks => "html.a11y.landmarks",
            Self::HeadingOrder => "html.a11y.heading-order",
            Self::AccessibleName => "html.a11y.accessible-name",
            Self::LabelInName => "html.a11y.label-in-name",
            Self::ImageAlternative => "html.a11y.image-alternative",
            Self::AriaReferences => "html.a11y.aria-references",
            Self::AriaRoles => "html.a11y.aria-roles",
            Self::FocusableHidden => "html.a11y.focusable-hidden",
            Self::Tabindex => "html.a11y.tabindex",
            Self::NestedInteractive => "html.a11y.nested-interactive",
            Self::TableHeaders => "html.a11y.table-headers",
            Self::FocusVisible => "css.a11y.focus-visible",
            Self::ReducedMotion => "css.a11y.reduced-motion",
            Self::Contrast => "css.a11y.contrast",
        }
    }

    pub fn title(self) -> &'static str {
        match self {
            Self::TypeScale => "Font sizes stay within the declared type scale",
            Self::TypeWeightSet => "Font weights stay within the declared weight set",
            Self::TokensDefined => "Custom-property references resolve to defined tokens",
            Self::SpacingScale => "Spacing stays on the declared base unit grid",
            Self::ColorPalette => "Colors use declared tokens or palette values",
            Self::BorderRadius => "Border radii stay within the declared radius scale",
            Self::GridRatio => "Grid track ratios stay within the declared ratio set",
            Self::DocumentLanguage => "Documents declare their language",
            Self::DocumentTitle => "Documents have a title",
            Self::Landmarks => "Documents have one main landmark and a working skip link",
            Self::HeadingOrder => "Headings form an outline with one h1 and no skipped level",
            Self::AccessibleName => "Interactive elements have an accessible name",
            Self::LabelInName => "The accessible name contains the visible label",
            Self::ImageAlternative => "Images and graphics have a text alternative",
            Self::AriaReferences => "ARIA and label references resolve to unique ids",
            Self::AriaRoles => "ARIA roles are valid and carry their required states",
            Self::FocusableHidden => "Nothing focusable hides inside aria-hidden",
            Self::Tabindex => "No positive tabindex",
            Self::NestedInteractive => "Interactive elements do not nest",
            Self::TableHeaders => "Data tables have header cells with a scope",
            Self::FocusVisible => "Removed focus outlines are replaced",
            Self::ReducedMotion => "Motion yields to prefers-reduced-motion",
            Self::Contrast => "Declared color pairs meet WCAG contrast in every theme",
        }
    }

    pub fn rule(self) -> &'static str {
        match self {
            Self::TypeScale => {
                "Every font size, written as a longhand or inside the font shorthand, is one of the sizes the project declares in overtruss-web.json."
            }
            Self::TypeWeightSet => {
                "Every font weight, written as a longhand or inside the font shorthand, is one of the weights the project declares in overtruss-web.json."
            }
            Self::TokensDefined => {
                "Every custom-property reference, written as a var() in CSS or inside a TypeScript, JavaScript or JSX string, names a token defined somewhere in the audited tree."
            }
            Self::SpacingScale => {
                "Every padding, margin, and gap length is zero, an allowed micro-step, or an integer multiple of spacing-unit declared in overtruss-web.json."
            }
            Self::ColorPalette => {
                "Every color value outside custom-property definitions uses a var() token or a color declared in color-palette in overtruss-web.json."
            }
            Self::BorderRadius => {
                "Every border-radius value is one of the radii declared in border-radii in overtruss-web.json."
            }
            Self::GridRatio => {
                "Every fr track factor in grid-template-columns and grid-template-rows is one of the ratios declared in grid-ratios in overtruss-web.json."
            }
            Self::DocumentLanguage => {
                "Every audited document's html element carries a non-empty lang attribute, so a screen reader selects the right pronunciation (WCAG 3.1.1)."
            }
            Self::DocumentTitle => {
                "Every audited document has a title element with text, the first thing a screen reader announces and the name of the tab (WCAG 2.4.2)."
            }
            Self::Landmarks => {
                "Every audited document has exactly one visible main landmark, and when its first focusable element is an in-page link, the id it names exists (WCAG 1.3.1, 2.4.1)."
            }
            Self::HeadingOrder => {
                "Every audited document has exactly one level-1 heading, headings with a name, and no heading more than one level deeper than the one before it (WCAG 1.3.1, 2.4.6)."
            }
            Self::AccessibleName => {
                "Every link, button, summary, form control, element with an interactive role and element in the tab order has a non-empty accessible name, computed by the simplified algorithm in docs/web-and-css.md (WCAG 4.1.2)."
            }
            Self::LabelInName => {
                "Every control whose name comes from aria-label or aria-labelledby contains its visible text, ignoring case and whitespace, so speech input can address it (WCAG 2.5.3)."
            }
            Self::ImageAlternative => {
                "Every img has an alt attribute, and every inline svg is aria-hidden, presentational or an image with a name (WCAG 1.1.1)."
            }
            Self::AriaReferences => {
                "Every id named by aria-labelledby, aria-describedby, aria-controls, aria-owns, aria-activedescendant, aria-details, aria-errormessage or label for exists in the document, and no id is used twice (WCAG 4.1.2)."
            }
            Self::AriaRoles => {
                "Every role token is a WAI-ARIA 1.2 role, and a role that requires a state carries it: aria-checked, aria-valuenow, aria-expanded, aria-selected or aria-level (WCAG 4.1.2)."
            }
            Self::FocusableHidden => {
                "No focusable element is inside an aria-hidden=\"true\" subtree, because a keyboard user would land on a control a screen reader cannot announce (WCAG 4.1.2)."
            }
            Self::Tabindex => {
                "No element has a tabindex above zero, which overrides the document's reading order (WCAG 2.4.3)."
            }
            Self::NestedInteractive => {
                "No interactive element is inside a link with an href, a button or a summary, where a screen reader cannot reach it separately (WCAG 4.1.2)."
            }
            Self::TableHeaders => {
                "Every table that is not role=\"presentation\" or \"none\" has a th, and every th outside a thead carries a scope (WCAG 1.3.1)."
            }
            Self::FocusVisible => {
                "Every rule that removes the focus outline of a focus or interactive selector is matched by a :focus-visible rule that draws an outline or box-shadow for the same selector, or draws one itself (WCAG 2.4.7)."
            }
            Self::ReducedMotion => {
                "Every animation or transition that lasts longer than a millisecond is neutralized under @media (prefers-reduced-motion: reduce), or is declared only under (prefers-reduced-motion: no-preference) (WCAG 2.3.3)."
            }
            Self::Contrast => {
                "Every pair in contrast-pairs reaches 4.5:1 for text or 3:1 for ui, measured between the colors the custom properties resolve to in each theme of contrast-themes (WCAG 1.4.3, 1.4.11)."
            }
        }
    }

    pub fn fix(self) -> &'static str {
        match self {
            Self::TypeScale => {
                "Use a declared size, or add the size to font-sizes in overtruss-web.json when the design system changes."
            }
            Self::TypeWeightSet => {
                "Use a declared weight, or add the weight to font-weights in overtruss-web.json when the design system changes."
            }
            Self::TokensDefined => {
                "Define the custom property in a stylesheet or script, or correct the reference's name; narrow the check with token-prefixes in overtruss-web.json if part of the tree is outside the system."
            }
            Self::SpacingScale => {
                "Snap the spacing value to a multiple of spacing-unit (or a spacing token), or update spacing-unit / spacing-allow in overtruss-web.json."
            }
            Self::ColorPalette => {
                "Replace the raw color with a design-system var() token, or add the color to color-palette in overtruss-web.json."
            }
            Self::BorderRadius => {
                "Use a declared radius from border-radii in overtruss-web.json, or add the radius when the design system changes."
            }
            Self::GridRatio => {
                "Use a declared fr ratio from grid-ratios in overtruss-web.json (such as 1fr or 1.618fr), or add the ratio when the layout grid changes."
            }
            Self::DocumentLanguage => "Add lang to the html element, such as lang=\"en\".",
            Self::DocumentTitle => "Give the document a title that names the page.",
            Self::Landmarks => {
                "Wrap the page's primary content in one main element, and point the skip link at an id that exists."
            }
            Self::HeadingOrder => {
                "Use one h1, give every heading text, and step down one level at a time."
            }
            Self::AccessibleName => {
                "Add visible text, an aria-label, an aria-labelledby, a label element, an alt or a title that names the control."
            }
            Self::LabelInName => {
                "Start the aria-label with the visible text, or drop the aria-label and let the visible text name the control."
            }
            Self::ImageAlternative => {
                "Add alt (empty when the image is decorative), or hide the svg with aria-hidden or give it role=\"img\" and a name."
            }
            Self::AriaReferences => {
                "Correct the id, add the missing element, or make the duplicated id unique."
            }
            Self::AriaRoles => {
                "Correct the role name, or add the state the role requires; prefer a native element that supplies the role."
            }
            Self::FocusableHidden => {
                "Remove aria-hidden, or make the element unfocusable with tabindex=\"-1\", disabled or inert."
            }
            Self::Tabindex => {
                "Use tabindex=\"0\" or \"-1\" and put the elements in the order they should be reached."
            }
            Self::NestedInteractive => {
                "Move the inner control out of the link or button, or make it plain content."
            }
            Self::TableHeaders => {
                "Mark the header cells with th and a scope, or mark a layout table with role=\"presentation\"."
            }
            Self::FocusVisible => {
                "Add a :focus-visible rule with a visible outline for the same selector, or stop removing the outline."
            }
            Self::ReducedMotion => {
                "Add a prefers-reduced-motion: reduce rule for the selector that sets its animation or transition to none or a zero duration."
            }
            Self::Contrast => {
                "Change one color of the pair in the failing theme, or correct the pair's kind in overtruss-web.json."
            }
        }
    }

    /// The second segment of the code.
    pub fn family(self) -> &'static str {
        self.code().split('.').nth(1).unwrap_or_default()
    }

    /// Whether `check` holds the check to a recorded baseline. The design
    /// checks other than the token check are ratchets. The token check and
    /// every accessibility check are structural: each finding counts, so
    /// none takes a baseline.
    pub fn takes_baseline(self) -> bool {
        !matches!(self, Self::TokensDefined) && !self.is_accessibility()
    }

    /// Whether the truss belongs to the `a11y` family.
    pub fn is_accessibility(self) -> bool {
        self.family() == "a11y"
    }

    /// Whether the truss reads the final documents `a11y-documents` names,
    /// not the stylesheets.
    pub fn reads_documents(self) -> bool {
        self.code().starts_with("html.")
    }
}

impl TrussSpec for Truss {
    fn code(self) -> &'static str {
        Truss::code(self)
    }

    fn title(self) -> &'static str {
        Truss::title(self)
    }

    fn rule(self) -> &'static str {
        Truss::rule(self)
    }

    fn fix(self) -> &'static str {
        Truss::fix(self)
    }

    fn control(self) -> &'static str {
        "css"
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn every_truss_is_listed_once_by_its_code() {
        let codes: Vec<_> = Truss::ALL.iter().map(|truss| truss.code()).collect();
        assert_eq!(
            codes,
            [
                "css.design.type-scale",
                "css.design.type-weight-set",
                "css.design.tokens-defined",
                "css.design.spacing-scale",
                "css.design.color-palette",
                "css.design.border-radius",
                "css.design.grid-ratio",
                "html.a11y.document-language",
                "html.a11y.document-title",
                "html.a11y.landmarks",
                "html.a11y.heading-order",
                "html.a11y.accessible-name",
                "html.a11y.label-in-name",
                "html.a11y.image-alternative",
                "html.a11y.aria-references",
                "html.a11y.aria-roles",
                "html.a11y.focusable-hidden",
                "html.a11y.tabindex",
                "html.a11y.nested-interactive",
                "html.a11y.table-headers",
                "css.a11y.focus-visible",
                "css.a11y.reduced-motion",
                "css.a11y.contrast",
            ]
        );
        for code in &codes {
            assert_eq!(
                Truss::parse(std::ffi::OsStr::new(code)),
                Truss::ALL
                    .iter()
                    .find(|truss| truss.code() == *code)
                    .copied()
            );
        }
    }

    #[test]
    fn the_ratchets_take_a_baseline_and_the_token_check_takes_none() {
        assert!(Truss::TypeScale.takes_baseline());
        assert!(Truss::TypeWeightSet.takes_baseline());
        assert!(!Truss::TokensDefined.takes_baseline());
    }

    #[test]
    fn every_accessibility_truss_is_structural_and_named_for_its_input() {
        let a11y: Vec<_> = Truss::ALL
            .into_iter()
            .filter(|truss| truss.is_accessibility())
            .collect();
        assert_eq!(a11y.len(), 16);
        for truss in a11y {
            assert!(!truss.takes_baseline(), "{}", truss.code());
            assert_eq!(truss.reads_documents(), truss.code().starts_with("html."));
        }
        assert_eq!(
            Truss::ALL
                .iter()
                .filter(|truss| truss.reads_documents())
                .count(),
            13
        );
    }
}
