//! Types that are valid when every byte is zero.

/// # Safety
///
/// An implementor is valid when all of its bytes are zero.
pub unsafe trait Zeroable {}

unsafe impl Zeroable for u32 {}
