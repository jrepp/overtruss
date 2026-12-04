//! Async handlers that run blocking work off the executor.
use std::time::Duration;

pub async fn size(path: String) -> usize {
    tokio::task::spawn_blocking(move || load(&path)).await.len()
}

fn load(path: &str) -> String {
    std::fs::read_to_string(path).unwrap_or_default()
}

pub async fn pause() {
    tokio::task::block_in_place(|| std::thread::sleep(Duration::from_millis(10)));
}

pub fn listen() -> tokio::task::JoinHandle<bool> {
    tokio::spawn(async { tokio::task::spawn_blocking(connect).await })
}

fn connect() -> bool {
    std::net::TcpStream::connect("127.0.0.1:9").is_ok()
}

/// Synchronous code may block; it is not on the executor.
pub fn size_now(path: &str) -> usize {
    load(path).len()
}
