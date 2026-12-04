use crate::order::Order;

pub struct Invoice {
    pub amount: u32,
}

pub fn bill(order: &Order) -> Invoice {
    Invoice { amount: order.total }
}
