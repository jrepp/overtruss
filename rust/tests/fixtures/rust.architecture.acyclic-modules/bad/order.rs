use crate::invoice::Invoice;

pub struct Order {
    pub total: u32,
}

pub fn bill(order: &Order) -> Invoice {
    Invoice { amount: order.total }
}
