from sqlalchemy import create_engine


def get_engine(url: str) -> object:
    return create_engine(url)
