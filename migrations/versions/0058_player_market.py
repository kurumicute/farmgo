"""player market and pollen lending

Revision ID: 0058
Revises: 0057
Create Date: 2026-12-18

Go 版新增（Python 版沒有對應的程式）：玩家市集與借花粉（規則在 internal/game/market，設計見「玩家市集_流程圖.md」）。

玩家市集
- market_shops：每座農場一間賣場（標題、等級＝格數、營業中／休息中、管理員關閉、改標題時間、賣出通知看到哪裡）。
- market_listings：上架的商品（一格一種商品；作物／加工品／素材／特殊種子）。物品上架時先從倉庫、素材背包或種子庫移出，
  賣完、到期或下架後剩下的放在「待取回」，取回時才放回去。
- market_listing_seeds：上架中的特殊種子（一格可以放好幾顆同款種子；一顆種子同時只能在一格）。
- market_trades：成交紀錄（每日上限、24 小時不能轉賣、管理網站查詢都用這張）。

雜交種子受贈與育苗者
- lab_seeds.no_clone：受贈（別人分享或在市集買到的雜交種子）不能育苗；舊資料不補標。
- lab_seeds.cloner_farm_id：育苗的人（顯示用）。
- lab_seeds.market_bought_at：在市集買到的時間（24 小時內不能再上架）。
- lab_seeds.status 加上 listed（上架中：不能種、不能分享、不能研究）。

借花粉
- lab_seeds.pollen_open／pollen_fee：開放借花粉與謝禮；lab_seeds.co_breeder_farm_id：共同培育者（出借花粉的人）。
- pollen_loans：借用紀錄與花粉快照（作物、基因、世代、突變、受贈）；group_id 是借用時雙方共同的群組。
- lab_jobs.pollen_loan_id：雜交的父本可以是自己的種子（father_seed_id）或借來的花粉（pollen_loan_id），二選一。

交易類型：market_shop、market_list_fee、market_sale、market_purchase、pollen_fee、pollen_reward。

升級只新增資料表、欄位與放寬檢查，不改動現有資料。
降版會刪除市集與借花粉的全部資料：上架中、待取回的物品不會還給玩家（上架中的種子改回種子庫），
借花粉的雜交改成取消（研究槽與母本保留，結果只能用自己的父本），新交易類型的紀錄改記成 admin_adjust。
"""

import sqlalchemy as sa
from alembic import op

revision = "0058"
down_revision = "0057"
branch_labels = None
depends_on = None

TS = sa.DateTime(timezone=True)

# 0056 之後的交易類型（0057 沒有改）
EVENTS_0057 = (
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
)
NEW_EVENTS = ("market_shop", "market_list_fee", "market_sale", "market_purchase", "pollen_fee", "pollen_reward")

OLD_SEED_STATUS = ("stored", "busy", "planted", "used")
NEW_SEED_STATUS = OLD_SEED_STATUS + ("listed",)


def _set_events(events: tuple[str, ...]) -> None:
    op.drop_constraint(op.f("ck_game_transactions_event_type_valid"), "game_transactions", type_="check")
    op.create_check_constraint(
        op.f("ck_game_transactions_event_type_valid"), "game_transactions",
        "event_type IN (" + ", ".join(f"'{v}'" for v in events) + ")",
    )


def _set_seed_status(statuses: tuple[str, ...]) -> None:
    op.drop_constraint(op.f("ck_lab_seeds_status_valid"), "lab_seeds", type_="check")
    op.create_check_constraint(
        op.f("ck_lab_seeds_status_valid"), "lab_seeds",
        "status IN (" + ", ".join(f"'{v}'" for v in statuses) + ")")


def upgrade() -> None:
    _set_events(EVENTS_0057 + NEW_EVENTS)
    _set_seed_status(NEW_SEED_STATUS)

    # ---------- 雜交種子受贈、育苗者、借花粉 ----------
    op.add_column("lab_seeds", sa.Column("no_clone", sa.Boolean(), nullable=False, server_default=sa.text("false")))
    op.add_column("lab_seeds", sa.Column(
        "cloner_farm_id", sa.BigInteger(), sa.ForeignKey("farms.id", ondelete="SET NULL"), nullable=True))
    op.add_column("lab_seeds", sa.Column(
        "co_breeder_farm_id", sa.BigInteger(), sa.ForeignKey("farms.id", ondelete="SET NULL"), nullable=True))
    op.add_column("lab_seeds", sa.Column("market_bought_at", TS, nullable=True))
    op.add_column("lab_seeds", sa.Column("pollen_open", sa.Boolean(), nullable=False, server_default=sa.text("false")))
    op.add_column("lab_seeds", sa.Column("pollen_fee", sa.Integer(), nullable=False, server_default=sa.text("0")))
    op.create_check_constraint(op.f("ck_lab_seeds_pollen_fee_range"), "lab_seeds", "pollen_fee >= 0")
    op.create_index("ix_lab_seeds_pollen_open", "lab_seeds", ["farm_id"], postgresql_where=sa.text("pollen_open"))

    # ---------- 賣場 ----------
    op.create_table(
        "market_shops",
        sa.Column("farm_id", sa.BigInteger(), sa.ForeignKey("farms.id", ondelete="CASCADE"), primary_key=True),
        sa.Column("title", sa.String(40), nullable=False),
        sa.Column("level", sa.SmallInteger(), nullable=False, server_default=sa.text("1")),
        sa.Column("is_open", sa.Boolean(), nullable=False, server_default=sa.text("true")),
        sa.Column("admin_closed", sa.Boolean(), nullable=False, server_default=sa.text("false")),
        sa.Column("title_changed_at", TS, nullable=True),
        sa.Column("sales_seen_at", TS, nullable=True),
        sa.Column("created_at", TS, nullable=False),
        sa.Column("updated_at", TS, nullable=False),
        sa.CheckConstraint("level BETWEEN 1 AND 20", name=op.f("ck_market_shops_level_range")),
    )
    op.create_table(
        "market_listings",
        sa.Column("id", sa.BigInteger(), primary_key=True, autoincrement=True),
        sa.Column("farm_id", sa.BigInteger(), sa.ForeignKey("farms.id", ondelete="CASCADE"), nullable=False),
        sa.Column("kind", sa.String(16), nullable=False),
        sa.Column("item_code", sa.String(64), nullable=False),
        sa.Column("quality", sa.String(16), nullable=False, server_default="normal"),
        sa.Column("mutation", sa.String(16), nullable=False, server_default="none"),
        sa.Column("qty_total", sa.Integer(), nullable=False),
        sa.Column("qty_left", sa.Integer(), nullable=False),
        sa.Column("unit_price", sa.Integer(), nullable=False),
        sa.Column("list_fee", sa.Integer(), nullable=False),
        sa.Column("status", sa.String(16), nullable=False, server_default="open"),
        sa.Column("created_at", TS, nullable=False),
        sa.Column("expires_at", TS, nullable=False),
        sa.Column("closed_at", TS, nullable=True),
        sa.CheckConstraint("kind IN ('crop', 'good', 'material', 'seed')", name=op.f("ck_market_listings_kind_valid")),
        sa.CheckConstraint("status IN ('open', 'sold', 'expired', 'cancelled', 'returned')",
                           name=op.f("ck_market_listings_status_valid")),
        sa.CheckConstraint("qty_total > 0 AND qty_left BETWEEN 0 AND qty_total", name=op.f("ck_market_listings_qty_range")),
        sa.CheckConstraint("unit_price > 0 AND list_fee >= 0", name=op.f("ck_market_listings_price_positive")),
    )
    op.create_index("ix_market_listings_farm_status", "market_listings", ["farm_id", "status"])
    op.create_index("ix_market_listings_open", "market_listings", ["expires_at"], postgresql_where=sa.text("status = 'open'"))
    op.create_table(
        "market_listing_seeds",
        sa.Column("seed_id", sa.BigInteger(), sa.ForeignKey("lab_seeds.id", ondelete="CASCADE"), primary_key=True),
        sa.Column("listing_id", sa.BigInteger(), sa.ForeignKey("market_listings.id", ondelete="CASCADE"), nullable=False),
    )
    op.create_index("ix_market_listing_seeds_listing", "market_listing_seeds", ["listing_id"])
    op.create_table(
        "market_trades",
        sa.Column("id", sa.BigInteger(), primary_key=True, autoincrement=True),
        sa.Column("listing_id", sa.BigInteger(), sa.ForeignKey("market_listings.id", ondelete="CASCADE"), nullable=False),
        sa.Column("seller_farm_id", sa.BigInteger(), sa.ForeignKey("farms.id", ondelete="CASCADE"), nullable=False),
        sa.Column("buyer_farm_id", sa.BigInteger(), sa.ForeignKey("farms.id", ondelete="CASCADE"), nullable=False),
        sa.Column("group_id", sa.BigInteger(), sa.ForeignKey("groups.id", ondelete="SET NULL"), nullable=True),
        sa.Column("kind", sa.String(16), nullable=False),
        sa.Column("item_code", sa.String(64), nullable=False),
        sa.Column("quality", sa.String(16), nullable=False, server_default="normal"),
        sa.Column("mutation", sa.String(16), nullable=False, server_default="none"),
        sa.Column("item_name", sa.String(80), nullable=False),
        sa.Column("qty", sa.Integer(), nullable=False),
        sa.Column("unit_price", sa.Integer(), nullable=False),
        sa.Column("total", sa.BigInteger(), nullable=False),
        sa.Column("fee", sa.BigInteger(), nullable=False),
        sa.Column("created_at", TS, nullable=False),
        sa.CheckConstraint("qty > 0 AND unit_price > 0 AND total > 0 AND fee >= 0", name=op.f("ck_market_trades_amount_positive")),
    )
    op.create_index("ix_market_trades_buyer_created", "market_trades", ["buyer_farm_id", "created_at"])
    op.create_index("ix_market_trades_seller_created", "market_trades", ["seller_farm_id", "created_at"])

    # ---------- 借花粉 ----------
    op.create_table(
        "pollen_loans",
        sa.Column("id", sa.BigInteger(), primary_key=True, autoincrement=True),
        sa.Column("lender_farm_id", sa.BigInteger(), sa.ForeignKey("farms.id", ondelete="CASCADE"), nullable=False),
        sa.Column("borrower_farm_id", sa.BigInteger(), sa.ForeignKey("farms.id", ondelete="CASCADE"), nullable=False),
        sa.Column("group_id", sa.BigInteger(), sa.ForeignKey("groups.id", ondelete="SET NULL"), nullable=True),
        sa.Column("seed_id", sa.BigInteger(), sa.ForeignKey("lab_seeds.id", ondelete="SET NULL"), nullable=True),
        sa.Column("crop_code", sa.String(64), nullable=False),
        sa.Column("gene_growth", sa.SmallInteger(), nullable=False),
        sa.Column("gene_yield", sa.SmallInteger(), nullable=False),
        sa.Column("gene_quality", sa.SmallInteger(), nullable=False),
        sa.Column("gene_mutation", sa.SmallInteger(), nullable=False),
        sa.Column("generation", sa.Integer(), nullable=False),
        sa.Column("mutation", sa.String(16), nullable=False, server_default="none"),
        sa.Column("no_clone", sa.Boolean(), nullable=False, server_default=sa.text("false")),
        sa.Column("fee", sa.Integer(), nullable=False),
        sa.Column("system_fee", sa.Integer(), nullable=False),
        sa.Column("status", sa.String(16), nullable=False, server_default="open"),
        sa.Column("success", sa.Boolean(), nullable=True),
        sa.Column("lender_got", sa.Boolean(), nullable=True),
        sa.Column("created_at", TS, nullable=False),
        sa.Column("closed_at", TS, nullable=True),
        sa.CheckConstraint("status IN ('open', 'used', 'cancelled')", name=op.f("ck_pollen_loans_status_valid")),
        sa.CheckConstraint("fee >= 0 AND system_fee >= 0", name=op.f("ck_pollen_loans_fee_positive")),
        sa.CheckConstraint("lender_farm_id <> borrower_farm_id", name=op.f("ck_pollen_loans_not_self")),
    )
    op.create_index("ix_pollen_loans_borrower_created", "pollen_loans", ["borrower_farm_id", "created_at"])
    op.create_index("ix_pollen_loans_lender_created", "pollen_loans", ["lender_farm_id", "created_at"])
    op.create_index("ix_pollen_loans_seed_created", "pollen_loans", ["seed_id", "created_at"])

    op.add_column("lab_jobs", sa.Column(
        "pollen_loan_id", sa.BigInteger(), sa.ForeignKey("pollen_loans.id", ondelete="RESTRICT"), nullable=True))
    op.drop_constraint(op.f("ck_lab_jobs_father_consistency"), "lab_jobs", type_="check")
    op.create_check_constraint(
        op.f("ck_lab_jobs_father_consistency"), "lab_jobs",
        "(kind = 'cross') = (father_seed_id IS NOT NULL OR pollen_loan_id IS NOT NULL) "
        "AND NOT (father_seed_id IS NOT NULL AND pollen_loan_id IS NOT NULL)")


def downgrade() -> None:
    # 借花粉的雜交：還沒領取的刪掉（母本放回種子庫），已領取的只清掉關聯
    op.execute("""UPDATE lab_seeds SET status = 'stored' WHERE id IN (
        SELECT mother_seed_id FROM lab_jobs WHERE pollen_loan_id IS NOT NULL AND collected_at IS NULL)""")
    op.execute("DELETE FROM lab_jobs WHERE pollen_loan_id IS NOT NULL AND collected_at IS NULL")
    op.execute("DELETE FROM lab_jobs WHERE pollen_loan_id IS NOT NULL")
    op.drop_constraint(op.f("ck_lab_jobs_father_consistency"), "lab_jobs", type_="check")
    op.create_check_constraint(
        op.f("ck_lab_jobs_father_consistency"), "lab_jobs", "(kind = 'cross') = (father_seed_id IS NOT NULL)")
    op.drop_column("lab_jobs", "pollen_loan_id")
    op.drop_table("pollen_loans")

    op.execute("UPDATE lab_seeds SET status = 'stored' WHERE status = 'listed'")
    op.drop_table("market_trades")
    op.drop_table("market_listing_seeds")
    op.drop_table("market_listings")
    op.drop_table("market_shops")

    op.drop_index("ix_lab_seeds_pollen_open", table_name="lab_seeds")
    op.drop_constraint(op.f("ck_lab_seeds_pollen_fee_range"), "lab_seeds", type_="check")
    for col in ("pollen_fee", "pollen_open", "market_bought_at", "co_breeder_farm_id", "cloner_farm_id", "no_clone"):
        op.drop_column("lab_seeds", col)
    _set_seed_status(OLD_SEED_STATUS)

    op.execute("UPDATE game_transactions SET event_type = 'admin_adjust' WHERE event_type IN ("
               + ", ".join(f"'{v}'" for v in NEW_EVENTS) + ")")
    _set_events(EVENTS_0057)
