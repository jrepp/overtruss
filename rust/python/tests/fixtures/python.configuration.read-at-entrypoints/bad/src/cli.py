import os


def read_port() -> int:
    return int(os.environ.get("PORT", "8080"))
