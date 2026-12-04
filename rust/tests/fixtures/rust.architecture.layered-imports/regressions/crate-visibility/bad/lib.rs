//! A crate-visible domain item names `crate` only to state its visibility.
pub fn shell_name() -> &'static str {
    "shop"
}

pub mod domain {
    pub(crate) struct Price(pub(crate) u32);

    pub(in crate::domain) fn double(price: &Price) -> u32 {
        price.0 * 2
    }

    pub fn quote() -> u32 {
        double(&Price(2))
    }

    pub fn label() -> &'static str {
        crate::shell_name()
    }
}
