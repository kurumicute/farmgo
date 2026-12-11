"""academy and caravan: academy levels, research slot, craft lines, caravans

Revision ID: 0056
Revises: 0055
Create Date: 2026-12-11

Go 版新增（Python 版沒有對應的程式）：農業學院與商隊貿易
（設計見專案根目錄「金幣回收第三波_新玩法四項_流程圖.md」第 1、3 節）。
- farms.academy_plant／academy_ranch／academy_craft／academy_fish：四條路線的等級（0～55；30 級＋之後的傳承星）。
  放在 farms（比照 greenhouse_level、fish_basket_level）：收成、加工、釣魚本來就會讀農場，不用多查一張表。
- farms.wagon_level：馬車等級 0～10；farms.caravan_slots：商隊位 1～2。
- academy_research：研究位，每座農場最多 1 列（同時只能研究 1 項），領取時刪除。
- craft_orders.line：加工設施的生產線 1／2（加工 Lv.30「雙生產線」；舊訂單都是第 1 條）。
- farm_caravans：商隊。每一趟一列，claimed_at 為 NULL = 在路上或回來等待領取；
  cargo_value、guard_level 在出發時鎖定；result 是出發時就擲好的結果（領取前不對外公布），避免倉庫放不下時重複領取來重抽。
- 交易類型新增 academy_research、caravan_depart、caravan_upgrade、caravan_reward（都不算「淨賺金幣」）。

升級只新增欄位與資料表，不改動現有資料。
降版會刪除上面兩張表與六個欄位（學院等級、馬車等級、進行中的研究與商隊會消失，已扣的金幣與貨物不會退回），
並把四種交易改記成 admin_adjust（保留金額與說明，金幣與排行統計不變）。
"""

import sqlalchemy as sa
from alembic import op

revision = "0056"
down_revision = "0055"
branch_labels = None
depends_on = None

TS = sa.DateTime(timezone=True)

# 0055 之後的交易類型
EVENTS_0055 = (
    "create_farm", "buy_seed", "plant", "harvest", "sell", "upgrade",
    "buy_item", "use_item", "water", "clear", "steal", "stolen", "bind_group",
    "steal_blocked", "defended", "defense_place",
    "build", "buy_animal", "feed_animal", "collect_animal", "craft_start", "craft_collect",
    "quest_reward", "competition_reward", "admin_adjust", "ranking_reward", "transfer_group",
    "gamble", "explore", "build_machine", "exchange", "make_seed",
    "fishing_buy", "fish_sell", "release_animal", "boss_donate", "boss_reward",
    "rename_farm", "checkin_reward", "achievement_reward",
    "ruins_donate", "ruins_guardian", "rumor_treasure",
    "seed_lab", "seed_share",
    "aid_gift", "aid_water",
    "reputation_donate", "auction_bid", "auction_refund", "auction_win",
    "fair_entry", "fair_reward",
    "town_donate",
    "visit_like",
    "race_buy", "race_train", "race_gear", "race_feed", "race_entry", "race_entry_refund",
    "race_bet", "race_payout",
)
NEW_EVENTS = ("academy_research", "caravan_depart", "caravan_upgrade", "caravan_reward")

BRANCHES = ("plant", "ranch", "craft", "fish")
MAX_LEVEL = 55


def _set_events(events: tuple[str, ...]) -> None:
    op.drop_constraint(op.f("ck_game_transactions_event_type_valid"), "game_transactions", type_="check")
    op.create_check_constraint(
        op.f("ck_game_transactions_event_type_valid"), "game_transactions",
        "event_type IN (" + ", ".join(f"'{v}'" for v in events) + ")",
    )


def upgrade() -> None:
    _set_events(EVENTS_0055 + NEW_EVENTS)

    for branch in BRANCHES:
        op.add_column("farms", sa.Column(f"academy_{branch}", sa.SmallInteger(), nullable=False, server_default=sa.text("0")))
    op.add_column("farms", sa.Column("wagon_level", sa.SmallInteger(), nullable=False, server_default=sa.text("0")))
    op.add_column("farms", sa.Column("caravan_slots", sa.SmallInteger(), nullable=False, server_default=sa.text("1")))
    op.create_check_constraint(
        op.f("ck_farms_academy_levels"), "farms",
        " AND ".join(f"academy_{b} BETWEEN 0 AND {MAX_LEVEL}" for b in BRANCHES))
    op.create_check_constraint(
        op.f("ck_farms_caravan_range"), "farms", "wagon_level BETWEEN 0 AND 10 AND caravan_slots BETWEEN 1 AND 2")

    op.create_table(
        "academy_research",
        sa.Column("farm_id", sa.BigInteger(), sa.ForeignKey("farms.id", ondelete="CASCADE"), primary_key=True),
        sa.Column("branch", sa.String(16), nullable=False),
        sa.Column("target_level", sa.SmallInteger(), nullable=False),
        sa.Column("price", sa.BigInteger(), nullable=False),
        sa.Column("started_at", TS, nullable=False),
        sa.Column("ready_at", TS, nullable=False),
        sa.CheckConstraint("branch IN (" + ", ".join(f"'{b}'" for b in BRANCHES) + ")",
                           name=op.f("ck_academy_research_branch_valid")),
        sa.CheckConstraint(f"target_level BETWEEN 1 AND {MAX_LEVEL} AND price >= 0", name=op.f("ck_academy_research_range")),
    )

    op.add_column("craft_orders", sa.Column("line", sa.SmallInteger(), nullable=False, server_default=sa.text("1")))
    op.create_check_constraint(op.f("ck_craft_orders_line_valid"), "craft_orders", "line IN (1, 2)")

    op.create_table(
        "farm_caravans",
        sa.Column("id", sa.BigInteger(), primary_key=True, autoincrement=True),
        sa.Column("farm_id", sa.BigInteger(), sa.ForeignKey("farms.id", ondelete="CASCADE"), nullable=False),
        sa.Column("slot", sa.SmallInteger(), nullable=False),
        sa.Column("route", sa.String(16), nullable=False),
        sa.Column("cargo", sa.JSON(), nullable=False),
        sa.Column("cargo_value", sa.BigInteger(), nullable=False),
        sa.Column("guard_level", sa.SmallInteger(), nullable=False),
        sa.Column("cost", sa.BigInteger(), nullable=False),
        sa.Column("depart_at", TS, nullable=False),
        sa.Column("return_at", TS, nullable=False),
        sa.Column("claimed_at", TS, nullable=True),
        sa.Column("result", sa.JSON(), nullable=True),
        sa.CheckConstraint("route IN ('oasis', 'snow', 'port')", name=op.f("ck_farm_caravans_route_valid")),
        sa.CheckConstraint("slot IN (1, 2) AND guard_level BETWEEN 0 AND 3", name=op.f("ck_farm_caravans_range")),
        sa.CheckConstraint("cargo_value >= 0 AND cost >= 0 AND depart_at < return_at", name=op.f("ck_farm_caravans_values")),
    )
    # 一個商隊位同時只有一趟還沒領取的商隊（並行出發時第二筆在這裡失敗並回滾）
    op.create_index("uq_farm_caravans_open_slot", "farm_caravans", ["farm_id", "slot"], unique=True,
                    postgresql_where=sa.text("claimed_at IS NULL"))
    op.create_index("ix_farm_caravans_farm", "farm_caravans", ["farm_id", "depart_at"])


def downgrade() -> None:
    op.drop_table("farm_caravans")
    op.drop_constraint(op.f("ck_craft_orders_line_valid"), "craft_orders", type_="check")
    op.drop_column("craft_orders", "line")
    op.drop_table("academy_research")
    op.drop_constraint(op.f("ck_farms_caravan_range"), "farms", type_="check")
    op.drop_constraint(op.f("ck_farms_academy_levels"), "farms", type_="check")
    op.drop_column("farms", "caravan_slots")
    op.drop_column("farms", "wagon_level")
    for branch in BRANCHES:
        op.drop_column("farms", f"academy_{branch}")
    op.execute("UPDATE game_transactions SET event_type = 'admin_adjust' WHERE event_type IN ("
               + ", ".join(f"'{v}'" for v in NEW_EVENTS) + ")")
    _set_events(EVENTS_0055)
