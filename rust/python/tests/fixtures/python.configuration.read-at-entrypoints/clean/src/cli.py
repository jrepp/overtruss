import os
from src.service import format_header


def main() -> str:
    return format_header(os.getenv("API_KEY", ""))
