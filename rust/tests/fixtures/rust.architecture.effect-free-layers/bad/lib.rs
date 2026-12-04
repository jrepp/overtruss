//! A domain that reads the clock through a helper and prints.
pub mod support {
    use std::time::Instant;

    pub fn stamp() -> Instant {
        started()
    }

    fn started() -> Instant {
        Instant::now()
    }
}

pub mod domain {
    pub fn expired(limit: u64) -> bool {
        crate::support::stamp().elapsed().as_secs() > limit
    }

    pub fn announce(total: u32) {
        println!("total {total}");
    }

    pub fn region() -> String {
        std::env::var("REGION").unwrap_or_default()
    }
}
