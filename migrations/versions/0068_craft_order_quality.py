"""craft order quality

Revision ID: 0068
Revises: 0067
Create Date: 2026-12-23

Go 版新增（Python 版沒有對應的程式，使用者要求）：各品質的作物都可以加工，成品的品質和原料相同。
- craft_orders.quality：這張訂單成品的品質（normal／good／rare／legendary）；舊訂單都是 normal。

升級只新增欄位，不改動現有資料。
降版會刪除欄位：還沒領取的高品質訂單會變成普通品質；背包裡已經領取的高品質加工品不會改變
（舊版程式的販售頁、背包只認得普通品質的加工品，降版前請先處理）。
"""

import sqlalchemy as sa
from alembic import op

revision = "0068"
down_revision = "0067"
branch_labels = None
depends_on = None


def upgrade() -> None:
    op.add_column(
        "craft_orders", sa.Column("quality", sa.String(length=16), nullable=False, server_default=sa.text("'normal'"))
    )
    op.create_check_constraint(
        op.f("ck_craft_orders_quality_valid"), "craft_orders", "quality IN ('normal', 'good', 'rare', 'legendary')"
    )


def downgrade() -> None:
    op.drop_constraint(op.f("ck_craft_orders_quality_valid"), "craft_orders", type_="check")
    op.drop_column("craft_orders", "quality")
