"""world boss: second global schedule (遠古泰坦)

Revision ID: 0062
Revises: 0061
Create Date: 2026-12-21

Go 版新增（使用者要求）：全服第二隻固定出現的世界 Boss「遠古泰坦」，與深淵魔龍同時出現，玩家可以兩隻一起打
（面板「🔀 切換世界 Boss」切換；捐獻上限、排行與領獎都是每場分開算）。
- 出現時間與深淵魔龍相同：直接複製深淵魔龍排程的起始日期、間隔、時分與持續時間（正式機為每 2 天 21:00、3 小時）。
- 難度約 20 人才能擊敗：HP 45,000，補給目標為深淵魔龍的 2.5 倍。依正式機第 17–24 場的捐獻（每人每場平均約 450 積分）
  模擬：20 人約 80 分鐘擊敗，18 人約 2.5 小時，15 人以下打不倒（深淵魔龍同樣模擬 7 人約 55 分鐘，與實際相符）。
- 其他設定（基礎傷害、可捐獻物品與積分、捐獻限制）照抄深淵魔龍目前的設定。
- 獎勵（使用者決定，2026-12-21）：大獎集中在擊敗，沒擊敗只有安慰獎；以稀有素材（古木核心、機械核心、水晶）為主。
  參與門檻 100 分、貢獻達標 300 分，擊敗時前 3 名獲得稱號「泰坦終結者」。
找不到深淵魔龍排程（例如被管理員刪除）時改用 0020 寫入的時間與設定。之後可在管理網站的排程中修改。

降版：結束還沒結束的那一場並刪除這個排程；已產生的活動與捐獻、領獎紀錄保留（schedule_id 設為 NULL）。
"""

import json
import math

import sqlalchemy as sa
from alembic import op

revision = "0062"
down_revision = "0061"
branch_labels = None
depends_on = None

NAME = "遠古泰坦"
MAX_HP = 45_000
TARGET_MULT = 2.5
CREATED_BY = "migration-0062"


def _r(gold: int, **items: int) -> dict:
    return {"gold": gold, "items": items}


REWARDS = {
    "min_points": 100,
    "victory": _r(20_000, crystal=3, ancient_core=1, hourglass=3),          # 擊敗：每位達門檻的玩家
    "participation": _r(6_000, crystal=1),                                # 沒擊敗：安慰獎
    "bonus_points": 300,
    "bonus": _r(10_000, machine_core=1, crystal=2),                         # 個人積分 ≥ 300
    "rank": [
        _r(50_000, ancient_core=2, machine_core=2, crystal=3, hourglass=5),  # 第 1 名
        _r(35_000, ancient_core=1, machine_core=2, crystal=2),               # 第 2 名
        _r(25_000, ancient_core=1, machine_core=1, crystal=1),               # 第 3 名
        _r(15_000, ancient_core=1, crystal=2),                               # 第 4 名
        _r(15_000, ancient_core=1, crystal=2),                               # 第 5 名
    ] + [_r(8_000, crystal=2, gear=2) for _ in range(5)],                    # 第 6–10 名
    "title": "泰坦終結者",
    "title_top": 3,
}

# 找不到深淵魔龍排程時使用（與 0020 寫入的數值相同）
FALLBACK_TIMES = {"interval_days": 2, "spawn_hour": 21, "spawn_minute": 0, "anchor_date": "2026-11-04",
                  "duration_minutes": 180}
FALLBACK_SETTINGS = {
    "base_damage_per_hour": 1500, "instant_damage_per_point": 2, "gold_per_point": 10,
    "crop_supply": "food", "fish_supply": "combat",
    "supply_targets": {"food": 1000, "medical": 600, "combat": 700, "equipment": 800},
    "effects": {"ratio_cap_pct": 150, "base_uptime_pct": 30, "medical_recovery_pct": 50, "combat_attack_pct": 100,
                "equipment_attack_pct": 50},
    "limits": {"per_item_max": 200, "per_action_max": 99},
    "items": {
        "herb": {"supply": "medical", "points": 6}, "egg": {"supply": "medical", "points": 3},
        "milk": {"supply": "medical", "points": 6}, "strawberry_jam": {"supply": "medical", "points": 30},
        "flour": {"supply": "combat", "points": 5}, "bread": {"supply": "combat", "points": 20},
        "wool": {"supply": "equipment", "points": 12}, "wood": {"supply": "equipment", "points": 2},
        "stone": {"supply": "equipment", "points": 2}, "copper_ore": {"supply": "equipment", "points": 3},
        "resin": {"supply": "equipment", "points": 2}, "iron_ore": {"supply": "equipment", "points": 6},
        "gear": {"supply": "equipment", "points": 12}, "crystal": {"supply": "equipment", "points": 15},
        "ancient_core": {"supply": "equipment", "points": 40}, "machine_core": {"supply": "equipment", "points": 40},
    },
}

TARGET_MAX = 100_000_000  # game/worldboss TargetRange


def upgrade() -> None:
    conn = op.get_bind()
    if conn.execute(sa.text("SELECT 1 FROM world_boss_schedules WHERE name = :n AND group_id IS NULL"),
                    {"n": NAME}).first():
        return  # 已經有同名的全服排程（例如管理員先手動建立）：不重複建立
    row = conn.execute(sa.text(
        "SELECT interval_days, spawn_hour, spawn_minute, anchor_date, duration_minutes, settings "
        "FROM world_boss_schedules WHERE name = '深淵魔龍' AND group_id IS NULL ORDER BY id LIMIT 1")).mappings().first()
    if row:
        times = {k: row[k] for k in ("interval_days", "spawn_hour", "spawn_minute", "duration_minutes")}
        times["anchor_date"] = row["anchor_date"].isoformat()
        settings = row["settings"]
        settings = json.loads(settings) if isinstance(settings, str) else settings
    else:
        times = dict(FALLBACK_TIMES)
        settings = json.loads(json.dumps(FALLBACK_SETTINGS))
    settings["supply_targets"] = {code: min(TARGET_MAX, math.ceil(int(v) * TARGET_MULT))
                                  for code, v in settings["supply_targets"].items()}
    conn.execute(sa.text(
        "INSERT INTO world_boss_schedules (name, group_id, interval_days, spawn_hour, spawn_minute, anchor_date, "
        "duration_minutes, max_hp, settings, rewards, enabled, created_by, created_at, updated_at) VALUES "
        "(:name, NULL, :interval_days, :spawn_hour, :spawn_minute, CAST(:anchor_date AS date), :duration_minutes, "
        ":max_hp, CAST(:settings AS json), CAST(:rewards AS json), true, :created_by, now(), now())"
    ), {**times, "name": NAME, "max_hp": MAX_HP, "created_by": CREATED_BY,
        "settings": json.dumps(settings, ensure_ascii=False), "rewards": json.dumps(REWARDS, ensure_ascii=False)})


def downgrade() -> None:
    # 先結束還沒結束的那一場（schedule_id 變成 NULL 後可能和手動建立的全服活動撞到「同範圍最多一場」的唯一索引）
    op.execute(sa.text(
        "UPDATE world_boss_events SET status = 'ended', end_reason = 'admin', ended_at = now(), settled_at = now(), "
        "paused_at = NULL, updated_at = now() WHERE status <> 'ended' "
        "AND schedule_id IN (SELECT id FROM world_boss_schedules WHERE created_by = :c)").bindparams(c=CREATED_BY))
    op.execute(sa.text("DELETE FROM world_boss_schedules WHERE created_by = :c").bindparams(c=CREATED_BY))
