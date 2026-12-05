"""reminders, farm visits with likes, weekend fishing cup

Revision ID: 0052
Revises: 0051
Create Date: 2026-12-04

Go 版新增（Python 版沒有對應的程式），設計見 Go 專案「上線動機五項_流程圖.md」#1、#5、#7。
- farm_reminders（#1 提醒私訊）：每座農場一列，玩家在面板自己開啟。Bot 每分鐘只取 enabled 且 next_check_at 已到的農場
  （部分索引 ix_farm_reminders_due），整批查詢狀態後合併成一則私訊。
  kinds：勾選的提醒項目（逗號分隔）；quiet_start／quiet_end：安靜時段（台灣時間的小時，NULL = 不設）；
  sent：已提醒過的事件 {項目: 事件鍵}；dm_day／dm_count：每人每天的私訊上限；fail_count：連續送信失敗次數；
  disabled_reason：自動關閉的原因（dm_closed = 對方關閉私訊）。
- farm_likes（#5 按讚）：同一位玩家每天對同一座農場只能按一次（唯一鍵 from_farm_id, like_day, to_farm_id，
  也用來算「今天按了幾次」）。明細只保留 35 天（程式定期刪除），累計人氣在 farm_popularity。
- farm_popularity（#5）：累計人氣、還沒看到的讚數、是否開放參觀。按讚時只鎖自己的農場，這張表用原子性 +1 更新。
- fishing_cup_entries（#7 週末釣魚大賽）：每週（week_start = 週六，台灣日期）每個伺服器每人一列，只記最重的一條指定魚。
- fishing_cups（#7）：每週每個伺服器的結算結果（唯一鍵 group_id, week_start：同一週只結算一次，可以中斷後重跑）。
- 交易類型新增 visit_like（按讚的人得到的金幣；釣魚大賽獎金沿用 competition_reward）。

降版會刪除上面五張表，並把 visit_like 交易改記成 admin_adjust（保留金額與說明，金幣與排行統計不變）。
"""

import sqlalchemy as sa
from alembic import op

revision = "0052"
down_revision = "0051"
branch_labels = None
depends_on = None

TS = sa.DateTime(timezone=True)

# 0050 之後的交易類型（0051 沒有改動交易類型）
EVENTS_0051 = (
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
)
NEW_EVENTS = ("visit_like",)


def _set_events(events: tuple[str, ...]) -> None:
    op.drop_constraint(op.f("ck_game_transactions_event_type_valid"), "game_transactions", type_="check")
    op.create_check_constraint(
        op.f("ck_game_transactions_event_type_valid"), "game_transactions",
        "event_type IN (" + ", ".join(f"'{v}'" for v in events) + ")",
    )


def upgrade() -> None:
    _set_events(EVENTS_0051 + NEW_EVENTS)

    # ---------- #1 提醒私訊 ----------
    op.create_table(
        "farm_reminders",
        sa.Column("farm_id", sa.BigInteger(), sa.ForeignKey("farms.id", ondelete="CASCADE"), primary_key=True),
        sa.Column("discord_user_id", sa.String(32), nullable=False),
        sa.Column("guild_id", sa.String(32), nullable=True),
        sa.Column("channel_id", sa.String(32), nullable=True),
        sa.Column("dm_channel_id", sa.String(32), nullable=True),
        sa.Column("lang", sa.String(8), nullable=False, server_default=sa.text("'zh-TW'")),
        sa.Column("kinds", sa.String(200), nullable=False, server_default=sa.text("''")),
        sa.Column("quiet_start", sa.SmallInteger(), nullable=True),
        sa.Column("quiet_end", sa.SmallInteger(), nullable=True),
        sa.Column("enabled", sa.Boolean(), nullable=False, server_default=sa.text("true")),
        sa.Column("paused_until", TS, nullable=True),
        sa.Column("next_check_at", TS, nullable=False, server_default=sa.func.now()),
        sa.Column("last_dm_at", TS, nullable=True),
        sa.Column("dm_day", sa.Date(), nullable=True),
        sa.Column("dm_count", sa.Integer(), nullable=False, server_default=sa.text("0")),
        sa.Column("sent", sa.JSON(), nullable=False, server_default=sa.text("'{}'")),
        sa.Column("fail_count", sa.Integer(), nullable=False, server_default=sa.text("0")),
        sa.Column("disabled_reason", sa.String(20), nullable=True),
        sa.Column("created_at", TS, nullable=False, server_default=sa.func.now()),
        sa.Column("updated_at", TS, nullable=False, server_default=sa.func.now()),
        sa.CheckConstraint("quiet_start IS NULL OR (quiet_start BETWEEN 0 AND 23)", name=op.f("ck_farm_reminders_quiet_start_valid")),
        sa.CheckConstraint("quiet_end IS NULL OR (quiet_end BETWEEN 0 AND 23)", name=op.f("ck_farm_reminders_quiet_end_valid")),
        sa.CheckConstraint("dm_count >= 0 AND fail_count >= 0", name=op.f("ck_farm_reminders_counts_non_negative")),
    )
    op.create_index("ix_farm_reminders_due", "farm_reminders", ["next_check_at"],
                    postgresql_where=sa.text("enabled"))

    # ---------- #5 參觀農場＋按讚 ----------
    op.create_table(
        "farm_likes",
        sa.Column("id", sa.BigInteger(), primary_key=True, autoincrement=True),
        sa.Column("from_farm_id", sa.BigInteger(), sa.ForeignKey("farms.id", ondelete="CASCADE"), nullable=False),
        sa.Column("to_farm_id", sa.BigInteger(), sa.ForeignKey("farms.id", ondelete="CASCADE"), nullable=False),
        sa.Column("group_id", sa.BigInteger(), sa.ForeignKey("groups.id", ondelete="CASCADE"), nullable=False),
        sa.Column("kind", sa.String(10), nullable=False),
        sa.Column("like_day", sa.Date(), nullable=False),
        sa.Column("created_at", TS, nullable=False, server_default=sa.func.now()),
        sa.UniqueConstraint("from_farm_id", "like_day", "to_farm_id", name=op.f("uq_farm_likes_from_day_to")),
        sa.CheckConstraint("kind IN ('like', 'pretty', 'strong')", name=op.f("ck_farm_likes_kind_valid")),
        sa.CheckConstraint("from_farm_id <> to_farm_id", name=op.f("ck_farm_likes_not_self")),
    )
    op.create_index("ix_farm_likes_group_day", "farm_likes", ["group_id", "like_day"])
    op.create_index("ix_farm_likes_day", "farm_likes", ["like_day"])

    op.create_table(
        "farm_popularity",
        sa.Column("farm_id", sa.BigInteger(), sa.ForeignKey("farms.id", ondelete="CASCADE"), primary_key=True),
        sa.Column("total", sa.Integer(), nullable=False, server_default=sa.text("0")),
        sa.Column("unseen_like", sa.Integer(), nullable=False, server_default=sa.text("0")),
        sa.Column("unseen_pretty", sa.Integer(), nullable=False, server_default=sa.text("0")),
        sa.Column("unseen_strong", sa.Integer(), nullable=False, server_default=sa.text("0")),
        sa.Column("hidden", sa.Boolean(), nullable=False, server_default=sa.text("false")),
        sa.Column("updated_at", TS, nullable=False, server_default=sa.func.now()),
        sa.CheckConstraint("total >= 0 AND unseen_like >= 0 AND unseen_pretty >= 0 AND unseen_strong >= 0",
                           name=op.f("ck_farm_popularity_counts_non_negative")),
    )

    # ---------- #7 週末釣魚大賽 ----------
    op.create_table(
        "fishing_cup_entries",
        sa.Column("week_start", sa.Date(), nullable=False),
        sa.Column("group_id", sa.BigInteger(), sa.ForeignKey("groups.id", ondelete="CASCADE"), nullable=False),
        sa.Column("farm_id", sa.BigInteger(), sa.ForeignKey("farms.id", ondelete="CASCADE"), nullable=False),
        sa.Column("best_weight_g", sa.Integer(), nullable=False),
        sa.Column("best_fish_id", sa.BigInteger(), sa.ForeignKey("farm_fish.id", ondelete="SET NULL"), nullable=True),
        sa.Column("best_at", TS, nullable=False),
        sa.Column("catches", sa.Integer(), nullable=False, server_default=sa.text("1")),
        sa.PrimaryKeyConstraint("week_start", "group_id", "farm_id", name=op.f("pk_fishing_cup_entries")),
        sa.CheckConstraint("best_weight_g > 0 AND catches > 0", name=op.f("ck_fishing_cup_entries_positive")),
    )
    op.create_index("ix_fishing_cup_entries_rank", "fishing_cup_entries",
                    ["week_start", "group_id", sa.text("best_weight_g DESC"), "best_at"])

    op.create_table(
        "fishing_cups",
        sa.Column("id", sa.BigInteger(), primary_key=True, autoincrement=True),
        sa.Column("group_id", sa.BigInteger(), sa.ForeignKey("groups.id", ondelete="CASCADE"), nullable=False),
        sa.Column("week_start", sa.Date(), nullable=False),
        sa.Column("fish_code", sa.String(50), nullable=False),
        sa.Column("participants", sa.Integer(), nullable=False),
        sa.Column("results", sa.JSON(), nullable=False, server_default=sa.text("'[]'")),
        sa.Column("settled_at", TS, nullable=False, server_default=sa.func.now()),
        sa.UniqueConstraint("group_id", "week_start", name=op.f("uq_fishing_cups_group_week")),
        sa.CheckConstraint("participants >= 0", name=op.f("ck_fishing_cups_participants_non_negative")),
    )


def downgrade() -> None:
    op.drop_table("fishing_cups")
    op.drop_table("fishing_cup_entries")
    op.drop_table("farm_popularity")
    op.drop_table("farm_likes")
    op.drop_table("farm_reminders")
    op.execute("UPDATE game_transactions SET event_type = 'admin_adjust' WHERE event_type IN ("
               + ", ".join(f"'{v}'" for v in NEW_EVENTS) + ")")
    _set_events(EVENTS_0051)
