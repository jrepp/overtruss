//! The signature hides the vendor's type but still promises its trait.
pub fn connect() -> impl vendor::Transport {
    vendor::Client { port: 1 }
}
