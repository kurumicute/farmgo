package bot

// 自動釣魚機的狀態與魚簍升級（Go 版新增，2026-11-15）。

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"farmgm/i18n"
	"farmgm/internal/bot/ui"
	"farmgm/internal/game/autofish"
	"farmgm/internal/game/balance"
	"farmgm/internal/game/exploration"
	"farmgm/internal/game/fishing"
	"farmgm/internal/services"
)

func TestAutoFisherAndBasketUpgradePanel(t *testing.T) {
	e := setup(t)
	p := e.makePlayer(alice, guildA, "阿明")
	pid := p.panel.playerID
	e.admin.AutoFishRng = func() float64 { return 0.3 }
	e.setGold(pid, 300_000)
	if _, err := e.admin.BuyItem(e.ctx, pid, balance.ToolAutoFisher, 1); err != nil {
		t.Fatal(err)
	}
	p.goPage("fishing")
	contains(t, p.Text, "🤖 自動釣魚機（每 5 分鐘 1 條）：⏸️ 沒有裝備魚餌，暫停中")
	for _, g := range []struct {
		code string
		qty  int
	}{{"bamboo_rod", 1}, {"basic_line", 1}, {"worm_bait", 20}} {
		if _, err := e.admin.BuyFishingGear(e.ctx, pid, g.code, g.qty); err != nil {
			t.Fatal(err)
		}
	}
	p.goPage("fishing")
	contains(t, p.Text, "🧺 魚簍：**0 / 20**")
	if strings.Contains(p.Text, "運作中") { // 面板精簡（2026-12-21）：釣魚中心只在釣魚機有狀況時顯示，平常的狀態在「🤖 釣魚機」頁
		t.Fatal(p.Text)
	}
	p.goPage("autofisher")
	contains(t, p.Text, "🤖 自動釣魚機（每 5 分鐘 1 條）：運作中，下一條", "還能釣 **20** 條")
	e.clock.Advance((10 * time.Minute).Seconds())
	p.goPage("fishing")
	contains(t, p.Text, "🤖 自動釣魚機釣到 2 條魚（用掉 2 個魚餌），已放進魚簍。", "🧺 魚簍：**2 / 20**")
	p.goPage("autofisher")
	contains(t, p.Text, "還能釣 **18** 條")
	// 加速：按兩次確認（2026-12-21 起在「🤖 釣魚機」頁）
	p.goPage("fishing")
	p.click("釣魚機")
	contains(t, p.Text, "🤖 ✦ 自動釣魚機 ✦", "導航模組 I", "🔧 組件")
	p.click("釣魚機加速（4 分鐘，50,000 金）")
	contains(t, p.Text, "再按一次「確認加速」")
	p.click("確認加速")
	contains(t, p.Text, "每 5 分鐘 → 每 **4** 分鐘")
	p.goPage("autofisher")
	contains(t, p.Text, "🤖 自動釣魚機（每 4 分鐘 1 條）")

	p.goPage("fish_basket")
	contains(t, p.Text, "🧺 **2 / 20** 隻", "🤖 自動釣魚機")
	p.click("升級魚簍（40 格，30,000 金）")
	contains(t, p.Text, "再按一次「確認升級魚簍」")
	p.click("確認升級魚簍")
	contains(t, p.Text, "魚簍升級：20 → **40** 格")
	p.goPage("fish_basket")
	contains(t, p.Text, "🧺 **2 / 40** 隻")
	if p.button("升級魚簍（60 格，50,000 金）") == nil {
		t.Fatal("下一級的按鈕")
	}
	e.checkLedger()
}

// 🤖 釣魚機頁（2026-12-21 第 4 批）：繁中、英文都要能顯示，英文不留中文。
func TestAutoFisherPageTranslated(t *testing.T) {
	next := time.Date(2026, 12, 21, 4, 0, 0, 0, time.UTC)
	have := map[string]int{exploration.FishGearPart: 25, exploration.FishMotor: 3}
	base := services.AutoFishStatus{Owned: true, Enabled: true, Interval: 3 * time.Minute, NextAt: &next, BaitName: "蚯蚓", BaitLeft: 40,
		NextSpeedMinutes: 3, NextSpeedPrice: 120_000}
	coast := base
	coast.Spot, coast.SpotLabel, coast.PricePct, coast.Modules = 1, fishing.SpotLabel(1), 60, []string{autofish.ModNav1}
	coast.Caught, coast.BaitUsed, coast.BaitSaved = 4, 3, 1
	sea := coast
	sea.Spot, sea.SpotLabel, sea.Interval, sea.Fuel, sea.FuelUsed = 2, fishing.SpotLabel(2), 15*time.Minute, 100, 400
	sea.Modules = []string{autofish.ModNav1, autofish.ModNav2}
	noBait, noFuel := sea, sea
	noBait.NeedSeaBait, noBait.NextAt = true, nil
	noFuel.NoFuel, noFuel.NextAt = true, nil
	statuses := []services.AutoFishStatus{{}, base, coast, sea, noBait, noFuel}
	notes := []string{"🔧 裝上🧭 導航模組 I（花費 300,000 金幣）：釣魚機可以去 🌊 海岸。\n用「📍 釣魚機的釣點」選單切換到 🌊 海岸。",
		"🔧 裝上🧭 導航模組 II（花費 1,000,000 金幣）：釣魚機可以去 ⛵ 外海（每 10 分鐘 1 條，加速滿級 6 分鐘；每條油錢 100）。\n用「📍 釣魚機的釣點」選單切換到 ⛵ 外海（要裝 🦑 深海誘餌以上）。",
		"🤖 釣魚機移到⛵ 外海：每 6 分鐘 1 條，售價 60%，每條油錢 100 金幣。", "釣魚機到不了 🌀 深海，深海只能自己出航。",
		"釣魚機要裝🧭 導航模組 II才能去⛵ 外海。", "釣魚機已經在🌊 海岸了。", "要先裝 🧭 導航模組 I 才能裝導航模組 II。",
		"❄️ 冷藏模組已經裝上了。", "🔩 防鏽齒輪不夠：要 20 個，目前 3 個。", "金幣不足：要 300,000，目前只有 3,000。", "這不是可以組裝的組件。", "這不是釣魚機可以去的釣點。",
		"🔩 防鏽齒輪 撿到 1 個（共 4 個，組裝釣魚機組件用）"}
	for _, lang := range []string{i18n.Default, "en"} {
		for i, a := range statuses {
			p := offlinePanel(lang)
			if i == 2 {
				p.confirm = "module:" + autofish.ModBaitSaver
			}
			v := services.AutoFisherView{Status: a, Gold: 900_000, Modules: services.AutoFisherModuleViews(context.Background(), a.Modules, 900_000, have)}
			for _, code := range autofish.PartOrder {
				v.Parts = append(v.Parts, services.AutoFishPart{Code: code, Label: autofish.PartLabel(code), Have: have[code]})
			}
			for _, s := range []int{0, 1, 2} {
				v.Spots = append(v.Spots, services.AutoFishSpotOption{Spot: s, Label: fishing.SpotLabel(s), Unlocked: true, Current: s == a.Spot})
			}
			e, err := p.buildAutoFisher(context.Background(), v)
			if err != nil {
				t.Fatal(err)
			}
			checkEnglish(t, lang, fmt.Sprint("釣魚機 ", i), pageText(t, p, e))
		}
		for _, n := range notes {
			p := offlinePanel(lang)
			checkEnglish(t, lang, "訊息", pageText(t, p, &ui.Embed{Description: n}))
		}
	}
}

// TestAutoFisherModulesStayListed 裝完導航 II 後金幣、零件不夠時，組裝選單還在，並寫明還差什麼；加速滿級也留著說明（2027-01-01 玩家反映按鈕不見）。
func TestAutoFisherModulesStayListed(t *testing.T) {
	e := setup(t)
	p := e.makePlayer(alice, guildA, "阿明")
	pid := p.panel.playerID
	e.exec("UPDATE farms SET level = 30 WHERE player_id = $1", pid)
	e.setGold(pid, 5_000_000)
	if _, err := e.admin.BuyItem(e.ctx, pid, balance.ToolAutoFisher, 1); err != nil {
		t.Fatal(err)
	}
	p.goPage("autofisher")
	if got := p.options("組裝組件"); !slices.Equal(got, autofish.ModuleOrder) { // 一個零件都沒有也看得到全部組件
		t.Fatal(got)
	}
	notContains(t, strings.Join(p.labels(), ","), "已滿級")
	e.exec(`UPDATE farm_tools SET settings = (coalesce(settings::jsonb, '{}') || '{"modules": ["nav1"], "speed_level": 2}')::json WHERE tool_code = 'auto_fisher'`)
	qty := func(code string, n int) {
		if _, err := e.admin.SetInventory(e.ctx, "test", pid, code, "normal", "none", n); err != nil {
			t.Fatal(err)
		}
	}
	qty(exploration.FishGearPart, 10)
	qty(exploration.FishMotor, 11)
	qty(exploration.FishCore, 5)
	e.setGold(pid, 1_011_408)
	p.goPage("autofisher")
	p.choose("組裝組件", autofish.ModNav2)
	p.click("確認組裝")
	contains(t, p.Text, "裝上🧭 導航模組 II")
	if g := e.gold(pid); g != 11_408 {
		t.Fatal(g)
	}

	p.goPage("autofisher")
	if got := p.options("組裝組件"); !slices.Equal(got, []string{autofish.ModBaitSaver, autofish.ModFuelSaver, autofish.ModCold}) {
		t.Fatal(got)
	}
	if o := p.selectMenu("組裝組件").Options[0]; o.Emoji != "🔒" || o.Description != "還差 💰 388,592、🔩 防鏽齒輪 ×10、⚙️ 防水馬達 ×9" {
		t.Fatalf("%+v", o)
	}
	if b := p.button("釣魚機加速已滿級"); !b.Disabled {
		t.Fatal("滿級的按鈕不能按")
	}
	p.choose("組裝組件", autofish.ModBaitSaver) // 還不能組裝：說明差什麼，不會出現確認按鈕
	contains(t, p.Text, "還不能組裝🪱 省餌模組：還差 💰 388,592")
	notContains(t, strings.Join(p.labels(), ","), "確認組裝")

	e.setGold(pid, 900_000) // 湊齊了就和以前一樣可以組裝；確認時不放滿級按鈕
	qty(exploration.FishGearPart, 10)
	qty(exploration.FishMotor, 10)
	p.goPage("autofisher")
	if o := p.selectMenu("組裝組件").Options[0]; o.Emoji != "🔧" {
		t.Fatalf("%+v", o)
	}
	p.choose("組裝組件", autofish.ModBaitSaver)
	notContains(t, strings.Join(p.labels(), ","), "已滿級")
	p.click("確認組裝")
	contains(t, p.Text, "裝上🪱 省餌模組")
	e.exec(`UPDATE farm_tools SET settings = (settings::jsonb || '{"modules": ["nav1", "bait_saver", "fuel_saver", "nav2", "cold"]}')::json WHERE tool_code = 'auto_fisher'`)
	p.goPage("autofisher")
	for _, s := range p.panel.View.Selects() {
		if strings.Contains(s.Placeholder, "組裝組件") {
			t.Fatal("全部裝好就不用再列")
		}
	}
	e.checkLedger()
}
