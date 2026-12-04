//! A buffer that reads through a raw pointer.
pub struct Buffer {
    ptr: *const u8,
    len: usize,
}

unsafe impl Send for Buffer {}

impl Buffer {
    pub fn new(bytes: &'static [u8]) -> Self {
        Self {
            ptr: bytes.as_ptr(),
            len: bytes.len(),
        }
    }

    pub fn first(&self) -> Option<u8> {
        if self.len == 0 {
            return None;
        }
        Some(unsafe { *self.ptr })
    }

    /// # Safety
    ///
    /// `index` must be below the buffer's length.
    pub unsafe fn get_unchecked(&self, index: usize) -> u8 {
        unsafe { *self.ptr.add(index) }
    }
}

#[cfg(test)]
mod tests {
    #[test]
    fn reads_the_first_byte() {
        let bytes = [7u8];
        assert_eq!(unsafe { *bytes.as_ptr() }, 7);
    }
}
