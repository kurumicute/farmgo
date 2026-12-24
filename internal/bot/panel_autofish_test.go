package bot

// 自動釣魚機的狀態與魚簍升級（Go 版新增，2026-11-15）。

import (
	"context"
	"fmt"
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
