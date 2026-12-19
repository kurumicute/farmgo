"""seed library: 20 expansion levels

Revision ID: 0060
Revises: 0059
Create Date: 2026-12-19

Go 版新增（Python 版沒有對應的程式）：種子庫擴充從 10 級增加到 20 級（使用者要求），
seed_labs.library_level 的 CHECK 0–10 改成 0–20。後 10 級的價格在程式預設值與管理網站「種子實驗室」設定。

降版：擴充超過 10 級的種子庫改回 10 級（已花的金幣不退；種子庫裡超出容量的種子保留，只是不能再放新的），CHECK 改回 0–10。
"""

from alembic import op

revision = "0060"
down_revision = "0059"
branch_labels = None
depends_on = None


def upgrade() -> None:
    op.drop_constraint(op.f("ck_seed_labs_library_level_range"), "seed_labs", type_="check")
    op.create_check_constraint(op.f("ck_seed_labs_library_level_range"), "seed_labs", "library_level BETWEEN 0 AND 20")


def downgrade() -> None:
    op.execute("UPDATE seed_labs SET library_level = 10 WHERE library_level > 10")
    op.drop_constraint(op.f("ck_seed_labs_library_level_range"), "seed_labs", type_="check")
    op.create_check_constraint(op.f("ck_seed_labs_library_level_range"), "seed_labs", "library_level BETWEEN 0 AND 10")
