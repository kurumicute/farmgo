package services

// 回歸禮包與回歸 7 日禮（Go 版新增，2026-12-04）。

import (
	"strings"
	"testing"
)

// veteran 符合回歸禮包門檻的玩家：農場 Lv.5、建立 30 天、累計簽到 10 天。
func (e *env) veteran() int64 {
	pid := e.player()
	e.exec("UPDATE farms SET level = 5, created_at = $2 WHERE player_id = $1", pid, e.clock.Now().AddDate(0, 0, -30))
	e.exec(`INSERT INTO daily_checkins (farm_id, day, streak, gold, items, created_at)
		SELECT f.id, ($2::date - g), 1, 0, '{}', $3 FROM farms f, generate_series(1, 10) g WHERE f.player_id = $1`,
		pid, e.clock.Now(), e.clock.Now())
	return pid
}

func (e *env) welcome(pid int64) string {
	return strings.Join(must[WelcomeBack](e.t)(e.p.WelcomeBack(e.ctx, pid)).Lines, "\n")
}

func TestComebackGiftAndTrack(t *testing.T) {
	e := setup(t)
	pid := e.veteran()
	e.welcome(pid)                   // 打開面板，記下上線時間
	e.grow(pid, 1, "strawberry")     // 離開期間會乾枯
	e.clock.Advance(6*day + 23*3600) // 6 天 23 小時：還不到 7 天
	if text := e.welcome(pid); strings.Contains(text, "🎁") {
		t.Fatal("不到 7 天不送禮包：", text)
	}

	e.clock.Advance(8 * day)
	gold, fert, seeds := e.gold(pid), e.qty(pid, "fertilizer"), e.qty(pid, "seed_strawberry")
	text := e.welcome(pid)
	if !strings.Contains(text, "🎁 歡迎回來！你離開了 8 天，送你「回歸禮包」") || !strings.Contains(text, "🧹 幫你清掉 1 格乾枯作物，退回種子 ×1") ||
		!strings.Contains(text, "📅 回歸 7 日禮") {
		t.Fatal(text)
	}
	// 回歸禮包：3,000 + Lv.5 × 100 = 3,500 金、化肥 ×10；乾枯的草莓退 1 顆種子
	if got := e.gold(pid) - gold; got != 3_500 {
		t.Fatal("金幣", got)
	}
	if e.qty(pid, "fertilizer")-fert != 10 || e.qty(pid, "seed_strawberry")-seeds != 1 {
		t.Fatal("道具或種子")
	}
	if e.status(pid).Plots[0].CropCode != nil {
		t.Fatal("乾枯作物要清掉")
	}
	if e.scalar("SELECT count(*) FROM farm_effects f JOIN farms m ON m.id = f.farm_id WHERE m.player_id = $1 AND f.effect_code IN ('sprinkler', 'storm_guard')", pid) != 2 {
		t.Fatal("灑水器與雨衣稻草人效果")
	}
	if e.welcome(pid) != "" {
		t.Fatal("同一天再打開不會再送，7 日禮也是隔天才能領")
	}

	// 回歸 7 日禮：隔天第 1 格 500 金；同一天只能領一次
	e.clock.Advance(day)
	gold = e.gold(pid)
	if text := e.welcome(pid); !strings.Contains(text, "🎁 回歸 7 日禮第 1／7 格：金幣 +500") {
		t.Fatal(text)
	}
	if e.gold(pid)-gold != 500 || strings.Contains(e.welcome(pid), "回歸 7 日禮") {
		t.Fatal("第 1 格只領一次")
	}
	// 中間斷掉 3 天：接著領第 2 格（化肥 ×5）；離開 3 天不到 7 天，也還在 45 天冷卻內，不會再送禮包
	e.clock.Advance(3 * day)
	if text := e.welcome(pid); !strings.Contains(text, "第 2／7 格") || strings.Contains(text, "送你「") { // 一般的離線摘要也有「歡迎回來」，只檢查禮包
		t.Fatal(text)
	}
	// 冷卻中：離開 10 天回來不送禮包（7 日禮期限 14 天也過了）
	e.clock.Advance(10 * day)
	if text := e.welcome(pid); strings.Contains(text, "🎁") {
		t.Fatal("45 天內不再送禮包、7 日禮過期：", text)
	}
	// 冷卻過了，離開 30 天以上：老朋友禮包＋名牌
	e.clock.Advance(40 * day)
	if text := e.welcome(pid); !strings.Contains(text, "「老朋友禮包」") || !strings.Contains(text, "🕊️ 歸來者") {
		t.Fatal(text)
	}
	if e.scalar("SELECT count(*) FROM game_transactions g JOIN farms f ON f.id = g.farm_id WHERE f.player_id = $1 AND g.event_type = 'checkin_reward' AND g.description LIKE '老朋友禮包%'", pid) == 0 {
		t.Fatal("禮包記成 checkin_reward")
	}
	e.invariant()
}

func TestComebackRequiresVeteran(t *testing.T) {
	e := setup(t)
	pid := e.player() // Lv.1、剛建立、沒有簽到
	e.welcome(pid)
	e.clock.Advance(20 * day)
	if text := e.welcome(pid); strings.Contains(text, "🎁") {
		t.Fatal("新玩家不送回歸禮包：", text)
	}
}
