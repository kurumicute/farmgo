"""community stew pot

Revision ID: 0066
Revises: 0065
Create Date: 2026-12-22

Go 版新增（使用者要求，設計見「大鍋菜_流程圖.md」）：同群組的人一起湊 4 格食材煮一鍋，出過力的人各得 1 碗增益。
- group_pots：每個群組同時最多一鍋在煮（部分唯一索引 uq_group_pots_cooking）。
  dish：菜色（garden／forest／stew／seafood）；chef_player_id：第一個放食材的人；players：開鍋時的活躍人數（決定每人可以放幾格）；
  slot_target：每一格的目標份量；veg／wild／staple／sea：四格目前的份量；done_at：煮好的時間（一天最多一鍋從這裡算）。
- group_pot_contribs：每鍋每位玩家一列，四格各放了多少份量、煮好後加湯補的份量（soup）、有沒有得到一碗（bowl）、吃掉的時間（eaten_at）。
- 吃了之後的增益放在現有的 farm_effects（effect_code = pot_*），放進去的魚用現有的 farm_fish.donated_at，交易類型沿用 use_item。

降版會刪除這兩張表（已經吃的增益照常到期，還沒吃的碗就吃不到了）。
"""

import sqlalchemy as sa
from alembic import op

revision = "0066"
down_revision = "0065"
branch_labels = None
depends_on = None

TS = sa.DateTime(timezone=True)


def _amount(name: str) -> sa.Column:
    return sa.Column(name, sa.Integer(), nullable=False, server_default=sa.text("0"))


def upgrade() -> None:
    op.create_table(
        "group_pots",
        sa.Column("id", sa.BigInteger(), primary_key=True, autoincrement=True),
        sa.Column("group_id", sa.BigInteger(), sa.ForeignKey("groups.id", ondelete="CASCADE"), nullable=False),
        sa.Column("dish", sa.String(16), nullable=False),
        sa.Column("chef_player_id", sa.BigInteger(), sa.ForeignKey("players.id", ondelete="SET NULL"), nullable=True),
        sa.Column("status", sa.String(16), nullable=False, server_default=sa.text("'cooking'")),
        sa.Column("players", sa.Integer(), nullable=False),
        sa.Column("slot_target", sa.Integer(), nullable=False),
        _amount("veg"),
        _amount("wild"),
        _amount("staple"),
        _amount("sea"),
        sa.Column("created_at", TS, nullable=False, server_default=sa.func.now()),
        sa.Column("done_at", TS, nullable=True),
        sa.CheckConstraint("status IN ('cooking', 'done')", name=op.f("ck_group_pots_status_valid")),
        sa.CheckConstraint("(status = 'done') = (done_at IS NOT NULL)", name=op.f("ck_group_pots_done_at")),
        sa.CheckConstraint("dish IN ('garden', 'forest', 'stew', 'seafood')", name=op.f("ck_group_pots_dish_valid")),
        sa.CheckConstraint(
            "slot_target > 0 AND veg BETWEEN 0 AND slot_target AND wild BETWEEN 0 AND slot_target "
            "AND staple BETWEEN 0 AND slot_target AND sea BETWEEN 0 AND slot_target",
            name=op.f("ck_group_pots_amounts"),
        ),
    )
    op.create_index("uq_group_pots_cooking", "group_pots", ["group_id"], unique=True,
                    postgresql_where=sa.text("status = 'cooking'"))
    op.create_index("ix_group_pots_group_done", "group_pots", ["group_id", "done_at"])
    op.create_table(
        "group_pot_contribs",
        sa.Column("pot_id", sa.BigInteger(), sa.ForeignKey("group_pots.id", ondelete="CASCADE"), primary_key=True),
        sa.Column("player_id", sa.BigInteger(), sa.ForeignKey("players.id", ondelete="CASCADE"), primary_key=True),
        _amount("veg"),
        _amount("wild"),
        _amount("staple"),
        _amount("sea"),
        _amount("soup"),
        sa.Column("bowl", sa.Boolean(), nullable=False, server_default=sa.text("false")),
        sa.Column("eaten_at", TS, nullable=True),
        sa.Column("updated_at", TS, nullable=False, server_default=sa.func.now()),
        sa.CheckConstraint("veg >= 0 AND wild >= 0 AND staple >= 0 AND sea >= 0 AND soup >= 0",
                           name=op.f("ck_group_pot_contribs_non_negative")),
        sa.CheckConstraint("eaten_at IS NULL OR bowl", name=op.f("ck_group_pot_contribs_eaten_has_bowl")),
    )
    op.create_index("ix_group_pot_contribs_player", "group_pot_contribs", ["player_id", "eaten_at"])


def downgrade() -> None:
    op.drop_table("group_pot_contribs")
    op.drop_table("group_pots")
