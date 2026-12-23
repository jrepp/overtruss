def handle(raw: str) -> None:
    try:
        _ = int(raw)
    except RuntimeError:  # deliberately ignored
        pass
