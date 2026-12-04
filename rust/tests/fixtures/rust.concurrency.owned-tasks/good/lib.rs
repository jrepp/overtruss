//! Tasks and threads whose handles are kept.
pub async fn start(jobs: Vec<u32>) -> Vec<u32> {
    let mut handles = Vec::new();
    for job in jobs {
        handles.push(tokio::spawn(async move { job * 2 }));
    }
    let mut results = Vec::new();
    for handle in handles {
        results.push(handle.await);
    }
    results
}

pub async fn flush() -> bool {
    tokio::task::spawn_blocking(|| std::fs::write("log.txt", "flushed"))
        .await
        .is_ok()
}

pub fn watch() -> std::thread::JoinHandle<()> {
    std::thread::spawn(|| std::thread::sleep(std::time::Duration::from_secs(1)))
}

pub fn wait() {
    let worker = std::thread::spawn(|| ());
    worker.join().unwrap();
}
