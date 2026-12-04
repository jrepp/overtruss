use std::sync::Mutex;

/// A node and its parent, locked parent first; `try_lock` lets the child
/// be locked first when the parent is free.
pub struct Tree {
    parent: Mutex<u64>,
    child: Mutex<u64>,
}

impl Tree {
    /// Takes the parent, then the child.
    pub fn attach(&self) {
        let _parent = self.parent.lock().unwrap();
        let _child = self.child.lock().unwrap();
    }

    /// Holds the child and tries the parent; when that fails, releases the
    /// child in that branch before waiting for the parent.
    pub fn climb(&self) -> u64 {
        let child = self.child.lock().unwrap();
        match self.parent.try_lock() {
            Ok(parent) => *parent + *child,
            Err(_) => {
                drop(child);
                let parent = self.parent.lock().unwrap();
                *parent
            }
        }
    }
}
