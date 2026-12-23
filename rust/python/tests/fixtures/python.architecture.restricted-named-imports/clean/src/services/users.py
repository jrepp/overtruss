from src.infra.db import get_engine


def connect(url: str) -> object:
    return get_engine(url)
