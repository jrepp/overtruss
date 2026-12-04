//! Types that have an all-zero value.
pub trait Zeroed {
    fn zeroed() -> Self;
}

impl Zeroed for u32 {
    fn zeroed() -> Self {
        0
    }
}
