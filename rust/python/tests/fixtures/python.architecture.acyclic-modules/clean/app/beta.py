from dataclasses import dataclass
from typing import TYPE_CHECKING

if TYPE_CHECKING:
    from app.alpha import build_alpha


@dataclass(frozen=True)
class BetaConfig:
    name: str
