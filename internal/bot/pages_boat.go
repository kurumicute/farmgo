package bot

// 子面板：漁船（Go 版新增，2026-12-21，規則見 game/boat，設計見「釣魚深化_流程圖.md」）。
// 入口在釣魚中心；買漁船、升級，關鍵資訊（下一級缺什麼）放最下面貼近按鈕。

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"farmgm/i18n"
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
	if l.Owned { // 2026-12-22 精簡：買過的不再寫價格
		return p.f("%s **Lv.%d %s**：%s", mark, l.Level, p.s(l.Label), p.s(l.Unlocks))
	}
	cost := p.f("💰 %s", money(l.Price))
	if l.MaterialQty > 0 {
		cost += p.f("＋%s ×%d", p.s(l.MaterialLabel), l.MaterialQty)
	}
	return p.f("%s **Lv.%d %s**：%s\n　%s（農場 Lv.%d）", mark, l.Level, p.s(l.Label), p.s(l.Unlocks), cost, l.FarmLevel)
}

func (p *Panel) buildBoat(_ context.Context, data any) (*ui.Embed, error) {
	v := data.(services.BoatView)
	e := &ui.Embed{Title: p.s("🚤 ✦ 漁船 ✦"), Color: Sea}
	intro := p.s("漁船越好，能去的釣點越多，魚也越貴。")
	var levels []string
	for _, l := range v.Levels {
		levels = append(levels, p.boatLevelLine(l))
	}
	parts := []any{intro, Section{Title: p.s("漁船等級"), Lines: levels}}
	if v.Level > 0 {
		parts = append(parts, Section{Title: p.s("🧰 船上道具（海岸以上有效）"), Lines: p.boatItemLines(v)})
		parts = append(parts, p.f("目前：**%s**　📍 %s　🔥 連竿 %d（+%d%%）", p.s(v.Label), p.s(v.SpotLabel), v.Streak, v.StreakPct)+
			p.itemsLine(v.Active))
		if v.Ship > v.Level { // 搭船長的船（2026-12-26）
			parts = append(parts, p.f("🚢 這趟搭的船是 **%s**：%s（回岸前照這艘船算）", p.s(boat.Label(v.Ship)), p.shipPerks(v.Ship)))
		}
		if note := p.merchantLine(v.Sea); note != "" { // 🧭 出航中：道具跟航海船商買（2026-12-26）
			parts = append(parts, note)
		}
	}
	parts = append(parts, p.holdSection(v, 4)) // 組隊出航的共用魚艙（2026-12-22 從釣具商店搬過來）
	// 下一級缺什麼放最後，貼近按鈕
	if n := v.Next; n != nil {
		need := p.f("⬆️ 下一級 **%s**：💰 %s（你有 %s）", p.s(n.Label), money(n.Price), money(v.Gold))
		if n.MaterialQty > 0 {
			need += p.f("　%s **%d / %d**", p.s(n.MaterialLabel), v.MaterialHave, n.MaterialQty)
		}
		if n.Level == boat.LevelLegend && v.MaterialHave < n.MaterialQty { // 🌠 星海龍骨（2026-12-28）
			need += p.f("\n　在深海、傳說海域釣魚會撿到，今天還能撿 **%d** 個", v.KeelLeft)
		}
		if v.FarmLevel < n.FarmLevel {
			need += p.f("　🔒 農場 Lv.%d（目前 Lv.%d）", n.FarmLevel, v.FarmLevel)
		}
		parts = append(parts, need)
	} else {
		parts = append(parts, p.s("🏆 漁船已經是最高等級了！"))
	}
	if v.Missed != "" && !strings.HasPrefix(p.confirm, "use_item:") { // 正在確認要不要用道具時，下面的提示已經寫了
		parts = append(parts, v.Missed)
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
		options = append(options, option{p.f("釣法改成%s", p.s(fishing.MethodLabel(m, o.Spot))), "method:" + m, p.s(fishing.MethodHints[m]), ""})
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
	if !o.CoastUnlocked && !o.OnTrip { // 沒有船也能搭別人的船出航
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
	if o.Missed != "" { // 🏝️ 沒上船（2026-12-25）：寫在一般的出航狀態前面
		return "\n" + o.Missed + p.tripState(o)
	}
	return p.tripState(o)
}

func (p *Panel) tripState(o services.FishingOverview) string {
	if o.OnTrip {
		line := p.f("⛵ **%s出航中**，%s回到海岸", p.s(o.SpotLabel), tsv(o.TripEndsAt, "R"))
		if o.TripStorm {
			line += p.s("（⛈️ 暴風：傳說魚變多、魚更兇）")
		}
		if o.Crew != nil { // 組隊出航（2026-12-22）
			line = p.crewLines(o.Crew)
		}
		return "\n" + line
	}
	switch {
	case o.Crew != nil:
		return p.s("\n⛵ 你回來了，等隊友都回航就會結算")
	case o.NotReady:
		return p.s("\n⚠️ 你在船上，但還沒按「準備好了」：船長出發時你會留在岸上，按「等待出發」去準備")
	case o.Waiting:
		return p.s("\n🚢 你在船上等出發，按「等待出發」查看")
	case o.ResultNew:
		return p.s("\n📦 組隊出航結算好了，按「組隊結算」查看")
	case o.TicketOnly:
		return p.f("\n🎫 你有出航券：農場等級到了（外海 Lv.%d、深海 Lv.%d、傳說海域 Lv.%d）就能當船長組隊出航", boat.CaptainFarmLevel(fishing.SpotOffshore),
			boat.CaptainFarmLevel(fishing.SpotAbyss), boat.CaptainFarmLevel(fishing.SpotLegend))
	case len(o.Trips) == 0 && o.SailOpen:
		return p.s("\n🚢 沒有船也能組隊出航：按「出航」上別人的船")
	case len(o.Trips) == 0:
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

// ---------- 船上道具（第 3 批） ----------

// boatItemLines 漁船頁的道具清單：持有數量、價格（漂流瓶道具標示來源）與效果。
func (p *Panel) boatItemLines(v services.BoatView) []string {
	var lines []string
	for _, i := range v.Items {
		src := p.s("🍾 漂流瓶")
		if i.Price > 0 {
			src = p.f("💰 %s 金", seaPrice(v.Sea, i.Price))
		}
		lines = append(lines, p.f("%s **×%d**　%s\n　%s", p.s(i.Label), i.Have, src, p.s(i.Desc)))
		if i.Code == boat.ItemClip {
			lines = append(lines, p.f("　👉 現在會救：%s", p.clipNames(v.Active.ClipFor)))
		}
	}
	if v.TimedSlots > 1 {
		lines = append(lines, p.s("❄️ 冷藏艙：集魚燈、冰鮮箱可以同時開"))
	} else {
		lines = append(lines, p.s("⏱️ 集魚燈、冰鮮箱同時只能開 1 個（❄️ 冷藏艙可以同時開 2 個）"))
	}
	return lines
}

// clipNames 保險扣要救的稀有度（都不救時說明先存著）。
func (p *Panel) clipNames(rarities []string) string {
	if len(rarities) == 0 {
		return p.s("都不救，先存著")
	}
	names := make([]string, len(rarities))
	for i, r := range rarities {
		names[i] = fishing.RarityEmoji[r] + " " + p.s(fishing.RarityNames[r])
	}
	return strings.Join(names, p.s("、"))
}

// clipNone 保險扣選單的「都不救」（Discord 的選單至少要選 1 項）。
const clipNone = "none"

// clipSelect 🛟 選保險扣要救哪些稀有度（可複選，2026-12-27 使用者要求）。
func (p *Panel) clipSelect(current []string) {
	opts := make([]ui.SelectOption, 0, len(fishing.Rarities)+1)
	for _, r := range fishing.Rarities {
		opts = append(opts, ui.SelectOption{Label: p.f("保險扣救%s魚", p.s(fishing.RarityNames[r])), Value: r, Emoji: fishing.RarityEmoji[r],
			Default: slices.Contains(current, r)})
	}
	opts = append(opts, ui.SelectOption{Label: p.s("保險扣都不救，先存著"), Value: clipNone, Emoji: "🚫", Default: len(current) == 0})
	p.add(&ui.Select{Placeholder: p.s("🛟 保險扣要救哪些魚（可複選）…"), Row: 3, MinValues: 1, MaxValues: len(opts), Options: opts,
		OnSelectMany: func(ctx context.Context, it ui.Interaction, values []string) error {
			picked := slices.DeleteFunc(slices.Clone(values), func(v string) bool { return v == clipNone })
			if len(picked) < len(values) && len(current) > 0 { // 剛選了「都不救」：其他還勾著的不算；原本就是都不救時則以新勾的為準
				picked = nil
			}
			p.act(ctx, it, p.call("set_clip_rarities", func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().SetClipRarities(ctx, p.playerID, picked)
			}), actOpts{})
			return nil
		}})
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
	if s.MasterLeft > 0 {
		parts = append(parts, p.f("🧑‍🏫 剩 %d 竿", s.MasterLeft))
	}
	if s.TridentLeft > 0 {
		parts = append(parts, p.f("🪝 剩 %d 竿", s.TridentLeft))
	}
	if s.LuckyFloat {
		parts = append(parts, p.s("🌟 下一竿至少史詩"))
	}
	if s.Clips > 0 {
		icons := "🚫"
		if len(s.ClipFor) > 0 {
			icons = ""
			for _, r := range s.ClipFor {
				icons += fishing.RarityEmoji[r]
			}
		}
		parts = append(parts, p.f("🛟 ×%d（%s）", s.Clips, icons))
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

// useBoatItem 使用船上道具；服務層回傳 Ask（不在船上等）時不用掉，改成顯示確認按鈕。
func (p *Panel) useBoatItem(ctx context.Context, it ui.Interaction, code string, sure bool) {
	ask := false
	use := func(ctx context.Context) (string, error) {
		r, err := Call(i18n.WithLang(ctx, p.lang), p.cmds.Runner, "use_boat_item", func(ctx context.Context) (services.ActionResult, error) {
			return p.svc().UseBoatItem(ctx, p.playerID, code, sure)
		})
		if ask = err == nil && r.Ask; ask {
			p.confirm = "use_item:" + code
			return r.Message, nil
		}
		return "✅ " + r.Message, err
	}
	p.act(ctx, it, use, actOpts{plain: true})
}

// boatItemControls 使用道具、買道具的選單；選了要買的道具後出現數量按鈕（第 3 列；2026-12-27 起可以自訂數量）。
func (p *Panel) boatItemControls(v services.BoatView) {
	var use, buy []option
	for _, i := range v.Items {
		if i.Usable {
			use = append(use, option{p.f("使用 %s（剩 %d）", p.s(i.Label), i.Have), i.Code, runes(p.s(i.Desc), 100), ""})
		}
		if i.Price > 0 && !i.NoNeed {
			buy = append(buy, option{p.f("買 %s（%s 金）", p.s(i.Label), seaPrice(v.Sea, i.Price)), i.Code, runes(p.s(i.Desc), 100), ""})
		}
	}
	asking := strings.TrimPrefix(p.confirm, "use_item:")
	if asking == p.confirm {
		asking = ""
	}
	p.selectMenu(p.s("🧰 使用道具…"), use, func(ctx context.Context, it ui.Interaction, code string) error {
		p.useBoatItem(ctx, it, code, false)
		return nil
	}, 1, asking)
	selected := strings.TrimPrefix(p.confirm, "buy_item:")
	if selected == p.confirm {
		selected = ""
	}
	placeholder := p.s("🛒 買道具…")
	if v.Sea.AtSea() {
		placeholder = p.s("🧭 跟航海船商買道具…")
	}
	p.selectMenu(placeholder, buy, func(ctx context.Context, it ui.Interaction, code string) error {
		p.confirm = "buy_item:" + code
		p.refresh(ctx, it, p.s("👇 選擇要買幾個"), nil, p.s("重繪"), time.Time{})
		return nil
	}, 2, selected)
	if asking != "" { // 組隊出航沒上船（或還沒準備好）：按了才真的用掉
		p.nav(p.s("去出航頁"), "sail", btn{emoji: "⛵", style: ui.Primary, row: 3})
		p.button(p.f("還是要用 %s", p.s(boat.ItemLabel(asking))), func(ctx context.Context, it ui.Interaction) error {
			p.useBoatItem(ctx, it, asking, true)
			return nil
		}, btn{style: ui.Danger, row: 3})
		p.button(p.s("取消"), func(ctx context.Context, it ui.Interaction) error {
			p.confirm = ""
			p.refresh(ctx, it, "", nil, p.s("重繪"), time.Time{})
			return nil
		}, btn{emoji: "✖️", row: 3})
	}
	if selected == "" {
		if asking == "" { // 第 3 列空著時
			p.clipSelect(v.Active.ClipFor)
		}
		return
	}
	price, title := 0, ""
	for _, i := range v.Items {
		if i.Code == selected {
			price, title = i.Price, p.f("買 %s（%s 金）", p.s(i.Label), seaPrice(v.Sea, i.Price))
		}
	}
	buyQty := func(ctx context.Context, it ui.Interaction, qty int) {
		p.act(ctx, it, p.call("buy_boat_item", func(ctx context.Context) (services.ActionResult, error) {
			return p.svc().BuyBoatItem(ctx, p.playerID, selected, qty)
		}), actOpts{})
	}
	for _, q := range []int{1, 5} {
		qty := q
		cost := v.Sea.Cost(price * qty)
		p.button(p.f("買 %d 個（%s 金）", qty, money(cost)), func(ctx context.Context, it ui.Interaction) error {
			buyQty(ctx, it, qty)
			return nil
		}, btn{emoji: "🛒", style: ui.Success, row: 3, disabled: v.Gold < cost})
	}
	most := min(boat.ItemMaxBuy, v.Sea.Affordable(v.Gold, price)) // 出航中跟航海船商買比較貴，買得起的比較少
	p.button(p.s("自訂數量…"), func(ctx context.Context, it ui.Interaction) error {
		return it.SendModal(ctx, p.quantityModal(title, p.f("要買幾個（最多 %d）", most), most, buyQty))
	}, btn{emoji: "✏️", row: 3, disabled: most < 1})
	p.button(p.s("取消"), func(ctx context.Context, it ui.Interaction) error {
		p.confirm = ""
		p.refresh(ctx, it, "", nil, p.s("重繪"), time.Time{})
		return nil
	}, btn{emoji: "✖️", row: 3})
}
