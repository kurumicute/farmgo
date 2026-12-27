package bot

// 剷除作物頁的面板測試（2026-12-06）：勾選後要按紅色確認按鈕才剷除，不退種子。

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"farmgm/i18n"
	"farmgm/internal/game/balance"
	"farmgm/internal/game/rules"
	"farmgm/internal/services"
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

// TestRareShovelPanel 只要珍稀鏟（2026-12-27）：剷除頁上面選要留下的品質、特殊變種，按一下就把其他的全部剷掉。
func TestRareShovelPanel(t *testing.T) {
	e := setup(t)
	p := e.makePlayer(alice, guildA, "阿明")
	pid := p.panel.playerID
	e.waterWheat(p) // 4 格小麥，澆過水
	e.exec("UPDATE farm_plots SET quality = CASE plot_number WHEN 2 THEN 'legendary' ELSE 'normal' END, mutation = CASE plot_number WHEN 3 THEN 'golden' ELSE 'none' END WHERE crop_type_id IS NOT NULL")
	p.goPage("uproot")
	contains(t, p.Text, "商店的「只要珍稀鏟」（100,000 金）")
	if p.selectMenu("要留下哪些品質") != nil {
		t.Fatal("沒有鏟子時不顯示選單")
	}
	gold := 150_000
	must[services.FarmValues](t)(e.admin.SetFarmValues(e.ctx, "root", pid, &gold, nil))
	p.goPage("shop")
	p.click("工具與倉庫")
	p.choose("選擇要買的商品", "item:rare_shovel")
	p.click("確認購買")
	contains(t, p.Text, "已購買 1 個只要珍稀鏟", "剷除作物")
	p.goPage("backpack")
	if slices.ContainsFunc(p.labels(), func(l string) bool { return strings.Contains(l, "只要珍稀鏟：") }) {
		t.Fatal("沒有開關")
	}
	p.click("只要珍稀鏟")
	contains(t, p.Text, "留下：稀有品質、傳說品質、巨型作物", "會剷掉 **2** 格", "小麥 ×2（#1、#4）")
	p.chooseMany("要留下哪些品質", []string{"m:golden"})
	contains(t, p.Text, "會留下：黃金作物", "會剷掉 **3** 格", "#1、#2、#4")
	p.selectMenu("勾選要剷除的土地") // 還是可以自己勾
	p.click("一次剷掉 3 格")
	contains(t, p.Text, "一次剷掉 3 格（小麥×3）", "現在沒有要剷掉的作物")
	if n := e.scalar("SELECT count(*) FROM farm_plots pl JOIN farms f ON f.id = pl.farm_id WHERE f.player_id = $1 AND mutation = 'golden'", pid); n != int64(1) {
		t.Fatal(n)
	}
	e.checkLedger()
}

// TestRareShovelTranslated 剷除頁（有、沒有只要珍稀鏟）的中英文，英文不留中文。
func TestRareShovelTranslated(t *testing.T) {
	code, name, now := "wheat", "小麥", time.Date(2026, 12, 27, 4, 0, 0, 0, time.UTC)
	normal, rare, none := "normal", "rare", "none"
	d := uprootData{status: services.FarmStatus{Now: now}}
	for n, x := range []struct {
		state   rules.PlotState
		quality *string
	}{{rules.PlotGrowing, &normal}, {rules.PlotWaitingWater, &rare}, {rules.PlotReady, &normal}, {rules.PlotWithered, &rare}} {
		d.status.Plots = append(d.status.Plots, services.PlotInfo{PlotNumber: n + 1, State: x.state, CropCode: &code, CropName: &name,
			PlantedAt: &now, WateredAt: &now, ReadyAt: &now, RemainingSeconds: 600, Quality: x.quality, Mutation: &none})
	}
	owned, idle := d, d
	owned.shovel = services.RareShovelView{Owned: true, Options: services.ShovelChoices(), Uproot: []int{1, 4}, Kept: 1, Ready: 1, Lab: 1}
	idle.shovel = services.RareShovelView{Owned: true, Options: services.ShovelChoices(), Kept: 4}
	for i := range owned.shovel.Options {
		owned.shovel.Options[i].Selected, idle.shovel.Options[i].Selected = true, true
	}
	for _, lang := range []string{i18n.Default, i18n.English} {
		for label, data := range map[string]uprootData{"沒有鏟子": d, "有鏟子": owned, "沒有要剷的": idle} {
			p := offlinePanel(lang)
			e, err := p.buildUproot(context.Background(), data)
			if err != nil {
				t.Fatal(err)
			}
			checkEnglish(t, lang, label, pageText(t, p, e))
		}
		for _, text := range []string{"到「🌱 農田」→「🪓 剷除作物」使用。", "你還沒有只要珍稀鏟。", "至少要選一種留下的品質或特殊變種。",
			"⛏️ 只要珍稀鏟會留下：%s，其他的按「一次剷掉」就剷光。", "⛏️ 一次剷掉 %d 格（%s），土地恢復為空地，不退種子。",
			balance.Items[balance.ToolRareShovel].Name, balance.Items[balance.ToolRareShovel].Desc} {
			checkEnglish(t, lang, text, i18n.Text(lang, text))
		}
	}
}
