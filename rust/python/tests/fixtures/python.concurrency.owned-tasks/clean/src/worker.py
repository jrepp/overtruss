import asyncio


async def sync_job() -> None:
    await asyncio.sleep(0)


async def dispatch() -> None:
    async with asyncio.TaskGroup() as tg:
        tg.create_task(sync_job())
    pending = asyncio.create_task(sync_job())
    await pending
