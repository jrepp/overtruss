//! Tasks and threads started and then forgotten.
pub fn start(jobs: Vec<u32>) {
    for job in jobs {
        tokio::spawn(async move { job * 2 });
    }
}

pub fn flush() {
    let _ = tokio::task::spawn_blocking(|| std::fs::write("log.txt", "flushed"));
}

pub fn watch() {
    std::thread::spawn(|| std::thread::sleep(std::time::Duration::from_secs(1)));
}
