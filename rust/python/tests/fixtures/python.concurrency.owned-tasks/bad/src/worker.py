import asyncio


async def sync_job() -> None:
    await asyncio.sleep(0)


async def dispatch() -> None:
    asyncio.create_task(sync_job())
