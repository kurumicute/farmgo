"""fishing parties

Revision ID: 0067
Revises: 0066
Create Date: 2026-12-22

Go 版新增（使用者要求，設計見「組隊出航_流程圖.md」）：1～6 人搭同一艘船出航，魚先進共用魚艙，回航後一起結算分錢。
- fishing_parties：一隊一列。spot：2 外海、3 深海；ticket：船長用出航券開船；ship_level：船的等級（出航券算 Lv.3、Lv.5）；
  hold_capacity：出發時的魚艙容量；expires_at：招募到什麼時候；best_fish_id：最貴的那條魚（結算後放進釣到的人的魚簍；
  不設外鍵，避免和 farm_fish.party_id 互相參照）。
- fishing_party_members：一人一列。active：還在這一隊（招募中、出航中還沒結算），部分唯一索引保證同時只能在一隊；
  ends_at：這個人的回航時間（順風會延長）；left_at：提早下船；sold／cut／payout：結算的賣出、給船長的錢（船長是收到的）、實拿；
  seen_at：看過結算畫面。
- farm_fish.party_id：還在共用魚艙裡（或已經從魚艙結算賣掉）的魚；最貴那條結算後清成 NULL 回到魚簍。
- 交易類型新增 crew_share（船員分給船長的錢）。

降版：還沒結算的隊伍，魚會回到各自的魚簍（不會賣掉、也不分錢），隊伍與結算紀錄刪除；crew_share 的紀錄改成 admin_adjust。
建議先等所有隊伍結算完再降版。
"""

import sqlalchemy as sa
from alembic import op

revision = "0067"
down_revision = "0066"
branch_labels = None
depends_on = None

TS = sa.DateTime(timezone=True)

EVENTS_0066 = (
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
    "academy_research", "caravan_depart", "caravan_upgrade", "caravan_reward",
    "market_shop", "market_list_fee", "market_sale", "market_purchase", "pollen_fee", "pollen_reward",
)
NEW_EVENTS = ("crew_share",)


def _set_events(events: tuple[str, ...]) -> None:
    op.drop_constraint(op.f("ck_game_transactions_event_type_valid"), "game_transactions", type_="check")
    op.create_check_constraint(
        op.f("ck_game_transactions_event_type_valid"), "game_transactions",
        "event_type IN (" + ", ".join(f"'{v}'" for v in events) + ")",
    )


def _gold(name: str) -> sa.Column:
    return sa.Column(name, sa.BigInteger(), nullable=False, server_default=sa.text("0"))


def upgrade() -> None:
    _set_events(EVENTS_0066 + NEW_EVENTS)
    op.create_table(
        "fishing_parties",
        sa.Column("id", sa.BigInteger(), primary_key=True, autoincrement=True),
        sa.Column("group_id", sa.BigInteger(), sa.ForeignKey("groups.id", ondelete="CASCADE"), nullable=False),
        sa.Column("captain_farm_id", sa.BigInteger(), sa.ForeignKey("farms.id", ondelete="CASCADE"), nullable=False),
        sa.Column("spot", sa.SmallInteger(), nullable=False),
        sa.Column("status", sa.String(16), nullable=False, server_default=sa.text("'recruiting'")),
        sa.Column("ticket", sa.Boolean(), nullable=False, server_default=sa.text("false")),
        sa.Column("ship_level", sa.SmallInteger(), nullable=False),
        sa.Column("hold_capacity", sa.Integer(), nullable=False),
        sa.Column("created_at", TS, nullable=False, server_default=sa.func.now()),
        sa.Column("expires_at", TS, nullable=False),
        sa.Column("departed_at", TS, nullable=True),
        sa.Column("settled_at", TS, nullable=True),
        sa.Column("best_fish_id", sa.BigInteger(), nullable=True),
        sa.CheckConstraint("status IN ('recruiting', 'sailing', 'settled', 'cancelled')", name=op.f("ck_fishing_parties_status_valid")),
        sa.CheckConstraint("spot IN (2, 3)", name=op.f("ck_fishing_parties_spot_valid")),
        sa.CheckConstraint("hold_capacity > 0", name=op.f("ck_fishing_parties_hold_positive")),
        sa.CheckConstraint("(status IN ('sailing', 'settled')) = (departed_at IS NOT NULL)", name=op.f("ck_fishing_parties_departed_at")),
        sa.CheckConstraint("(status = 'settled') = (settled_at IS NOT NULL)", name=op.f("ck_fishing_parties_settled_at")),
    )
    op.create_index("ix_fishing_parties_open", "fishing_parties", ["group_id"],
                    postgresql_where=sa.text("status IN ('recruiting', 'sailing')"))
    op.create_table(
        "fishing_party_members",
        sa.Column("party_id", sa.BigInteger(), sa.ForeignKey("fishing_parties.id", ondelete="CASCADE"), primary_key=True),
        sa.Column("farm_id", sa.BigInteger(), sa.ForeignKey("farms.id", ondelete="CASCADE"), primary_key=True),
        sa.Column("ready", sa.Boolean(), nullable=False, server_default=sa.text("false")),
        sa.Column("active", sa.Boolean(), nullable=False, server_default=sa.text("true")),
        sa.Column("joined_at", TS, nullable=False, server_default=sa.func.now()),
        sa.Column("fee", sa.Integer(), nullable=False, server_default=sa.text("0")),
        sa.Column("ends_at", TS, nullable=True),
        sa.Column("left_at", TS, nullable=True),
        _gold("sold"),
        _gold("cut"),
        _gold("payout"),
        sa.Column("seen_at", TS, nullable=True),
        sa.CheckConstraint("fee >= 0 AND sold >= 0 AND cut >= 0 AND payout >= 0",
                           name=op.f("ck_fishing_party_members_non_negative")),
    )
    op.create_index("uq_fishing_party_members_active", "fishing_party_members", ["farm_id"], unique=True,
                    postgresql_where=sa.text("active"))
    op.create_index("ix_fishing_party_members_farm", "fishing_party_members", ["farm_id", "party_id"])
    op.add_column("farm_fish", sa.Column("party_id", sa.BigInteger(), nullable=True))
    op.create_foreign_key(op.f("fk_farm_fish_party_id_fishing_parties"), "farm_fish", "fishing_parties", ["party_id"], ["id"],
                          ondelete="SET NULL")
    op.create_index("ix_farm_fish_party", "farm_fish", ["party_id"], postgresql_where=sa.text("party_id IS NOT NULL"))


def downgrade() -> None:
    op.drop_index("ix_farm_fish_party", table_name="farm_fish")
    op.drop_constraint(op.f("fk_farm_fish_party_id_fishing_parties"), "farm_fish", type_="foreignkey")
    op.drop_column("farm_fish", "party_id")
    op.drop_table("fishing_party_members")
    op.drop_table("fishing_parties")
    op.execute("UPDATE game_transactions SET event_type = 'admin_adjust' WHERE event_type IN ("
               + ", ".join(f"'{v}'" for v in NEW_EVENTS) + ")")
    _set_events(EVENTS_0066)
