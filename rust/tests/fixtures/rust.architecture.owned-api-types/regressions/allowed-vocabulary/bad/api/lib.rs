//! The API hands out the vendor's client on purpose.
pub fn connect() -> vendor::Client {
    vendor::Client { port: 1 }
}
