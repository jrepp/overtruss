pub fn entry() -> u32 {
    2
}

pub fn balance() -> u32 {
    crate::ledger::post()
}
