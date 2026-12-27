package bot

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"farmgm/i18n"
	"farmgm/internal/bot/ui"
	"farmgm/internal/game/boat"
	"farmgm/internal/game/fishing"
	"farmgm/internal/services"
)

// 漁船（2026-12-21）：從釣魚中心進漁船頁、按兩次確認買船，回釣魚中心切換到海岸。
func TestPanelBuyBoatAndSwitchToCoast(t *testing.T) {
	e := setup(t)
	p := e.fisher(alice, "漁夫")
	p.goPage("fishing")
	contains(t, p.Text, "📍 釣點：🏞️ 小溪")
	if p.selectMenu("切換釣點") != nil {
		t.Fatal("沒有漁船時不顯示釣點選單")
	}
	p.click("漁船")
	contains(t, p.Text, "舢舨", "農場 Lv.8")
	gold, level := boat.Price(1), boat.FarmLevel(1)
	must[services.FarmValues](t)(e.admin.SetFarmValues(e.ctx, "test", p.panel.playerID, &gold, &level))
	p.goPage("boat")
	p.click("購買")
	contains(t, p.Text, "再按一次")
	p.click("確定花")
	contains(t, p.Text, "到手了")
	p.goPage("fishing")
	p.choose("切換釣點", "1")
	p.goPage("fishing")
	if !strings.Contains(p.Text, "📍 釣點：**🌊 海岸**") && !strings.Contains(p.Text, "🌊 海岸") {
		t.Fatal(p.Text)
	}
	contains(t, p.Text, "連竿 0")
	// 船上道具（第 3 批）：選要買的道具 → 按數量買 → 用掉
	gold = 10_000
	must[services.FarmValues](t)(e.admin.SetFarmValues(e.ctx, "test", p.panel.playerID, &gold, &level))
	p.goPage("boat")
	contains(t, p.Text, "船上道具", "誘魚粉")
	p.choose("買道具", boat.ItemPowder)
	p.click("買 1 個")
	contains(t, p.Text, "買了")
	p.choose("使用道具", boat.ItemPowder)
	contains(t, p.Text, "撒了誘魚粉", "🍤 剩 60 竿")
	// 自訂數量（2026-12-27 使用者要求）：最多買到金幣用完或 99 個，超過就不執行
	price := boat.ItemPrice(boat.ItemPowder)
	gold = price*7 + price/2
	must[services.FarmValues](t)(e.admin.SetFarmValues(e.ctx, "test", p.panel.playerID, &gold, &level))
	p.goPage("boat")
	p.choose("買道具", boat.ItemPowder)
	if it := p.modal("自訂數量", "8"); !strings.Contains(it.Text(), "請輸入 1–7 的整數") {
		t.Fatal(it.Text())
	}
	p.modal("自訂數量", "7")
	contains(t, p.Text, "買了", "×7")
	p.goPage("boat")
	p.choose("買道具", boat.ItemPowder)
	if b := p.button("自訂數量"); b == nil || !b.Disabled {
		t.Fatal("一個都買不起時不能按", p.labels())
	}
	gold = price * 1000
	must[services.FarmValues](t)(e.admin.SetFarmValues(e.ctx, "test", p.panel.playerID, &gold, &level))
	p.goPage("boat")
	p.choose("買道具", boat.ItemPowder)
	p.modal("自訂數量", "99")
	contains(t, p.Text, "×99")
	// 🛟 保險扣要救哪些稀有度（2026-12-27 使用者要求）
	const clip = "保險扣要救哪些魚"
	p.goPage("boat")
	contains(t, p.Text, "現在會救：🟣 史詩、🟡 傳說")
	p.chooseMany(clip, []string{"rare", "epic", "legendary"})
	contains(t, p.Text, "改成只救：🔵 稀有、🟣 史詩、🟡 傳說", "現在會救：🔵 稀有、🟣 史詩、🟡 傳說")
	p.chooseMany(clip, []string{"rare", "epic", clipNone}) // 剛勾「都不救」
	contains(t, p.Text, "先存著", "現在會救：都不救")
	p.chooseMany(clip, []string{"legendary", clipNone}) // 原本都不救，再勾傳說
	contains(t, p.Text, "現在會救：🟡 傳說")
}

// 漁船頁、釣魚中心的釣點那一行：繁中、英文都要能顯示，英文不留中文（2026-12-21）。
func TestBoatPagesTranslated(t *testing.T) {
	views := map[string]services.BoatView{}
	now := time.Date(2026, 12, 21, 4, 0, 0, 0, time.UTC)
	lamp := now.Add(20 * time.Minute)
	active := services.BoatItemsState{PowderLeft: 42, LampUntil: &lamp, IceUntil: &lamp, MasterLeft: 12, TridentLeft: 3, LuckyFloat: true, Clips: 2, ClipFor: []string{"epic", "legendary"},
		DolphinLeft: 3, JellyLeft: 2, SchoolLeft: 4, Gull: true, Rainbow: true, DealerUntil: &lamp} // 隨機事件（第 5-1 批）
	for _, lv := range []int{0, 1, 2, 5} {
		v := services.BoatView{Level: lv, Label: boat.Label(lv), Spot: 1, SpotLabel: fishing.SpotLabel(1), Streak: 3, StreakPct: 6,
			FarmLevel: 11, Gold: 120_000, Levels: services.BoatLevelInfos(lv), Reason: "🚤 快艇要農場 Lv.11（目前 Lv.10）。"}
		// 船上道具（第 3 批）：每種道具都有 1 個，限時道具都開著（使用選單會列出不能用的原因以外的道具）
		have := map[string]int{}
		for _, code := range append(append([]string{}, boat.ShopItems...), boat.BottleItems...) {
			have[code] = 1
		}
		st := boat.State{Level: lv, TripStart: now.Add(-time.Hour), TripSpot: 2}
		v.Items, v.Active, v.TimedSlots = services.BoatItemViews(context.Background(), st, have, now), active, boat.TimedSlots(lv)
		if lv < boat.MaxLevel {
			v.Next = &v.Levels[lv]
			v.MaterialHave = 4
		}
		views[fmt.Sprint(lv)] = v
		if lv > 0 { // 出航中（2026-12-26）：搭船長的 Lv.5、跟 🧭 航海船商買
			at := v
			at.Ship, at.Sea = 5, services.SeaShop{Until: lamp, Open: true, Boat: true}
			views[fmt.Sprint(lv, " 出航中")] = at
		}
	}
	overviews := []services.FishingOverview{
		{BoatFarmLevel: 10},
		{CoastUnlocked: true, BoatLevel: 1, BoatLabel: boat.Label(1), Spot: 1, SpotLabel: fishing.SpotLabel(1), Streak: 5, StreakPct: 10,
			Method: fishing.MethodBottom, MethodLabel: fishing.MethodNames[fishing.MethodBottom], Tide: fishing.TideRising, TideEnds: &lamp}, // 第 7 批
		{CoastUnlocked: true, BoatLevel: 1, BoatLabel: boat.Label(1), Spot: 0, SpotLabel: fishing.SpotLabel(0), Method: fishing.MethodFloat,
			MethodLabel: fishing.MethodNames[fishing.MethodFloat]},
	}
	// 出航（第 2 批）：出航中、整備中、次數用完、可以出航（魚簍快滿、暴風天、沒裝深海誘餌）
	next := now.Add(3 * time.Hour)
	trips := []services.TripOption{{Spot: 2, Label: fishing.SpotLabel(2), Fee: 5_000, Ready: true},
		{Spot: 3, Label: fishing.SpotLabel(3), Fee: 15_000, Reason: "出航要裝 🦑 深海誘餌、🐉 龍涎香餌或鐵板假餌，請到釣具商店購買並裝備。"}}
	sea := services.FishingOverview{CoastUnlocked: true, BoatLevel: 5, BoatLabel: boat.Label(5), Spot: 1, SpotLabel: fishing.SpotLabel(1),
		Trips: trips, TripsLeft: 2, TripsPerDay: 3, BasketWarn: 60, Basket: 70, BasketCapacity: 100, StormToday: true, Items: active}
	onTrip := sea
	onTrip.OnTrip, onTrip.TripStorm, onTrip.TripEndsAt, onTrip.Spot, onTrip.SpotLabel = true, true, now, 2, fishing.SpotLabel(2)
	cooling := sea
	cooling.NextTripAt = &next
	used := sea
	used.TripsLeft = 0
	noBait := sea
	noBait.Trips = []services.TripOption{trips[1]}
	overviews = append(overviews, sea, onTrip, cooling, used, noBait)
	notes := []string{"🔥 連竿 4（+8%）　⭐⭐⭐ 品相 +15%\n🪵 防水船板 撿到 1 個（3 / 18）",
		"⛵ 出航到⛵ 外海（出航費 5,000 金幣）！30 分鐘內拋的竿都在這裡。\n⛈️ 暴風出航：傳說魚機率 1.5%，但魚的強力衝刺變多。",
		"‼️ 拉竿成功，魚上鉤了！開始拉扯！\n🟡 傳說魚！不會脫鉤，穩穩拉", "⛵ 出航前先做一次人機確認：答對才出發、才扣出航費。",
		"漁船還在整備，3 小時 20 分後才能再出航。", "今天已經出航 3 次了，台灣時間 00:00 重置。", "已經在⛵ 外海了，回來後才能再出航。",
		"出航到🌀 深海要漁船 🌀 深海探測（目前：⛵ 專業漁船）。", "出航費要 15,000 金幣，目前只有 3,000。", "只有外海、深海要出航。",
		"出航中要裝 🦑 深海誘餌、🐉 龍涎香餌或鐵板假餌才釣得到魚。", "出航中不能換釣點，從⛵ 外海回來後再換。",
		"出航到⛵ 外海，出航費 -5000",
		// 🧭 航海船商（2026-12-26）
		"⛵ 你正在出航，不能在岸上的商店買東西（<t:1800000000:f> 回岸）。要補魚餌、船上道具，到「🎣 釣魚」→「🧭 航海船商」。",
		"這艘船上沒有 🧭 航海船商（漁船 Lv.3 起才有），<t:1800000000:f> 回岸後再買。", "蚯蚓用完了，請跟「🧭 航海船商」補充魚餌。",
		// 船上道具（第 3 批）
		"🧰 🍤 誘魚粉（剩 59 竿）、🔦 集魚燈、🧊 冰鮮箱、🪝 三叉鉤（剩 9 竿）、🌟 幸運浮標：這一竿至少是史詩",
		"🔥 連竿 2（+4%）　⭐ 品相 +0%\n🛟 保險扣把魚救回來了！（用掉 1 個）\n🪝 三叉鉤：多釣到 1 條一樣的魚！\n🍾 撿到漂流瓶：🗺️ 海圖 ×1",
		"買了 🔦 集魚燈 ×5（花費 50,000 金幣）。到「🚤 漁船」頁按「使用」。", "🍤 撒了誘魚粉：接下來 60 竿（海岸以上）上鉤更快。",
		"🧑‍🏫 釣魚師傅來支援了：接下來 60 竿（海岸以上）脫鉤機率降到 2%。", "🧰 🧑‍🏫 釣魚師傅支援（剩 59 竿）、🪝 三叉鉤（剩 9 竿）",
		"🎣 你已經是真正的釣魚大師（脫鉤機率 0%），不用請師傅支援。", "你已經是真正的釣魚大師，用不到了",
		"🪝 換上三叉鉤：接下來 10 竿（海岸以上）釣到時有機會多 1 條。", "🌟 裝上幸運浮標：下一竿（海岸以上）至少是史詩魚！",
		"🗺️ 照著海圖找到捷徑：漁船整備完成，現在就可以再出航！", "🔦 打開集魚燈：<t:1800000000:f> 前史詩、傳說魚變多（海岸以上）。",
		"🧊 打開冰鮮箱：<t:1800000000:f> 前釣到的魚售價 +20%（海岸以上）。", "要先有漁船才能使用船上道具。", "要先有漁船才能買船上道具。",
		"🛟 保險扣不用按：在海岸以上，選好的稀有度的魚斷線、逃走、脫鉤時會自動用掉 1 個，把魚救回來。", "🛟 保險扣改成只救：🟣 史詩、🟡 傳說。", "🛟 保險扣先存著：魚跑掉時不會用掉。", "這不是可以使用的船上道具。", "🔦 集魚燈用完了。",
		"集魚燈、冰鮮箱已經都開著了。", "限時道具同時只能開 1 個（漁船升到 ❄️ 冷藏艙可以同時開 2 個），等目前的用完再開。",
		"已經裝上幸運浮標了，下一竿（海岸以上）至少是史詩。", "海圖要有 ⛵ 專業漁船、可以出航時才用得到。",
		"出航中不能用海圖，回來後漁船整備時再用。", "漁船現在不用整備，可以直接出航，不用海圖。",
		"今天的出航次數用完了，用海圖也不能再出航（台灣時間 00:00 重置）。", "這個道具不能用買的。", "一次可以買 1～99 個。",
		"金幣不足：需要 15,000，目前只有 3,000。",
		// 隨機事件（第 5-1 批）
		// 「💰 漂流寶箱！撿到…」不放這裡：執行時是用翻好的樣板組字（txf），事後翻中文整句時「💰」開頭的樣板會先吃掉，不代表實際畫面
		"🔥 連竿 4（+8%）　⭐⭐⭐ 品相 +15%",
		"🛥️ 觀光客買魚！想用 1,234 金幣買下這條魚（下一竿前按「💰 賣給觀光客」）", "🐬 海豚帶路！接下來 5 竿上鉤更快",
		"🐟 魚群經過！接下來 5 竿稀有、史詩魚比較多", "🐦 海鷗指路！下一竿至少是稀有魚", "🧑‍🍳 漁市大盤商！10 分鐘內釣到的魚售價 +15%",
		"🕸️ 網子纏到魚！多得 1 條 🐟 香魚（250 g）", "🕸️ 網子纏到魚！纏到 🐟 香魚，魚簍滿了直接換成 120 金幣", "🕸️ 網子纏到魚！可惜網子裡是空的",
		"🌈 彩虹！下一竿釣到的話品相直接 ⭐⭐⭐", "🔥 手感正好！連竿變成 7（+14%）", "⛵ 順風！這次出航多 5 分鐘，<t:1800000000:R>回到海岸",
		"🦭 海獅搶魚！這條魚被咬了一口，售價 −40%", "🌊 大浪！蚯蚓被沖走 5 個", "🌊 大浪！還好沒有魚餌可以沖走", "🪼 水母群！接下來 5 竿上鉤比較慢",
		"🔧 引擎故障！付了 4,000 金幣修理費", "🧰 🐬 海豚帶路（剩 4 竿）、🪼 水母群（剩 1 竿）、🐟 魚群經過（剩 2 竿）、🐦 海鷗指路：這一竿至少是稀有、🌈 彩虹：釣到的話品相 ⭐⭐⭐、🧑‍🍳 漁市大盤商",
		"🛥️ 觀光客開心地買走了魚，得到 1,234 金幣。", "觀光客已經離開了。", "這條魚已經不在魚簍裡了。"}
	for _, lang := range []string{i18n.Default, "en"} {
		for name, v := range views {
			p := offlinePanel(lang)
			if v.Level == 2 {
				v.Active.ClipFor = []string{} // 都不救
			}
			if lv := v.Level; lv > 0 && lv < 3 {
				p.confirm = "buy_item:" + boat.ItemLamp // 選了要買的道具：數量按鈕
			}
			e, err := p.buildBoat(context.Background(), v)
			if err != nil {
				t.Fatal(err)
			}
			checkEnglish(t, lang, "漁船 Lv."+name, pageText(t, p, e))
		}
		for i, o := range overviews {
			p := offlinePanel(lang)
			e := &ui.Embed{Description: p.spotLine(o) + p.tripLine(o) + p.itemsLine(o.Items)}
			p.spotSelect(o, 3)
			p.sailButton(o, 4)
			checkEnglish(t, lang, fmt.Sprint("釣點 ", i), pageText(t, p, e))
		}
		for _, n := range notes {
			p := offlinePanel(lang)
			checkEnglish(t, lang, "結算", pageText(t, p, &ui.Embed{Description: n}))
		}
	}
}

func checkEnglish(t *testing.T, lang, name, text string) {
	t.Helper()
	if strings.Contains(text, "%!") {
		t.Errorf("%s：格式錯誤\n%s", name, text)
	}
	if m := chinese.FindAllString(text, -1); lang == "en" && m != nil {
		t.Errorf("%s：英文畫面還有中文 %q\n%s", name, m, text)
	}
}
