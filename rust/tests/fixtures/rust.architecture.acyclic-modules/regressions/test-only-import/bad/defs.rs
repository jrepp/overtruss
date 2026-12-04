//! Imports the parser only for its tests, as ripgrep's flag definitions do.
#[cfg(test)]
use crate::parse::parse_low;

pub fn flag() -> u32 {
    1
}

#[cfg(test)]
mod tests {
    #[test]
    fn parses() {
        assert_eq!(super::parse_low(), 1);
    }
}
