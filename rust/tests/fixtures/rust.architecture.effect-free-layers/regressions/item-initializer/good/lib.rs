pub mod domain {
    /// The shell reads the environment and hands the region in.
    pub struct Region(pub String);
}

pub fn region() -> domain::Region {
    domain::Region(std::env::var("REGION").unwrap_or_default())
}
