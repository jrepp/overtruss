//! A buffer that owns its bytes.
pub struct Buffer {
    bytes: Vec<u8>,
}

impl Buffer {
    pub fn new(bytes: &[u8]) -> Self {
        Self {
            bytes: bytes.to_vec(),
        }
    }

    pub fn first(&self) -> Option<u8> {
        self.bytes.first().copied()
    }

    pub fn get(&self, index: usize) -> Option<u8> {
        self.bytes.get(index).copied()
    }
}

#[cfg(test)]
mod tests {
    #[test]
    fn test_code_may_use_unsafe() {
        let bytes = [7u8];
        assert_eq!(unsafe { *bytes.as_ptr() }, 7);
    }
}
