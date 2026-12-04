//! Unsafe code outside the layer that declares it may hold some.
pub mod ffi {
    pub fn first(bytes: &[u8]) -> u8 {
        assert!(!bytes.is_empty());
        unsafe { *bytes.as_ptr() }
    }
}

pub mod domain {
    pub struct Order(*const u8);

    unsafe impl Send for Order {}

    pub fn total(prices: &[u8]) -> u8 {
        assert!(!prices.is_empty());
        unsafe { *prices.as_ptr() }
    }
}

pub fn run(prices: &[u8]) -> u8 {
    domain::total(prices) + ffi::first(prices)
}
