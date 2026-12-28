"""legend sea fish price x0.6 (fishing methods became bets)

Revision ID: 0076
Revises: 0075
Create Date: 2026-12-28

Go 版新增（Python 版沒有對應的程式，使用者要求）：🌠 傳說海域的釣法改成追星光、釣魚時間和深海差不多，不會再選錯釣法，
一趟釣到的好魚多很多。30 種幻想魚的售價 ×0.6（最低價、最高價都乘），一趟淨收入維持約 60 萬。
只改管理網站沒動過的價格；已經釣到的魚照釣到當時的價格賣（farm_fish.price 不變）。

降版：價格改回（只改還是新價格的）。
"""

import sqlalchemy as sa
from alembic import op

revision = "0076"
down_revision = "0075"
branch_labels = None
depends_on = None

# code, (原本最低, 最高), (新的最低, 最高)
PRICES = (
    ("cloud_puffer", (3130, 5010), (1880, 3010)),
    ("stardust_flying_fish", (3530, 5650), (2120, 3390)),
    ("aurora_saury", (5400, 8640), (3240, 5180)),
    ("wind_chime_fish", (5740, 9180), (3440, 5510)),
    ("moon_rabbit_fish", (5910, 9460), (3550, 5680)),
    ("rainbow_pegasus_fish", (10830, 17330), (6500, 10400)),
    ("thundercloud_ray", (10720, 17150), (6430, 10290)),
    ("phoenix_fish", (11600, 18560), (6960, 11140)),
    ("sky_whale", (67900, 108600), (40740, 65160)),
    ("solar_dragon", (75100, 120200), (45060, 72120)),
    ("jewel_flounder", (3230, 5170), (1940, 3100)),
    ("stone_idol_fish", (3430, 5490), (2060, 3290)),
    ("ancient_coin_bream", (5520, 8830), (3310, 5300)),
    ("clockwork_fish", (5570, 8910), (3340, 5350)),
    ("lava_eel", (5970, 9550), (3580, 5730)),
    ("ghost_captain_fish", (10500, 16800), (6300, 10080)),
    ("crystal_sturgeon", (11160, 17860), (6700, 10720)),
    ("elder_tree_catfish", (11490, 18380), (6890, 11030)),
    ("black_tortoise", (70100, 112200), (42060, 67320)),
    ("abyss_dragon_king", (72900, 116600), (43740, 69960)),
    ("silver_blade_fish", (3300, 5280), (1980, 3170)),
    ("shadow_mackerel", (3360, 5380), (2020, 3230)),
    ("twin_headed_barracuda", (5290, 8460), (3170, 5080)),
    ("frostfang_wolffish", (5690, 9100), (3410, 5460)),
    ("phantom_marlin", (6080, 9730), (3650, 5840)),
    ("thunderfang_shark", (11820, 18910), (7090, 11350)),
    ("griffin_fish", (11050, 17680), (6630, 10610)),
    ("nine_tailed_fox_fish", (10270, 16430), (6160, 9860)),
    ("leviathan", (78600, 125800), (47160, 75480)),
    ("star_eater_shark", (64300, 102900), (38580, 61740)),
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
