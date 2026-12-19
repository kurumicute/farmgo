"""group town: vote to pause a building

Revision ID: 0061
Revises: 0060
Create Date: 2026-12-19

Go 版新增（Python 版沒有對應的程式）：群組小鎮的建築可以投票暫停（使用者要求，預設 3 票）。
- town_buildings.paused_at：投票暫停的時間（NULL = 沒有暫停）。暫停的建築已經付過的運轉期照常運轉，
  到期後不續約、不扣維護費，也不會停工降級；恢復也要投票。
- town_votes：每人對每棟建築一票（action：pause 暫停／resume 恢復），票數到了就執行並清空這棟建築的票。
- town_logs.kind 加上 pause（暫停）、resume（恢復）。

降版：暫停中的建築改回一般狀態（不在運轉的會從降版時開始停工倒數）、刪除 pause／resume 動態與 town_votes。
"""

import sqlalchemy as sa
from alembic import op

revision = "0061"
down_revision = "0060"
branch_labels = None
depends_on = None

TS = sa.DateTime(timezone=True)
CODES = "code IN ('market', 'windmill', 'lab', 'shrine', 'seedlab')"
OLD_KINDS = ("built", "upgrade", "stall", "restart", "downgrade")


def _set_kinds(kinds: tuple[str, ...]) -> None:
    op.drop_constraint(op.f("ck_town_logs_kind_valid"), "town_logs", type_="check")
    op.create_check_constraint(op.f("ck_town_logs_kind_valid"), "town_logs",
                               "kind IN (" + ", ".join(f"'{k}'" for k in kinds) + ")")


def upgrade() -> None:
    op.add_column("town_buildings", sa.Column("paused_at", TS, nullable=True))
    _set_kinds(OLD_KINDS + ("pause", "resume"))
    op.create_table(
        "town_votes",
        sa.Column("group_id", sa.BigInteger(), sa.ForeignKey("groups.id", ondelete="CASCADE"), nullable=False),
        sa.Column("code", sa.String(20), nullable=False),
        sa.Column("player_id", sa.BigInteger(), sa.ForeignKey("players.id", ondelete="CASCADE"), nullable=False),
        sa.Column("action", sa.String(8), nullable=False),
        sa.Column("created_at", TS, nullable=False, server_default=sa.func.now()),
        sa.PrimaryKeyConstraint("group_id", "code", "player_id", name=op.f("pk_town_votes")),
        sa.CheckConstraint(CODES, name=op.f("ck_town_votes_code_valid")),
        sa.CheckConstraint("action IN ('pause', 'resume')", name=op.f("ck_town_votes_action_valid")),
    )


def downgrade() -> None:
    op.drop_table("town_votes")
    op.execute("DELETE FROM town_logs WHERE kind IN ('pause', 'resume')")
    _set_kinds(OLD_KINDS)
    # 暫停中、已經不在運轉的建築：從現在開始停工倒數（不會因為暫停期間直接降級）
    op.execute("UPDATE town_buildings SET stall_from = now() WHERE paused_at IS NOT NULL AND level > 0 "
               "AND (active_until IS NULL OR active_until <= now())")
    op.drop_column("town_buildings", "paused_at")
