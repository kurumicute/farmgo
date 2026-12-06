"""group co-op orders

Revision ID: 0053
Revises: 0052
Create Date: 2026-12-06

Go 版新增（Python 版沒有對應的程式）：群組合作訂單（2026-12-06 使用者要求「NPC 訂單多一個能多人完成的訂單」）。
- group_orders：每個群組同時最多一張進行中的合作訂單（部分唯一索引 uq_group_orders_open）。
  items：需要的物品 [{"code", "qty", "delivered"}]，交貨時鎖這一列再累加 delivered；
  status：open（進行中）／done（交齊）／expired（逾時）；ended_at：交齊或逾時的時間（下一張的冷卻從這裡算）。
- group_order_contribs：每張訂單每位玩家一列，累計交出的數量與基準價值（value）、交貨時已領的金幣（paid）；
  交齊後各自領取完成獎勵（bonus、claimed_at；唯一鍵 order_id, player_id 防止重複領取）。
- 交易類型不變：交貨記成 sell（同 NPC 訂單），完成獎勵記成 quest_reward（同群組任務，不算「淨賺金幣」）。

降版會刪除這兩張表（已發的金幣與交易紀錄不變，還沒領的完成獎勵就領不到了）。
"""

import sqlalchemy as sa
from alembic import op

revision = "0053"
down_revision = "0052"
branch_labels = None
depends_on = None

TS = sa.DateTime(timezone=True)


def upgrade() -> None:
    op.create_table(
        "group_orders",
        sa.Column("id", sa.BigInteger(), primary_key=True, autoincrement=True),
        sa.Column("group_id", sa.BigInteger(), sa.ForeignKey("groups.id", ondelete="CASCADE"), nullable=False),
        sa.Column("client", sa.String(32), nullable=False),
        sa.Column("items", sa.JSON(), nullable=False),
        sa.Column("status", sa.String(16), nullable=False, server_default=sa.text("'open'")),
        sa.Column("created_at", TS, nullable=False, server_default=sa.func.now()),
        sa.Column("expires_at", TS, nullable=False),
        sa.Column("ended_at", TS, nullable=True),
        sa.CheckConstraint("status IN ('open', 'done', 'expired')", name=op.f("ck_group_orders_status_valid")),
    )
    op.create_index("ix_group_orders_group_created", "group_orders", ["group_id", "created_at"])
    op.create_index("uq_group_orders_open", "group_orders", ["group_id"], unique=True,
                    postgresql_where=sa.text("status = 'open'"))
    op.create_table(
        "group_order_contribs",
        sa.Column("order_id", sa.BigInteger(), sa.ForeignKey("group_orders.id", ondelete="CASCADE"), primary_key=True),
        sa.Column("player_id", sa.BigInteger(), sa.ForeignKey("players.id", ondelete="CASCADE"), primary_key=True),
        sa.Column("quantity", sa.Integer(), nullable=False, server_default=sa.text("0")),
        sa.Column("value", sa.Integer(), nullable=False, server_default=sa.text("0")),
        sa.Column("paid", sa.Integer(), nullable=False, server_default=sa.text("0")),
        sa.Column("bonus", sa.Integer(), nullable=True),
        sa.Column("claimed_at", TS, nullable=True),
        sa.Column("updated_at", TS, nullable=False, server_default=sa.func.now()),
        sa.CheckConstraint("quantity >= 0 AND value >= 0 AND paid >= 0", name=op.f("ck_group_order_contribs_non_negative")),
    )
    op.create_index("ix_group_order_contribs_player", "group_order_contribs", ["player_id"])


def downgrade() -> None:
    op.drop_table("group_order_contribs")
    op.drop_table("group_orders")
