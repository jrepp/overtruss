//! The domain asks for time through a trait the shell implements.
pub mod support {
    use crate::domain::Clock;
    use std::time::Instant;

    pub struct Wall(pub Instant);

    impl Clock for Wall {
        fn elapsed_seconds(&self) -> u64 {
            Instant::now().duration_since(self.0).as_secs()
        }
    }

    pub fn report(total: u32) {
        println!("{}", crate::domain::summary(total));
    }
}

pub mod domain {
    pub trait Clock {
        fn elapsed_seconds(&self) -> u64;
    }

    pub fn expired(clock: &dyn Clock, limit: u64) -> bool {
        clock.elapsed_seconds() > limit
    }

    pub fn summary(total: u32) -> String {
        format!("total {total}")
    }
}
