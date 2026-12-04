//! The API hands callers the vendor's client.
pub struct Session {
    pub client: vendor::Client,
    retries: u32,
}

pub fn connect() -> Option<vendor::Client> {
    Some(vendor::Client { port: 1 })
}

pub fn retries(session: &Session) -> u32 {
    session.retries
}
