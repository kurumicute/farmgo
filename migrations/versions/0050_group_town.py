"""group town: buildings funded by the group's players

Revision ID: 0050
Revises: 0049
Create Date: 2026-11-29

Go 版新增（Python 版沒有對應的程式），群組小鎮（設計見 Go 專案「群組小鎮_流程圖.md」）。
同一個主群組（farms.home_group_id）的玩家捐金幣蓋小鎮建築（市集、風車，之後還有研究所、豐收祭壇），
建好後整個群組有加成；建築靠維護基金每次扣一週維持運轉。捐出的金幣直接消失。
- town_buildings：每個群組每棟建築一列。level 0–10；active_until 之後停工；stall_from 是降級倒數的起點；
  upkeep_fund 維護基金；upgrade_progress／upgrade_target／target_until 升級募集（目標鎖定到 target_until）；
  base_sales／base_week 這週的基準銷售額（每週一結算）。
- town_donations：每一筆捐款（kind：upgrade 升級／upkeep 維護基金；auto：每週自動捐款）。
- town_autopay：玩家設定的每週自動捐款上限（每座農場每棟建築一列）。
- town_gains：建築帶來的收益（市集多賺的金幣 gold、風車省下的生長秒數 seconds），每個玩家每週一列（week 是台灣時間的週一）。
- farm_town_points：建設點（累計捐款、繁榮榜加碼、已兌換）。
- town_prosperity_weeks：每週的小鎮繁榮榜結果（依當週捐款總額排名）。
- town_logs：建築的動態（built 蓋好、upgrade 升級、stall 停工、restart 恢復運轉、downgrade 降級），日報與小鎮頁使用。
- 交易類型新增 town_donate（捐給小鎮；建設點兌換道具沿用 exchange）。

降版會刪除上面七張表（建築、基金、募集進度、建設點全部消失，捐出的金幣不會退回），
並把 town_donate 交易改記成 admin_adjust（保留金額與說明，金幣與排行統計不變）。
"""

import sqlalchemy as sa
from alembic import op

revision = "0050"
down_revision = "0049"
branch_labels = None
depends_on = None

TS = sa.DateTime(timezone=True)

# 0048 之後的交易類型（0049 沒有改動交易類型）
EVENTS_0049 = (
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
)
NEW_EVENTS = ("town_donate",)
CODES = "code IN ('market', 'windmill', 'lab', 'shrine')"


def _set_events(events: tuple[str, ...]) -> None:
    op.drop_constraint(op.f("ck_game_transactions_event_type_valid"), "game_transactions", type_="check")
    op.create_check_constraint(
        op.f("ck_game_transactions_event_type_valid"), "game_transactions",
        "event_type IN (" + ", ".join(f"'{v}'" for v in events) + ")",
    )


def _group_fk() -> sa.Column:
    return sa.Column("group_id", sa.BigInteger(), sa.ForeignKey("groups.id", ondelete="CASCADE"), nullable=False)


def _farm_fk() -> sa.Column:
    return sa.Column("farm_id", sa.BigInteger(), sa.ForeignKey("farms.id", ondelete="CASCADE"), nullable=False)


def upgrade() -> None:
    _set_events(EVENTS_0049 + NEW_EVENTS)

    op.create_table(
        "town_buildings",
        _group_fk(),
        sa.Column("code", sa.String(20), nullable=False),
        sa.Column("level", sa.SmallInteger(), nullable=False, server_default=sa.text("0")),
        sa.Column("active_until", TS, nullable=True),
        sa.Column("stall_from", TS, nullable=True),
        sa.Column("upkeep_fund", sa.BigInteger(), nullable=False, server_default=sa.text("0")),
        sa.Column("upgrade_progress", sa.BigInteger(), nullable=False, server_default=sa.text("0")),
        sa.Column("upgrade_target", sa.BigInteger(), nullable=True),
        sa.Column("target_until", TS, nullable=True),
        sa.Column("base_sales", sa.BigInteger(), nullable=False, server_default=sa.text("0")),
        sa.Column("base_week", sa.Date(), nullable=True),
        sa.Column("updated_at", TS, nullable=False, server_default=sa.func.now()),
        sa.PrimaryKeyConstraint("group_id", "code", name=op.f("pk_town_buildings")),
        sa.CheckConstraint(CODES, name=op.f("ck_town_buildings_code_valid")),
        sa.CheckConstraint("level BETWEEN 0 AND 10", name=op.f("ck_town_buildings_level_range")),
        sa.CheckConstraint("upkeep_fund >= 0 AND upgrade_progress >= 0 AND base_sales >= 0",
                           name=op.f("ck_town_buildings_values_non_negative")),
        sa.CheckConstraint("upgrade_target IS NULL OR upgrade_target > 0", name=op.f("ck_town_buildings_target_positive")),
    )
    op.create_index("ix_town_buildings_active_until", "town_buildings", ["active_until"],
                    postgresql_where=sa.text("level > 0"))

    op.create_table(
        "town_donations",
        sa.Column("id", sa.BigInteger(), primary_key=True, autoincrement=True),
        _group_fk(),
        sa.Column("code", sa.String(20), nullable=False),
        _farm_fk(),
        sa.Column("kind", sa.String(10), nullable=False),
        sa.Column("amount", sa.BigInteger(), nullable=False),
        sa.Column("auto", sa.Boolean(), nullable=False, server_default=sa.text("false")),
        sa.Column("created_at", TS, nullable=False, server_default=sa.func.now()),
        sa.CheckConstraint(CODES, name=op.f("ck_town_donations_code_valid")),
        sa.CheckConstraint("kind IN ('upgrade', 'upkeep')", name=op.f("ck_town_donations_kind_valid")),
        sa.CheckConstraint("amount > 0", name=op.f("ck_town_donations_amount_positive")),
    )
    op.create_index("ix_town_donations_group_created", "town_donations", ["group_id", "created_at"])
    op.create_index("ix_town_donations_created", "town_donations", ["created_at"])
    op.create_index("ix_town_donations_farm_created", "town_donations", ["farm_id", "created_at"])

    op.create_table(
        "town_autopay",
        _farm_fk(),
        sa.Column("code", sa.String(20), nullable=False),
        _group_fk(),
        sa.Column("weekly_max", sa.BigInteger(), nullable=False),
        sa.Column("created_at", TS, nullable=False, server_default=sa.func.now()),
        sa.PrimaryKeyConstraint("farm_id", "code", name=op.f("pk_town_autopay")),
        sa.CheckConstraint(CODES, name=op.f("ck_town_autopay_code_valid")),
        sa.CheckConstraint("weekly_max > 0", name=op.f("ck_town_autopay_weekly_max_positive")),
    )
    op.create_index("ix_town_autopay_group_code", "town_autopay", ["group_id", "code"])

    op.create_table(
        "town_gains",
        _group_fk(),
        sa.Column("code", sa.String(20), nullable=False),
        _farm_fk(),
        sa.Column("week", sa.Date(), nullable=False),
        sa.Column("gold", sa.BigInteger(), nullable=False, server_default=sa.text("0")),
        sa.Column("seconds", sa.BigInteger(), nullable=False, server_default=sa.text("0")),
        sa.PrimaryKeyConstraint("group_id", "code", "farm_id", "week", name=op.f("pk_town_gains")),
        sa.CheckConstraint(CODES, name=op.f("ck_town_gains_code_valid")),
    )

    op.create_table(
        "farm_town_points",
        sa.Column("farm_id", sa.BigInteger(), sa.ForeignKey("farms.id", ondelete="CASCADE"), primary_key=True),
        sa.Column("donated_total", sa.BigInteger(), nullable=False, server_default=sa.text("0")),
        sa.Column("bonus_points", sa.BigInteger(), nullable=False, server_default=sa.text("0")),
        sa.Column("spent_points", sa.BigInteger(), nullable=False, server_default=sa.text("0")),
        sa.CheckConstraint("donated_total >= 0 AND bonus_points >= 0 AND spent_points >= 0",
                           name=op.f("ck_farm_town_points_non_negative")),
    )

    op.create_table(
        "town_prosperity_weeks",
        sa.Column("week", sa.Date(), nullable=False),
        _group_fk(),
        sa.Column("donated", sa.BigInteger(), nullable=False),
        sa.Column("rank", sa.SmallInteger(), nullable=False),
        sa.PrimaryKeyConstraint("week", "group_id", name=op.f("pk_town_prosperity_weeks")),
        sa.CheckConstraint("donated > 0 AND rank >= 1", name=op.f("ck_town_prosperity_weeks_values_positive")),
    )

    op.create_table(
        "town_logs",
        sa.Column("id", sa.BigInteger(), primary_key=True, autoincrement=True),
        _group_fk(),
        sa.Column("code", sa.String(20), nullable=False),
        sa.Column("kind", sa.String(10), nullable=False),
        sa.Column("level", sa.SmallInteger(), nullable=False),
        sa.Column("created_at", TS, nullable=False, server_default=sa.func.now()),
        sa.CheckConstraint(CODES, name=op.f("ck_town_logs_code_valid")),
        sa.CheckConstraint("kind IN ('built', 'upgrade', 'stall', 'restart', 'downgrade')", name=op.f("ck_town_logs_kind_valid")),
    )
    op.create_index("ix_town_logs_group_created", "town_logs", ["group_id", "created_at"])


def downgrade() -> None:
    op.drop_table("town_logs")
    op.drop_table("town_prosperity_weeks")
    op.drop_table("farm_town_points")
    op.drop_table("town_gains")
    op.drop_table("town_autopay")
    op.drop_table("town_donations")
    op.drop_table("town_buildings")
    op.execute("UPDATE game_transactions SET event_type = 'admin_adjust' WHERE event_type IN ("
               + ", ".join(f"'{v}'" for v in NEW_EVENTS) + ")")
    _set_events(EVENTS_0049)
