from typing import Any


def fetch_user(resp: object, adapter: Any) -> Any:
    return adapter.validate_python(resp.json())


@app.post("/users")
async def create_user(payload: Any) -> Any:
    return payload
