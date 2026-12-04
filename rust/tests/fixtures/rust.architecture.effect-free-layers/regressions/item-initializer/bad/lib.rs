pub mod domain {
    use std::sync::LazyLock;

    /// No function of the domain reads the environment, yet using this item does.
    pub static REGION: LazyLock<String> =
        LazyLock::new(|| std::env::var("REGION").unwrap_or_default());
}
