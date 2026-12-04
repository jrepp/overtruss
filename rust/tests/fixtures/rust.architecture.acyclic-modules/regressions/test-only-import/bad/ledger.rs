/// Production code that depends on the journal, which depends back on it.
pub fn post() -> u32 {
    crate::journal::entry() + crate::defs::flag()
}
