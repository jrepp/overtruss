import os


def api_key() -> str:
    return os.getenv("API_KEY", "")
