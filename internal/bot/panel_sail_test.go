package bot

// 組隊出航的面板（2026-12-22）：出航頁、招募卡、等待出發、出航中、魚艙、結算、商店升級魚艙；繁中與英文都能顯示。

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode"

	"farmgm/i18n"
	"farmgm/internal/bot/ui"
	"farmgm/internal/bot/ui/uitest"
	"farmgm/internal/game/boat"
	"farmgm/internal/game/fishing"
	"farmgm/internal/services"
)

// sailorOf 農場 Lv.14、金幣 1,000,000、裝好深海誘餌的玩家（沒有船）。
func (e *botEnv) sailorOf(user, name string) *player {
	e.t.Helper()
	p := e.fisher(user, name)
	gold, level := 1_000_000, 14
	must[services.FarmValues](e.t)(e.admin.SetFarmValues(e.ctx, "test", p.panel.playerID, &gold, &level))
	p.buyGear("bamboo_rod", 0)
	p.buyGear("basic_line", 0)
	p.buyGear("deep_sea_bait", 10)
	return p
}

func TestCrewTripPanel(t *testing.T) {
	e := setup(t)
	a, b := e.sailorOf(alice, "阿明"), e.sailorOf(bob, "小美")
	// 沒有船、沒有出航券：不能開團，但看得到「出航」
	a.goPage("fishing")
	contains(t, a.Text, "沒有船也能組隊出航")
	a.click("出航")
	contains(t, a.Text, "招募中的船", "目前沒有", "出航券（外海）")
	if !a.button("組隊・外海").Disabled {
		t.Fatal("沒有船和券不能當船長")
	}
	// 漁船頁升級魚艙：按兩次才扣錢（2026-12-22 從釣具商店搬過來）
	a.goPage("fish_shop")
	if strings.Contains(a.Text, "共用魚艙") {
		t.Fatal("釣具商店不再放魚艙")
	}
	a.goPage("boat")
	contains(t, a.Text, "共用魚艙", "200 格")
	a.click("魚艙升到 250 格")
	contains(t, a.Text, "再按一次")
	a.click("確認升級魚艙")
	contains(t, a.Text, "250 格", "下一級 300 格")
	e.setInventory(a.panel.playerID, boat.ItemTicketAbyss, 1)
	a.goPage("sail")
	contains(t, a.Text, "出航券 外海 **0**・深海 **1**")
	a.click("組隊・深海")
	contains(t, a.Text, "👑 阿明", "魚艙 250 格", "會用掉 1 張🎫 出航券（深海）", "按「發招募卡」找人", "船員的魚錢 10% 分給船長")
	// 船長選收 1% 或 10%（2026-12-27）
	a.click("分成改 1%")
	contains(t, a.Text, "船長分成改成 1%", "船員的魚錢 1% 分給船長")
	a.click("分成改 10%")
	contains(t, a.Text, "船員的魚錢 10% 分給船長")
	a.click("分成改 1%")

	// 招募卡：公開訊息，按「上船」的人開自己的面板
	it := a.click("發招募卡")
	var card *ui.Message
	for _, en := range it.Entries() {
		if en.Kind == "followup" && en.Message.View != nil {
			card = &en.Message
		}
	}
	if card == nil || card.Ephemeral {
		t.Fatal("沒有發出公開的招募卡")
	}
	contains(t, uitest.EmbedText(card.Embed), "找人上船", "1/6 人", "農場 Lv.12 以上", "船員的魚錢 1% 分給船長")
	id := card.View.Buttons()[0].CustomID()
	if !strings.HasPrefix(id, PartyJoinPrefix) || e.cmds.Registry.Has(id) {
		t.Fatal("招募卡要用固定的按鈕編號", id)
	}
	var opened *Panel
	restore := e.cmds.onPanel
	e.cmds.onPanel = func(p *Panel) { opened = p }
	join := uitest.New(t, e.cmds.Registry, bob, guildA)
	e.cmds.JoinFromCard(e.ctx, join, id)
	if last := join.Last(); opened == nil || opened.Page != "sail" || !last.Message.Ephemeral {
		t.Fatalf("%+v", last)
	}
	contains(t, join.Last().Text(), "上船了", "小美")
	// 沒有農場、別的伺服器（還沒有魚竿；群組不擋）、亂填編號
	stranger := uitest.New(t, e.cmds.Registry, "900000000000000009", guildA)
	e.cmds.JoinFromCard(e.ctx, stranger, id)
	contains(t, stranger.Last().Text(), "你還沒有農場")
	e.cmds.onPanel = restore
	c := e.makePlayer("900000000000000003", guildB, "外人")
	outsider := uitest.New(t, e.cmds.Registry, c.user, c.guild)
	e.cmds.JoinFromCard(e.ctx, outsider, id)
	if text := outsider.Last().Text(); strings.Contains(text, "群組") || !strings.Contains(text, "還沒有裝備魚竿") {
		t.Fatal("別的伺服器的人只檢查裝備與等級，不看群組：", text)
	}
	e.cmds.JoinFromCard(e.ctx, uitest.New(t, e.cmds.Registry, bob, guildA), PartyJoinPrefix+"abc")

	// 等待出發：小美準備好、船長出發
	b.goPage("sail")
	contains(t, b.Text, "⏳ 小美", "按「準備好了」")
	b.click("準備好了")
	contains(t, b.Text, "✅ 小美", "等船長出發")
	b.goPage("fishing")
	contains(t, b.Text, "你在船上等出發")
	a.goPage("sail")
	contains(t, a.Text, "大家都準備好了")
	a.click("出發")
	contains(t, a.Text, "魚艙 **0/250**", "👑阿明的農場 沒在釣｜小美的農場 沒在釣", "2 人一起出航", "🧭 魚群動向", "選跟得上魚群的釣法",
		"全船都有 **🌀 深海探測** 的效果：上鉤等待 −15%、魚價 +5%")
	a.click("底釣") // 2026-12-28：深海先看魚群選釣法，不會自動拋第一竿
	contains(t, a.Text, "👑阿明的農場 等上鉤｜小美的農場 沒在釣", "你已經拋出魚竿")
	// 🧭 航海船商、岸上的商店關門（2026-12-26）：沒有船的船員也能跟船商買魚餌
	b.goPage("fishing")
	contains(t, b.Text, "全船都有 **🌀 深海探測** 的效果")
	wormPrice := int(e.scalar("SELECT price FROM fishing_gear WHERE code = 'worm_bait'").(int32))
	b.click("航海船商")
	contains(t, b.Text, "航海船商｜魚餌", "比岸上貴 **10%**")
	b.choose("選擇要買的魚餌", "fish:worm_bait")
	contains(t, b.Text, "每個 "+seaPrice(services.SeaShop{Until: e.clock.Now()}, wormPrice)+" 金")
	before := e.gold(b.panel.playerID)
	b.click("買 10（")
	if paid := before - e.gold(b.panel.playerID); paid != boat.MerchantCost(10*wormPrice) {
		t.Fatal("船商的價錢不對", paid)
	}
	b.goPage("shop")
	contains(t, b.Text, "出航中，岸上的商店不能買")
	contains(t, b.Footer, "按「航海船商」")
	if b.selectMenu("選擇要買的商品") != nil {
		t.Fatal("出航中商店不能放購買選單")
	}
	b.goPage("shop_special")
	contains(t, b.Text, "出航中，岸上的商店不能買")
	b.goPage("sail")
	contains(t, b.Text, "組隊出航", "按「開始釣魚」拋竿")

	// 隊友的好魚顯示在釣魚畫面上方
	fish := func(p *player, rarity string, price int) {
		e.exec(`INSERT INTO farm_fish (farm_id, fish_code, rarity, weight_g, price, caught_at, party_id)
			SELECT f.id, 'loach', $2, 500, $3, $4, m.party_id FROM farms f JOIN fishing_party_members m ON m.farm_id = f.id AND m.active
			WHERE f.player_id = $1`, p.panel.playerID, rarity, price, e.clock.Now())
	}
	for i := range 28 {
		fish(b, "common", 100+i)
	}
	fish(b, "legendary", 9_000)
	fish(a, "epic", 2_000)
	b.click("開始釣魚")
	b.click("懸浮釣")
	contains(t, b.Text, "魚艙 **30/250**", "🟣 阿明的農場 釣到", "🟡 **你**釣到") // 自己的好魚也會顯示（2026-12-24）
	notContains(t, b.Text, "🟡 小美")
	a.goPage("party_hold")
	contains(t, a.Text, "共用魚艙 30/250", "目前全部價值", "9,000")
	a.click("下一頁")
	contains(t, a.Text, "`26`")
	a.choose("看誰的魚", fmt.Sprint(e.scalar("SELECT id FROM farms WHERE player_id = $1", a.panel.playerID)))
	contains(t, a.Text, "` 1`")
	if n := len(a.options("看魚")); n != 1 {
		t.Fatal("只看阿明的魚", n)
	}

	// 都回航：結算、看過以後總覽就不再提醒
	for _, p := range []*player{a, b} {
		v := e.fishState(p.panel.playerID)
		must[services.FishingView](t)(e.admin.GiveUpFishing(e.ctx, p.panel.playerID, v.ID))
	}
	e.clock.Advance(31 * 60)
	a.goPage("fishing")
	contains(t, a.Text, "組隊出航結算好了")
	a.goPage("main")
	contains(t, a.Text, "組隊出航結算好了，還沒看")
	a.goPage("fishing")
	a.click("組隊結算")
	sold := 28*100 + 27*28/2 // 小美的 28 條普通魚
	contains(t, a.Text, "深海回航結算", "30 條", "普通 **28**", "🏆 最貴：小美", "9,000", fmt.Sprintf("實拿 **%s**", money(2_000+sold/100)),
		fmt.Sprintf("實拿 **%s**", money(sold-sold/100))) // 前面選了收 1%
	share := a.click("分享結算")
	contains(t, share.Text(), "深海回航結算")
	a.goPage("main")
	notContains(t, a.Text, "組隊出航結算好了，還沒看")
	b.goPage("fish_basket")
	contains(t, b.Text, "9,000") // 最貴的那條在小美的魚簍
	a.goPage("sail")
	contains(t, a.Text, "整備中")
	// 🎫 出航券無視冷卻（2026-12-27 使用者要求）：整備中也能用券開團，沒有券的釣點照樣不能按
	if !a.button("組隊・深海").Disabled {
		t.Fatal("沒有券要等整備")
	}
	notContains(t, a.Text, "有出航券不用等")
	e.setInventory(a.panel.playerID, boat.ItemTicketAbyss, 1)
	a.goPage("sail")
	contains(t, a.Text, "整備中", "有出航券不用等")
	if a.button("組隊・深海").Disabled || !a.button("組隊・外海").Disabled {
		t.Fatal("只有有券的釣點能按")
	}
	a.click("組隊・深海")
	contains(t, a.Text, "會用掉 1 張🎫 出航券（深海）")
}

// TestFishCupPrizesShown 釣魚大賽頁列出獎金與出航券（2026-12-27）；英文介面不留中文。
func TestFishCupPrizesShown(t *testing.T) {
	e := setup(t)
	a := e.sailorOf(alice, "阿明")
	a.goPage("fish_cup")
	contains(t, a.Text, "🥇 **", "🎫 出航券（傳說海域） ×1", "🎫 出航券（深海） ×2", "＋🎫 出航券（外海） ×2", "＋🎫 出航券（外海） ×1", "至少 3 人參加", "漁船整備中也能組隊出航", "參加獎", "下一場起改成全伺服器一起比")
	a.goPage("main")
	a.choose("更多功能", langToggle)
	a.goPage("fish_cup")
	contains(t, a.Text, "🥇 **", "Trip Ticket (Deep Sea) ×2", "Trip Ticket (Offshore) ×1", "at least 3 participants", "in cooldown", "Participation")
	if strings.ContainsFunc(a.Text, func(r rune) bool { return unicode.Is(unicode.Han, r) }) {
		t.Fatal("英文介面還有中文：" + a.Text)
	}
}

// TestSoloTripFromSailPage 單人出航搬到出航頁：魚簍快滿先提醒，再按一次才出發。
func TestSoloTripFromSailPage(t *testing.T) {
	e := setup(t)
	a := e.sailorOf(alice, "阿明")
	must[services.ActionResult](t)(e.admin.UpgradeBoat(e.ctx, a.panel.playerID))
	e.exec("UPDATE farm_tools SET settings = jsonb_set(settings::jsonb, '{level}', '3')::json WHERE tool_code = $1", boat.ToolCode)
	e.exec(`INSERT INTO farm_fish (farm_id, fish_code, rarity, weight_g, price, caught_at) SELECT id, 'loach', 'common', 1, 1, now() FROM farms, generate_series(1, 10)`)
	a.goPage("fishing")
	a.click("出航")
	a.click("單人・外海")
	contains(t, a.Text, "可能裝不下")
	a.click("確定出航")
	contains(t, a.Text, "你已經拋出魚竿", "出航到")
	notContains(t, a.Text, "魚艙")
}

// TestMissedBoatPanel 玩家反映的情況（2026-12-25）：等出發時面板重置，回來後在漁船頁開道具，船長已經出發、自己不在船上。
func TestMissedBoatPanel(t *testing.T) {
	e := setup(t)
	a, b := e.sailorOf(alice, "阿明"), e.sailorOf(bob, "小美")
	must[services.ActionResult](t)(e.admin.UpgradeBoat(e.ctx, b.panel.playerID))
	e.setInventory(b.panel.playerID, boat.ItemLamp, 2)
	e.setInventory(a.panel.playerID, boat.ItemTicketAbyss, 1)
	lamps := func() int64 {
		return e.scalar("SELECT COALESCE(sum(quantity), 0)::bigint FROM inventory_items WHERE item_code = $1", boat.ItemLamp).(int64)
	}
	// reopen 按到失效的面板：在同一則訊息重開，回傳新的面板
	reopen := func() *Panel {
		var got *Panel
		restore := e.cmds.onPanel
		e.cmds.onPanel = func(p *Panel) { got = p }
		defer func() { e.cmds.onPanel = restore }()
		it := uitest.New(t, e.cmds.Registry, bob, guildA)
		e.cmds.ReopenPanel(e.ctx, it)
		b.update(it)
		return got
	}
	a.goPage("sail")
	a.click("組隊・深海")
	if p := reopen(); p.Page != "main" || strings.Contains(b.Text, "你沒有在船上") {
		t.Fatal("沒有組隊時維持回到總覽", p.Page)
	}
	b.goPage("sail")
	b.choose("選一艘船上船", b.options("選一艘船上船")[0])
	contains(t, b.Text, "按「準備好了」")
	b.goPage("main")
	contains(t, b.Text, "你在船上，但還沒按「準備好了」")
	b.goPage("fishing")
	contains(t, b.Text, "你在船上，但還沒按「準備好了」")
	// 面板重置：直接回到船上的畫面，不會下船
	if p := reopen(); p.Page != "sail" {
		t.Fatal("還在船上要回到出航頁", p.Page)
	}
	contains(t, b.Text, "已經幫你重新開啟", "⏳ 小美", "按「準備好了」")

	// 小美停在漁船頁，船長出發了
	b.goPage("boat")
	a.goPage("sail")
	a.click("出發")
	contains(t, a.Text, "留在岸上", "小美")
	b.choose("使用道具", boat.ItemLamp)
	contains(t, b.Text, "你沒有在船上", "還沒按「準備好了」", "道具還沒用掉")
	notContains(t, b.Text, "✅ 🏝️")
	if n := lamps(); n != 2 {
		t.Fatal("還沒確認不能用掉道具", n)
	}
	b.click("取消")
	contains(t, b.Text, "你沒有在船上")
	for _, page := range []string{"main", "fishing", "sail", "boat"} {
		b.goPage(page)
		contains(t, b.Text, "你沒有在船上")
	}
	if p := reopen(); p.Page != "main" {
		t.Fatal(p.Page)
	}
	contains(t, b.Text, "已經幫你重新開啟", "你沒有在船上")
	b.goPage("boat")
	b.choose("使用道具", boat.ItemLamp)
	b.click("還是要用")
	contains(t, b.Text, "✅ 🔦 打開集魚燈")
	notContains(t, b.Text, "你沒有在船上")
	if n := lamps(); n != 1 {
		t.Fatal("確認後用掉 1 個", n)
	}
}

// TestRoomHoldButtonOpensBoatPage 整備畫面的「升級魚艙」要開漁船頁（2026-12-26；魚艙升級 12/22 就從釣具商店搬走了，按鈕還連到釣具商店）。
func TestRoomHoldButtonOpensBoatPage(t *testing.T) {
	e := setup(t)
	a := e.sailorOf(alice, "阿明")
	e.setInventory(a.panel.playerID, boat.ItemTicketAbyss, 1)
	a.goPage("sail")
	a.click("組隊・深海")
	id := e.scalar("SELECT id FROM fishing_parties").(int64)
	for _, m := range []*player{e.sailorOf(bob, "小美"), e.sailorOf(carol, "小華")} {
		must[services.ActionResult](t)(e.admin.JoinParty(e.ctx, m.panel.playerID, id))
	}
	a.goPage("sail")
	contains(t, a.Text, "可以到漁船頁升級魚艙")
	a.click("分成改 1%")
	if b := a.button("分成改 10%"); b == nil || !b.Disabled {
		t.Fatal("有人上船後不能調高", a.labels())
	}
	a.click("升級魚艙")
	if a.panel.Page != "boat" {
		t.Fatal(a.panel.Page)
	}
	contains(t, a.Text, "共用魚艙")
	a.button("魚艙升到 250 格")
}

// TestCrewPollOnlyWhileWaiting 等出發時才自動更新，換頁就停。
func TestCrewPollOnlyWhileWaiting(t *testing.T) {
	e := setup(t)
	a := e.sailorOf(alice, "阿明")
	a.panel.fishTimersEnabled = true
	a.goPage("sail")
	if a.panel.fishTimer != nil {
		t.Fatal("沒有在船上不用自動更新")
	}
	e.setInventory(a.panel.playerID, boat.ItemTicketOffshore, 1)
	a.goPage("sail")
	a.click("組隊・外海")
	if a.panel.fishTimer == nil || a.panel.crewSignal == "" {
		t.Fatal("等出發時要自動更新")
	}
	// 快到上限：最後畫一次，說明還在船上，之後不再更新
	it := a.interaction()
	a.panel.scheduleCrewPoll(it)
	a.panel.crewPoll(e.ctx, it)
	if a.panel.fishTimer == nil || len(it.Entries()) != 0 {
		t.Fatal("沒有變化時不重畫，繼續檢查")
	}
	a.panel.crewSince = time.Now().Add(-crewPollLimit + time.Second)
	a.panel.crewPoll(e.ctx, it)
	a.update(it)
	contains(t, a.Text, "你還在船上", "👑 阿明")
	if a.panel.fishTimer != nil {
		t.Fatal("最後一次之後不再更新")
	}
	a.panel.crewSince = time.Now().Add(-crewPollLimit - time.Second) // 太久沒點：互動憑證快失效，不再更新
	a.panel.scheduleCrewPoll(a.panel.crewIt)
	if a.panel.fishTimer != nil {
		t.Fatal("超過時間要停")
	}
	a.goPage("fishing")
	if a.panel.fishTimer != nil {
		t.Fatal("離開後要停")
	}
	// 面板逾時：說明沒有讓人下船
	a.goPage("sail")
	m := &fakeMessage{}
	a.panel.message = m
	a.panel.onTimeout(e.ctx)
	if n := len(m.edits); n != 1 || !strings.Contains(m.edits[0].Embed.Footer, "沒有讓你下船") {
		t.Fatalf("%d %+v", n, m.edits)
	}
	if v := must[services.SailView](t)(e.admin.SailPage(e.ctx, a.panel.playerID)); v.Room == nil {
		t.Fatal("面板逾時不能下船")
	}
}

func TestSailPagesTranslated(t *testing.T) {
	now := time.Now()
	later := now.Add(time.Hour)
	off, abyss := fishing.SpotOffshore, fishing.SpotAbyss
	members := []services.CrewMember{{Name: "A", Captain: true, State: services.CrewFighting}, {Name: "B", Me: true, Ready: true, State: services.CrewWaiting},
		{Name: "C", State: services.CrewIdle}, {Name: "D", State: services.CrewBack}, {Name: "E", State: services.CrewLeft}}
	crew := &services.CrewView{Spot: abyss, Ship: 5, EndsAt: &later, Hold: 143, Capacity: 250, Members: members,
		Recent: []services.CrewCatch{{Name: "C", Fish: "香魚", Emoji: "🐟", Rarity: "legendary", Price: 18_976, At: now},
			{Name: "B", Fish: "香魚", Emoji: "🐟", Rarity: "epic", Price: 3_000, At: now, Mine: true}}}
	full := *crew
	full.Hold, full.EndsAt = 250, &now
	party := []services.PartyOption{{Spot: off, Label: fishing.SpotLabel(off), Fee: 5_000, Ready: true}, {Spot: abyss, Label: fishing.SpotLabel(abyss), Fee: 15_000, Ticket: true, Ready: true}}
	menu := services.SailView{Now: now, Gold: 100_000, FarmLevel: 14, HasGroup: true, TripsLeft: 2, TripsPerDay: 2, StormToday: true, Free: 10, BasketWarn: 60,
		Tickets: map[int]int{off: 1, abyss: 2}, Party: party, Solo: []services.TripOption{{Spot: off, Label: fishing.SpotLabel(off), Fee: 5_000, Ready: true}},
		Open: []services.OpenParty{{ID: 1, Captain: "A", Spot: abyss, Crew: 3, Capacity: 250, SharePct: 10, ExpiresAt: later}, {ID: 2, Captain: "B", Spot: off, Crew: 1, Capacity: 200, SharePct: 1, ExpiresAt: later, Elsewhere: true}}, Result: 3, ResultNew: true, ServiceFee: 75_000}
	noShip := menu
	noShip.Solo, noShip.Open, noShip.Tickets, noShip.ServiceFee = nil, nil, map[int]int{}, 0
	noShip.Party = []services.PartyOption{{Spot: off, Reason: "當船長去⛵ 外海要漁船 ⛵ 專業漁船，或 1 張🎫 出航券（外海）。"}, {Spot: abyss, Reason: "去🌀 深海要農場 Lv.14（目前 Lv.12）。"}}
	var views []services.SailView
	for _, change := range []func(*services.SailView){func(*services.SailView) {}, func(v *services.SailView) { v.TripsLeft = 0 },
		func(v *services.SailView) { v.NextTripAt = &later }, func(v *services.SailView) { v.Active = true }, func(v *services.SailView) { v.HasGroup = false },
		func(v *services.SailView) { v.OnTrip, v.SpotLabel, v.TripEndsAt = true, fishing.SpotLabel(off), later }} {
		v := menu
		change(&v)
		views = append(views, v)
	}
	views = append(views, noShip)
	room := services.PartyRoom{ID: 1, Spot: abyss, Captain: "A", IsCaptain: true, Members: members[:3], MaxCrew: 6, Capacity: 200, Enough: 210, Fee: 15_000, Ticket: true, SharePct: 10, ExpiresAt: later}
	for _, change := range []func(*services.PartyRoom){func(*services.PartyRoom) {}, func(r *services.PartyRoom) { r.Members = r.Members[:1] },
		func(r *services.PartyRoom) { r.Members, r.SharePct = r.Members[:2], 1 }, func(r *services.PartyRoom) { r.IsCaptain = false },
		func(r *services.PartyRoom) { r.IsCaptain, r.Ready = false, true },
		func(r *services.PartyRoom) { r.IsCaptain, r.Ready, r.Blocked = false, true, "⚠️ No bait." }} {
		r := room
		change(&r)
		views = append(views, services.SailView{Room: &r, Active: r.Ready})
	}
	views = append(views, services.SailView{Crew: crew, OnTrip: true}, services.SailView{Crew: crew, OnTrip: true, Active: true},
		services.SailView{Crew: &full, OnTrip: true}, services.SailView{Crew: &full})

	fish := func(id, farm int64, owner, rarity string, price int, best bool) services.PartyFish {
		f := services.PartyFish{FarmID: farm, Owner: owner, Best: best}
		f.ID, f.Name, f.Emoji, f.Rarity, f.RarityName, f.RarityEmoji, f.WeightText, f.Price, f.CaughtAt = id, "香魚", "🐟", rarity, fishing.RarityNames[rarity],
			fishing.RarityEmoji[rarity], "250 g", price, now
		return f
	}
	report := services.PartyReport{ID: 1, Spot: abyss, Settled: true, Capacity: 250, Counts: map[string]int{"common": 29, "legendary": 1}, Sold: 450_823, SharePct: 10,
		Members: []services.PartyShare{{FarmID: 1, Name: "A", Captain: true, Counts: map[string]int{"common": 29}, Fish: 29, Sold: 100, Payout: 120},
			{FarmID: 2, Name: "B", Me: true, Counts: map[string]int{"legendary": 1}, Fish: 1, Sold: 200, Cut: 20, Payout: 180}}}
	report.Fish = append(report.Fish, fish(1, 2, "B", "legendary", 18_976, true))
	for i := range 29 {
		report.Fish = append(report.Fish, fish(int64(i+2), 1, "A", "common", 100, false))
	}
	report.Best = &report.Fish[0]
	sailing := report
	sailing.Settled, sailing.Best = false, nil
	empty := services.PartyReport{Spot: off, Settled: true, Capacity: 200, Counts: map[string]int{}, SharePct: 10, Members: report.Members}
	emptySailing := empty
	emptySailing.Settled = false

	overviews := []services.FishingOverview{{SailOpen: true}, {SailOpen: true, Waiting: true}, {SailOpen: true, Waiting: true, NotReady: true}, {SailOpen: true, ResultNew: true}, {SailOpen: true, Crew: &full},
		{SailOpen: true, OnTrip: true, SpotLabel: fishing.SpotLabel(abyss), BoatLabel: boat.Label(5), Spot: abyss, Crew: crew}}
	notes := []string{"共用魚艙要農場 Lv.12（目前 Lv.10）。", "共用魚艙已經是最高等級了。", "📦 共用魚艙升到 Lv.2：300 格（花費 100,000 金幣），下一次當船長時生效。",
		"你已經在一艘船上等出發了，要先離開那艘船。", "🚢 開始招募去🌀 深海的船員！20 分鐘內按「⛵ 出發」，時間到會自動解散（不扣出航費）。",
		"找不到這艘船。", "當船長要農場 Lv.12 才能去🌊 外海（目前 Lv.11）。", "這艘船已經滿了（6 人）。", "🙋 上船了！按「✅ 準備好了」，船長出發時才扣出航費 15,000 金幣。",
		"⛵ 3 人一起出航到🌀 深海（每人出航費 15,000 金幣）！30 分鐘內釣到的魚都進共用魚艙。", "🏝️ 留在岸上（還沒準備好或條件不符，沒有扣費）：B",
		"🎫 出航券（深海）用掉了 1 張", "🏝️ 你先下船了。釣到的魚留在魚艙，結算時照樣分錢。", "隊伍解散了，沒有扣出航費。", "✅ 準備好了！等船長出發。",
		"📦 魚艙滿了（250 格），這趟不能再拋竿，回航後就會結算。", "沒有可以看的組隊出航結算（只保留 7 天）。", "🕸️ 網子纏到魚！可惜魚艙滿了，只好放回海裡"}
	ctx := context.Background()
	for _, lang := range []string{i18n.Default, "en"} {
		for i, v := range views {
			for _, confirm := range []string{"", "trip_2", "boat_service", "party_leave"} {
				p := offlinePanel(lang)
				p.confirm = confirm
				e, err := p.buildSail(ctx, v)
				if err != nil {
					t.Fatal(err)
				}
				checkEnglish(t, lang, fmt.Sprint("出航頁 ", i), pageText(t, p, e))
			}
		}
		for i, r := range []services.PartyReport{report, sailing, empty, emptySailing} {
			for _, state := range [][2]int64{{0, 0}, {2, 1}, {99, 0}} {
				p := offlinePanel(lang)
				p.holdOwner, p.holdFish = state[0], state[1]
				e, err := p.buildPartyHold(ctx, r)
				if err != nil {
					t.Fatal(err)
				}
				text := pageText(t, p, e)
				checkEnglish(t, lang, fmt.Sprint("魚艙 ", i), text)
				if lang == i18n.Default && i == 0 && state[0] == 0 && !strings.Contains(text, "🏆 最貴：B 🐟 香魚 **18,976** 金") {
					t.Error(text)
				}
			}
		}
		seats := []services.PartySeat{{State: services.SeatWaiting, At: later}, {State: services.SeatWaiting, At: later, Ready: true},
			{State: services.SeatWaiting, At: later, IsCaptain: true}, {State: services.SeatSailing, At: later}}
		for i, s := range seats { // 總覽的提示（2026-12-25）
			hints, goes := todoHints(lang, mainData{todo: services.TodoSummary{Seat: &s}})
			if len(hints) != 1 || len(goes) != 1 || goes[0].page != "sail" {
				t.Fatal(i, hints, goes)
			}
			checkEnglish(t, lang, fmt.Sprint("總覽 ", i), hints[0]+goes[0].label)
		}
		if hints, _ := todoHints(lang, mainData{todo: services.TodoSummary{Seat: &services.PartySeat{State: services.SeatSailing, At: now}}}); len(hints) != 0 {
			t.Fatal("回航了就不用提示", hints)
		}
		p := offlinePanel(lang)
		card := p.partyCard(&room)
		checkEnglish(t, lang, "招募卡", pageText(t, p, card.Embed)+card.View.Buttons()[0].Label)
		for i, o := range overviews {
			p := offlinePanel(lang)
			p.sailButton(o, 4)
			checkEnglish(t, lang, fmt.Sprint("釣魚中心 ", i), pageText(t, p, &ui.Embed{Description: p.spotLine(services.FishingOverview{CoastUnlocked: true, SpotLabel: o.SpotLabel, BoatLabel: o.BoatLabel}) + p.tripLine(o)}))
		}
		for _, lv := range []int{0, boat.HoldMax()} {
			for _, confirm := range []string{"", "hold_upgrade"} {
				p := offlinePanel(lang)
				p.confirm = confirm
				checkEnglish(t, lang, "魚艙升級", pageText(t, p, &ui.Embed{Description: p.holdSection(services.BoatView{Gold: 1, FarmLevel: 1, HoldLevel: lv}, 4)}))
			}
		}
		for _, n := range notes {
			p := offlinePanel(lang)
			checkEnglish(t, lang, "訊息", pageText(t, p, &ui.Embed{Description: n}))
		}
		for _, v := range []services.FishingView{{Phase: "waiting", Crew: crew}, {Phase: "bite", Crew: crew}, {Phase: "result", Status: "landed", Crew: &full,
			Fish: &services.FishView{Name: "香魚", Emoji: "🐟", Rarity: "common", RarityName: "普通", RarityEmoji: "⚪", WeightText: "1 g"}}} {
			p := offlinePanel(lang)
			e, err := p.buildFishGame(ctx, v)
			if err != nil {
				t.Fatal(err)
			}
			text := pageText(t, p, e)
			if lang == i18n.Default && (!strings.HasPrefix(e.Description, "🌀 深海") || strings.Contains(text, "放進魚塘") || strings.Contains(text, "🧺 魚簍")) {
				t.Errorf("組隊的釣魚畫面不對：\n%s", text)
			}
		}
	}
}
