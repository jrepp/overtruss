/// Production code that depends on the journal only.
pub fn post() -> u32 {
    crate::journal::entry() + crate::defs::flag()
}
