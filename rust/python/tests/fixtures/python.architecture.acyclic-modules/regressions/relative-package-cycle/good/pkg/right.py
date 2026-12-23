import typing

if typing.TYPE_CHECKING:
    from . import left

VALUE = 1


def lazy_call() -> int:
    from . import left as deferred_left

    return deferred_left.run_left()
