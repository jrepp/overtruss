//! The cart is defined in a private module and re-exported at the crate
//! root, so its `pub` methods are part of the published API.
mod inner {
    pub struct Cart {
        pub items: Vec<u32>,
    }

    impl Cart {
        pub fn total(&self) -> u32 {
            self.items.iter().sum()
        }

        /// Only the crate's own test calls it, yet callers outside can.
        pub fn is_empty(&self) -> bool {
            self.items.is_empty()
        }

        /// Compiled into the library, yet nothing calls it.
        fn audit(&self) -> bool {
            self.items.len() < 100
        }
    }

    pub fn checkout(cart: &Cart) -> u32 {
        cart.total()
    }
}

pub use inner::{Cart, checkout as pay};

#[cfg(test)]
mod tests {
    #[test]
    fn empty() {
        assert!(super::Cart { items: vec![] }.is_empty());
    }
}
