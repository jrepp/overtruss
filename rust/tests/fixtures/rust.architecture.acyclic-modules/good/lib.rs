//! Invoices are derived from orders; orders know nothing of invoices.
pub mod invoice;
pub mod order;

pub use order::Order;

pub fn first() -> Order {
    Order { total: 0 }
}
