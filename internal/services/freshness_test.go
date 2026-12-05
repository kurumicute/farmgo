package services

// 新鮮收成（Go 版新增，2026-12-04）：成熟後新鮮期內手動收成，有機率品質提升一級。

import (
	"strings"
	"testing"

	"farmgm/internal/game/featurecfg"
	"farmgm/internal/game/freshness"
)

func TestFreshHarvest(t *testing.T) {
	e := setup(t)
	freshness.TestOff = false
	defer func() { freshness.TestOff = true }()
	// 測試的作物生長時間很短（草莓 600 秒），把最短生長時間改成 0 才有新鮮加成。
	// 要寫進資料庫（管理網站的做法）：只改記憶體的話，定期從資料庫重新讀設定時會被蓋回預設值。
	e.mustFeature(freshness.ConfigKey, featurecfg.Value{"enabled": 1, "window_minutes": 60, "upgrade_pct": 20, "min_grow_minutes": 0})
	pid := e.player()

	// 新鮮期內、擲骰中：品質提升一級
	e.s.FreshRng = func() float64 { return 0 }
	e.grow(pid, 1, "strawberry")
	e.clock.Advance(600 + 60)
	e.exec("UPDATE farm_plots SET quality = 'normal' WHERE plot_number = 1")
	if st := e.status(pid); st.Plots[0].FreshLeft <= 0 || st.Plots[0].FreshLeft > 3600 {
		t.Fatalf("農田狀態要帶新鮮期剩餘秒數：%d", st.Plots[0].FreshLeft)
	}
	if r := e.ok(e.s.HarvestCrop(e.ctx, pid, 1)); !strings.Contains(r.Message, "🌿 新鮮收成，品質提升為優良") {
		t.Fatal(r.Message)
	}
	if e.scalar("SELECT coalesce(sum(quantity), 0) FROM inventory_items WHERE item_code = 'strawberry' AND quality = 'good'") == 0 {
		t.Fatal("新鮮收成後要有優良品質的草莓")
	}

	// 新鮮期內、沒中：只標記新鮮，品質不變
	e.s.FreshRng = func() float64 { return 0.99 }
	e.grow(pid, 1, "strawberry")
	e.clock.Advance(600 + 60)
	e.exec("UPDATE farm_plots SET quality = 'normal' WHERE plot_number = 1")
	if r := e.ok(e.s.HarvestCrop(e.ctx, pid, 1)); !strings.Contains(r.Message, "（🌿 新鮮收成）") || strings.Contains(r.Message, "品質提升") {
		t.Fatal(r.Message)
	}

	// 超過新鮮期：沒有加成
	e.s.FreshRng = func() float64 { return 0 }
	e.grow(pid, 1, "strawberry")
	e.clock.Advance(600 + 3600 + 60)
	e.exec("UPDATE farm_plots SET quality = 'normal' WHERE plot_number = 1")
	if st := e.status(pid); st.Plots[0].FreshLeft != 0 {
		t.Fatal("超過新鮮期剩餘秒數要是 0")
	}
	if r := e.ok(e.s.HarvestCrop(e.ctx, pid, 1)); strings.Contains(r.Message, "新鮮") {
		t.Fatal(r.Message)
	}

	// 一鍵收成的摘要
	e.grow(pid, 1, "strawberry")
	e.clock.Advance(600 + 60)
	e.exec("UPDATE farm_plots SET quality = 'normal' WHERE plot_number = 1")
	if r := e.ok(e.s.HarvestAll(e.ctx, pid)); !strings.Contains(r.Message, "🌿 新鮮收成 1 格，其中 1 格品質提升一級") {
		t.Fatal(r.Message)
	}

	// 生長時間不到門檻的作物沒有加成
	e.mustFeature(freshness.ConfigKey, featurecfg.Value{"enabled": 1, "window_minutes": 60, "upgrade_pct": 100, "min_grow_minutes": 30})
	e.grow(pid, 1, "strawberry")
	e.clock.Advance(600 + 60)
	if r := e.ok(e.s.HarvestCrop(e.ctx, pid, 1)); strings.Contains(r.Message, "新鮮") {
		t.Fatal("草莓 10 分鐘，不到 30 分鐘門檻：", r.Message)
	}
	e.invariant()
}
