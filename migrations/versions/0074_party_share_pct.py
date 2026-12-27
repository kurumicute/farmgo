"""party captain picks the crew share

Revision ID: 0074
Revises: 0073
Create Date: 2026-12-27

Go 版新增（Python 版沒有對應的程式，使用者要求）：組隊出航的船長可以自己選收船員 1% 或 10%。

- fishing_parties.share_pct：這一趟船員的魚錢幾 % 給船長，預設 10（之前的隊伍都是 10%）。
  升版後、重啟前還在執行的舊程式沒有寫這一欄，會用預設值，結算照舊。

降版：刪除這一欄；還沒結算、船長選 1% 的隊伍會照原本的 10% 分（已經結算的金額不變）。
"""

import sqlalchemy as sa
from alembic import op

revision = "0074"
down_revision = "0073"
branch_labels = None
depends_on = None


def upgrade() -> None:
    op.add_column("fishing_parties", sa.Column("share_pct", sa.SmallInteger(), nullable=False, server_default=sa.text("10")))
    op.create_check_constraint(op.f("ck_fishing_parties_share_pct_valid"), "fishing_parties", "share_pct BETWEEN 0 AND 100")


def downgrade() -> None:
    op.drop_constraint(op.f("ck_fishing_parties_share_pct_valid"), "fishing_parties", type_="check")
    op.drop_column("fishing_parties", "share_pct")
