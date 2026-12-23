from typing import TypedDict, cast


class UserPayload(TypedDict):
    id: str


def fetch_user(resp: object) -> UserPayload:
    return cast(UserPayload, resp.json())


@app.post("/users")
async def create_user(request: object) -> dict[str, object]:
    body = await request.json()
    return body
