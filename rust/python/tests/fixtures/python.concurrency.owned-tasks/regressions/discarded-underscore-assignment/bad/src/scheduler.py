import asyncio


async def run_job() -> None:
    await asyncio.sleep(0)


async def schedule() -> None:
    _ = asyncio.ensure_future(run_job())
