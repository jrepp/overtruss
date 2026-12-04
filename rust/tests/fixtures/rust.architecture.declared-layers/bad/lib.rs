//! A shop with an application shell, adapters and a domain.
pub mod adapters {
    pub mod sql {}

    pub fn open() -> u32 {
        crate::domain::price(1)
    }
}

pub mod domain {
    pub fn price(quantity: u32) -> u32 {
        quantity * 3
    }
}
