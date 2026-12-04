//! The vendor's client is imported for use inside the crate only.
pub(crate) use vendor::Client;

pub struct Session {
    client: Client,
}

pub fn connect() -> Session {
    Session { client: Client { port: 1 } }
}

pub fn port(session: &Session) -> u16 {
    session.client.port
}
