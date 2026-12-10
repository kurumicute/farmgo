"""farm race: racers, meets, heats, entries, bets, fund

Revision ID: 0055
Revises: 0054
Create Date: 2026-12-10

Go 版新增（Python 版沒有對應的程式）：農場賽跑（設計見專案根目錄「金幣回收第三波_新玩法四項_流程圖.md」第 2 節）。
- farm_racers：每座農場最多 1 隻現役選手（部分唯一索引 uq_farm_racers_active）；retired_at 不為 NULL = 名人堂。
  condition／condition_at：狀態與上次更新的時間（每天自然下降，讀取時才換算）；
  train_day／train_count：當天訓練次數（逐次加價）；tickets：訓練券；gear：裝備與剩餘場數 {"shoe": 5}；
  trophies：各名次獎盃數 {"1": 2}。
- race_meets：每一期（預設 3 天一期）；status：entry（報名）→ betting（分組後下注）→ racing（直播）→ finished／canceled。
  各時間點在建立時依當時的設定算好存下來，之後改設定只影響下一期。
- race_heats：每一組；fund_quota：分組時從保底基金撥給這一組的額度；seed：開跑前產生的亂數種子（事後查核）；
  script：直播劇本（公布前不對外）；broadcast_*：官方頻道的直播訊息與進度；results：公布後的名次與派彩摘要。
- race_entries：報名（每期每隻選手一列）；snapshot：報名截止時鎖定的能力、狀態、裝備、跑法、名字。
- race_bets：下注；payout：公布後寫入（0 = 沒押中）。
- race_fund：保底基金（只有一列）；burned_total：累計銷毀的金幣（監控用）。
- 交易類型新增 race_buy、race_train、race_gear、race_feed、race_entry、race_entry_refund、race_bet、race_payout
  （都不算「淨賺金幣」）。

降版會刪除上面六張表，並把八種交易改記成 admin_adjust（保留金額與說明，金幣與排行統計不變）。
進行中的下注與報名費不會自動退回，降版前要先結算或手動退款。
"""

import sqlalchemy as sa
from alembic import op

revision = "0055"
down_revision = "0054"
branch_labels = None
depends_on = None

TS = sa.DateTime(timezone=True)

# 0052 之後的交易類型（0053、0054 沒有改動交易類型）
EVENTS_0054 = (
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
)
NEW_EVENTS = ("race_buy", "race_train", "race_gear", "race_feed", "race_entry", "race_entry_refund",
              "race_bet", "race_payout")


def _set_events(events: tuple[str, ...]) -> None:
    op.drop_constraint(op.f("ck_game_transactions_event_type_valid"), "game_transactions", type_="check")
    op.create_check_constraint(
        op.f("ck_game_transactions_event_type_valid"), "game_transactions",
        "event_type IN (" + ", ".join(f"'{v}'" for v in events) + ")",
    )


def upgrade() -> None:
    _set_events(EVENTS_0054 + NEW_EVENTS)

    op.create_table(
        "farm_racers",
        sa.Column("id", sa.BigInteger(), primary_key=True, autoincrement=True),
        sa.Column("farm_id", sa.BigInteger(), sa.ForeignKey("farms.id", ondelete="CASCADE"), nullable=False),
        sa.Column("kind", sa.String(16), nullable=False),
        sa.Column("name", sa.String(40), nullable=False),
        sa.Column("speed", sa.SmallInteger(), nullable=False, server_default=sa.text("0")),
        sa.Column("stamina", sa.SmallInteger(), nullable=False, server_default=sa.text("0")),
        sa.Column("burst", sa.SmallInteger(), nullable=False, server_default=sa.text("0")),
        sa.Column("pot_speed", sa.SmallInteger(), nullable=False),
        sa.Column("pot_stamina", sa.SmallInteger(), nullable=False),
        sa.Column("pot_burst", sa.SmallInteger(), nullable=False),
        sa.Column("condition", sa.SmallInteger(), nullable=False, server_default=sa.text("50")),
        sa.Column("condition_at", TS, nullable=False, server_default=sa.func.now()),
        sa.Column("style", sa.String(16), nullable=False, server_default=sa.text("'stalker'")),
        sa.Column("gear", sa.JSON(), nullable=False, server_default=sa.text("'{}'")),
        sa.Column("races", sa.Integer(), nullable=False, server_default=sa.text("0")),
        sa.Column("trophies", sa.JSON(), nullable=False, server_default=sa.text("'{}'")),
        sa.Column("tickets", sa.Integer(), nullable=False, server_default=sa.text("0")),
        sa.Column("train_day", sa.Date(), nullable=True),
        sa.Column("train_count", sa.Integer(), nullable=False, server_default=sa.text("0")),
        sa.Column("retired_at", TS, nullable=True),
        sa.Column("created_at", TS, nullable=False, server_default=sa.func.now()),
        sa.CheckConstraint("kind IN ('pony', 'pig', 'duck')", name=op.f("ck_farm_racers_kind_valid")),
        sa.CheckConstraint("style IN ('leader', 'stalker', 'closer')", name=op.f("ck_farm_racers_style_valid")),
        sa.CheckConstraint("char_length(name) BETWEEN 1 AND 12", name=op.f("ck_farm_racers_name_len")),
        sa.CheckConstraint("speed BETWEEN 0 AND pot_speed AND stamina BETWEEN 0 AND pot_stamina AND burst BETWEEN 0 AND pot_burst",
                           name=op.f("ck_farm_racers_stats_within_potential")),
        sa.CheckConstraint("pot_speed BETWEEN 1 AND 200 AND pot_stamina BETWEEN 1 AND 200 AND pot_burst BETWEEN 1 AND 200",
                           name=op.f("ck_farm_racers_potential_range")),
        sa.CheckConstraint("condition BETWEEN 0 AND 100", name=op.f("ck_farm_racers_condition_range")),
        sa.CheckConstraint("races >= 0 AND tickets >= 0 AND train_count >= 0", name=op.f("ck_farm_racers_non_negative")),
    )
    op.create_index("ix_farm_racers_farm", "farm_racers", ["farm_id", "created_at"])
    op.create_index("uq_farm_racers_active", "farm_racers", ["farm_id"], unique=True,
                    postgresql_where=sa.text("retired_at IS NULL"))

    op.create_table(
        "race_meets",
        sa.Column("id", sa.BigInteger(), primary_key=True, autoincrement=True),
        sa.Column("starts_at", TS, nullable=False),
        sa.Column("ends_at", TS, nullable=False),
        sa.Column("entry_close_at", TS, nullable=False),
        sa.Column("bet_close_at", TS, nullable=False),
        sa.Column("race_at", TS, nullable=False),
        sa.Column("heat_gap_seconds", sa.Integer(), nullable=False),
        sa.Column("tick_seconds", sa.Integer(), nullable=False),
        sa.Column("status", sa.String(16), nullable=False, server_default=sa.text("'entry'")),
        sa.Column("distance", sa.String(8), nullable=True),
        sa.Column("weather", sa.String(16), nullable=True),
        sa.Column("created_at", TS, nullable=False, server_default=sa.func.now()),
        sa.UniqueConstraint("starts_at", name=op.f("uq_race_meets_starts_at")),
        sa.CheckConstraint("status IN ('entry', 'betting', 'racing', 'finished', 'canceled')",
                           name=op.f("ck_race_meets_status_valid")),
        sa.CheckConstraint("distance IS NULL OR distance IN ('short', 'mid', 'long')", name=op.f("ck_race_meets_distance_valid")),
        sa.CheckConstraint("starts_at < entry_close_at AND entry_close_at < bet_close_at AND bet_close_at <= race_at "
                           "AND race_at < ends_at", name=op.f("ck_race_meets_time_order")),
        sa.CheckConstraint("heat_gap_seconds > 0 AND tick_seconds > 0", name=op.f("ck_race_meets_positive")),
    )
    op.create_index("ix_race_meets_status", "race_meets", ["status", "starts_at"])

    op.create_table(
        "race_heats",
        sa.Column("id", sa.BigInteger(), primary_key=True, autoincrement=True),
        sa.Column("meet_id", sa.BigInteger(), sa.ForeignKey("race_meets.id", ondelete="CASCADE"), nullable=False),
        sa.Column("heat_no", sa.SmallInteger(), nullable=False),
        sa.Column("start_at", TS, nullable=False),
        sa.Column("reveal_at", TS, nullable=False),
        sa.Column("fund_quota", sa.BigInteger(), nullable=False, server_default=sa.text("0")),
        sa.Column("pool_total", sa.BigInteger(), nullable=False, server_default=sa.text("0")),
        sa.Column("seed", sa.LargeBinary(), nullable=True),
        sa.Column("script", sa.JSON(), nullable=True),
        sa.Column("results", sa.JSON(), nullable=True),
        sa.Column("broadcast_message_id", sa.String(64), nullable=True),  # 「頻道 ID:訊息 ID」
        sa.Column("broadcast_frame", sa.SmallInteger(), nullable=True),
        sa.Column("broadcast_done_at", TS, nullable=True),
        sa.Column("settled_at", TS, nullable=True),
        sa.UniqueConstraint("meet_id", "heat_no", name=op.f("uq_race_heats_meet_heat")),
        sa.CheckConstraint("fund_quota >= 0 AND pool_total >= 0", name=op.f("ck_race_heats_non_negative")),
        sa.CheckConstraint("start_at < reveal_at", name=op.f("ck_race_heats_time_order")),
    )
    op.create_index("ix_race_heats_broadcast", "race_heats", ["start_at"], postgresql_where=sa.text("broadcast_done_at IS NULL"))

    op.create_table(
        "race_entries",
        sa.Column("meet_id", sa.BigInteger(), sa.ForeignKey("race_meets.id", ondelete="CASCADE"), primary_key=True),
        sa.Column("racer_id", sa.BigInteger(), sa.ForeignKey("farm_racers.id", ondelete="CASCADE"), primary_key=True),
        sa.Column("farm_id", sa.BigInteger(), sa.ForeignKey("farms.id", ondelete="CASCADE"), nullable=False),
        sa.Column("heat_id", sa.BigInteger(), sa.ForeignKey("race_heats.id", ondelete="SET NULL"), nullable=True),
        sa.Column("lane", sa.SmallInteger(), nullable=True),
        sa.Column("fee", sa.Integer(), nullable=False),
        sa.Column("snapshot", sa.JSON(), nullable=True),
        sa.Column("win_bp", sa.Integer(), nullable=True),
        sa.Column("top3_bp", sa.Integer(), nullable=True),
        sa.Column("bet_total", sa.BigInteger(), nullable=False, server_default=sa.text("0")),
        sa.Column("rank", sa.SmallInteger(), nullable=True),
        sa.Column("margin", sa.String(16), nullable=True),
        sa.Column("created_at", TS, nullable=False, server_default=sa.func.now()),
        sa.CheckConstraint("fee >= 0 AND bet_total >= 0", name=op.f("ck_race_entries_non_negative")),
    )
    op.create_index("ix_race_entries_heat", "race_entries", ["heat_id", "lane"])
    op.create_index("uq_race_entries_meet_farm", "race_entries", ["meet_id", "farm_id"], unique=True)

    op.create_table(
        "race_bets",
        sa.Column("id", sa.BigInteger(), primary_key=True, autoincrement=True),
        sa.Column("meet_id", sa.BigInteger(), sa.ForeignKey("race_meets.id", ondelete="CASCADE"), nullable=False),
        sa.Column("heat_id", sa.BigInteger(), sa.ForeignKey("race_heats.id", ondelete="CASCADE"), nullable=False),
        sa.Column("farm_id", sa.BigInteger(), sa.ForeignKey("farms.id", ondelete="CASCADE"), nullable=False),
        sa.Column("racer_id", sa.BigInteger(), sa.ForeignKey("farm_racers.id", ondelete="CASCADE"), nullable=False),
        sa.Column("amount", sa.BigInteger(), nullable=False),
        sa.Column("payout", sa.BigInteger(), nullable=True),
        sa.Column("created_at", TS, nullable=False, server_default=sa.func.now()),
        sa.CheckConstraint("amount > 0 AND (payout IS NULL OR payout >= 0)", name=op.f("ck_race_bets_amounts")),
    )
    op.create_index("ix_race_bets_heat", "race_bets", ["heat_id", "racer_id"])
    op.create_index("ix_race_bets_farm", "race_bets", ["farm_id", "meet_id"])

    op.create_table(
        "race_fund",
        sa.Column("id", sa.SmallInteger(), primary_key=True),
        sa.Column("balance", sa.BigInteger(), nullable=False, server_default=sa.text("0")),
        sa.Column("burned_total", sa.BigInteger(), nullable=False, server_default=sa.text("0")),
        sa.CheckConstraint("id = 1", name=op.f("ck_race_fund_single_row")),
        sa.CheckConstraint("balance >= 0 AND burned_total >= 0", name=op.f("ck_race_fund_non_negative")),
    )
    op.execute("INSERT INTO race_fund (id, balance, burned_total) VALUES (1, 0, 0)")


def downgrade() -> None:
    op.drop_table("race_fund")
    op.drop_table("race_bets")
    op.drop_table("race_entries")
    op.drop_table("race_heats")
    op.drop_table("race_meets")
    op.drop_table("farm_racers")
    op.execute("UPDATE game_transactions SET event_type = 'admin_adjust' WHERE event_type IN ("
               + ", ".join(f"'{v}'" for v in NEW_EVENTS) + ")")
    _set_events(EVENTS_0054)
