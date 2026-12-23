from datetime import UTC, datetime
from src.billing import issue_invoice


def main() -> datetime:
    return issue_invoice(datetime.now(UTC))
