from typing import overload


class OrderService:
    @overload
    def create(self, a: str, b: str, c: int, d: int, e: str) -> None: ...

    def create(self, customer_id: str, sku: str, qty: int, price: int) -> None:
        _ = (customer_id, sku, qty, price)
