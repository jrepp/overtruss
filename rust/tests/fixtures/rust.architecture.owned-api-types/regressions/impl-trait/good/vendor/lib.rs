pub struct Client {
    pub port: u16,
}

pub trait Transport {
    fn port(&self) -> u16;
}

impl Transport for Client {
    fn port(&self) -> u16 {
        self.port
    }
}
