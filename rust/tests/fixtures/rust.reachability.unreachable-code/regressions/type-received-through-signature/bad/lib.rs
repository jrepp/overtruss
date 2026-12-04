//! Callers receive `Throttle` and `NoMatch` without being able to name
//! them, as with tokio-stream's `StreamExt::throttle` and axum's
//! `TryFrom<Method>` error, so their `pub` methods are callable.
mod throttle {
    pub struct Throttle<S> {
        pub(crate) stream: S,
    }

    impl<S> Throttle<S> {
        pub fn get_ref(&self) -> &S {
            &self.stream
        }
    }
}

mod filter {
    pub struct NoMatch {
        pub(crate) code: u8,
    }

    impl NoMatch {
        pub fn code(&self) -> u8 {
            self.code
        }
    }

    /// No signature hands it to a caller, and nothing calls it.
    pub struct Unused;

    impl Unused {
        pub fn never(&self) -> u8 {
            0
        }
    }
}

pub trait StreamExt: Sized {
    fn throttle(self) -> throttle::Throttle<Self> {
        throttle::Throttle { stream: self }
    }
}

impl<S> StreamExt for S {}

pub struct Filter(pub u8);

impl TryFrom<u8> for Filter {
    type Error = filter::NoMatch;

    fn try_from(code: u8) -> Result<Filter, filter::NoMatch> {
        if code < 8 { Ok(Filter(code)) } else { Err(filter::NoMatch { code }) }
    }
}
