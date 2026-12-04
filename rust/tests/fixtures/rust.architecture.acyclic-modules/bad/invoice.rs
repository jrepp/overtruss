use crate::order::Order;

pub struct Invoice {
    pub amount: u32,
}

pub fn reopen(invoice: &Invoice) -> Order {
    Order { total: invoice.amount }
}
