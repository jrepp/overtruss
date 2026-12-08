//! The styles and scripts embedded in component and document files: the
//! `<style>` and `<script>` blocks of an `.astro` component or an `.html`
//! document. Extraction is a literal, balanced scan that both scanners
//! feed from: tags match case-insensitively, an open tag may carry any
//! attributes, and the first closing tag of a block closes it, the way
//! such documents are authored. The scan reads no markup grammar: HTML
//! comments are document content, so a `<style>` inside one is extracted
//! exactly as if it were not commented, and markup inside a script's
//! strings is not this scan's problem — the script ends at its own first
//! closing tag, whatever its strings quote.

/// What an embedded block holds: a stylesheet for the CSS scanners, or a
/// script for the TypeScript/JavaScript one.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Kind {
    Style,
    Script,
}

/// One extracted block: what it holds, the 1-based host line its content
/// starts on, and the raw text between its tags.
#[derive(Debug)]
pub struct Block {
    pub kind: Kind,
    /// The 1-based line of the host file the block's first content byte
    /// falls on.
    pub line: u32,
    /// The content between the open tag's `>` and the closing tag.
    pub text: String,
}

impl Block {
    /// The block's text padded above with newlines, so its first content
    /// line is the line it sits on in the host file. Every line the CSS
    /// and script scanners read out of the padded text is already the
    /// host file's absolute line — a finding points into the host file —
    /// while the line-free keys never move.
    pub fn padded(&self) -> String {
        let mut padded = "\n".repeat((self.line - 1) as usize);
        padded.push_str(&self.text);
        padded
    }
}

/// What extraction concluded for one host file: the blocks to parse in
/// document order, and one input error per block or open tag left open at
/// the end of the file — the same partial shape an unparsable file
/// reports.
#[derive(Debug)]
pub struct Extracted {
    pub blocks: Vec<Block>,
    pub errors: Vec<String>,
    /// One note per skipped block: `file:line reason`, in document order.
    pub skipped: Vec<String>,
}

/// Extracts every `<style>` and `<script>` block of one host file. A
/// script is parsed when its `type` names executable script — absent,
/// `module` or `text/javascript` — and it is written here: a `src`
/// attribute names a file outside this tree, and every other `type`, such
/// as `application/json`, is a data block the scanners do not read.
pub fn extract(file: &str, source: &str) -> Extracted {
    let bytes = source.as_bytes();
    let mut blocks = Vec::new();
    let mut errors = Vec::new();
    let mut skipped = Vec::new();
    let mut cursor = 0;
    while let Some((open_at, name)) = open_tag(bytes, cursor) {
        let (content_start, attributes) = match open_tag_end(bytes, open_at + 1 + name.len()) {
            Some(found) => found,
            None => {
                errors.push(format!(
                    "{file}: <{name}> tag runs past the end of the file"
                ));
                break;
            }
        };
        let (content_end, next) = match close_tag(bytes, content_start, name) {
            Some(close_at) => (close_at, close_at + close_tag_len(name)),
            None => {
                errors.push(format!("{file}: unclosed <{name}> block at end of file"));
                (bytes.len(), bytes.len())
            }
        };
        cursor = next;
        let kind = match name {
            "style" => Some(Kind::Style),
            "script" => script_kind(&attributes),
            _ => None,
        };
        if let Some(kind) = kind {
            let text = source[content_start..content_end].to_owned();
            // Template composition holds no client source: parsing it would
            // judge markup, not style. The region is reported, never
            // silently dropped.
            if text.contains("{{") {
                skipped.push(format!(
                    "{file}:{} template composition",
                    1 + bytes[..content_start]
                        .iter()
                        .filter(|byte| **byte == b'\n')
                        .count() as u32
                ));
            } else {
                blocks.push(Block {
                    kind,
                    line: 1 + bytes[..content_start]
                        .iter()
                        .filter(|byte| **byte == b'\n')
                        .count() as u32,
                    text,
                });
            }
        }
    }
    Extracted {
        blocks,
        errors,
        skipped,
    }
}

/// The next open tag at or after `from`: its offset and tag name, matched
/// case-insensitively. A `<style` or `<script` counts only when a name
/// terminator — `>`, `/` or whitespace — follows it, so `<styled>` is no
/// open tag.
fn open_tag(bytes: &[u8], from: usize) -> Option<(usize, &'static str)> {
    for start in from..bytes.len() {
        if bytes[start] != b'<' {
            continue;
        }
        for name in ["style", "script"] {
            let terminator = start + 1 + name.len();
            if terminator <= bytes.len()
                && bytes[start + 1..terminator].eq_ignore_ascii_case(name.as_bytes())
                && bytes
                    .get(terminator)
                    .is_none_or(|byte| *byte == b'>' || *byte == b'/' || byte.is_ascii_whitespace())
            {
                return Some((start, name));
            }
        }
    }
    None
}

/// The end of one open tag: the byte after its `>` and its attribute
/// text. The first `>` outside a quoted attribute value ends the tag.
fn open_tag_end(bytes: &[u8], from: usize) -> Option<(usize, String)> {
    let mut quote = 0u8;
    for end in from..bytes.len() {
        let byte = bytes[end];
        if quote != 0 {
            if byte == quote {
                quote = 0;
            }
        } else if byte == b'"' || byte == b'\'' {
            quote = byte;
        } else if byte == b'>' {
            return Some((
                end + 1,
                String::from_utf8_lossy(&bytes[from..end]).into_owned(),
            ));
        }
    }
    None
}

/// The offset of a block's closing `</name>` after its content, matched
/// case-insensitively; the first one closes the block.
fn close_tag(bytes: &[u8], from: usize, name: &str) -> Option<usize> {
    let close = close_tag_len(name);
    let mut start = from;
    while start + close <= bytes.len() {
        if bytes[start..start + 2].eq_ignore_ascii_case(b"</")
            && bytes[start + 2..start + close - 1].eq_ignore_ascii_case(name.as_bytes())
            && bytes[start + close - 1] == b'>'
        {
            return Some(start);
        }
        start += 1;
    }
    None
}

fn close_tag_len(name: &str) -> usize {
    2 + name.len() + 1
}

/// Whether a `<script>` block is parsed: executable script — its `type`
/// is absent, `module` or `text/javascript` — and not a remote `src`
/// reference, whose content is not in this tree.
fn script_kind(attributes: &str) -> Option<Kind> {
    if attribute("src", attributes).is_some() {
        return None;
    }
    match attribute("type", attributes) {
        None => Some(Kind::Script),
        Some(value) => match value.trim().to_ascii_lowercase().as_str() {
            "module" | "text/javascript" => Some(Kind::Script),
            _ => None,
        },
    }
}

/// Reads one attribute of an open tag's attribute text: its value when it
/// has one, an empty value when it is written bare (`<script defer>`).
/// Names match case-insensitively, the way HTML reads them, and values
/// may be quoted or bare.
fn attribute(name: &str, text: &str) -> Option<String> {
    let bytes = text.as_bytes();
    let mut index = 0;
    while index < bytes.len() {
        while matches!(
            bytes.get(index),
            Some(b' ' | b'\t' | b'\n' | b'\r' | b'\x0c' | b'/')
        ) {
            index += 1;
        }
        let name_start = index;
        while let Some(byte) = bytes.get(index) {
            if matches!(byte, b'=' | b' ' | b'\t' | b'\n' | b'\r' | b'\x0c') {
                break;
            }
            index += 1;
        }
        let found = text[name_start..index].to_ascii_lowercase();
        let mut value = String::new();
        if bytes.get(index) == Some(&b'=') {
            index += 1;
            while matches!(
                bytes.get(index),
                Some(b' ' | b'\t' | b'\n' | b'\r' | b'\x0c')
            ) {
                index += 1;
            }
            match bytes.get(index) {
                Some(quote @ (b'"' | b'\'')) => {
                    let quote = *quote;
                    index += 1;
                    let value_start = index;
                    while bytes.get(index).is_some_and(|byte| *byte != quote) {
                        index += 1;
                    }
                    value = text[value_start..index.min(bytes.len())].to_owned();
                    index = (index + 1).min(bytes.len());
                }
                _ => {
                    let value_start = index;
                    while let Some(byte) = bytes.get(index) {
                        if matches!(byte, b' ' | b'\t' | b'\n' | b'\r' | b'\x0c') {
                            break;
                        }
                        index += 1;
                    }
                    value = text[value_start..index].to_owned();
                }
            }
        }
        if found == name {
            return Some(value);
        }
    }
    None
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::config::Config;
    use crate::css;
    use crate::js;
    use crate::names::TokenFacts;
    use overtruss_core::catalog::Finding;

    fn blocks(source: &str) -> Vec<(Kind, u32, String)> {
        extract("src/Card.astro", source)
            .blocks
            .into_iter()
            .map(|block| (block.kind, block.line, block.text))
            .collect()
    }

    fn errors(source: &str) -> Vec<String> {
        extract("src/Card.astro", source).errors
    }

    #[test]
    fn style_blocks_extract_in_document_order_with_their_lines() {
        let source =
            "<div>\n  <style>\n    .a {}\n  </style>\n  <style>\n    .b {}\n  </style>\n</div>\n";
        assert_eq!(
            blocks(source),
            [
                (Kind::Style, 2, "\n    .a {}\n  ".to_owned()),
                (Kind::Style, 5, "\n    .b {}\n  ".to_owned()),
            ]
        );
    }

    #[test]
    fn content_on_the_open_tags_line_is_attributed_to_it() {
        let source = "x\n<style>.a { color: red }</style>\ny\n";
        assert_eq!(
            blocks(source),
            [(Kind::Style, 2, ".a { color: red }".to_owned())]
        );
    }

    #[test]
    fn an_open_tag_may_carry_any_attributes() {
        let source = "<style is:global media=\"screen\">\n.a {}\n</style>\n";
        assert_eq!(blocks(source), [(Kind::Style, 1, "\n.a {}\n".to_owned())]);
    }

    #[test]
    fn tags_match_case_insensitively() {
        let source = "<STYLE>\n.a {}\n</STYLE>\n";
        assert_eq!(blocks(source), [(Kind::Style, 1, "\n.a {}\n".to_owned())]);
        let source = "<Script Type=\"Module\">\nconst a = 1;\n</SCRIPT>\n";
        assert_eq!(
            blocks(source),
            [(Kind::Script, 1, "\nconst a = 1;\n".to_owned())]
        );
    }

    #[test]
    fn a_name_ending_in_the_tag_name_is_not_an_open_tag() {
        assert_eq!(
            blocks("<styled>.a{}</styled>\n<scripture>1</scripture>"),
            []
        );
    }

    #[test]
    fn executable_script_types_are_parsed() {
        for open in [
            "<script>",
            "<script type=\"module\">",
            "<script type=\"text/javascript\">",
            "<script type=\"MODULE\">",
        ] {
            let source = format!("{open}\nconst a = 1;\n</script>\n");
            assert_eq!(
                blocks(&source),
                [(Kind::Script, 1, "\nconst a = 1;\n".to_owned())],
                "{open}"
            );
        }
    }

    #[test]
    fn a_templated_block_is_a_named_skipped_region() {
        // Template actions the host renders before any client sees the page
        // hold no client source. The block is neither scanned nor silently
        // dropped: extraction names the region and the line it sits on.
        let extracted = extract(
            "cmd/pages/layout.html",
            "<style>{{template \"report.css\"}}{{template \"styles\" .}}</style>\n<style>\n.a { color: red }\n</style>\n",
        );
        assert_eq!(extracted.blocks.len(), 1);
        assert_eq!(extracted.blocks[0].line, 2);
        assert_eq!(
            extracted.skipped,
            ["cmd/pages/layout.html:1 template composition".to_owned()]
        );
        // An action beside real client source still skips the whole block:
        // the parseable half does not stand in for the rendered whole.
        let mixed = extract(
            "src/partial.html",
            "<style>\n.a { color: red }\n{{ if dark }}.b {}{{ end }}\n</style>\n",
        );
        assert!(mixed.blocks.is_empty());
        assert_eq!(mixed.skipped.len(), 1);
    }

    #[test]
    fn data_and_remote_script_blocks_are_skipped() {
        // A data block holds no script, and a src reference names a file
        // that is not in this tree; neither yields a block, and both still
        // consume their content, so the later style block is found.
        let source = "<script type=\"application/json\">{\"a\":1}</script>\n<script src=\"/app.js\"></script>\n<script type=\"text/plain\">x</script>\n<style>\n.a {}\n</style>\n";
        assert_eq!(blocks(source), [(Kind::Style, 4, "\n.a {}\n".to_owned())]);
        // A bare attribute counts as its presence.
        let source = "<script defer src></script>\n";
        assert_eq!(blocks(source), []);
    }

    #[test]
    fn a_quoted_gt_does_not_end_an_open_tag() {
        let source = "<script data-x=\"a > b\">\nconst a = 1;\n</script>\n";
        assert_eq!(
            blocks(source),
            [(Kind::Script, 1, "\nconst a = 1;\n".to_owned())]
        );
    }

    #[test]
    fn an_unclosed_block_runs_to_the_end_of_the_file_and_is_an_input_error() {
        let source = "<div>\n<style>\n.a {}\n";
        assert_eq!(blocks(source), [(Kind::Style, 2, "\n.a {}\n".to_owned())]);
        assert_eq!(
            errors(source),
            ["src/Card.astro: unclosed <style> block at end of file"]
        );
        let source = "<script>\nconst a = 1;\n";
        assert_eq!(
            blocks(source),
            [(Kind::Script, 1, "\nconst a = 1;\n".to_owned())]
        );
        assert_eq!(
            errors(source),
            ["src/Card.astro: unclosed <script> block at end of file"]
        );
    }

    #[test]
    fn an_open_tag_that_runs_past_the_end_of_the_file_is_an_input_error() {
        let source = "<div>\n<style media=\"screen\"\n";
        assert_eq!(blocks(source), []);
        assert_eq!(
            errors(source),
            ["src/Card.astro: <style> tag runs past the end of the file"]
        );
    }

    #[test]
    fn a_block_inside_a_markup_comment_is_still_extracted() {
        // Extraction is literal: a markup comment is document content, so
        // its blocks are read like any other. Commenting out a block does
        // not withdraw it from the checks.
        let source = "<!-- <style>\n.a {}\n</style> -->\n";
        assert_eq!(blocks(source), [(Kind::Style, 1, "\n.a {}\n".to_owned())]);
    }

    #[test]
    fn markup_in_a_scripts_strings_ends_the_block_at_its_own_close() {
        // A string quoting a close tag ends the block there — the way such
        // documents are authored — and whatever follows is markup again.
        let source = "<script>\nconst end = '</script>';\n</script>\n";
        assert_eq!(
            blocks(source),
            [(Kind::Script, 1, "\nconst end = '".to_owned())]
        );
    }

    /// The line a finding carries must be the host file's line, not a
    /// line inside the extracted block.
    #[test]
    fn a_style_finding_carries_the_host_files_line() {
        let source = "<section>\n  <style>\n    /* out of scale */\n    .hero {\n      font-size: 19px;\n    }\n  </style>\n</section>\n";
        let extracted = extract("src/Card.astro", source);
        assert!(extracted.errors.is_empty());
        let [block] = extracted.blocks.as_slice() else {
            panic!("one style block");
        };
        let findings =
            css::scan_tree(&[("src/Card.astro".to_owned(), block.padded())], &config()).unwrap();
        let [finding] = findings.as_slice() else {
            panic!("one finding");
        };
        let Finding { line, key, .. } = &finding.finding;
        // The rule sits three lines into the block but on the host file's
        // line 4, and the key stays line-free.
        assert_eq!(*line, 4);
        assert_eq!(key.as_deref(), Some("src/Card.astro font-size:19px"));
    }

    #[test]
    fn a_script_reference_carries_the_host_files_line() {
        let source = "<div>\n  <script>\n    const theme = {\n      '--card-accent': 'navy',\n    };\n    const rule = 'padding: var(--card-pad)';\n  </script>\n</div>\n";
        let extracted = extract("src/Card.astro", source);
        assert!(extracted.errors.is_empty());
        let [block] = extracted.blocks.as_slice() else {
            panic!("one script block");
        };
        let TokenFacts {
            definitions,
            references,
            ..
        } = js::token_facts(&block.padded(), "src/Card.astro").unwrap();
        assert_eq!(
            definitions.iter().map(String::as_str).collect::<Vec<_>>(),
            ["--card-accent"]
        );
        assert_eq!(
            references
                .iter()
                .map(|reference| (reference.name.as_str(), reference.line))
                .collect::<Vec<_>>(),
            [("--card-pad", 6)]
        );
    }

    #[test]
    fn the_blocks_read_as_component_sources_and_resolve_across_each_other() {
        // A block of a component or document file has no dialect of its
        // own: the script reads as TypeScript even with a type annotation,
        // and a definition the script writes resolves the style's
        // reference — the token check resolves over the whole file's facts.
        let source = "<div>\n  <style>\n    .card {\n      background: var(--card-accent);\n    }\n  </style>\n  <script lang=\"ts\">\n    const accent: string = '--card-accent';\n  </script>\n</div>\n";
        let extracted = extract("src/Card.astro", source);
        assert!(extracted.errors.is_empty());
        let sheets: Vec<_> = extracted
            .blocks
            .iter()
            .filter(|block| block.kind == Kind::Style)
            .map(|block| ("src/Card.astro".to_owned(), block.padded()))
            .collect();
        let scripts: Vec<_> = extracted
            .blocks
            .iter()
            .filter(|block| block.kind == Kind::Script)
            .map(|block| ("src/Card.astro".to_owned(), block.padded()))
            .collect();
        let scanned = crate::tokens::scan(&sheets, &scripts, &config());
        assert!(scanned.errors.is_empty(), "{:?}", scanned.errors);
        assert!(scanned.findings.is_empty(), "{:?}", scanned.findings);
    }

    fn config() -> Config {
        Config::parse(r#"{"font-sizes": ["12px", "16px"], "font-weights": [400, 600]}"#).unwrap()
    }
}
