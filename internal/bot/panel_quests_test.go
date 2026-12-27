package bot

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"farmgm/i18n"
	"farmgm/internal/bot/ui"
	"farmgm/internal/game/fishing"
	"farmgm/internal/services"
)

// 漁會委託（第 8 批）：從釣魚中心進委託頁、換一個委託；圖鑑可以切換釣點。
func TestPanelFishQuestsAndCodexSpots(t *testing.T) {
	e := setup(t)
	p := e.fisher(alice, "漁夫")
	p.goPage("fishing")
	contains(t, p.Text, Line+"\n📜 ") // 分隔線自己一行（2026-12-27）
	if _, rest, _ := strings.Cut(p.Text, Line+"\n📜 "); strings.Contains(rest, "\n\n") {
		t.Fatal("委託和目前狀態之間不要空行：" + p.Text)
	}
	p.click("委託 0/3")
	contains(t, p.Text, "漁會委託", "老漁夫 阿海", "今天的委託", "進度", "下一次 免費")
	if p.button("領取 1").Disabled != true {
		t.Fatal("還沒完成不能領")
	}
	p.choose("換委託", fmt.Sprint(must[services.QuestBoard](t)(e.admin.FishingQuests(e.ctx, p.panel.playerID)).Quests[0].ID))
	contains(t, p.Text, "換了一個新的委託", "下一次 💰 1,000")
	p.goPage("fish_codex")
	contains(t, p.Text, "🏞️ 小溪", "目前 0 條")
	p.choose("看其他釣點的魚", fmt.Sprint(fishing.SpotAbyss))
	contains(t, p.Text, "🌀 深海 **0 /")
}

// 委託頁、圖鑑（習性、線索）：繁中、英文都要能顯示，英文不留中文。
func TestQuestAndCodexPagesTranslated(t *testing.T) {
	for _, lang := range []string{i18n.Default, "en"} {
		ctx := i18n.WithLang(context.Background(), lang)
		p := offlinePanel(lang)
		b := services.QuestBoard{NPC: i18n.Text(lang, services.QuestNPC), RerollCost: 2_000, Claimable: 1, Finished: 1, Quests: []services.FishQuestView{
			{ID: 1, Kind: "fish", Text: i18n.Sprintf(lang, "釣到 %d 條%s", 2, "🐟 "+i18n.Text(lang, "香魚")), Have: 1, Need: 2,
				Reward: "💰 3,000＋" + i18n.Text(lang, "🍾 漂流瓶")},
			{ID: 2, Kind: "giant", Text: i18n.Sprintf(lang, "釣到 %d 條 🐋 巨物", 1), Have: 1, Need: 1, Done: true, Reward: "💰 500",
				Expires: i18n.Sprintf(lang, "%s 前有效", "12-23")},
			{ID: 3, Kind: "deliver", Text: i18n.Sprintf(lang, "交價值 %s 的%s給漁會（收購價 ×%s）", "1,560", "🐟 "+i18n.Text(lang, "香魚"), "1.5"), Have: 700, Need: 1_560,
				InBasket: 1, Reward: "💰 500" + i18n.Text(lang, "＋交魚收購")},
			{ID: 4, Kind: "stars", Text: i18n.Sprintf(lang, "在海岸以上釣到 %d 條 ⭐⭐⭐ 品相的魚", 5), Need: 5, Have: 5, Claimed: true, Reward: "💰 500"},
		}}
		e, err := p.buildFishQuests(ctx, b)
		if err != nil {
			t.Fatal(err)
		}
		text := pageText(t, p, e)
		checkEnglish(t, lang, "委託頁", text)
		// 📘 教學委託、還沒有漁船（第 9 批）
		novice := services.QuestBoard{NPC: b.NPC, DailyLocked: true, Tutorials: []services.FishQuestView{
			{ID: 1, Kind: "t_catch", Text: i18n.Sprintf(lang, "📘 看準浮標「沉下去」再按拉竿，釣到 %d 條魚", 3), Have: 3, Need: 3, Done: true, Reward: "💰 500"},
			{ID: 2, Kind: "t_net", Text: i18n.Sprintf(lang, "📘 拉到「最後 1 下」時按「🥅 抄網」，用抄網拉起 %d 條魚", 1), Need: 1, Reward: "💰 1,000"},
			{ID: 3, Kind: "t_trip", Text: i18n.Text(lang, "📘 完成第一次 ⛵ 出航"), Need: 1, Reward: i18n.Text(lang, "🍾 漂流瓶")},
		}}
		p = offlinePanel(lang)
		if e, err = p.buildFishQuests(ctx, novice); err != nil {
			t.Fatal(err)
		}
		checkEnglish(t, lang, "教學委託", pageText(t, p, e))
		// 🔧 保養、🏅 輪流換釣點的大賽（第 9 批）
		p = offlinePanel(lang)
		sea := services.FishingOverview{CoastUnlocked: true, BoatLevel: 5, Spot: 1, SpotLabel: fishing.SpotLabel(1), ServiceFee: 75_000,
			Trips: []services.TripOption{{Spot: 2, Label: fishing.SpotLabel(2), Fee: 5_000}}, TripsLeft: 3, TripsPerDay: 3}
		soon := sea
		soon.ServiceFee, soon.ServiceLeft, soon.Trips[0].Ready = 0, 2, true
		cup := &services.CupStatus{Running: true, Fish: services.CupFish{Code: "x", Name: "香魚", Emoji: "🐟"}, Spot: 2, Multiplier: 4}
		e = &ui.Embed{Description: p.tripLine(sea) + p.tripLine(soon) + p.cupLine(cup)}
		p.serviceButton(sea.ServiceFee, 0, 4)
		checkEnglish(t, lang, "保養", pageText(t, p, e))
		// 🌏 全伺服器釣魚大賽（2026-12-27）
		global := *cup
		global.Global, global.HasGroup = true, true
		upcoming := global
		upcoming.Running = false
		p = offlinePanel(lang)
		checkEnglish(t, lang, "全伺服器大賽", pageText(t, p, &ui.Embed{Description: p.cupLine(&global) + p.cupLine(&upcoming)}))
		for _, running := range []bool{true, false} {
			b := services.CupBoard{CupStatus: global, Page: 1, Pages: 1, Rows: []services.CupRow{{Rank: 1, Name: "A", WeightG: 900}}}
			b.Running, b.Participants = running, 1
			p = offlinePanel(lang)
			if e, err = p.buildFishCup(ctx, b); err != nil {
				t.Fatal(err)
			}
			text := pageText(t, p, e)
			checkEnglish(t, lang, "全伺服器排名", text)
			if lang == i18n.Default && (strings.Contains(text, "全伺服器一起比**") != running || strings.Contains(text, "下一場起改成")) {
				t.Fatal(text)
			}
		}
		if lang == i18n.Default && !strings.Contains(text, "💰 2,000") {
			t.Fatal(text)
		}
		rising := fishing.TideRising
		var entries []services.FishCodexEntry
		for i, temper := range fishing.Tempers {
			x := services.FishCodexEntry{Caught: i%2 == 0, Count: 20}
			x.Name, x.Emoji, x.Rarity, x.Spot, x.Temper, x.Layer = "香魚", "🐟", fishing.Rarities[i%len(fishing.Rarities)], 1, temper, fishing.Layers[i%3]
			x.Predator = i == 2 || i == 3 // 釣到的掠食魚顯示「掠食」、沒釣到的顯示「路亞容易」
			if i%3 == 0 {
				x.Tide = rising
			}
			entries = append(entries, x)
		}
		p = offlinePanel(lang)
		p.codexSpot = 1
		e, err = p.buildFishCodex(ctx, services.FishCodex{Entries: entries, Discovered: 4, Total: 100})
		if err != nil {
			t.Fatal(err)
		}
		text = pageText(t, p, e)
		checkEnglish(t, lang, "圖鑑", text)
		if lang == i18n.Default && (len(text) < 200 || !strings.Contains(text, "🌊 漲潮") || !strings.Contains(text, "掠食") || !strings.Contains(text, "🪨 鑽洞")) {
			t.Fatal(text)
		}
	}
}
