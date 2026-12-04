//! Async handlers that block the executor's thread.
use std::time::Duration;

pub async fn size(path: String) -> usize {
    load(&path).len()
}

fn load(path: &str) -> String {
    std::fs::read_to_string(path).unwrap_or_default()
}

pub async fn pause() {
    std::thread::sleep(Duration::from_millis(10));
}

pub fn listen() -> tokio::task::JoinHandle<bool> {
    tokio::spawn(async { std::net::TcpStream::connect("127.0.0.1:9").is_ok() })
}

pub async fn report() -> usize {
    pause().await;
    size("report.txt".to_owned()).await
}
