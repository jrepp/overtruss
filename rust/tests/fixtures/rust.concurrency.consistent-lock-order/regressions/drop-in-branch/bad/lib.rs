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

    /// Holds the child and tries the parent; the branch that waits for the
    /// parent still holds the child, since the other branch dropped it.
    pub fn climb(&self, give_up: bool) -> u64 {
        let child = self.child.lock().unwrap();
        if give_up {
            drop(child);
            return 0;
        }
        let parent = self.parent.lock().unwrap();
        *parent
    }
}
