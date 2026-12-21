"""fishing deepening: new tackle and premium bait prices

Revision ID: 0065
Revises: 0064
Create Date: 2026-12-21

Go 版新增（使用者要求，設計見「釣魚深化_流程圖.md」第 6、22 節）：
- 新釣具：🪢 鈦合金魚線（最大張力 160，15,000，Lv.10）、🎣 深海魚竿（收線力 20、穩定度 30%、拉竿時間 +2.5 秒，50,000，Lv.12）。
  效果都在現有的範圍內，不用改驗證。
- 金幣回收（v10）：🦑 深海誘餌 40 → 50、🐉 龍涎香餌 120 → 150（只改管理網站沒動過的價格）。
- 路亞假餌、鐵板假餌的說明不變（第 7 批起真的不會用掉，斷線、魚逃走才會掉 1 個）。

降版：價格改回（只改還是新價格的）；新釣具只刪除沒有玩家持有的。
"""

import json

import sqlalchemy as sa
from alembic import op

revision = "0065"
down_revision = "0064"
branch_labels = None
depends_on = None

# code, 類型, 名稱, emoji, 價格, 需要等級, 說明, 效果, 排序
GEAR = (
    ("deep_sea_rod", "rod", "深海魚竿", "🎣", 50000, 12, "出航專用的粗壯魚竿：收線最有力，拉竿的反應時間也最長。",
     {"reel_power": 20, "control_pct": 30, "reaction_bonus_ms": 2500}, 55),
    ("titanium_line", "line", "鈦合金魚線", "🪢", 15000, 10, "最強韌的魚線，深海大魚的衝刺也扯不斷。",
     {"max_tension": 160}, 85),
)

# code, 舊價格, 新價格
PRICES = (("deep_sea_bait", 40, 50), ("dragon_bait", 120, 150))
PRICE_SQL = "UPDATE fishing_gear SET price = :new WHERE code = :code AND price = :old"


def upgrade() -> None:
    gear = sa.text(
        "INSERT INTO fishing_gear (code, kind, name, emoji, price, required_level, description, effects, "
        "sort_order, active) SELECT :code, :kind, :name, :emoji, :price, :level, :desc, CAST(:effects AS json), "
        ":sort, true WHERE NOT EXISTS (SELECT 1 FROM fishing_gear WHERE code = :code OR name = :name)"
    )
    for code, kind, name, emoji, price, level, desc, effects, sort in GEAR:
        op.execute(gear.bindparams(code=code, kind=kind, name=name, emoji=emoji, price=price, level=level, desc=desc,
                                   effects=json.dumps(effects), sort=sort))
    for code, old, new in PRICES:
        op.execute(sa.text(PRICE_SQL).bindparams(code=code, old=old, new=new))


def downgrade() -> None:
    for code, old, new in PRICES:
        op.execute(sa.text(PRICE_SQL).bindparams(code=code, old=new, new=old))
    op.execute(sa.text(
        "DELETE FROM fishing_gear g WHERE g.code = ANY(:codes) "
        "AND NOT EXISTS (SELECT 1 FROM farm_fishing_gear x WHERE x.gear_code = g.code)"
    ).bindparams(codes=[x[0] for x in GEAR]))
