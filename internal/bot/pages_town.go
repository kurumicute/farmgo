package bot

// 面板頁面：🏘️ 群組小鎮、小鎮繁榮榜、建設點商店（Go 版新增，2026-11-29，Migration 0050；從總覽的「🧭 更多功能」進入）。
// 小鎮圖是 Embed 的大圖，所以貼近按鈕的只有 footer：操作結果由 placeNotice 接在 footer 下面，各建築的狀態放在欄位。

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"farmgm/internal/bot/farmimage"
	"farmgm/internal/bot/ui"
	"farmgm/internal/game/town"
	"farmgm/internal/game/treasure"
	"farmgm/internal/services"
)

func (p *Panel) loadTown(ctx context.Context) (any, error) { return p.svc().Town(ctx, p.playerID) }

// townBuildingOf 目前選取的建築（沒選過或已不開放時用第一棟）。
func (p *Panel) townBuildingOf(v services.TownView) (services.TownBuildingView, bool) {
	for _, b := range v.Buildings {
		if b.Code == p.townSel {
			return b, true
		}
	}
	if len(v.Buildings) == 0 {
		return services.TownBuildingView{}, false
	}
	return v.Buildings[0], true
}

func (p *Panel) townStateText(b services.TownBuildingView) string {
	switch b.State {
	case "empty":
		return p.s("🟫 空地")
	case "funding":
		return p.s("🏗️ 募集中")
	case "active":
		if b.Paused {
			return p.s("✅ 運轉中（已投票暫停）")
		}
		return p.s("✅ 運轉中")
	case "paused":
		return p.s("⏸️ 暫停中")
	}
	return p.s("⚠️ 停工")
}

// townGainText 建築帶來的收益（市集：多賺的金幣；風車：省下的生長時間）。
func (p *Panel) townGainText(b services.TownBuildingView) string {
	if b.Code == town.Windmill {
		if b.WeekSeconds == 0 && b.LastWeekSeconds == 0 {
			return ""
		}
		return p.f("⏱️ 本週替群組省下 %s（你 %s）｜上週 %s", p.dur(false, b.WeekSeconds), p.dur(false, b.MySeconds), p.dur(false, b.LastWeekSeconds))
	}
	if b.WeekGold == 0 && b.LastWeekGold == 0 {
		return ""
	}
	return p.f("📈 本週讓群組多賺 %s 金（你 %s）｜上週 %s", money(b.WeekGold), money(b.MyGold), money(b.LastWeekGold))
}

func (p *Panel) townField(v services.TownView, b services.TownBuildingView) (string, string) {
	name := p.f("%s %s Lv.%d　%s", b.Emoji, p.s(b.Name), b.Level, p.townStateText(b))
	var lines []string
	if b.Level == 0 {
		lines = append(lines, p.s("蓋好後：")+p.s(b.EffectText))
	} else {
		lines = append(lines, "✨ "+p.s(b.EffectText))
	}
	switch {
	case b.State == "active" && b.Paused:
		lines = append(lines, p.f("運轉到 %s，之後暫停（不扣維護費、不會降級）", ts(b.ActiveUntil)))
	case b.State == "active":
		lines = append(lines, p.f("運轉到 %s", ts(b.ActiveUntil)))
	case b.State == "paused":
		lines = append(lines, p.s("群組投票暫停中：沒有加成，不扣維護費，也不會降級"))
	case b.State == "stalled":
		lines = append(lines, p.f("維護基金不夠一週，加成暫停；%s降一級", ts(b.DowngradeAt)))
	}
	if b.Level > 0 && !b.Paused {
		lines = append(lines, p.f("🔧 每 7 天扣維護費 %s", money(b.Upkeep)))
	}
	if len(b.Voters) > 0 {
		names := make([]string, len(b.Voters))
		for i, n := range b.Voters {
			names[i] = escapeMD(n)
		}
		format := "🗳️ 投票暫停 %d／%d：%s"
		if b.VoteAction == town.VoteResume {
			format = "🗳️ 投票恢復 %d／%d：%s"
		}
		lines = append(lines, p.f(format, len(b.Voters), v.VotesNeeded, strings.Join(names, p.s("、"))))
	}
	if b.Target > 0 {
		head := p.f("⬆️ Lv.%d：%s", b.Level+1, p.s(b.NextEffectText))
		if b.Level == 0 {
			head = ""
		}
		locked := ""
		if b.TargetLocked {
			locked = p.f("，目標鎖定到 %s", ts(b.TargetUntil))
		}
		if head != "" {
			lines = append(lines, head)
		}
		lines = append(lines, p.f("🔨 %s %s／%s%s", bar(b.Progress, b.Target, 10), money(b.Progress), money(b.Target), locked))
	} else {
		lines = append(lines, p.s("🏆 已是最高等級"))
	}
	if g := p.townGainText(b); g != "" {
		lines = append(lines, g)
	}
	return name, strings.Join(lines, "\n")
}

// townFundLines 共用維護基金（2026-12-19 起所有建築共用一份）。
func (p *Panel) townFundLines(v services.TownView) []string {
	if v.TotalUpkeep == 0 {
		return []string{p.s("蓋好第一棟建築後才需要維護。")}
	}
	lines := []string{p.f("%s %s／%s（所有建築每 7 天合計扣 %s）", bar(v.Fund, v.Fund+v.FundRoom, 10), money(v.Fund), money(v.Fund+v.FundRoom), money(v.TotalUpkeep))}
	if v.Autopay > 0 {
		lines = append(lines, p.f("🔁 你的自動捐款：每週最多 %s", money(v.Autopay)))
	}
	return lines
}

var townMedals = map[int]string{1: "🥇", 2: "🥈", 3: "🥉"}

func (p *Panel) buildTown(_ context.Context, data any) (*ui.Embed, error) {
	v := data.(services.TownView)
	e := &ui.Embed{Title: p.s("🏘️ ✦ 群組小鎮 ✦"), Color: Green}
	switch {
	case !v.Enabled:
		e.Description = p.s("群組小鎮目前沒有開放。")
		p.nav(p.s("大鍋菜"), "stew", btn{emoji: "🍲", row: 0})
		p.navBack(0)
		return e, nil
	case !v.HasGroup:
		e.Description = p.s("你的農場沒有主群組，不能參加群組小鎮。到 Discord 伺服器中開啟面板就會設定。")
		p.navBack(0)
		return e, nil
	}
	group := escapeMD(v.GroupName)
	if m := townMedals[v.Medal]; m != "" {
		group = m + " " + group
	}
	e.Title += "　" + group
	var donors []string
	for _, d := range v.Donors {
		name := escapeMD(d.Name)
		if d.Badge != "" {
			name = d.Badge + " " + name
		}
		mine := ""
		if d.Mine {
			mine = p.s("（你）")
		}
		donors = append(donors, p.f("%s **%s**%s　%s 金", medalOr(d.Rank, fmt.Sprintf("`%d.`", d.Rank)), name, mine, money(d.Amount)))
	}
	rank := p.s("本週還沒有人捐款")
	if v.WeekRank > 0 {
		rank = p.f("本週第 **%d** 名（群組捐款 %s 金）", v.WeekRank, money(v.WeekDonated))
	}
	rep := p.f("⭐ **Lv.%d**（%s 點）　下一級還差 **%s**", v.Reputation.Level, money(v.Reputation.Points), money(v.Reputation.NextNeed-v.Reputation.Points))
	if r := v.Reputation.NextReward; r != nil {
		rep += "\n" + p.f("🎁 Lv.%d：%s", r.Level, p.s(services.RewardText(*r)))
	}
	var logs []string
	for _, l := range v.Logs {
		logs = append(logs, p.f("%s %s", ts(&l.At), p.townLogLine(l)))
	}
	e.Description = runes(sections(
		p.s("大家一起捐金幣蓋建築，整個群組都有加成。捐出的金幣不會退還。"),
		// 2026-12-21：建造費改看成員昨天的平均收入（每天更新），維護費照舊看本週的作物銷售額
		p.f("📊 建造費看成員昨天平均收入（%s 金），維護費看本週作物銷售額（%s 金）", money(v.BuildBase), money(v.BaseSales)),
		Section{Title: p.s("🔧 共用維護基金（不夠扣就停工，太久會降級）"), Lines: p.townFundLines(v)},
		Section{Title: p.s("🏆 小鎮繁榮榜（跨群組）"), Lines: []string{rank}},
		Section{Title: p.s("本週捐款排行"), Lines: donors},
		Section{Title: p.s("最近動態"), Lines: logs},
		Section{Title: p.s("🏛️ 農場聲望（捐 1 金 = 1 點，升級拿稱號和名牌）"), Lines: []string{rep}},
	), 4000)
	for _, b := range v.Buildings {
		name, value := p.townField(v, b)
		e.AddField(name, cut(value, 1024), false)
	}
	capText := p.s("不限")
	if v.DailyCap > 0 {
		capText = money(v.DailyCap)
	}
	e.Footer = p.f("💳 金幣 %s｜🎁 建設點 %d｜今天已捐 %s／%s", money(v.Gold), v.Points, money(v.DonatedToday), capText)
	p.attachImage(e, p.image(p.s("群組小鎮"), func() ([]byte, error) {
		return farmimage.TownPNG(farmimage.TownPlotsFromView(v), v.Medal)
	}))

	sel, ok := p.townBuildingOf(v)
	if !ok {
		p.nav(p.s("大鍋菜"), "stew", btn{emoji: "🍲", row: 1})
		p.navBack(1)
		return e, nil
	}
	var options []option
	for _, b := range v.Buildings {
		options = append(options, option{p.f("%s Lv.%d", p.s(b.Name), b.Level), b.Code, p.townStateText(b), b.Emoji})
	}
	p.selectMenu(p.s("🏘️ 選擇建築…"), options, func(ctx context.Context, it ui.Interaction, code string) error {
		p.townSel, p.confirm = code, ""
		p.refresh(ctx, it, "", nil, p.s("重繪"), time.Time{})
		return nil
	}, 0, sel.Code)

	canDonate := v.FarmLevel >= v.MinLevel
	if !canDonate {
		e.Description += "\n\n" + p.f("🔒 農場 Lv.%d 以上才能捐款（目前 Lv.%d）。", v.MinLevel, v.FarmLevel)
	}
	if strings.HasPrefix(p.confirm, "town:") {
		parts := strings.Split(p.confirm, ":")
		if len(parts) == 4 {
			kind, code := parts[1], parts[2]
			amount, _ := strconv.Atoi(parts[3])
			target := sel
			for _, b := range v.Buildings {
				if b.Code == code {
					target = b
				}
			}
			text := p.f("捐給%s **%s** 金幣（%s，不會退還；超過需要的部分不扣）", p.s(target.Name), money(amount), p.s("升級募集"))
			if kind == town.KindUpkeep {
				text = p.f("捐給共用維護基金 **%s** 金幣（所有建築共用，不會退還；超過上限的部分不扣）", money(amount))
			}
			e.AddField(p.s("🏘️ 確認捐款"), text, false)
			p.button(p.f("確認捐 %s 金", money(amount)), func(ctx context.Context, it ui.Interaction) error {
				p.confirm = ""
				p.act(ctx, it, p.call("donate_town", func(ctx context.Context) (services.ActionResult, error) {
					return p.svc().DonateTown(ctx, p.playerID, code, kind, amount)
				}), actOpts{})
				return nil
			}, btn{emoji: "✅", row: 3, style: ui.Danger})
			p.button(p.s("取消"), func(ctx context.Context, it ui.Interaction) error {
				p.confirm = ""
				p.refresh(ctx, it, "", nil, p.s("重繪"), time.Time{})
				return nil
			}, btn{emoji: "✖️", row: 3})
		}
	}
	ask := func(kind, title, hint string) ui.Handler {
		code := sel.Code
		if kind == town.KindUpkeep {
			code = town.FundCode
		}
		return func(ctx context.Context, it ui.Interaction) error {
			return it.SendModal(ctx, &ui.Modal{
				Title:  title,
				Inputs: []ui.TextInput{{Label: p.s("捐款金額（金幣）"), Placeholder: hint, MaxLength: 12, Required: true}},
				OnSubmit: func(ctx context.Context, mit ui.Interaction, values []string) error {
					n, ok := parseDigits(strings.ReplaceAll(strings.TrimSpace(first(values)), ",", ""))
					if !ok || n < 1 {
						return mit.SendMessage(ctx, ui.Message{Content: ptr(p.s("請輸入正整數的金額。")), Ephemeral: true})
					}
					p.confirm = fmt.Sprintf("town:%s:%s:%d", kind, code, n)
					p.refresh(ctx, mit, "", nil, p.s("重繪"), time.Time{})
					return nil
				},
			})
		}
	}
	room := max(0, sel.Target-sel.Progress)
	p.button(p.s("捐款升級"), ask(town.KindUpgrade, p.f("升級%s", p.s(sel.Name)), p.f("還差 %s（至少 %s）", money(room), money(v.MinDonation))),
		btn{emoji: "🔨", row: 1, style: ui.Primary, disabled: !canDonate || sel.Target == 0 || v.Gold < v.MinDonation})
	p.button(p.s("捐維護基金"), ask(town.KindUpkeep, p.s("共用維護基金"), p.f("最多還能存 %s", money(v.FundRoom))),
		btn{emoji: "🔧", row: 1, disabled: !canDonate || v.FundRoom == 0 || v.Gold < v.MinDonation})
	p.button(p.s("自動捐款"), func(ctx context.Context, it ui.Interaction) error {
		return it.SendModal(ctx, &ui.Modal{
			Title: p.s("每週自動捐維護基金"),
			Inputs: []ui.TextInput{{Label: p.s("每週最多捐多少（0 = 取消）"),
				Placeholder: p.s("只在快到期、維護基金不夠時才扣"), MaxLength: 12, Required: true}},
			OnSubmit: func(ctx context.Context, mit ui.Interaction, values []string) error {
				n, ok := parseDigits(strings.ReplaceAll(strings.TrimSpace(first(values)), ",", ""))
				if !ok {
					return mit.SendMessage(ctx, ui.Message{Content: ptr(p.s("請輸入 0 或正整數的金額。")), Ephemeral: true})
				}
				p.act(ctx, mit, p.call("town_autopay", func(ctx context.Context) (services.ActionResult, error) {
					return p.svc().SetTownAutopay(ctx, p.playerID, n)
				}), actOpts{noProgress: true})
				return nil
			},
		})
	}, btn{emoji: "🔁", row: 1, disabled: !canDonate && v.Autopay == 0})
	// 投票暫停／恢復（2026-12-19）：選取的建築蓋好才能投；已經投過時按鈕變成收回
	if sel.VoteAction != "" {
		label := p.f("投票暫停 %d／%d", len(sel.Voters), v.VotesNeeded)
		if sel.VoteAction == town.VoteResume {
			label = p.f("投票恢復 %d／%d", len(sel.Voters), v.VotesNeeded)
		}
		if sel.MyVote {
			label = p.s("收回投票")
		}
		code := sel.Code
		p.button(label, func(ctx context.Context, it ui.Interaction) error {
			p.act(ctx, it, p.call("town_vote", func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().VoteTown(ctx, p.playerID, code)
			}), actOpts{noProgress: true})
			return nil
		}, btn{emoji: "🗳️", row: 1, disabled: !canDonate})
	}
	p.nav(p.s("大鍋菜"), "stew", btn{emoji: "🍲", row: 2, style: ui.Primary}) // 2026-12-22
	p.nav(p.s("繁榮榜"), "town_board", btn{emoji: "🏆", row: 2})
	p.nav(p.s("建設點商店"), "town_shop", btn{emoji: "🎁", row: 2})
	p.button(p.s("捐獻紀錄"), func(ctx context.Context, it ui.Interaction) error {
		p.townRecordPage, p.townRecordMine = 0, false
		p.goTo(ctx, it, "town_records", "")
		return nil
	}, btn{emoji: "📜", row: 2})
	p.navBack(2)
	return e, nil
}

func (p *Panel) townLogLine(l services.TownLogView) string {
	name := l.Emoji + " " + p.s(l.Name)
	switch l.Kind {
	case town.LogBuilt:
		return p.f("%s蓋好了", name)
	case town.LogUpgrade:
		return p.f("%s升到 Lv.%d", name, l.Level)
	case town.LogStall:
		return p.f("%s停工", name)
	case town.LogRestart:
		return p.f("%s恢復運轉", name)
	case town.LogDowngrade:
		return p.f("%s降為 Lv.%d", name, l.Level)
	case town.LogPause:
		return p.f("%s投票暫停", name)
	case town.LogResume:
		return p.f("%s投票恢復", name)
	}
	return name
}

// ---------- 🏆 小鎮繁榮榜 ----------

func (p *Panel) loadTownBoard(ctx context.Context) (any, error) {
	return p.svc().TownBoard(ctx, p.playerID)
}

func (p *Panel) townBoardLine(r services.TownBoardRow) string {
	name := p.s("（匿名群組）")
	if r.Name != "" {
		name = escapeMD(r.Name)
	}
	mine := ""
	if r.Mine {
		mine = p.s("　👈 你的群組")
	}
	return p.f("%s **%s**　捐款 %s 金｜繁榮度 %d%s", medalOr(r.Rank, fmt.Sprintf("`%2d.`", r.Rank)), name, money(r.Donated), r.Levels, mine)
}

func (p *Panel) buildTownBoard(_ context.Context, data any) (*ui.Embed, error) {
	v := data.(services.TownBoardView)
	var rows, last []string
	for _, r := range v.Rows {
		rows = append(rows, p.townBoardLine(r))
	}
	if v.Mine != nil && v.Mine.Rank > len(v.Rows) {
		rows = append(rows, "…", p.townBoardLine(*v.Mine))
	}
	if len(rows) == 0 {
		rows = []string{p.s("本週還沒有群組捐款。")}
	}
	for _, r := range v.LastWeek {
		last = append(last, p.townBoardLine(r))
	}
	e := &ui.Embed{Title: p.s("🏆 ✦ 小鎮繁榮榜 ✦"), Color: Gold, Description: runes(sections(
		p.f("所有群組依本週（台灣時間週一 00:00 起）捐給小鎮的金幣總額排名；繁榮度是所有建築的等級總和。每週一結算：前 3 名下一週在小鎮插上 🥇🥈🥉 旗子，那一週有捐款的成員建設點加碼 %d%%／%d%%／%d%%。",
			v.Bonus[0], v.Bonus[1], v.Bonus[2]),
		Section{Title: p.s("本週排名"), Lines: rows},
		Section{Title: p.s("上週前 3 名"), Lines: last},
	), 4000)}
	p.nav(p.s("回群組小鎮"), "town", btn{emoji: "🏘️", row: 0, back: true})
	p.navBack(0)
	return e, nil
}

// ---------- 🎁 建設點商店 ----------

func (p *Panel) loadTownShop(ctx context.Context) (any, error) {
	return p.svc().TownShop(ctx, p.playerID)
}

func (p *Panel) buildTownShop(_ context.Context, data any) (*ui.Embed, error) {
	v := data.(services.TownShopView)
	var lines []string
	var options []option
	var sel *services.TownShopItem
	for i, it := range v.Items {
		name := p.s(it.Name)
		lines = append(lines, p.f("• **%s** ×%d　%d 點", name, it.Qty, it.Points))
		options = append(options, option{p.f("%s ×%d（%d 點）", name, it.Qty, it.Points), it.Code, p.f("商店價 %s 金／個", money(it.Price)), "🎁"})
		if it.Code == p.townItem {
			sel = &v.Items[i]
		}
	}
	weekly, souvenirs, special, picked := p.townSpecials(v)
	e := &ui.Embed{Title: p.s("🎁 ✦ 建設點商店 ✦"), Color: Purple, Description: runes(sections(
		p.f("捐款給小鎮時，每累計 %s 金得 1 點建設點（自動捐款也算）。1 點可以換價值約 %s 金的道具。", money(v.GoldPerPoint), money(v.PointValue)),
		Section{Title: p.s("一份可以換"), Lines: lines},
		Section{Title: p.s("🏅 小鎮收藏（每人 1 次）"), Lines: souvenirs},
		Section{Title: p.s("✨ 每週限量（週一 00:00 重置）"), Lines: weekly},
	), 4000), Footer: p.f("🎁 建設點 %d｜累計捐款 %s 金", v.Points, money(v.DonatedTotal))}
	if !p.shopClosed(e, v.SeaUntil, 0) { // 出航中只能看，不能換（2026-12-26）
		pick := func(ctx context.Context, it ui.Interaction, code string) error {
			p.townItem = code
			p.refresh(ctx, it, "", nil, p.s("重繪"), time.Time{})
			return nil
		}
		p.selectMenu(p.s("✨ 選擇限量道具、小鎮收藏…"), special, pick, 0, p.townItem)
		p.selectMenu(p.s("🎁 選擇要換的道具…"), options, pick, 1, p.townItem)
		if sel != nil {
			code, per := sel.Code, sel.Points
			for _, n := range []int{1, 5, 10} {
				bundles := n
				p.townRedeem(p.f("換 %d 份（%d 點）", n, n*per), "🎁", v.Points < n*per, func(ctx context.Context) (services.ActionResult, error) {
					return p.svc().RedeemTownPoints(ctx, p.playerID, code, bundles)
				})
			}
		}
		if picked != nil {
			p.townSpecialButtons(*picked, v.Points)
		}
	}
	p.nav(p.s("回群組小鎮"), "town", btn{emoji: "🏘️", row: 3, back: true})
	p.navBack(3)
	return e, nil
}

// townSpecials 限定商品（2026-12-26）的說明列、選單與選取的商品。換過的收藏、這週換滿的道具、還沒有漁船時的船上道具不放進選單。
func (p *Panel) townSpecials(v services.TownShopView) (weekly, souvenirs []string, options []option, picked *services.TownSpecialItem) {
	add := func(it services.TownSpecialItem) {
		options = append(options, option{p.f("%s（%d 點）", p.s(it.Name), it.Points), it.Code, runes(it.Desc, 100), it.Emoji})
		if it.Code == p.townItem {
			picked = &it
		}
	}
	for _, it := range v.Specials {
		state := p.f("這週還能換 %d／%d", it.Left, it.Weekly)
		switch {
		case it.NeedBoat:
			state = p.s("🔒 要先有漁船")
		case it.Left == 0:
			state = p.s("✅ 這週換滿了")
		default:
			add(it)
		}
		weekly = append(weekly, p.f("%s **%s**　%d 點　%s\n　%s", it.Emoji, p.s(it.Name), it.Points, state, it.Desc))
	}
	for _, it := range v.Souvenirs {
		line := p.f("%s **%s**　%d 點　%s", it.Emoji, p.s(it.Name), it.Points, it.Desc)
		if it.Owned {
			line = p.f("%s **%s**　✅ 已擁有", it.Emoji, p.s(it.Name))
		} else {
			add(it)
		}
		souvenirs = append(souvenirs, line)
	}
	return weekly, souvenirs, options, picked
}

// townSpecialButtons 限定商品的兌換按鈕：碎片選方位（一次 1 片），道具換 1 個或這週剩下的全部，收藏 1 個。
func (p *Panel) townSpecialButtons(it services.TownSpecialItem, points int) {
	redeem := func(label, piece string, n int) {
		p.townRedeem(label, it.Emoji, points < n*it.Points, func(ctx context.Context) (services.ActionResult, error) {
			return p.svc().RedeemTownSpecial(ctx, p.playerID, it.Code, piece, n)
		})
	}
	switch {
	case it.Kind == town.KindPiece:
		for _, piece := range treasure.Pieces {
			redeem(p.f("換%s方碎片（%d 點）", p.s(treasure.PieceNames[piece]), it.Points), piece, 1)
		}
	case it.Weekly == 0:
		redeem(p.f("換「%s」（%d 點）", p.s(it.Name), it.Points), "", 1)
	default:
		redeem(p.f("換 %d 個（%d 點）", 1, it.Points), "", 1)
		if it.Left > 1 {
			redeem(p.f("換 %d 個（%d 點）", it.Left, it.Left*it.Points), "", it.Left)
		}
	}
}

func (p *Panel) townRedeem(label, emoji string, disabled bool, run func(context.Context) (services.ActionResult, error)) {
	p.button(label, func(ctx context.Context, it ui.Interaction) error {
		p.act(ctx, it, p.call("redeem_town", run), actOpts{noProgress: true})
		return nil
	}, btn{emoji: emoji, row: 2, disabled: disabled})
}

// ---------- 📜 捐獻紀錄 ----------

func (p *Panel) loadTownRecords(ctx context.Context) (any, error) {
	return p.svc().TownRecords(ctx, p.playerID, p.townRecordPage, p.townRecordMine)
}

func (p *Panel) buildTownRecords(_ context.Context, data any) (*ui.Embed, error) {
	v := data.(services.TownRecordsView)
	p.townRecordPage = v.Page
	e := &ui.Embed{Title: p.s("📜 ✦ 小鎮捐獻紀錄 ✦"), Color: Green}
	if !v.HasGroup {
		e.Description = p.s("你的農場沒有主群組，不能參加群組小鎮。到 Discord 伺服器中開啟面板就會設定。")
		p.navBack(0)
		return e, nil
	}
	var lines []string
	for _, r := range v.Rows {
		name := escapeMD(r.Name)
		if r.Badge != "" {
			name = r.Badge + " " + name
		}
		what := p.s("升級募集")
		if r.Kind == town.KindUpkeep {
			what = p.s("維護基金")
		}
		if r.Auto {
			what += p.s("（自動）")
		}
		mine := ""
		if r.Mine {
			mine = p.s("（你）")
		}
		at := r.At
		lines = append(lines, p.f("%s %s **%s**　%s　**%s** 金\n　└ %s%s", ts(&at, "f"), r.Emoji, p.s(r.What), what, money(r.Amount), name, mine))
	}
	if len(lines) == 0 {
		lines = []string{p.s("還沒有捐款紀錄。")}
	}
	scope := p.s("群組所有人的捐款")
	if v.MineOnly {
		scope = p.s("只看你自己的捐款")
	}
	e.Description = runes(sections(p.f("🏘️ %s｜%s（新的在前）", escapeMD(v.GroupName), scope), strings.Join(lines, "\n")), 4000)
	e.Footer = p.f("第 %d／%d 頁｜共 %d 筆｜你累計捐了 %s 金", v.Page+1, v.Pages, v.Total, money(v.MyTotal))
	label, emoji := p.s("只看我的"), "🙋"
	if v.MineOnly {
		label, emoji = p.s("看全部"), "👥"
	}
	p.button(label, func(ctx context.Context, it ui.Interaction) error {
		p.townRecordMine, p.townRecordPage = !p.townRecordMine, 0
		p.goTo(ctx, it, "town_records", "")
		return nil
	}, btn{emoji: emoji, row: 0})
	p.pageButtons("", &p.townRecordPage, v.Pages, 1, "town_records")
	p.nav(p.s("回群組小鎮"), "town", btn{emoji: "🏘️", row: 2, back: true})
	p.navBack(2)
	return e, nil
}
