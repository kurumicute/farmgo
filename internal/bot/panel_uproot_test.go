package bot

// 剷除作物頁的面板測試（2026-12-06）：勾選後要按紅色確認按鈕才剷除，不退種子。

import (
	"slices"
	"strings"
	"testing"
)

func TestUprootPanel(t *testing.T) {
	e := setup(t)
	p := e.makePlayer(alice, guildA, "阿明")
	pid := p.panel.playerID
	e.waterWheat(p) // 4 格小麥，澆過水
	seeds := e.scalar("SELECT coalesce(sum(quantity), 0) FROM inventory_items i JOIN farms f ON f.id = i.farm_id WHERE f.player_id = $1 AND item_code = 'seed_wheat'", pid)
	p.click("剷除作物")
	contains(t, p.Text, "剷除作物", "不退種子")
	if slices.ContainsFunc(p.labels(), func(l string) bool { return strings.Contains(l, "確定剷除") }) {
		t.Fatal("還沒勾選不顯示確認按鈕")
	}
	p.chooseMany("勾選要剷除的土地", []string{"1", "3"})
	contains(t, p.Text, "要剷除的 2 格", "#1", "#3")
	p.click("確定剷除 2 格")
	contains(t, p.Text, "已剷除第 1 格小麥、第 3 格小麥")
	if n := e.scalar("SELECT count(*) FROM farm_plots pl JOIN farms f ON f.id = pl.farm_id WHERE f.player_id = $1 AND crop_type_id IS NOT NULL", pid); n != int64(2) {
		t.Fatal("剩 2 格", n)
	}
	if after := e.scalar("SELECT coalesce(sum(quantity), 0) FROM inventory_items i JOIN farms f ON f.id = i.farm_id WHERE f.player_id = $1 AND item_code = 'seed_wheat'", pid); after != seeds {
		t.Fatal("不退種子", seeds, after)
	}
	e.checkLedger()
}
