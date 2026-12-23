import contextlib


def parse_items(items: list[str]) -> int:
    with contextlib.suppress(IndexError):
        try:
            return int(items[0])
        except ValueError as err:
            raise RuntimeError("invalid number") from err
    return 0
