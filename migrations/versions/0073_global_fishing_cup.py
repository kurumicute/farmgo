"""weekend fishing cup across all servers

Revision ID: 0073
Revises: 0072
Create Date: 2026-12-27

Go 版新增（Python 版沒有對應的程式，使用者要求）：週末釣魚大賽從 2027-01-02 那一場起，全伺服器一起比。

- fishing_cup_entries.group_id、fishing_cups.group_id 可以是 NULL（= 全伺服器的比賽）；以前各伺服器的比賽照舊有值。
- 唯一鍵改成 NULLS NOT DISTINCT（PostgreSQL 15 起）：全伺服器的比賽每座農場一列成績、每週只結算一次。
  欄位和原本的主鍵、唯一鍵相同，升版後、重啟前還在執行的舊程式照常寫得進去。

降版：刪除全伺服器比賽的成績與結算結果（獎品已經寫進交易紀錄，不影響金幣與道具），再改回原本的主鍵與唯一鍵。
"""

import sqlalchemy as sa
from alembic import op

revision = "0073"
down_revision = "0072"
branch_labels = None
depends_on = None


def upgrade() -> None:
    op.drop_constraint(op.f("pk_fishing_cup_entries"), "fishing_cup_entries", type_="primary")
    op.alter_column("fishing_cup_entries", "group_id", existing_type=sa.BigInteger(), nullable=True)
    op.execute("ALTER TABLE fishing_cup_entries ADD CONSTRAINT uq_fishing_cup_entries_farm "
               "UNIQUE NULLS NOT DISTINCT (week_start, group_id, farm_id)")
    op.drop_constraint(op.f("uq_fishing_cups_group_week"), "fishing_cups", type_="unique")
    op.alter_column("fishing_cups", "group_id", existing_type=sa.BigInteger(), nullable=True)
    op.execute("ALTER TABLE fishing_cups ADD CONSTRAINT uq_fishing_cups_group_week "
               "UNIQUE NULLS NOT DISTINCT (group_id, week_start)")


def downgrade() -> None:
    op.execute("DELETE FROM fishing_cups WHERE group_id IS NULL")
    op.drop_constraint(op.f("uq_fishing_cups_group_week"), "fishing_cups", type_="unique")
    op.alter_column("fishing_cups", "group_id", existing_type=sa.BigInteger(), nullable=False)
    op.create_unique_constraint(op.f("uq_fishing_cups_group_week"), "fishing_cups", ["group_id", "week_start"])
    op.execute("DELETE FROM fishing_cup_entries WHERE group_id IS NULL")
    op.drop_constraint(op.f("uq_fishing_cup_entries_farm"), "fishing_cup_entries", type_="unique")
    op.alter_column("fishing_cup_entries", "group_id", existing_type=sa.BigInteger(), nullable=False)
    op.create_primary_key(op.f("pk_fishing_cup_entries"), "fishing_cup_entries", ["week_start", "group_id", "farm_id"])
