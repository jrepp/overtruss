from sqlalchemy import create_engine as make_engine
import sqlalchemy as sa


def connect(url: str) -> tuple[object, object]:
    return make_engine(url), sa.create_engine(url)
