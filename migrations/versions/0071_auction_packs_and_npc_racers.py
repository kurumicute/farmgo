"""auction item packs, npc racers and auto entries

Revision ID: 0071
Revises: 0070
Create Date: 2026-12-25

Go 版新增（Python 版沒有對應的程式，使用者要求）：讓很少人玩的玩法比較多人用。

1. 每週拍賣可以拍道具包：auctions.item_kind 多一種 'pack'（內容在 internal/game/auction 的 Packs）。
2. 動物競賽的 NPC 選手：farm_racers.farm_id、race_entries.farm_id 可以是 NULL（沒有主人）。
   報名人數不夠時由 NPC 選手補滿，不再整期取消；NPC 不付報名費、不拿獎金。
3. 自動報名：farm_racers.auto_entries 是接下來還要自動報名幾期（0 = 沒有開）。

降版：有 NPC 選手的一期還沒比完時不能降版（會直接報錯，等比完再執行）；之後刪除 NPC 選手與它們的報名、下注紀錄
（派彩已經寫進交易紀錄，不影響金幣）。還沒結標的道具包拍賣把凍結的金幣退給最高出價者並改成流標；
結束的道具包拍賣改記成稱號「道具包」（只影響「上一場」顯示的名稱）。
"""

import sqlalchemy as sa
from alembic import op

revision = "0071"
down_revision = "0070"
branch_labels = None
depends_on = None


def _set_auction_kinds(kinds: str) -> None:
    op.drop_constraint(op.f("ck_auctions_item_kind_valid"), "auctions", type_="check")
    op.create_check_constraint(op.f("ck_auctions_item_kind_valid"), "auctions", f"item_kind IN ({kinds})")


def upgrade() -> None:
    _set_auction_kinds("'decor', 'badge', 'title', 'pack'")
    op.alter_column("farm_racers", "farm_id", existing_type=sa.BigInteger(), nullable=True)
    op.alter_column("race_entries", "farm_id", existing_type=sa.BigInteger(), nullable=True)
    op.add_column("farm_racers", sa.Column("auto_entries", sa.SmallInteger(), nullable=False, server_default=sa.text("0")))
    op.create_check_constraint(op.f("ck_farm_racers_auto_entries_range"), "farm_racers", "auto_entries BETWEEN 0 AND 30")


def downgrade() -> None:
    op.execute("""
        DO $$ BEGIN
            IF EXISTS (SELECT 1 FROM race_entries e JOIN race_meets m ON m.id = e.meet_id
                       WHERE e.farm_id IS NULL AND m.status IN ('entry', 'betting', 'racing')) THEN
                RAISE EXCEPTION '有 NPC 選手的動物競賽還沒比完，請等這一期結束再降版';
            END IF;
        END $$
    """)
    op.execute("DELETE FROM race_entries WHERE farm_id IS NULL")
    op.execute("DELETE FROM farm_racers WHERE farm_id IS NULL")
    op.drop_constraint(op.f("ck_farm_racers_auto_entries_range"), "farm_racers", type_="check")
    op.drop_column("farm_racers", "auto_entries")
    op.alter_column("race_entries", "farm_id", existing_type=sa.BigInteger(), nullable=False)
    op.alter_column("farm_racers", "farm_id", existing_type=sa.BigInteger(), nullable=False)

    # 還沒結標的道具包：退回凍結的金幣（交易紀錄一起寫，金幣才會等於紀錄合計）
    op.execute("""
        WITH a AS (SELECT id, top_farm_id, top_bid FROM auctions
                   WHERE item_kind = 'pack' AND status = 'open' AND top_farm_id IS NOT NULL),
        paid AS (UPDATE farms f SET gold = f.gold + a.top_bid FROM a WHERE f.id = a.top_farm_id
                 RETURNING f.id, a.top_bid)
        INSERT INTO game_transactions (farm_id, event_type, description, gold_delta, quantity, created_at)
        SELECT id, 'auction_refund', '拍賣取消，退回 ' || top_bid || ' 金', top_bid, 1, now() FROM paid
    """)
    op.execute("""UPDATE auction_bids b SET refunded_at = now() FROM auctions a
                  WHERE a.id = b.auction_id AND a.item_kind = 'pack' AND a.status = 'open' AND b.refunded_at IS NULL""")
    op.execute("""UPDATE auctions SET status = 'unsold', settled_at = now(), top_bid = NULL, top_farm_id = NULL
                  WHERE item_kind = 'pack' AND status = 'open'""")
    op.execute("UPDATE auctions SET item_kind = 'title', item_code = '道具包' WHERE item_kind = 'pack'")
    _set_auction_kinds("'decor', 'badge', 'title'")
