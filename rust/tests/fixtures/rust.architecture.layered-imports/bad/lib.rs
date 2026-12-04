//! The domain reaches outward for its storage.
pub mod store {
    pub struct Db;

    impl Db {
        pub fn stock(&self) -> u32 {
            4
        }
    }
}

pub mod domain {
    use crate::store::Db;

    pub fn available(db: &Db) -> bool {
        db.stock() > 0
    }
}
