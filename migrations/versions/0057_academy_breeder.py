"""academy breeder: fifth academy branch for the seed lab

Revision ID: 0057
Revises: 0056
Create Date: 2026-12-18

Go 版新增（Python 版沒有對應的程式）：農業學院第五條路線「🧬 植物育種家」，加強種子實驗室
（規則在 internal/game/academy；效果是育苗、雜交、突變研究的時間、費用、成功率與研究槽）。
- farms.academy_breed：植物育種家的等級（0～55，和其他四條路線相同）。
- ck_farms_academy_levels、ck_academy_research_branch_valid 加上 breed。

升級只新增欄位與放寬檢查，不改動現有資料（所有農場的植物育種家從 Lv.0 開始）。
降版會刪除 academy_breed 欄位與進行中的植物育種家研究（已扣的金幣與素材不會退回）。
"""

import sqlalchemy as sa
from alembic import op

revision = "0057"
down_revision = "0056"
branch_labels = None
depends_on = None

OLD_BRANCHES = ("plant", "ranch", "craft", "fish")
NEW_BRANCHES = OLD_BRANCHES + ("breed",)
MAX_LEVEL = 55


def _set_checks(branches: tuple[str, ...]) -> None:
    op.drop_constraint(op.f("ck_farms_academy_levels"), "farms", type_="check")
    op.create_check_constraint(
        op.f("ck_farms_academy_levels"), "farms",
        " AND ".join(f"academy_{b} BETWEEN 0 AND {MAX_LEVEL}" for b in branches))
    op.drop_constraint(op.f("ck_academy_research_branch_valid"), "academy_research", type_="check")
    op.create_check_constraint(
        op.f("ck_academy_research_branch_valid"), "academy_research",
        "branch IN (" + ", ".join(f"'{b}'" for b in branches) + ")")


def upgrade() -> None:
    op.add_column("farms", sa.Column("academy_breed", sa.SmallInteger(), nullable=False, server_default=sa.text("0")))
    _set_checks(NEW_BRANCHES)


def downgrade() -> None:
    op.execute("DELETE FROM academy_research WHERE branch = 'breed'")
    _set_checks(OLD_BRANCHES)
    op.drop_column("farms", "academy_breed")
