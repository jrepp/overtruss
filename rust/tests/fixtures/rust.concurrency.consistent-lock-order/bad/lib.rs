use std::sync::Mutex;

/// Two ledgers guarded by separate locks.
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

    /// Takes checking, then savings: the opposite order.
    pub fn cover(&self, amount: u64) {
        let mut checking = self.checking.lock().unwrap();
        let mut savings = self.savings.lock().unwrap();
        *savings -= amount;
        *checking += amount;
    }
}
