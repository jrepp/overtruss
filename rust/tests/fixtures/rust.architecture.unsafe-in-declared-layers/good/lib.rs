//! Unsafe code only in the layer that declares it may hold some.
pub mod ffi {
    pub fn first(bytes: &[u8]) -> u8 {
        assert!(!bytes.is_empty());
        unsafe { *bytes.as_ptr() }
    }
}

pub mod domain {
    pub fn total(prices: &[u8]) -> u8 {
        crate::ffi::first(prices)
    }
}

pub fn run(prices: &[u8]) -> u8 {
    domain::total(prices)
}
