"""seed lab: 10 more hybrid crops (12 -> 22)

Revision ID: 0054
Revises: 0053
Create Date: 2026-12-09

Go 版新增（Python 版沒有對應的程式）：種子實驗室再加 10 種雜交作物（2026-12-09 使用者要求「不要只是售價提高，
要有能搭配機器的特殊作物或不同機制」）。設計與效果見專案根目錄「種子實驗室流程圖.md」§A-2。
- crop_types：新增 10 種雜交作物（shop_buyable = false，商店不賣，只能從實驗室取得）。
  種子價格與售價 = 雙親（資料庫目前的值）的總和 × 各作物的倍率（和 Go 的 seedlab.HybridPricePct 相同），四捨五入。
  最後兩種（齒輪瓜、七彩星花）的親本之一是 0039 的雜交作物（二代雜交），所以要在 0039 之後執行。
- 不改 schema：作物的特殊效果（收成掉素材、菇房加成、黑糖蜜配方、每次最多被偷 1 顆）都在 Go 程式裡，
  雜交組合的成功率與培育時間存在 feature_settings（之前存的設定快照沒有新作物時用預設值）。

降版會刪除還沒被使用過的新作物（種過、偷過、有交易紀錄、種子庫有種子或背包有這種作物的保留，避免破壞玩家資料）。
"""

import json

import sqlalchemy as sa
from alembic import op

revision = "0054"
down_revision = "0053"
branch_labels = None
depends_on = None

# code, 名稱, 雙親 A, 雙親 B, 生長秒數, 收成數量, 價格倍率（雙親總和的 %）, 變種代碼, 變種名稱, 季節（None = 不限）
HYBRIDS = (
    ("flash_sprout", "閃電芽菜", "wheat", "carrot", 1200, 2, 60, "thunder_sprout", "雷光芽菜", None),
    ("slumber_melon", "沉睡巨瓜", "watermelon", "moonflower", 172800, 4, 180, "dream_melon", "夢境巨瓜",
     ["spring", "summer", "winter"]),
    ("gem_berry", "寶石莓", "grape", "moonflower", 57600, 2, 110, "diamond_berry", "鑽石莓", None),
    ("spore_wheat", "菌絲麥", "wheat", "tomato", 10800, 3, 100, "golden_spore_wheat", "金孢麥", None),
    ("woodear_gourd", "菇木瓜", "pumpkin", "grape", 43200, 4, 140, "ancient_wood_gourd", "古木瓜", ["summer", "autumn"]),
    ("sugar_beet", "糖蜜甜菜", "carrot", "watermelon", 36000, 4, 60, "crystal_beet", "晶糖甜菜", None),
    ("resin_cone", "琥珀松果", "amber_melon", "corn", 28800, 3, 100, "golden_cone", "金松果", None),
    ("herb_berry", "百草莓", "strawberry", "corn", 21600, 4, 100, "ginseng_berry", "人蔘莓", ["spring", "summer", "winter"]),
    ("gear_gourd", "齒輪瓜", "lantern_gourd", "corn", 43200, 3, 100, "brass_gourd", "黃銅瓜", None),
    ("prism_flower", "七彩星花", "rainbow_carrot", "moonflower", 86400, 3, 200, "aurora_prism_flower", "極光星花",
     ["spring", "autumn", "winter"]),
)


def upgrade() -> None:
    price = ("GREATEST(1, ROUND((COALESCE((SELECT {col} FROM crop_types WHERE code = :pa), 1) "
             "+ COALESCE((SELECT {col} FROM crop_types WHERE code = :pb), 1)) * :pct / 100.0)::int)")
    crop = sa.text(
        "INSERT INTO crop_types (code, name, seed_price, grow_seconds, harvest_quantity, sell_price, variant_code, "
        f"variant_name, active, shop_buyable, seasons) SELECT :code, :name, {price.format(col='seed_price')}, :grow, :qty, "
        f"{price.format(col='sell_price')}, :vc, :vn, true, false, CAST(:seasons AS json) "
        "WHERE NOT EXISTS (SELECT 1 FROM crop_types WHERE code IN (:code, :vc) OR variant_code IN (:code, :vc) "
        "OR name IN (:name, :vn) OR variant_name IN (:name, :vn))"
    )
    for code, name, pa, pb, grow, qty, pct, vc, vn, seasons in HYBRIDS:
        op.execute(crop.bindparams(code=code, name=name, pa=pa, pb=pb, grow=grow, qty=qty, pct=pct, vc=vc, vn=vn,
                                   seasons=json.dumps(seasons) if seasons else None))


def downgrade() -> None:
    op.execute(sa.text(
        "DELETE FROM crop_types c WHERE c.code = ANY(:codes) "
        "AND NOT EXISTS (SELECT 1 FROM farm_plots p WHERE p.crop_type_id = c.id) "
        "AND NOT EXISTS (SELECT 1 FROM steal_records s WHERE s.crop_type_id = c.id) "
        "AND NOT EXISTS (SELECT 1 FROM game_events e WHERE e.crop_type_id = c.id) "
        "AND NOT EXISTS (SELECT 1 FROM lab_seeds l WHERE l.crop_code = c.code) "
        "AND NOT EXISTS (SELECT 1 FROM inventory_items i WHERE i.item_code IN (c.code, c.variant_code))"
    ).bindparams(codes=[h[0] for h in HYBRIDS]))
