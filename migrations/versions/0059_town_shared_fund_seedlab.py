"""group town: shared upkeep fund and the seed lab building

Revision ID: 0059
Revises: 0058
Create Date: 2026-12-19

Go 版新增（Python 版沒有對應的程式）：群組小鎮的維護基金改成所有建築共用，並新增第五棟建築「種子實驗室」。
- town_funds：每個群組一列，所有建築共用的維護基金（原本每棟建築各自的 town_buildings.upkeep_fund）。
  升級時把各建築的基金加總搬進來，town_buildings.upkeep_fund 歸零（欄位保留、不再使用）。
- town_autopay：每週自動捐款改成每座農場一筆（code = 'fund'，捐進共用基金）；原本各建築的上限加總成一筆。
- town_donations：捐進共用基金的捐款記成 code = 'fund'（以前捐給各建築的紀錄不變）。
- 五張表的 code CHECK 加上 seedlab（town_donations、town_autopay 另外加上 fund）。

降版：刪除種子實驗室的建築、捐款、收益、動態與自動捐款；共用基金搬回該群組第一棟蓋好的建築（依代碼；沒有蓋好的建築時捨棄），
捐進共用基金的紀錄與自動捐款改記成 market（自動捐款同一座農場只保留一筆）；刪除 town_funds。捐出的金幣不會退回。
"""

import sqlalchemy as sa
from alembic import op

revision = "0059"
down_revision = "0058"
branch_labels = None
depends_on = None

TS = sa.DateTime(timezone=True)

OLD_CODES = ("market", "windmill", "lab", "shrine")
NEW_CODES = OLD_CODES + ("seedlab",)
BUILDING_TABLES = ("town_buildings", "town_gains", "town_logs")
FUND_TABLES = ("town_donations", "town_autopay")  # 可以記 fund（共用基金）的表


def _set_codes(table: str, codes: tuple[str, ...]) -> None:
    op.drop_constraint(op.f(f"ck_{table}_code_valid"), table, type_="check")
    op.create_check_constraint(op.f(f"ck_{table}_code_valid"), table,
                               "code IN (" + ", ".join(f"'{c}'" for c in codes) + ")")


def upgrade() -> None:
    for table in BUILDING_TABLES:
        _set_codes(table, NEW_CODES)
    for table in FUND_TABLES:
        _set_codes(table, NEW_CODES + ("fund",))

    op.create_table(
        "town_funds",
        sa.Column("group_id", sa.BigInteger(), sa.ForeignKey("groups.id", ondelete="CASCADE"), primary_key=True),
        sa.Column("fund", sa.BigInteger(), nullable=False, server_default=sa.text("0")),
        sa.Column("updated_at", TS, nullable=False, server_default=sa.func.now()),
        sa.CheckConstraint("fund >= 0", name=op.f("ck_town_funds_fund_non_negative")),
    )
    op.execute("INSERT INTO town_funds (group_id, fund) SELECT group_id, sum(upkeep_fund) FROM town_buildings "
               "GROUP BY group_id HAVING sum(upkeep_fund) > 0")
    op.execute("UPDATE town_buildings SET upkeep_fund = 0 WHERE upkeep_fund <> 0")

    # 自動捐款：每座農場合併成一筆（各建築上限加總）
    op.execute("""INSERT INTO town_autopay (farm_id, code, group_id, weekly_max, created_at)
        SELECT farm_id, 'fund', (array_agg(group_id ORDER BY created_at DESC))[1], sum(weekly_max), min(created_at)
        FROM town_autopay WHERE code <> 'fund' GROUP BY farm_id""")
    op.execute("DELETE FROM town_autopay WHERE code <> 'fund'")


def downgrade() -> None:
    for table in ("town_buildings", "town_gains", "town_logs", "town_donations", "town_autopay"):
        op.execute(f"DELETE FROM {table} WHERE code = 'seedlab'")
    op.execute("""UPDATE town_buildings b SET upkeep_fund = b.upkeep_fund + f.fund FROM town_funds f
        WHERE f.group_id = b.group_id AND b.code = (SELECT min(code) FROM town_buildings x
            WHERE x.group_id = b.group_id AND x.level > 0)""")
    op.drop_table("town_funds")
    op.execute("UPDATE town_donations SET code = 'market' WHERE code = 'fund'")
    op.execute("UPDATE town_autopay SET code = 'market' WHERE code = 'fund'")
    for table in BUILDING_TABLES + FUND_TABLES:
        _set_codes(table, OLD_CODES)
