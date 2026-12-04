pub struct Order {
    pub total: u32,
}

pub(crate) fn empty(order: &Order) -> bool {
    order.total == 0 && super::first().total == 0
}
