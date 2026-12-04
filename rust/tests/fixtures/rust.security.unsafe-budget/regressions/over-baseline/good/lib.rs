//! Two reads through raw pointers, where the recorded budget may allow one.
pub fn first(bytes: &[u8]) -> u8 {
    assert!(!bytes.is_empty());
    unsafe { *bytes.as_ptr() }
}

pub fn last(bytes: &[u8]) -> u8 {
    assert!(!bytes.is_empty());
    unsafe { *bytes.as_ptr().add(bytes.len() - 1) }
}
