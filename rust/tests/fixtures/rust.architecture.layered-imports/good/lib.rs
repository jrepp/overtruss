//! The domain states what it needs and the shell supplies it.
pub mod store {
    use crate::domain::Stock;

    pub struct Db;

    impl Stock for Db {
        fn stock(&self) -> u32 {
            4
        }
    }
}

pub mod domain {
    pub trait Stock {
        fn stock(&self) -> u32;
    }

    pub fn available(stock: &dyn Stock) -> bool {
        stock.stock() > 0
    }
}
