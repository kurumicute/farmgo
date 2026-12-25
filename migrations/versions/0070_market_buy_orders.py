"""market buy orders and free stalls

Revision ID: 0070
Revises: 0069
Create Date: 2026-12-25

Go 版新增（Python 版沒有對應的程式，使用者要求）：讓玩家市集比較多人用。規則在 internal/game/market。

1. 收購單 market_buy_orders：玩家貼「收水晶 5 個，每個 2 萬」，金幣先扣住；別人直接交貨，不用開店。
   farm_id 是 NULL 的是每天的官方收購（official_day＋official_slot，每天每個位置一張）。
2. 官方收購的交貨紀錄 market_official_fills：每人每張有上限，用這張算。
3. 成交紀錄 market_trades：listing_id 可以是 NULL，改由 buy_order_id 記錄（兩者剛好一個）；
   pending_qty 是收購單收到、買家還沒領取的數量。
4. 免費小攤位：market_shops.level 可以是 0（沒有開店的人也能放 1 件）。
5. 交易類型：market_order（收購單扣款、退款）、market_official（官方收購的收入）。

降版：還沒收滿的收購單把扣住的金幣退給玩家、還沒領取的東西放進倉庫，再刪除收購單與它的成交紀錄；
小攤位改成 Lv.1 賣場（不拿走上架中的東西）；新交易類型的紀錄改記成 admin_adjust（金幣合計不變）。
"""

import sqlalchemy as sa
from alembic import op

revision = "0070"
down_revision = "0069"
branch_labels = None
depends_on = None

TS = sa.DateTime(timezone=True)

EVENTS_0067 = (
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
    "crew_share",
)
NEW_EVENTS = ("market_order", "market_official")


def _set_events(events: tuple[str, ...]) -> None:
    op.drop_constraint(op.f("ck_game_transactions_event_type_valid"), "game_transactions", type_="check")
    op.create_check_constraint(
        op.f("ck_game_transactions_event_type_valid"), "game_transactions",
        "event_type IN (" + ", ".join(f"'{v}'" for v in events) + ")",
    )


def _set_shop_level(low: int) -> None:
    op.drop_constraint(op.f("ck_market_shops_level_range"), "market_shops", type_="check")
    op.create_check_constraint(op.f("ck_market_shops_level_range"), "market_shops", f"level BETWEEN {low} AND 20")


def upgrade() -> None:
    _set_events(EVENTS_0067 + NEW_EVENTS)
    _set_shop_level(0)

    op.create_table(
        "market_buy_orders",
        sa.Column("id", sa.BigInteger(), primary_key=True, autoincrement=True),
        sa.Column("farm_id", sa.BigInteger(), sa.ForeignKey("farms.id", ondelete="CASCADE"), nullable=True),
        sa.Column("kind", sa.String(16), nullable=False),
        sa.Column("item_code", sa.String(64), nullable=False),
        sa.Column("quality", sa.String(16), nullable=False, server_default="normal"),
        sa.Column("qty_total", sa.Integer(), nullable=False),
        sa.Column("qty_left", sa.Integer(), nullable=False),
        sa.Column("unit_price", sa.Integer(), nullable=False),
        sa.Column("status", sa.String(16), nullable=False, server_default="open"),
        sa.Column("official_day", sa.Date(), nullable=True),
        sa.Column("official_slot", sa.SmallInteger(), nullable=True),
        sa.Column("created_at", TS, nullable=False),
        sa.Column("expires_at", TS, nullable=False),
        sa.Column("closed_at", TS, nullable=True),
        sa.CheckConstraint("kind IN ('crop', 'good', 'material')", name=op.f("ck_market_buy_orders_kind_valid")),
        sa.CheckConstraint("quality IN ('normal', 'good', 'rare', 'legendary')", name=op.f("ck_market_buy_orders_quality_valid")),
        sa.CheckConstraint("status IN ('open', 'filled', 'cancelled', 'expired')", name=op.f("ck_market_buy_orders_status_valid")),
        sa.CheckConstraint("qty_total > 0 AND qty_left BETWEEN 0 AND qty_total", name=op.f("ck_market_buy_orders_qty_range")),
        sa.CheckConstraint("unit_price > 0", name=op.f("ck_market_buy_orders_price_positive")),
        sa.CheckConstraint("(farm_id IS NULL) = (official_day IS NOT NULL) AND (official_day IS NULL) = (official_slot IS NULL)",
                           name=op.f("ck_market_buy_orders_official")),
    )
    op.create_index("ix_market_buy_orders_farm_status", "market_buy_orders", ["farm_id", "status"])
    op.create_index("ix_market_buy_orders_open", "market_buy_orders", ["expires_at"], postgresql_where=sa.text("status = 'open'"))
    op.create_index("uq_market_buy_orders_official", "market_buy_orders", ["official_day", "official_slot"], unique=True,
                    postgresql_where=sa.text("official_day IS NOT NULL"))
    op.create_table(
        "market_official_fills",
        sa.Column("order_id", sa.BigInteger(), sa.ForeignKey("market_buy_orders.id", ondelete="CASCADE"), primary_key=True),
        sa.Column("farm_id", sa.BigInteger(), sa.ForeignKey("farms.id", ondelete="CASCADE"), primary_key=True),
        sa.Column("qty", sa.Integer(), nullable=False),
        sa.Column("total", sa.BigInteger(), nullable=False),
        sa.CheckConstraint("qty > 0 AND total > 0", name=op.f("ck_market_official_fills_positive")),
    )

    op.alter_column("market_trades", "listing_id", existing_type=sa.BigInteger(), nullable=True)
    op.add_column("market_trades", sa.Column("buy_order_id", sa.BigInteger(), nullable=True))
    op.create_foreign_key(op.f("fk_market_trades_buy_order_id_market_buy_orders"), "market_trades", "market_buy_orders",
                          ["buy_order_id"], ["id"], ondelete="CASCADE")
    op.add_column("market_trades", sa.Column("pending_qty", sa.Integer(), nullable=False, server_default=sa.text("0")))
    op.create_check_constraint(op.f("ck_market_trades_source"), "market_trades",
                               "(listing_id IS NULL) <> (buy_order_id IS NULL)")
    op.create_check_constraint(op.f("ck_market_trades_pending_range"), "market_trades",
                               "pending_qty BETWEEN 0 AND qty AND (pending_qty = 0 OR buy_order_id IS NOT NULL)")
    op.create_index("ix_market_trades_pending", "market_trades", ["buyer_farm_id"], postgresql_where=sa.text("pending_qty > 0"))


def downgrade() -> None:
    # 扣住的金幣退給玩家（交易紀錄也要補，金幣才會等於紀錄加總）
    op.execute("""WITH back AS (
            SELECT farm_id, sum(qty_left::bigint * unit_price) AS gold FROM market_buy_orders
            WHERE status = 'open' AND farm_id IS NOT NULL AND qty_left > 0 GROUP BY farm_id),
        paid AS (UPDATE farms f SET gold = f.gold + b.gold FROM back b WHERE f.id = b.farm_id RETURNING f.id, b.gold AS delta)
        INSERT INTO game_transactions (farm_id, event_type, gold_delta, description, created_at)
        SELECT id, 'admin_adjust', delta, '收購單功能移除，退回扣住的金幣', now() FROM paid""")
    # 還沒領取的東西放進倉庫
    op.execute("""INSERT INTO inventory_items (farm_id, item_code, quality, mutation, quantity, updated_at)
        SELECT buyer_farm_id, item_code, quality, mutation, sum(pending_qty)::int, now() FROM market_trades
        WHERE pending_qty > 0 GROUP BY 1, 2, 3, 4
        ON CONFLICT (farm_id, item_code, quality, mutation) DO UPDATE
        SET quantity = inventory_items.quantity + EXCLUDED.quantity, updated_at = now()""")
    op.execute("DELETE FROM market_trades WHERE buy_order_id IS NOT NULL")
    op.drop_index("ix_market_trades_pending", table_name="market_trades")
    op.drop_constraint(op.f("ck_market_trades_pending_range"), "market_trades", type_="check")
    op.drop_constraint(op.f("ck_market_trades_source"), "market_trades", type_="check")
    op.drop_column("market_trades", "pending_qty")
    op.drop_constraint(op.f("fk_market_trades_buy_order_id_market_buy_orders"), "market_trades", type_="foreignkey")
    op.drop_column("market_trades", "buy_order_id")
    op.alter_column("market_trades", "listing_id", existing_type=sa.BigInteger(), nullable=False)
    op.drop_table("market_official_fills")
    op.drop_table("market_buy_orders")

    op.execute("UPDATE market_shops SET level = 1 WHERE level = 0")
    _set_shop_level(1)
    op.execute("UPDATE game_transactions SET event_type = 'admin_adjust' WHERE event_type IN ("
               + ", ".join(f"'{v}'" for v in NEW_EVENTS) + ")")
    _set_events(EVENTS_0067)
