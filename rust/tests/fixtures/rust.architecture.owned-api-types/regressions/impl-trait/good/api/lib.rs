//! The API promises a trait of its own and implements it over the vendor's client.
use vendor::Transport as _;

pub trait Link {
    fn port(&self) -> u16;
}

struct Wire(vendor::Client);

impl Link for Wire {
    fn port(&self) -> u16 {
        self.0.port()
    }
}

pub fn connect() -> impl Link {
    Wire(vendor::Client { port: 1 })
}
