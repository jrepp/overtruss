from datetime import UTC, datetime


def issue_invoice() -> datetime:
    return datetime.now(UTC)
