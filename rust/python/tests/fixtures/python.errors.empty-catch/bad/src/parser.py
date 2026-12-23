def parse_items(items: list[str]) -> None:
    try:
        _ = int(items[0])
    except ValueError:
        pass
    try:
        _ = items[1]
    except* IndexError:
        ...
