import asyncio


async def run_job() -> None:
    await asyncio.sleep(0)


async def schedule(tasks: set[asyncio.Task[None]]) -> None:
    tasks.add(asyncio.create_task(run_job()))
    await asyncio.ensure_future(run_job())
