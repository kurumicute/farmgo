"""new weekly events and world boss tuning

Revision ID: 0069
Revises: 0068
Create Date: 2026-12-25

Go 版新增（Python 版沒有對應的程式，使用者要求）。

1. 限時活動新增三種效果（game_events 三個欄位，預設 0 = 沒有效果）：
   - craft_cut_pct：開始加工時，加工時間減少 %。
   - lab_time_pct：種子實驗室的育苗、雜交、突變研究時間減少 %。
   - fish_luck_bp：釣魚稀有度（萬分比）：稀有 +X、史詩 +X/3、傳說 +X/10（和雨天的比例相同，自動釣魚機也適用）。
2. 每週輪流的 7 個活動（Migration 0011 建立，用到現在）全部換成新的。只改還是原本名稱的那幾列，管理員改過的不動。
3. 兩隻全服世界 Boss 太快被打倒（正式機第 24、25、27、28 場：3、8、27、31 分鐘；HP 幾乎都是捐獻當下的傷害扣掉的）：
   捐獻當下的傷害減半（每積分 2 → 1）、前線每小時的基礎傷害提高、HP 提高，讓前線作戰變成主要傷害。
   用第 17～28 場的實際捐獻重播：深淵魔龍約 1～2.5 小時、遠古泰坦約 2 小時擊敗，每一場都打得倒。
   補給目標、可捐物品、獎勵不變。只改目前仍是舊數值的排程，以及還沒開始、沒有人捐獻過的那一場。

降版：活動改回原本的 7 個並刪除三個欄位（管理員另外用新效果建立的活動，會因為沒有效果而停用）；
Boss 的數值改回原本的（同樣只改還沒開始的那一場）。
"""

import json

import sqlalchemy as sa
from alembic import op

revision = "0069"
down_revision = "0068"
branch_labels = None
depends_on = None

COLUMNS = {"craft_cut_pct": 50, "lab_time_pct": 50, "fish_luck_bp": 1000}  # 欄位：上限
EFFECTS = {"sell_price_pct": 100, "grow_reduction_pct": 0, "quality_bonus_bp": 0, "mutation_bonus_bp": 0,
           "harvest_bonus_pct": 0, "free_water": 0, "harvest_loss": 0}  # 原有的效果與沒有效果的值

# (星期, 名稱, 說明, 效果)
OLD_EVENTS = [
    (1, "☀️ 晴朗好天氣", "陽光充足、土壤濕潤，今天種下的作物不用澆水就會開始生長。", {"free_water": 1}),
    (2, "🌬️ 大風來襲", "強風吹過農場，收成時每格作物會被吹走 1 個（至少保留 1 個）。", {"harvest_loss": 1}),
    (4, "🌧️ 及時雨", "一場好雨，今天澆水的作物生長時間減少 20%。", {"grow_reduction_pct": 20}),
    (8, "📈 市集熱絡", "城裡的商人都來了，今天販售農作物售價 ×1.2。", {"sell_price_pct": 120}),
    (16, "🐝 蜜蜂授粉", "蜜蜂忙著授粉，今天種下的作物收成 +20%。", {"harvest_bonus_pct": 20}),
    (32, "🌈 彩虹日", "彩虹帶來好運，今天種下的作物品質加成 +5%、突變機率 +2%。",
     {"quality_bonus_bp": 500, "mutation_bonus_bp": 200}),
    (64, "🎉 豐收慶典", "週末慶典！今天種下的作物不用澆水，販售售價 ×1.1。", {"free_water": 1, "sell_price_pct": 110}),
]
NEW_EVENTS = [
    (1, "🧪 研究衝刺日", "研究員通宵加班，今天開始的育苗、雜交與突變研究，時間都少 25%。", {"lab_time_pct": 25}),
    (2, "🐛 蟲害警報", "害蟲啃掉弱小的作物，收成時每格少 1 個（至少保留 1 個）；撐過來的都是好苗，今天種下的作物品質加成 +8%。",
     {"harvest_loss": 1, "quality_bonus_bp": 800}),
    (4, "⚙️ 工坊趕工日", "工坊燈火通明，今天開始的加工時間少 25%，澆水的作物生長時間也少 10%。",
     {"craft_cut_pct": 25, "grow_reduction_pct": 10}),
    (8, "🐟 魚群洄游", "大批魚群游過，今天釣到稀有、史詩、傳說魚的機率都提高，自動釣魚機也適用。", {"fish_luck_bp": 400}),
    (16, "🌕 滿月之夜", "月光灑滿農田，今天種下的作物突變機率 +3%。", {"mutation_bonus_bp": 300}),
    (32, "🚚 收購車進村", "收購車開進村子搶貨，今天販售農作物售價 ×1.2。", {"sell_price_pct": 120}),
    (64, "🥁 全村總動員", "全村一起下田，今天種下的作物不用澆水，收成數量 +20%。", {"free_water": 1, "harvest_bonus_pct": 20}),
]

# 名稱：(HP, 每積分立即傷害, 每小時基礎傷害)
OLD_BOSS = {"深淵魔龍": (15_000, 2, 1500), "遠古泰坦": (45_000, 2, 1500)}
NEW_BOSS = {"深淵魔龍": (25_000, 1, 4000), "遠古泰坦": (80_000, 1, 9000)}


def _swap_events(conn, before, after, effects) -> None:
    for (mask, old_name, _, _), (_, name, desc, values) in zip(before, after, strict=True):
        cols = {**effects, **values}
        conn.execute(sa.text(
            "UPDATE game_events SET name = :name, description = :descr, updated_at = now(), "
            + ", ".join(f"{k} = :{k}" for k in cols)
            + " WHERE created_by = 'system' AND schedule_type = 'weekly' AND weekdays = :mask AND name = :old"),
            {**cols, "name": name, "descr": desc, "mask": mask, "old": old_name})


def _tune_boss(conn, before, after) -> None:
    for name, (hp, instant, base) in after.items():
        old_hp, old_instant, old_base = before[name]

        def new_settings(raw):
            """仍是舊數值時回傳新的設定（JSON 字串）；管理員改過的回傳 None。"""
            s = json.loads(raw) if isinstance(raw, str) else dict(raw)
            if (s.get("instant_damage_per_point"), s.get("base_damage_per_hour")) != (old_instant, old_base):
                return None
            s["instant_damage_per_point"], s["base_damage_per_hour"] = instant, base
            return json.dumps(s, ensure_ascii=False)

        for r in conn.execute(sa.text(
                "SELECT id, settings FROM world_boss_schedules WHERE name = :n AND group_id IS NULL AND max_hp = :hp"),
                {"n": name, "hp": old_hp}).mappings().all():
            if settings := new_settings(r["settings"]):
                conn.execute(sa.text("UPDATE world_boss_schedules SET max_hp = :hp, settings = CAST(:s AS json), "
                                     "updated_at = now() WHERE id = :id"), {"hp": hp, "s": settings, "id": r["id"]})
        # 下一場在上一場結束時就建立好了（設定是快照），還沒開始的也要一起改
        for r in conn.execute(sa.text(
                "SELECT id, settings FROM world_boss_events e WHERE name = :n AND group_id IS NULL AND schedule_id IS NOT NULL "
                "AND status = 'active' AND starts_at > now() AND max_hp = :hp AND hp = max_hp "
                "AND NOT EXISTS (SELECT 1 FROM world_boss_contributions c WHERE c.event_id = e.id) FOR UPDATE"),
                {"n": name, "hp": old_hp}).mappings().all():
            if settings := new_settings(r["settings"]):
                conn.execute(sa.text("UPDATE world_boss_events SET max_hp = :hp, hp = :hp, settings = CAST(:s AS json), "
                                     "updated_at = now() WHERE id = :id"), {"hp": hp, "s": settings, "id": r["id"]})


def upgrade() -> None:
    for col, high in COLUMNS.items():
        op.add_column("game_events", sa.Column(col, sa.Integer(), nullable=False, server_default=sa.text("0")))
        op.create_check_constraint(op.f(f"ck_game_events_{col}_range"), "game_events", f"{col} >= 0 AND {col} <= {high}")
    conn = op.get_bind()
    _swap_events(conn, OLD_EVENTS, NEW_EVENTS, {**EFFECTS, **dict.fromkeys(COLUMNS, 0)})
    _tune_boss(conn, OLD_BOSS, NEW_BOSS)


def downgrade() -> None:
    conn = op.get_bind()
    _tune_boss(conn, NEW_BOSS, OLD_BOSS)
    _swap_events(conn, NEW_EVENTS, OLD_EVENTS, {**EFFECTS, **dict.fromkeys(COLUMNS, 0)})
    # 只有新效果的活動，刪除欄位後就沒有任何效果：停用
    conn.execute(sa.text("UPDATE game_events SET enabled = false, updated_at = now() WHERE enabled AND "
                         + " AND ".join(f"{k} = {v}" for k, v in EFFECTS.items())))
    for col in COLUMNS:
        op.drop_constraint(op.f(f"ck_game_events_{col}_range"), "game_events", type_="check")
        op.drop_column("game_events", col)
