//! Exposes `http::StatusCode`, which the manifest allows by the path users
//! write, although the type is defined at `http::status::StatusCode`.
pub fn status() -> http::StatusCode {
    http::ok()
}
