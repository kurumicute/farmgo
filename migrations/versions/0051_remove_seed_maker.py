"""remove seed maker and rare crop incubator, refund their materials

Revision ID: 0051
Revises: 0050
Create Date: 2026-11-29

Go 版新增（Python 版沒有對應的程式），移除兩台很少用到的山洞機器：
種子製造機（seed_maker）、稀有作物培育器（rare_incubator），改成 Go 版的自動牧場機、自動菇房機
（新機器存在 farm_tools，tool_code 是 auto_ranch、auto_cellar，不需要改 schema）。
- 持有舊機器的農場退還製作素材（放進 inventory_items，普通品質、沒有突變），每種素材記一筆 admin_adjust 交易
  （說明以「機器移除（Migration 0051）」開頭，降版用來辨認）。
  種子製造機：木材 10、石塊 10、銅礦 5、齒輪 3；稀有作物培育器：木材 20、藥草 15、水晶 5、古木核心 1。
- 刪除 farm_tools 裡的 seed_maker、rare_incubator。
- 稀有作物培育器的加工訂單（craft_orders.building_code = rare_incubator）不動：正式環境沒有人做過這台機器。
- 交易類型 make_seed 保留（舊紀錄還在用）。

降版會把機器加回 farm_tools，並扣回退還的素材（已經用掉的部分不會扣成負數），再刪除退還的交易紀錄。
"""

import sqlalchemy as sa
from alembic import op

revision = "0051"
down_revision = "0050"
branch_labels = None
depends_on = None

MARK = "機器移除（Migration 0051）"

# 機器代碼 → (名稱, [(素材代碼, 素材名稱, 數量)])
MACHINES = {
    "seed_maker": ("種子製造機", [("wood", "木材", 10), ("stone", "石塊", 10), ("copper_ore", "銅礦", 5), ("gear", "齒輪", 3)]),
    "rare_incubator": ("稀有作物培育器", [("wood", "木材", 20), ("herb", "藥草", 15), ("crystal", "水晶", 5),
                                    ("ancient_core", "古木核心", 1)]),
}


def upgrade() -> None:
    conn = op.get_bind()
    for code, (name, materials) in MACHINES.items():
        farms = [r[0] for r in conn.execute(
            sa.text("SELECT farm_id FROM farm_tools WHERE tool_code = :code ORDER BY farm_id"), {"code": code})]
        for farm_id in farms:
            for item, item_name, qty in materials:
                conn.execute(sa.text("""
                    INSERT INTO inventory_items (farm_id, item_code, quantity, quality, mutation, updated_at)
                    VALUES (:farm, :item, :qty, 'normal', 'none', now())
                    ON CONFLICT (farm_id, item_code, quality, mutation)
                    DO UPDATE SET quantity = inventory_items.quantity + EXCLUDED.quantity, updated_at = now()
                """), {"farm": farm_id, "item": item, "qty": qty})
                conn.execute(sa.text("""
                    INSERT INTO game_transactions (farm_id, event_type, item_code, quantity, gold_delta, description,
                        created_at, quality, mutation)
                    VALUES (:farm, 'admin_adjust', :item, :qty, 0, :desc, now(), 'normal', 'none')
                """), {"farm": farm_id, "item": item, "qty": qty,
                       "desc": f"{MARK}：{name}停用，退還{item_name} ×{qty}"})
        conn.execute(sa.text("DELETE FROM farm_tools WHERE tool_code = :code"), {"code": code})


def downgrade() -> None:
    conn = op.get_bind()
    for code, (name, materials) in MACHINES.items():
        prefix = f"{MARK}：{name}停用，"
        farms = [r[0] for r in conn.execute(sa.text("""
            SELECT DISTINCT farm_id FROM game_transactions
            WHERE event_type = 'admin_adjust' AND description LIKE :p ORDER BY farm_id
        """), {"p": prefix + "%"})]
        for farm_id in farms:
            conn.execute(sa.text("""
                INSERT INTO farm_tools (farm_id, tool_code, enabled, acquired_at)
                VALUES (:farm, :code, true, now()) ON CONFLICT (farm_id, tool_code) DO NOTHING
            """), {"farm": farm_id, "code": code})
            for item, _, qty in materials:
                conn.execute(sa.text("""
                    UPDATE inventory_items SET quantity = GREATEST(quantity - :qty, 0), updated_at = now()
                    WHERE farm_id = :farm AND item_code = :item AND quality = 'normal' AND mutation = 'none'
                """), {"farm": farm_id, "item": item, "qty": qty})
        conn.execute(sa.text("""
            DELETE FROM game_transactions WHERE event_type = 'admin_adjust' AND description LIKE :p
        """), {"p": prefix + "%"})
