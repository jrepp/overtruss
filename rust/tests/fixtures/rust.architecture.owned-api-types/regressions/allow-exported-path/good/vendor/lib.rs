//! Defines its status type in a private module and exports it at the root,
//! as the http crate does.
mod status {
    pub struct StatusCode(pub u16);
}

pub use status::StatusCode;

pub fn ok() -> StatusCode {
    StatusCode(200)
}
