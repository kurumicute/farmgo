package bot

// 子面板：漁船（Go 版新增，2026-12-21，規則見 game/boat，設計見「釣魚深化_流程圖.md」）。
// 入口在釣魚中心；買漁船、升級，關鍵資訊（下一級缺什麼）放最下面貼近按鈕。

import (
	"context"
	"strconv"
	"strings"
	"time"

	"farmgm/internal/bot/ui"
	"farmgm/internal/game/boat"
	"farmgm/internal/game/fishing"
	"farmgm/internal/services"
)

func (p *Panel) loadBoat(ctx context.Context) (any, error) {
	return p.svc().FishingBoat(ctx, p.playerID)
}

// boatLevelLine 升級清單的一行。
func (p *Panel) boatLevelLine(l services.BoatLevelInfo) string {
	mark := "🔒"
	if l.Owned {
		mark = "✅"
	}
	cost := p.f("💰 %s", money(l.Price))
	if l.MaterialQty > 0 {
		cost += p.f("＋%s ×%d", p.s(l.MaterialLabel), l.MaterialQty)
	}
	return p.f("%s **Lv.%d %s**（農場 Lv.%d）%s\n　→ %s", mark, l.Level, p.s(l.Label), l.FarmLevel, cost, p.s(l.Unlocks))
}

func (p *Panel) buildBoat(_ context.Context, data any) (*ui.Embed, error) {
	v := data.(services.BoatView)
	e := &ui.Embed{Title: p.s("🚤 ✦ 漁船 ✦"), Color: Sea}
	intro := p.s("有了漁船就能離開小溪：🌊 海岸有 27 種海魚，價格比小溪高很多；升到專業漁船還能出航到外海、深海。")
	var levels []string
	for _, l := range v.Levels {
		levels = append(levels, p.boatLevelLine(l))
	}
	parts := []any{intro, Section{Title: p.s("漁船等級"), Lines: levels}}
	if v.Level > 0 {
		parts = append(parts, Section{Title: p.s("🧰 船上道具（海岸以上有效）"), Lines: p.boatItemLines(v)})
		parts = append(parts, p.f("目前：**%s**　📍 %s　🔥 連竿 %d（+%d%%）", p.s(v.Label), p.s(v.SpotLabel), v.Streak, v.StreakPct)+
			p.itemsLine(v.Active))
	}
	// 下一級缺什麼放最後，貼近按鈕
	if n := v.Next; n != nil {
		need := p.f("⬆️ 下一級 **%s**：💰 %s（你有 %s）", p.s(n.Label), money(n.Price), money(v.Gold))
		if n.MaterialQty > 0 {
			need += p.f("　%s **%d / %d**", p.s(n.MaterialLabel), v.MaterialHave, n.MaterialQty)
		}
		if v.FarmLevel < n.FarmLevel {
			need += p.f("　🔒 農場 Lv.%d（目前 Lv.%d）", n.FarmLevel, v.FarmLevel)
		}
		parts = append(parts, need)
	} else {
		parts = append(parts, p.s("🏆 漁船已經是最高等級了！"))
	}
	e.Description = runes(sections(parts...), 4000)
	if n := v.Next; n != nil {
		verb := p.s("升級")
		if v.Level == 0 {
			verb = p.s("購買")
		}
		confirming := p.confirm == "boat_upgrade"
		label, style := p.f("%s %s（%s 金）", verb, p.s(n.Label), money(n.Price)), ui.Success
		if confirming {
			label, style = p.f("確定花 %s 金幣？", money(n.Price)), ui.Danger
		}
		p.button(label, func(ctx context.Context, it ui.Interaction) error {
			if p.confirm != "boat_upgrade" {
				p.confirm = "boat_upgrade"
				p.refresh(ctx, it, p.f("再按一次確定花 %s 金幣%s %s。", money(n.Price), verb, p.s(n.Label)), nil, p.s("重繪"), time.Time{})
				return nil
			}
			p.act(ctx, it, p.call("upgrade_boat", func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().UpgradeBoat(ctx, p.playerID)
			}), actOpts{})
			return nil
		}, btn{emoji: "⬆️", style: style, row: 0, disabled: !v.Ready})
	}
	p.nav(p.s("回釣魚中心"), "fishing", btn{emoji: "🎣", row: 0})
	p.navBack(0)
	if v.Level > 0 {
		p.boatItemControls(v)
	}
	if !v.Ready && v.Reason != "" && v.Next != nil {
		e.Footer = strings.TrimSpace(cleanMessage(v.Reason))
	}
	return e, nil
}

// spotSelect 釣魚中心的釣點選單（有漁船才顯示；外海、深海要出航）。
// 第 7 批起釣法（浮釣、底釣、路亞）也放在這個選單（元件列已經用滿）：值是「spot:N」或「method:代碼」。
func (p *Panel) spotSelect(o services.FishingOverview, row int) {
	var options []option
	for _, m := range fishing.Methods { // 🎯 釣法：隨時都能換（下一竿生效）
		if m == o.Method {
			continue
		}
		options = append(options, option{p.f("釣法改成%s", p.s(fishing.MethodNames[m])), "method:" + m, p.s(fishing.MethodHints[m]), ""})
	}
	for _, s := range []struct {
		spot  int
		label string
		desc  string
	}{
		{0, "🏞️ 小溪", "淡水魚，收入和以前一樣"},
		{1, "🌊 海岸", "27 種海魚，價格高；有連竿與品相加成"},
	} {
		if s.spot == o.Spot || !o.CoastUnlocked || o.Active || o.OnTrip {
			continue
		}
		options = append(options, option{p.f("前往%s", p.s(s.label)), "spot:" + strconv.Itoa(s.spot), p.s(s.desc), ""})
	}
	placeholder := p.f("🎯 %s｜換釣法…", p.s(o.MethodLabel))
	if o.CoastUnlocked {
		placeholder = p.f("📍 %s　🎯 %s｜切換釣點、釣法…", p.s(o.SpotLabel), p.s(o.MethodLabel))
	}
	p.selectMenu(placeholder, options, func(ctx context.Context, it ui.Interaction, code string) error {
		if m, ok := strings.CutPrefix(code, "method:"); ok {
			p.act(ctx, it, p.call("set_fishing_method", func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().SetFishingMethod(ctx, p.playerID, m)
			}), actOpts{})
			return nil
		}
		spot, err := strconv.Atoi(strings.TrimPrefix(code, "spot:"))
		if err != nil {
			return err
		}
		p.act(ctx, it, p.call("set_fishing_spot", func(ctx context.Context) (services.ActionResult, error) {
			return p.svc().SetFishingSpot(ctx, p.playerID, spot)
		}), actOpts{})
		return nil
	}, row, "")
}

// spotLine 釣魚中心第一行：目前的釣點與連竿；還沒有漁船時說明海岸在幾級開放。
func (p *Panel) spotLine(o services.FishingOverview) string {
	if !o.CoastUnlocked {
		return p.f("📍 釣點：🏞️ 小溪（農場 Lv.%d 可以到「🚤 漁船」買船去 🌊 海岸）\n", o.BoatFarmLevel)
	}
	line := p.f("📍 釣點：**%s**　%s", p.s(o.SpotLabel), p.s(o.BoatLabel))
	if o.Tide != "" && o.TideEnds != nil { // 🌊 潮汐（第 7 批，只有海岸）
		line += p.f("　%s（%s結束）", p.s(fishing.TideLabel(o.Tide)), tsv(*o.TideEnds, "R"))
	}
	if o.Spot != 0 {
		line += p.f("　🔥 連竿 %d（+%d%%）", o.Streak, o.StreakPct)
	}
	return line + "\n"
}

// tripLine 釣魚中心最下面、貼近按鈕的出航狀態（前面帶換行；沒有專業漁船時是空的）。
func (p *Panel) tripLine(o services.FishingOverview) string {
	if o.OnTrip {
		line := p.f("⛵ **%s出航中**，%s回到海岸", p.s(o.SpotLabel), tsv(o.TripEndsAt, "R"))
		if o.TripStorm {
			line += p.s("（⛈️ 暴風：傳說魚變多、魚更兇）")
		}
		return "\n" + line
	}
	if len(o.Trips) == 0 {
		return ""
	}
	var line string
	switch {
	case o.ServiceFee > 0: // 🔧 保養（第 9 批）
		line = p.f("🔧 漁船每出航 %d 次要保養一次：付 %s 金幣保養後才能再出航", boat.Current().Upkeep.Every, money(o.ServiceFee))
	case o.TripsLeft <= 0:
		line = p.s("⛵ 今天的出航次數用完了（台灣時間 00:00 重置）")
	case o.NextTripAt != nil:
		line = p.f("⛵ 漁船整備中，%s可以再出航（今天還能 %d 次）", tsv(*o.NextTripAt, "R"), o.TripsLeft)
	default:
		line = p.f("⛵ 可以出航（今天還能 %d 次，每次 %d 分鐘）", o.TripsLeft, boat.Current().TripMinutes)
		ready := false
		for _, t := range o.Trips {
			ready = ready || t.Ready
		}
		if !ready && o.Trips[0].Reason != "" {
			line += "\n" + cleanMessage(p.s(o.Trips[0].Reason))
		}
		if o.StormToday {
			line += p.s("\n⛈️ 今天暴風：出航的傳說魚變多，但魚更兇")
		}
		if o.ServiceLeft > 0 && o.ServiceLeft <= 3 {
			line += p.f("\n🔧 再出航 %d 次要保養", o.ServiceLeft)
		}
	}
	return "\n" + line
}

// tripButtons 出航按鈕（外海、深海）：魚簍空位不夠時先提醒，再按一次才出發；出發前會先做人機確認。
func (p *Panel) tripButtons(o services.FishingOverview, row int) {
	if o.Active || o.OnTrip {
		return
	}
	if o.ServiceFee > 0 { // 🔧 要保養（第 9 批）：出航按鈕換成保養按鈕，按兩次確認
		label, style := p.f("需要保養（%s 金）", money(o.ServiceFee)), ui.Primary
		if p.confirm == "boat_service" {
			label, style = p.f("確定花 %s 金幣保養？", money(o.ServiceFee)), ui.Danger
		}
		p.button(label, func(ctx context.Context, it ui.Interaction) error {
			if p.confirm != "boat_service" {
				p.confirm = "boat_service"
				p.refresh(ctx, it, p.f("再按一次確定花 %s 金幣保養漁船。", money(o.ServiceFee)), nil, p.s("重繪"), time.Time{})
				return nil
			}
			p.act(ctx, it, p.call("service_boat", func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().ServiceBoat(ctx, p.playerID)
			}), actOpts{})
			return nil
		}, btn{emoji: "🔧", style: style, row: row, disabled: o.Gold < o.ServiceFee})
		return
	}
	free := o.BasketCapacity - o.Basket
	for _, t := range o.Trips {
		key := "trip_" + strconv.Itoa(t.Spot)
		label, style := p.f("出航%s（%s 金）", p.s(fishing.SpotNames[t.Spot]), money(t.Fee)), ui.Primary
		if p.confirm == key {
			label, style = p.f("⚠️ 魚簍只剩 %d 格，確定出航？", free), ui.Danger
		}
		p.button(label, func(ctx context.Context, it ui.Interaction) error {
			if free < o.BasketWarn && p.confirm != key {
				p.confirm = key
				p.refresh(ctx, it, p.f("⚠️ 魚簍只剩 %d 格，出航 %d 分鐘可能裝不下。先賣掉一些魚，或再按一次直接出航。",
					free, boat.Current().TripMinutes), nil, p.s("重繪"), time.Time{})
				return nil
			}
			spot := t.Spot
			p.fishCall(ctx, it, "depart_fishing", func(ctx context.Context) (services.FishingView, error) {
				return p.svc().DepartFishing(ctx, p.playerID, spot)
			})
			return nil
		}, btn{emoji: fishing.SpotEmoji[t.Spot], style: style, row: row, disabled: !t.Ready})
	}
}

// ---------- 船上道具（第 3 批） ----------

// boatItemLines 漁船頁的道具清單：持有數量、價格（漂流瓶道具標示來源）與效果。
func (p *Panel) boatItemLines(v services.BoatView) []string {
	var lines []string
	for _, i := range v.Items {
		src := p.s("🍾 漂流瓶")
		if i.Price > 0 {
			src = p.f("💰 %s 金", money(i.Price))
		}
		lines = append(lines, p.f("%s **×%d**　%s\n　%s", p.s(i.Label), i.Have, src, p.s(i.Desc)))
	}
	if v.TimedSlots > 1 {
		lines = append(lines, p.s("❄️ 冷藏艙：集魚燈、冰鮮箱可以同時開"))
	} else {
		lines = append(lines, p.s("⏱️ 集魚燈、冰鮮箱同時只能開 1 個（❄️ 冷藏艙可以同時開 2 個）"))
	}
	return lines
}

// itemsLine 開著的道具效果（前面帶換行；沒有時是空的）。
func (p *Panel) itemsLine(s services.BoatItemsState) string {
	if !s.Any() {
		return ""
	}
	var parts []string
	if s.PowderLeft > 0 {
		parts = append(parts, p.f("🍤 剩 %d 竿", s.PowderLeft))
	}
	if s.LampUntil != nil {
		parts = append(parts, p.f("🔦 %s結束", tsv(*s.LampUntil, "R")))
	}
	if s.IceUntil != nil {
		parts = append(parts, p.f("🧊 %s結束", tsv(*s.IceUntil, "R")))
	}
	if s.TridentLeft > 0 {
		parts = append(parts, p.f("🪝 剩 %d 竿", s.TridentLeft))
	}
	if s.LuckyFloat {
		parts = append(parts, p.s("🌟 下一竿至少史詩"))
	}
	if s.Clips > 0 {
		parts = append(parts, p.f("🛟 ×%d", s.Clips))
	}
	// 隨機事件的效果（第 5-1 批）
	if s.DolphinLeft > 0 {
		parts = append(parts, p.f("🐬 ×%d", s.DolphinLeft))
	}
	if s.JellyLeft > 0 {
		parts = append(parts, p.f("🪼 ×%d", s.JellyLeft))
	}
	if s.SchoolLeft > 0 {
		parts = append(parts, p.f("🐟 ×%d", s.SchoolLeft))
	}
	if s.Gull {
		parts = append(parts, p.s("🐦 下一竿至少稀有"))
	}
	if s.Rainbow {
		parts = append(parts, p.s("🌈 下一竿 ⭐⭐⭐"))
	}
	if s.DealerUntil != nil {
		parts = append(parts, p.f("🧑‍🍳 %s結束", tsv(*s.DealerUntil, "R")))
	}
	return "\n🧰 " + strings.Join(parts, "　")
}

// boatItemControls 使用道具、買道具的選單；選了要買的道具後出現數量按鈕（第 3 列）。
func (p *Panel) boatItemControls(v services.BoatView) {
	var use, buy []option
	for _, i := range v.Items {
		if i.Usable {
			use = append(use, option{p.f("使用 %s（剩 %d）", p.s(i.Label), i.Have), i.Code, runes(p.s(i.Desc), 100), ""})
		}
		if i.Price > 0 {
			buy = append(buy, option{p.f("買 %s（%s 金）", p.s(i.Label), money(i.Price)), i.Code, runes(p.s(i.Desc), 100), ""})
		}
	}
	p.selectMenu(p.s("🧰 使用道具…"), use, func(ctx context.Context, it ui.Interaction, code string) error {
		p.act(ctx, it, p.call("use_boat_item", func(ctx context.Context) (services.ActionResult, error) {
			return p.svc().UseBoatItem(ctx, p.playerID, code)
		}), actOpts{})
		return nil
	}, 1, "")
	selected := strings.TrimPrefix(p.confirm, "buy_item:")
	if selected == p.confirm {
		selected = ""
	}
	p.selectMenu(p.s("🛒 買道具…"), buy, func(ctx context.Context, it ui.Interaction, code string) error {
		p.confirm = "buy_item:" + code
		p.refresh(ctx, it, p.s("👇 選擇要買幾個"), nil, p.s("重繪"), time.Time{})
		return nil
	}, 2, selected)
	if selected == "" {
		return
	}
	price := 0
	for _, i := range v.Items {
		if i.Code == selected {
			price = i.Price
		}
	}
	for _, q := range []int{1, 5} {
		qty := q
		p.button(p.f("買 %d 個（%s 金）", qty, money(price*qty)), func(ctx context.Context, it ui.Interaction) error {
			p.act(ctx, it, p.call("buy_boat_item", func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().BuyBoatItem(ctx, p.playerID, selected, qty)
			}), actOpts{})
			return nil
		}, btn{emoji: "🛒", style: ui.Success, row: 3, disabled: v.Gold < price*qty})
	}
	p.button(p.s("取消"), func(ctx context.Context, it ui.Interaction) error {
		p.confirm = ""
		p.refresh(ctx, it, "", nil, p.s("重繪"), time.Time{})
		return nil
	}, btn{emoji: "✖️", row: 3})
}
