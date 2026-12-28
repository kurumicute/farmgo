package bot

// 子面板：出航（Go 版新增，2026-12-22，規則見 game/boat/party.go，設計見「組隊出航_流程圖.md」）。
//
//   - sail：⛵ 出航頁（單人、組隊、上別人的船）。已經在船上時顯示等出發的船，出航中顯示隊伍。
//   - party_hold：📦 共用魚艙（出航中）或結算（回航後保留 7 天）。
//
// 等出發時每 15 秒檢查一次有沒有變化（有人上船、準備好、出發、解散），有變化才重畫；從最後一次點擊起最多 14 分鐘
// （Discord 的互動憑證 15 分鐘就失效）。

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"farmgm/internal/bot/ui"
	"farmgm/internal/game/boat"
	"farmgm/internal/game/fishing"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/services"
)

const (
	crewPollEvery = 15 * time.Second
	crewPollLimit = 14 * time.Minute
	// PartyJoinPrefix 招募卡「上船」按鈕的 custom_id 開頭，後面接隊伍編號（固定不變，Bot 重啟後按鈕仍然有效）
	PartyJoinPrefix = "farmgm:party:"
)

// partyPages 顯示組隊出航狀態的頁面：讀取前先看自己那一隊能不能結算（panel.go prepareWith）。
var partyPages = map[string]bool{"fishing": true, "sail": true, "party_hold": true}

func (p *Panel) loadSail(ctx context.Context) (any, error) { return p.svc().SailPage(ctx, p.playerID) }

func (p *Panel) buildSail(_ context.Context, data any) (*ui.Embed, error) {
	v := data.(services.SailView)
	p.crewSignal = ""
	switch {
	case v.Room != nil:
		p.crewSignal = v.Room.Signal
		return p.buildPartyRoom(v, v.Room), nil
	case v.Crew != nil:
		return p.buildPartySailing(v), nil
	}
	return p.buildSailMenu(v), nil
}

// ---------- 出航頁 ----------

func (p *Panel) buildSailMenu(v services.SailView) *ui.Embed {
	e := &ui.Embed{Title: p.s("⛵ 出航"), Color: Sea}
	lines := []string{p.f("今天剩 **%d** 次｜出航費 外海 %s・深海 %s・傳說海域 %s", v.TripsLeft, money(boat.TripFee(fishing.SpotOffshore)),
		money(boat.TripFee(fishing.SpotAbyss)), money(boat.TripFee(fishing.SpotLegend)))}
	if a, b, c := v.Tickets[fishing.SpotOffshore], v.Tickets[fishing.SpotAbyss], v.Tickets[fishing.SpotLegend]; a+b+c > 0 {
		lines = append(lines, p.f("🎫 出航券 外海 **%d**・深海 **%d**・傳說海域 **%d**（沒有船、漁船整備中也能當一次船長）", a, b, c))
	}
	switch { // 🌠 傳說海域每天 1 次（2026-12-28）；等級還不能去的人不顯示
	case v.LegendVisited:
		lines = append(lines, p.s("🌠 傳說海域：今天去過了（每天 1 次，台灣時間 00:00 重置）"))
	case v.FarmLevel >= boat.CrewFarmLevel(fishing.SpotLegend):
		lines = append(lines, p.s("🌠 傳說海域：今天還沒去（每天 1 次）"))
		if v.LegendBaitLow {
			lines = append(lines, p.f("🪱 深海誘餌、龍涎香餌不到 %d 個，去傳說海域可能不夠用一趟", boat.LegendBaitWarn))
		}
	}
	if v.StormToday {
		lines = append(lines, p.s("⛈️ 今天暴風：出航的傳說魚變多，但魚更兇"))
	}
	lines = append(lines, Line, p.s("🚢 **招募中的船**"))
	switch {
	case !v.HasGroup:
		lines = append(lines, p.s("你的農場還沒有主群組，不能當船長（還是可以上別人的船）"))
	case len(v.Open) == 0:
		lines = append(lines, p.s("目前沒有，自己開一艘找人上船吧"))
	}
	var open []option
	for i, o := range v.Open {
		spot := p.s(fishing.SpotLabel(o.Spot))
		if i < 10 {
			where := ""
			if o.Elsewhere {
				where = p.s("｜🌐 其他伺服器")
			}
			where = p.f("｜👑 收 %d%%", o.SharePct) + where
			lines = append(lines, p.f("%d. %s｜%s｜%d/%d 人｜魚艙 %d｜%s解散", i+1, escapeMD(o.Captain), spot, o.Crew, boat.MaxCrew(o.Spot),
				o.Capacity, tsv(o.ExpiresAt, "R"))+where)
		}
		desc := p.f("%d/%d 人｜出航費 %s 金", o.Crew, boat.MaxCrew(o.Spot), money(boat.TripFee(o.Spot))) + p.f("｜👑 收 %d%%", o.SharePct)
		open = append(open, option{p.f("上 %s 的船（%s）", plainName(o.Captain), spot), strconv.FormatInt(o.ID, 10), desc, fishing.SpotEmoji[o.Spot]})
	}
	// 現在能不能出航放最後，貼近按鈕
	switch {
	case v.OnTrip:
		lines = append(lines, Line, p.f("⛵ **%s出航中**，%s回到海岸", p.s(v.SpotLabel), tsv(v.TripEndsAt, "R")))
	case v.TripsLeft <= 0:
		lines = append(lines, Line, p.s("⛵ 今天的出航次數用完了（台灣時間 00:00 重置）"))
	case v.NextTripAt != nil:
		lines = append(lines, Line, p.f("⛵ 整備中，%s可以再出航", tsv(*v.NextTripAt, "R")))
		if slices.ContainsFunc(v.Party, func(o services.PartyOption) bool { return o.Ticket && o.Ready }) { // 🎫 無視冷卻（2026-12-27）
			lines = append(lines, p.s("🎫 有出航券不用等：按有 🎫 的「組隊」就能出航，一個人也可以"))
		}
	case v.Active:
		lines = append(lines, Line, p.s("🎣 先釣完這一竿才能出航"))
	default:
		if why := p.sailWhy(v); why != "" {
			lines = append(lines, Line, why)
		}
	}
	if v.Missed != "" { // 🏝️ 沒上船（2026-12-25）：最後一行，貼近按鈕
		lines = append(lines, Line, v.Missed)
	}
	e.Description = runes(strings.Join(lines, "\n"), 4000)
	busy := v.OnTrip || v.Active || v.TripsLeft <= 0
	for _, t := range v.Solo {
		p.soloButton(t, v, busy || v.NextTripAt != nil)
	}
	for _, o := range v.Party {
		p.partyButton(o, busy)
	}
	p.selectMenu(p.s("🙋 選一艘船上船…"), open, func(ctx context.Context, it ui.Interaction, value string) error {
		id, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return gameerr.Validationf("找不到這個項目。")
		}
		p.act(ctx, it, p.call("join_party", func(ctx context.Context) (services.ActionResult, error) {
			return p.svc().JoinParty(ctx, p.playerID, id)
		}), actOpts{})
		return nil
	}, 1, "")
	if v.ServiceFee > 0 {
		p.serviceButton(v.ServiceFee, v.Gold, 2)
	}
	if v.Result != 0 {
		style := ui.Secondary
		if v.ResultNew {
			style = ui.Success
		}
		p.nav(p.s("組隊結算"), "party_hold", btn{emoji: "📦", row: 2, style: style})
	}
	p.sailNav(3)
	return e
}

// plainName 按鈕、選單用的玩家名稱（不支援 markdown，不能放跳脫字元）。
func plainName(s string) string { return plainReplacer.Replace(escapeMD(s)) }

// sailWhy 不能出航的原因：單人、組隊都不行時說明最容易達成的那個。
func (p *Panel) sailWhy(v services.SailView) string {
	why := ""
	for _, t := range v.Solo {
		if t.Ready {
			return ""
		}
		if why == "" {
			why = t.Reason
		}
	}
	for _, o := range v.Party {
		if o.Ready {
			return ""
		}
		if why == "" {
			why = o.Reason
		}
	}
	return cleanMessage(p.s(why))
}

// soloButton 單人出航：魚簍空位不夠時先提醒，再按一次才出發；出發前會先做人機確認。
func (p *Panel) soloButton(t services.TripOption, v services.SailView, busy bool) {
	key := "trip_" + strconv.Itoa(t.Spot)
	label, style := p.f("單人・%s", p.s(fishing.SpotNames[t.Spot])), ui.Primary
	if p.confirm == key {
		label, style = p.f("⚠️ 魚簍只剩 %d 格，確定出航？", v.Free), ui.Danger
	}
	p.button(label, func(ctx context.Context, it ui.Interaction) error {
		if v.Free < v.BasketWarn && p.confirm != key {
			p.confirm = key
			p.refresh(ctx, it, p.f("⚠️ 魚簍只剩 %d 格，出航 %d 分鐘可能裝不下。先賣掉一些魚，或再按一次直接出航。",
				v.Free, boat.Current().TripMinutes), nil, p.s("重繪"), time.Time{})
			return nil
		}
		p.fishCall(ctx, it, "depart_fishing", func(ctx context.Context) (services.FishingView, error) {
			return p.svc().DepartFishing(ctx, p.playerID, t.Spot)
		})
		return nil
	}, btn{emoji: fishing.SpotEmoji[t.Spot], style: style, row: 0, disabled: busy || !t.Ready})
}

func (p *Panel) partyButton(o services.PartyOption, busy bool) {
	emoji := "🚢"
	if o.Ticket {
		emoji = "🎫" // 這趟會用掉出航券
	}
	p.button(p.f("組隊・%s", p.s(fishing.SpotNames[o.Spot])), func(ctx context.Context, it ui.Interaction) error {
		p.act(ctx, it, p.call("create_party", func(ctx context.Context) (services.ActionResult, error) {
			return p.svc().CreateParty(ctx, p.playerID, o.Spot)
		}), actOpts{})
		return nil
	}, btn{emoji: emoji, style: ui.Success, row: 0, disabled: busy || !o.Ready})
}

// serviceButton 🔧 保養漁船（按兩次確認）。
func (p *Panel) serviceButton(fee, gold, row int) {
	label, style := p.f("需要保養（%s 金）", money(fee)), ui.Primary
	if p.confirm == "boat_service" {
		label, style = p.f("確定花 %s 金幣保養？", money(fee)), ui.Danger
	}
	p.button(label, func(ctx context.Context, it ui.Interaction) error {
		if p.confirm != "boat_service" {
			p.confirm = "boat_service"
			p.refresh(ctx, it, p.f("再按一次確定花 %s 金幣保養漁船。", money(fee)), nil, p.s("重繪"), time.Time{})
			return nil
		}
		p.act(ctx, it, p.call("service_boat", func(ctx context.Context) (services.ActionResult, error) {
			return p.svc().ServiceBoat(ctx, p.playerID)
		}), actOpts{})
		return nil
	}, btn{emoji: "🔧", style: style, row: row, disabled: gold < fee})
}

func (p *Panel) sailNav(row int) {
	p.nav(p.s("回釣魚中心"), "fishing", btn{emoji: "🎣", row: row})
	p.nav(p.s("回總覽"), "main", btn{emoji: "🏠", row: row})
}

// ---------- 等出發 ----------

func (p *Panel) buildPartyRoom(v services.SailView, r *services.PartyRoom) *ui.Embed {
	names := make([]string, len(r.Members))
	ready := 0
	for i, m := range r.Members {
		mark := "⏳"
		switch {
		case m.Captain:
			mark = "👑"
		case m.Ready:
			mark = "✅"
			ready++
		}
		names[i] = mark + " " + escapeMD(m.Name)
	}
	lines := []string{strings.Join(names, "　"), p.f("📦 魚艙 %d 格｜💰 每人出航費 %s（出發才扣）", r.Capacity, money(r.Fee)), p.shareLine(r.SharePct)}
	if r.Ticket {
		lines = append(lines, p.f("🎫 出發時會用掉 1 張%s", p.s(boat.ItemLabel(boat.Ticket(r.Spot)))))
	}
	if r.Enough > r.Capacity {
		lines = append(lines, p.f("⚠️ %d 人出航大約需要 %d 格，可以到漁船頁升級魚艙", len(r.Members), r.Enough))
	}
	if v.Active {
		lines = append(lines, p.s("🎣 你還在釣魚，先釣完這一竿"))
	}
	var hint string
	switch {
	case r.IsCaptain && len(r.Members) == 1:
		hint = p.s("👇 按「發招募卡」找人，或直接「出發」")
	case r.IsCaptain && ready < len(r.Members)-1:
		hint = p.f("👇 還有 %d 人沒準備好，現在出發他們會留在岸上", len(r.Members)-1-ready)
	case r.IsCaptain:
		hint = p.s("👇 大家都準備好了，按「出發」")
	case r.Blocked != "":
		hint = p.f("⚠️ 現在出發你會留在岸上：%s", cleanMessage(r.Blocked))
	case r.Ready:
		hint = p.s("✅ 你準備好了，等船長出發（畫面會自動更新）")
	default:
		hint = p.s("👇 按「準備好了」，沒準備好的人會留在岸上")
	}
	lines = append(lines, Line, p.f("⏰ %s沒出發就解散", tsv(r.ExpiresAt, "R")), hint)
	e := &ui.Embed{Title: p.f("🚢 %s的船 → %s（%d/%d 人）", plainName(r.Captain), p.s(fishing.SpotLabel(r.Spot)), len(r.Members), r.MaxCrew),
		Color: Sea, Description: strings.Join(lines, "\n")}
	leave := p.s("離開")
	goButton := func(label, emoji string) {
		p.button(label, func(ctx context.Context, it ui.Interaction) error {
			p.fishCall(ctx, it, "ready_party", func(ctx context.Context) (services.FishingView, error) {
				return p.svc().ReadyParty(ctx, p.playerID)
			})
			return nil
		}, btn{emoji: emoji, style: ui.Success, row: 0, disabled: v.Active})
	}
	if r.IsCaptain {
		goButton(p.s("出發"), "⛵")
		p.button(p.s("發招募卡"), func(ctx context.Context, it ui.Interaction) error {
			p.shareParty(ctx, it)
			return nil
		}, btn{emoji: "📢", style: ui.Primary, row: 0, disabled: p.groupID == nil || len(r.Members) >= r.MaxCrew})
		p.shareButton(r)
		leave = p.s("解散")
	} else if !r.Ready {
		goButton(p.s("準備好了"), "✅")
	}
	p.button(leave, func(ctx context.Context, it ui.Interaction) error {
		p.act(ctx, it, p.leaveParty(), actOpts{})
		return nil
	}, btn{emoji: "🚪", row: 0})
	if r.IsCaptain && r.Enough > r.Capacity {
		p.nav(p.s("升級魚艙"), "boat", btn{emoji: "📦", row: 1})
	}
	p.nav(p.s("重新整理"), "sail", btn{emoji: "🔄", row: 1})
	p.sailNav(1)
	return e
}

// shareLine 這艘船的船長收多少分成（等出發、招募卡共用）。
func (p *Panel) shareLine(pct int) string { return p.f("👑 船員的魚錢 %d%% 分給船長", pct) }

// shareButton 船長切換這一趟的分成（2026-12-27 使用者要求，只有兩種可以選）；已經有人上船時不能調高。
func (p *Panel) shareButton(r *services.PartyRoom) {
	c := boat.Current().Party
	if c.Share(true) == c.Share(false) { // 管理網站設定成一樣：沒有東西可以選
		return
	}
	low := r.SharePct > c.Share(true)
	pct := c.Share(low)
	p.button(p.f("分成改 %d%%", pct), func(ctx context.Context, it ui.Interaction) error {
		p.act(ctx, it, p.call("set_party_share", func(ctx context.Context) (services.ActionResult, error) {
			return p.svc().SetPartyShare(ctx, p.playerID, low)
		}), actOpts{})
		return nil
	}, btn{emoji: "👑", row: 0, disabled: pct > r.SharePct && len(r.Members) > 1})
}

func (p *Panel) leaveParty() func(ctx context.Context) (string, error) {
	return p.call("leave_party", func(ctx context.Context) (services.ActionResult, error) { return p.svc().LeaveParty(ctx, p.playerID) })
}

// shareParty 📢 招募卡：發到目前的頻道，按「上船」直接加入（不限群組；後端檢查等級、出航費與裝備）。
func (p *Panel) shareParty(ctx context.Context, it ui.Interaction) {
	p.sharePublic(ctx, it, "party_recruit", func(ctx context.Context) (ui.Message, error) {
		v, err := p.svc().SailPage(ctx, p.playerID)
		if err != nil {
			return ui.Message{}, err
		}
		if v.Room == nil || !v.Room.IsCaptain {
			return ui.Message{}, gameerr.Validationf("這艘船已經出發或解散了。")
		}
		return p.partyCard(v.Room), nil
	})
}

func (p *Panel) partyCard(r *services.PartyRoom) ui.Message {
	need := p.f("🎒 農場 Lv.%d 以上，裝好魚竿、魚線和 🦑 深海誘餌以上的魚餌（不用有船）", boat.CrewFarmLevel(r.Spot))
	if r.Spot == fishing.SpotLegend { // 三種釣法都會用到，兩種餌都要帶
		need = p.f("🎒 農場 Lv.%d 以上，裝好魚竿、魚線，帶 🪝 鐵板假餌和 🦑 深海誘餌（不用有船；每人每天 1 次）", boat.CrewFarmLevel(r.Spot))
	}
	view := ui.NewView(PanelTimeout)
	view.Add(&ui.Button{Label: p.s("上船"), Emoji: "🙋", Style: ui.Success, FixedID: PartyJoinPrefix + strconv.FormatInt(r.ID, 10)})
	return ui.Message{View: view, Embed: &ui.Embed{Color: Sea,
		Title: p.f("🚢 %s要出航去%s，找人上船！", plainName(r.Captain), p.s(fishing.SpotLabel(r.Spot))),
		Description: strings.Join([]string{
			p.f("👥 %d/%d 人｜💰 每人出航費 %s｜📦 魚艙 %d 格", len(r.Members), r.MaxCrew, money(r.Fee), r.Capacity),
			p.shareLine(r.SharePct),
			need,
			p.f("⏰ %s沒出發就解散", tsv(r.ExpiresAt, "R")),
			p.s("👇 按「上船」加入，不同群組的人也可以")}, "\n")}}
}

// scheduleCrewPoll 等出發時定時檢查隊伍有沒有變化，有變化才重畫（scheduleFishTimer 呼叫）。
func (p *Panel) scheduleCrewPoll(it ui.Interaction) {
	p.cancelFishTimer()
	if p.crewIt != it {
		p.crewIt, p.crewSince = it, time.Now()
	}
	if time.Since(p.crewSince) > crewPollLimit {
		return
	}
	view := p.View
	p.fishTimer = time.AfterFunc(crewPollEvery, func() {
		p.cmds.Registry.RunFor(context.Background(), it, view, func(ctx context.Context) error {
			if p.Page == "sail" && p.crewSignal != "" && !view.Stopped() {
				p.crewPoll(ctx, it)
			}
			return nil
		})
	})
}

// crewPoll 檢查一次隊伍有沒有變化。快到更新上限（互動憑證 15 分鐘就失效）又沒有變化時，最後畫一次並說明還在船上（2026-12-25）。
func (p *Panel) crewPoll(ctx context.Context, it ui.Interaction) {
	now, err := Call(ctx, p.cmds.Runner, "party_signal", func(ctx context.Context) (string, error) {
		return p.svc().PartySignal(ctx, p.playerID)
	})
	switch {
	case err == nil && now != p.crewSignal:
		p.refresh(ctx, it, "", nil, "", time.Time{})
	case time.Since(p.crewSince)+crewPollEvery > crewPollLimit:
		p.crewSince = time.Now().Add(-crewPollLimit - time.Second)
		p.refresh(ctx, it, p.s("⏰ 等很久了，畫面不再自動更新。你還在船上，按「重新整理」就會繼續更新。"), nil, "", time.Time{})
	default:
		p.scheduleCrewPoll(it)
	}
}

// JoinFromCard 按了招募卡的「上船」：加入那艘船，並開一個自己的私密面板（已經開著的面板不受影響）。
func (c *Commands) JoinFromCard(ctx context.Context, it ui.Interaction, customID string) {
	id, err := strconv.ParseInt(strings.TrimPrefix(customID, PartyJoinPrefix), 10, 64)
	if err != nil {
		return
	}
	c.openPanel(ctx, it, func(ctx context.Context, p *Panel) (string, bool) {
		if p.playerID == 0 || p.Page != "main" {
			return p.s("你還沒有農場，先建立農場再來上船。"), true
		}
		text, err := p.call("join_party", func(ctx context.Context) (services.ActionResult, error) {
			return p.svc().JoinParty(ctx, p.playerID, id)
		})(ctx)
		if err != nil {
			logUnexpected(err, "上船失敗", "player", p.playerID)
			return "❌ " + p.msg(err), false
		}
		p.Page = "sail"
		return "✅ " + text, true
	})
}

// ---------- 出航中 ----------

var crewStateName = map[string]string{services.CrewFighting: "拉魚中", services.CrewWaiting: "等上鉤", services.CrewIdle: "沒在釣",
	services.CrewBack: "已回航", services.CrewLeft: "已下船"}

// crewLines 出航中的隊伍資訊：回航時間與魚艙、隊員狀態、這一趟最近釣到的史詩以上（含自己的，最多 5 筆）。
func (p *Panel) crewLines(c *services.CrewView) string {
	when := p.s("已回航")
	if c.EndsAt != nil && c.EndsAt.After(time.Now()) {
		when = p.f("%s回航", tsv(*c.EndsAt, "R"))
	}
	full := ""
	if c.Full() {
		full = p.s("（滿了）")
	}
	names := make([]string, len(c.Members))
	for i, m := range c.Members {
		crown := ""
		if m.Captain {
			crown = "👑"
		}
		names[i] = crown + escapeMD(m.Name) + " " + p.s(crewStateName[m.State])
	}
	lines := []string{p.f("%s %s｜📦 魚艙 **%d/%d**%s", p.s(fishing.SpotLabel(c.Spot)), when, c.Hold, c.Capacity, full), "👥 " + strings.Join(names, "｜")}
	if perks := p.shipPerks(c.Ship); perks != "" { // 船員也有船長那艘船的效果（2026-12-26 使用者要求寫清楚）
		lines = append(lines, p.f("🚢 全船都有 **%s** 的效果：%s（道具各用各的）", p.s(boat.Label(c.Ship)), perks))
	}
	for _, r := range c.Recent {
		if r.Mine { // 自己的魚（2026-12-24）
			lines = append(lines, p.f("%s **你**釣到 %s %s **%s** 金（%s）", fishing.RarityEmoji[r.Rarity], r.Emoji, p.s(r.Fish), money(r.Price), tsv(r.At, "R")))
			continue
		}
		lines = append(lines, p.f("%s %s 釣到 %s %s **%s** 金（%s）", fishing.RarityEmoji[r.Rarity], escapeMD(r.Name), r.Emoji, p.s(r.Fish), money(r.Price), tsv(r.At, "R")))
	}
	return strings.Join(lines, "\n")
}

// shipPerks 這一級漁船在海上給的效果（還沒有任何效果時是 ""）。
func (p *Panel) shipPerks(level int) string {
	var out []string
	if level >= boat.LevelSpeedboat {
		out = append(out, p.f("上鉤等待 −%d%%", boat.Current().SpeedPct))
	}
	if level >= boat.LevelColdStore {
		out = append(out, p.f("魚價 +%d%%", boat.Current().ColdPct))
	}
	return strings.Join(out, p.s("、"))
}

// crewBlock 釣魚畫面最上面的隊伍資訊（單人時是空的）；操作提示維持在最下面。
func (p *Panel) crewBlock(c *services.CrewView) string {
	if c == nil {
		return ""
	}
	return p.crewLines(c) + "\n" + Line + "\n"
}

func (p *Panel) buildPartySailing(v services.SailView) *ui.Embed {
	hint := p.s("👇 魚艙滿了，這趟不能再拋竿；等大家回航就會結算")
	switch {
	case !v.OnTrip:
		hint = p.s("👇 你回來了，等隊友都回航就會結算（最晚再等幾分鐘）")
	case v.Active:
		hint = p.s("👇 按「繼續釣魚」回到釣竿旁")
	case !v.Crew.Full():
		hint = p.s("👇 按「開始釣魚」拋竿，大家的魚都放進魚艙")
	}
	e := &ui.Embed{Title: p.f("⛵ 組隊出航：%s", p.s(fishing.SpotLabel(v.Crew.Spot))), Color: Sea, Description: p.crewBlock(v.Crew) + hint}
	switch {
	case v.Active:
		p.button(p.s("繼續釣魚"), func(ctx context.Context, it ui.Interaction) error {
			p.fishCache = nil
			p.goTo(ctx, it, "fish_game", "")
			return nil
		}, btn{emoji: "🎣", style: ui.Success, row: 0})
	case v.OnTrip:
		p.button(p.s("開始釣魚"), func(ctx context.Context, it ui.Interaction) error {
			if boat.ChooseMethod(v.Crew.Spot) { // 🌀 深海、🌠 傳說海域：先看魚群、魚影選釣法（2026-12-28）
				p.fishCache = nil
				p.goTo(ctx, it, "fish_game", "")
				return nil
			}
			p.fishCall(ctx, it, "start_fishing", func(ctx context.Context) (services.FishingView, error) {
				return p.svc().StartFishing(ctx, p.playerID)
			})
			return nil
		}, btn{emoji: "🎣", style: ui.Success, row: 0, disabled: v.Crew.Full()})
	}
	p.nav(p.s("魚艙"), "party_hold", btn{emoji: "📦", row: 0, style: ui.Primary})
	if v.OnTrip && !v.Active { // 提早下船：魚留在魚艙照樣分錢，出航費不退
		label := p.s("提早下船")
		if p.confirm == "party_leave" {
			label = p.s("確定下船")
		}
		p.button(label, func(ctx context.Context, it ui.Interaction) error {
			if p.confirm != "party_leave" {
				p.confirm = "party_leave"
				p.refresh(ctx, it, p.s("⚠️ 下船後這趟不能再釣（出航費不退），你釣到的魚照樣會分錢。再按一次確定。"), nil, p.s("重繪"), time.Time{})
				return nil
			}
			p.act(ctx, it, p.leaveParty(), actOpts{})
			return nil
		}, btn{emoji: "🚪", row: 0, style: ui.Danger})
	}
	p.nav(p.s("重新整理"), "sail", btn{emoji: "🔄", row: 1})
	p.sailNav(1)
	return e
}

// ---------- 共用魚艙與結算 ----------

func (p *Panel) loadPartyHold(ctx context.Context) (any, error) {
	return p.svc().PartyReport(ctx, p.playerID)
}

// rarityCounts 各稀有度的數量；long 帶名稱（⚪ 普通 95），否則只有圖示（⚪28）。
func (p *Panel) rarityCounts(counts map[string]int, long bool) string {
	parts := make([]string, len(fishing.Rarities))
	for i, r := range fishing.Rarities {
		if long {
			parts[i] = fmt.Sprintf("%s %s **%d**", fishing.RarityEmoji[r], p.s(fishing.RarityNames[r]), counts[r])
		} else {
			parts[i] = fmt.Sprintf("%s%d", fishing.RarityEmoji[r], counts[r])
		}
	}
	if long {
		return strings.Join(parts, p.s("　"))
	}
	return strings.Join(parts, " ")
}

// reportLines 結算（或目前魚艙）的總計與每個人的明細。
func (p *Panel) reportLines(r services.PartyReport) []string {
	lines := []string{p.rarityCounts(r.Counts, true)}
	if r.Settled {
		lines = append(lines, p.f("💰 賣出 **%s** 金", money(r.Sold)))
		if b := r.Best; b != nil {
			lines = append(lines, p.f("🏆 最貴：%s %s %s **%s** 金（自己帶走，不抽成）", escapeMD(b.Owner), b.Emoji, p.s(b.Name), money(b.Price)))
		}
	} else {
		lines = append(lines, p.f("💰 目前全部價值 **%s** 金", money(r.Sold)))
	}
	lines = append(lines, Line)
	for _, m := range r.Members {
		mark := "👤"
		if m.Captain {
			mark = "👑"
		}
		line := p.f("%s %s　%s　%s 金", mark, escapeMD(m.Name), p.rarityCounts(m.Counts, false), money(m.Sold))
		if r.Settled {
			line += p.f(" → 實拿 **%s**", money(m.Payout))
		}
		lines = append(lines, line)
	}
	return lines
}

func (p *Panel) buildPartyHold(_ context.Context, data any) (*ui.Embed, error) {
	r := data.(services.PartyReport)
	e := &ui.Embed{Title: p.f("📦 共用魚艙 %d/%d 格", len(r.Fish), r.Capacity), Color: Sea}
	if r.Settled {
		e.Title = p.f("%s回航結算｜📦 %d 條", p.s(fishing.SpotLabel(r.Spot)), len(r.Fish))
	}
	lines := p.reportLines(r)
	// 選單 1：看誰的魚；選單 2：看魚（每頁 25 條，和魚簍一樣）
	who := []option{{p.f("全部（%d 條）", len(r.Fish)), "0", "", "📦"}}
	known := false
	for _, m := range r.Members {
		who = append(who, option{p.f("%s 的魚（%d 條）", plainName(m.Name), m.Fish), strconv.FormatInt(m.FarmID, 10), "", ""})
		known = known || m.FarmID == p.holdOwner
	}
	if !known {
		p.holdOwner = 0
	}
	var fish []services.PartyFish
	var picked *services.PartyFish
	for i, f := range r.Fish {
		if p.holdOwner == 0 || f.FarmID == p.holdOwner {
			fish = append(fish, f)
		}
		if f.ID == p.holdFish {
			picked = &r.Fish[i]
		}
	}
	pages := pageCount(len(fish), basketPage)
	p.holdPage = max(0, min(p.holdPage, pages-1))
	shown := fish[min(len(fish), p.holdPage*basketPage):min(len(fish), (p.holdPage+1)*basketPage)]
	var options []option
	for i, f := range shown {
		if !r.Settled { // 出航中直接列出來；結算畫面已經有明細，要看再從選單選
			if i == 0 {
				lines = append(lines, Line)
			}
			lines = append(lines, fishLine(services.BasketFish{FishView: f.FishView}, p.holdPage*basketPage+i+1)+"　"+escapeMD(f.Owner))
		}
		label := p.s(f.Name) + " " + f.WeightText
		if f.Best {
			label = "🏆 " + label
		}
		options = append(options, option{label, strconv.FormatInt(f.ID, 10), p.f("%s｜💰 %s 金｜%s", p.s(f.RarityName), money(f.Price), plainName(f.Owner)), f.RarityEmoji})
	}
	switch {
	case picked != nil:
		lines = append(lines, Line, "👉 "+fishLine(services.BasketFish{FishView: picked.FishView}, 0), p.f("%s 釣到的　%s", escapeMD(picked.Owner), tsv(picked.CaughtAt, "t")))
	case len(r.Fish) == 0 && !r.Settled:
		lines = append(lines, Line, p.s("魚艙還是空的"))
	case len(r.Fish) == 0:
		lines = append(lines, Line, p.s("這趟沒有釣到魚"))
	}
	e.Description = runes(strings.Join(lines, "\n"), 4000)
	if r.Settled {
		e.Footer = p.f("船員的魚錢 %d%% 給船長；最貴的那條已經放進釣到的人的魚簍", r.SharePct)
	} else {
		e.Footer = p.s("回航後一起結算；魚艙的魚不能先賣")
	}
	redraw := func(ctx context.Context, it ui.Interaction) {
		p.refresh(ctx, it, "", nil, p.s("重繪"), time.Time{})
	}
	if len(r.Fish) > 0 && len(r.Members) > 1 {
		p.selectMenu(p.s("👤 看誰的魚…"), who, func(ctx context.Context, it ui.Interaction, value string) error {
			p.holdOwner, _ = strconv.ParseInt(value, 10, 64) // 不是隊員的編號會在重繪時改回「全部」
			p.holdPage, p.holdFish = 0, 0
			redraw(ctx, it)
			return nil
		}, 0, strconv.FormatInt(p.holdOwner, 10))
	}
	p.selectMenu(p.f("🐟 看魚（第 %d / %d 頁）…", p.holdPage+1, pages), options, func(ctx context.Context, it ui.Interaction, value string) error {
		p.holdFish, _ = strconv.ParseInt(value, 10, 64)
		redraw(ctx, it)
		return nil
	}, 1, strconv.FormatInt(p.holdFish, 10))
	if pages > 1 {
		turn := func(step int) ui.Handler {
			return func(ctx context.Context, it ui.Interaction) error {
				p.holdPage, p.holdFish = ((p.holdPage+step)%pages+pages)%pages, 0
				redraw(ctx, it)
				return nil
			}
		}
		p.button(p.s("上一頁"), turn(-1), btn{emoji: "◀️", row: 2})
		p.button(p.s("下一頁"), turn(1), btn{emoji: "▶️", row: 2})
	}
	if r.Settled {
		p.button(p.s("分享結算"), func(ctx context.Context, it ui.Interaction) error {
			p.shareReport(ctx, it)
			return nil
		}, btn{emoji: "📢", row: 3, disabled: p.groupID == nil})
		p.nav(p.s("出航"), "sail", btn{emoji: "⛵", row: 3})
	} else {
		p.nav(p.s("回隊伍"), "sail", btn{emoji: "↩️", row: 3})
	}
	p.sailNav(3)
	return e, nil
}

// shareReport 📢 把結算發到頻道。
func (p *Panel) shareReport(ctx context.Context, it ui.Interaction) {
	p.sharePublic(ctx, it, "party_report", func(ctx context.Context) (ui.Message, error) {
		r, err := p.svc().PartyReport(ctx, p.playerID)
		if err != nil {
			return ui.Message{}, err
		}
		if !r.Settled {
			return ui.Message{}, gameerr.Validationf("上一趟組隊出航還沒結算，等大家都回航後再出航。")
		}
		return ui.Message{Embed: &ui.Embed{Color: Gold, Title: p.f("%s回航結算｜📦 %d 條", p.s(fishing.SpotLabel(r.Spot)), len(r.Fish)),
			Description: strings.Join(p.reportLines(r), "\n")}}, nil
	})
}

// ---------- 釣魚中心、釣具商店 ----------

// sailButton 釣魚中心的「⛵ 出航」：在船上等出發、出航中、有還沒看的結算時換成對應的入口。
func (p *Panel) sailButton(o services.FishingOverview, row int) {
	label, page, emoji, style := p.s("出航"), "sail", "⛵", ui.Primary
	switch {
	case !o.SailOpen:
		return
	case o.Waiting:
		label = p.s("等待出發")
	case o.Crew != nil:
		label = p.s("我的隊伍")
	case o.ResultNew:
		label, page, emoji, style = p.s("組隊結算"), "party_hold", "📦", ui.Success
	}
	p.nav(label, page, btn{emoji: emoji, row: row, style: style, fold: 4})
}

// holdSection 漁船頁的共用魚艙升級：說明一段、按鈕按兩次確認（2026-12-22 從釣具商店搬過來；農場等級不夠時照樣顯示，按鈕停用）。
func (p *Panel) holdSection(d services.BoatView, row int) string {
	text := p.f("**📦 共用魚艙**\n📦 Lv.%d **%d 格**　組隊出航時大家的魚先放這裡，用船長的魚艙", d.HoldLevel, boat.HoldCapacity(d.HoldLevel))
	if d.HoldLevel >= boat.HoldMax() {
		return text + p.s("　✅ 最高級")
	}
	price, next := boat.HoldPrice(d.HoldLevel+1), boat.HoldCapacity(d.HoldLevel+1)
	label, style := p.f("魚艙升到 %d 格（%s 金）", next, money(price)), ui.Primary
	if p.confirm == "hold_upgrade" {
		label, style = p.s("確認升級魚艙"), ui.Danger
	}
	need := boat.HoldFarmLevel()
	p.button(label, func(ctx context.Context, it ui.Interaction) error {
		if p.confirm != "hold_upgrade" {
			p.confirm = "hold_upgrade"
			p.refresh(ctx, it, p.f("⚠️ 共用魚艙升級到 %d 格需要 %s 金幣，再按一次「確認升級魚艙」。", next, money(price)), nil, p.s("重繪"), time.Time{})
			return nil
		}
		p.act(ctx, it, p.call("upgrade_hold", func(ctx context.Context) (services.ActionResult, error) {
			return p.svc().UpgradeHold(ctx, p.playerID)
		}), actOpts{})
		return nil
	}, btn{emoji: "📦", row: row, style: style, disabled: d.Gold < price || d.FarmLevel < need})
	text += p.f("\n　下一級 %d 格　💰 **%s** 金", next, money(price))
	if d.FarmLevel < need {
		text += p.f("　🔒 農場 Lv.%d（目前 Lv.%d）", need, d.FarmLevel)
	}
	return text
}
