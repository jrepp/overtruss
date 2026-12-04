use std::sync::Mutex;

/// Two ledgers guarded by separate locks, always taken savings first.
pub struct Bank {
    savings: Mutex<u64>,
    checking: Mutex<u64>,
}

impl Bank {
    /// Takes savings, then checking.
    pub fn sweep(&self) {
        let mut savings = self.savings.lock().unwrap();
        let mut checking = self.checking.lock().unwrap();
        *savings += *checking;
        *checking = 0;
    }

    /// Takes savings, then checking: the same order.
    pub fn cover(&self, amount: u64) {
        let mut savings = self.savings.lock().unwrap();
        let mut checking = self.checking.lock().unwrap();
        *savings -= amount;
        *checking += amount;
    }

    /// Reads checking and releases it before taking savings.
    pub fn report(&self) -> u64 {
        let checking = {
            let checking = self.checking.lock().unwrap();
            *checking
        };
        checking + *self.savings.lock().unwrap()
    }

    /// Releases checking with `drop` before taking savings.
    pub fn settle(&self) -> u64 {
        let checking = self.checking.lock().unwrap();
        let owed = *checking;
        drop(checking);
        let mut savings = self.savings.lock().unwrap();
        *savings -= owed;
        *savings
    }
}
