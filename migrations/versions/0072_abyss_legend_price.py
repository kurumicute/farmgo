"""abyss legendary fish price x1.5

Revision ID: 0072
Revises: 0071
Create Date: 2026-12-27

Go 版新增（Python 版沒有對應的程式，使用者要求）：🌀 深海 9 種傳說魚的售價 ×1.5（最低價、最高價都乘）。
只改管理網站沒動過的價格；已經釣到的魚照釣到當時的價格賣（farm_fish.price 不變）。

降版：價格改回（只改還是新價格的）。
"""

import sqlalchemy as sa
from alembic import op

revision = "0072"
down_revision = "0071"
branch_labels = None
depends_on = None

# code, (原本最低, 最高), (新的最低, 最高)
PRICES = (
    ("oarfish", (18200, 29120), (27300, 43680)),
    ("coelacanth", (19500, 31200), (29250, 46800)),
    ("midnight_angler", (20280, 32450), (30420, 48675)),
    ("ghost_shark", (19240, 30780), (28860, 46170)),
    ("frost_dragon_fish", (22100, 35360), (33150, 53040)),
    ("giant_squid", (18720, 29950), (28080, 44925)),
    ("greenland_shark", (17940, 28700), (26910, 43050)),
    ("abyssal_maw", (19760, 31620), (29640, 47430)),
    ("dragon_palace_messenger", (21320, 34110), (31980, 51165)),
)
PRICE_SQL = (
    "UPDATE fish_types SET min_price = :new_min, max_price = :new_max "
    "WHERE code = :code AND min_price = :old_min AND max_price = :old_max"
)


def _set_prices(code: str, old: tuple[int, int], new: tuple[int, int]) -> None:
    op.execute(sa.text(PRICE_SQL).bindparams(code=code, old_min=old[0], old_max=old[1], new_min=new[0], new_max=new[1]))


def upgrade() -> None:
    for code, old, new in PRICES:
        _set_prices(code, old, new)


def downgrade() -> None:
    for code, old, new in PRICES:
        _set_prices(code, new, old)
