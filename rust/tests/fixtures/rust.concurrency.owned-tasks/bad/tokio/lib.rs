//! A stand-in for the part of tokio's task API the fixture uses, so the
//! workspace builds without the network.
pub mod task {
    use std::future::Future;
    use std::pin::Pin;
    use std::task::{Context, Poll};

    /// Owns a spawned task; awaiting it yields the task's output.
    pub struct JoinHandle<T>(Option<T>);

    impl<T: Unpin> Future for JoinHandle<T> {
        type Output = T;

        fn poll(mut self: Pin<&mut Self>, _cx: &mut Context<'_>) -> Poll<T> {
            match self.0.take() {
                Some(output) => Poll::Ready(output),
                None => Poll::Pending,
            }
        }
    }

    pub fn spawn<F>(_future: F) -> JoinHandle<F::Output>
    where
        F: Future + Send + 'static,
        F::Output: Send + 'static,
    {
        JoinHandle(None)
    }

    pub fn spawn_blocking<F, R>(f: F) -> JoinHandle<R>
    where
        F: FnOnce() -> R + Send + 'static,
        R: Send + 'static,
    {
        JoinHandle(Some(f()))
    }

    pub fn block_in_place<F, R>(f: F) -> R
    where
        F: FnOnce() -> R,
    {
        f()
    }
}

pub use task::spawn;
