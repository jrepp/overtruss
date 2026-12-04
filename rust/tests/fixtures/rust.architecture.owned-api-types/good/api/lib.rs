//! The API speaks its own type and keeps the vendor's client inside.
pub struct Session {
    client: vendor::Client,
    pub retries: u32,
}

pub fn connect() -> Option<Session> {
    Some(Session { client: vendor::Client { port: 1 }, retries: 0 })
}

pub fn port(session: &Session) -> u16 {
    session.client.port
}
