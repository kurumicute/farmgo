package bot

// 子面板：特賣與升級（Python special_shop_panel.py）、成就與圖鑑（progress_panel.py）、古代遺跡（ruins_panel.py）。

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"farmgm/internal/bot/ui"
	"farmgm/internal/game/achievements"
	"farmgm/internal/game/balance"
	"farmgm/internal/game/exploration"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/ruins"
	"farmgm/internal/services"
)

// Line 子面板的分隔線。
const Line = "━━━━━━━━━━━━━━"

// ======================================================================
// 特賣與升級（商店的第三個分頁）
// ======================================================================

func (p *Panel) loadShopSpecial(ctx context.Context) (any, error) {
	return p.svc().SpecialShop(ctx, p.playerID)
}

func (p *Panel) buildShopSpecial(_ context.Context, data any) (*ui.Embed, error) {
	d := data.(services.SpecialShopView)
	selected := ""
	if p.picker != nil {
		selected = p.picker.Key
	}
	mark := func(key string) string {
		if key == selected {
			return "▶ "
		}
		return ""
	}
	g := d.Greenhouse
	var greenhouse string
	if g.NextPrice == nil {
		greenhouse = p.f("🏡 **溫室**　Lv **%d/%d**（生長時間 -%d%%）　✅ 已達最高等級", g.Level, g.Max, g.Pct)
	} else {
		greenhouse = p.f("%s🏡 **溫室**　Lv **%d/%d**（目前 -%d%%）　💰 升級 **%s** 金 → -%d%%", mark("greenhouse"),
			g.Level, g.Max, g.Pct, money(*g.NextPrice), g.NextPct)
	}
	greenhouse += p.f("\n　每級讓之後澆水的作物生長時間再少 %d%%，永久有效", g.PerLevel)
	w := d.Weekly
	var deals []string
	for _, o := range w.Offers {
		left := o.Limit - o.Bought
		tag := p.f("🏷️ 原價 %d", o.OriginalPrice)
		if o.Rare {
			tag = p.s("🌟 平常不販售")
		}
		soldOut := ""
		if left <= 0 {
			soldOut = p.s("　❌ 本週已買完")
		}
		deals = append(deals, p.f("%s🌰 **%s**　💰 **%s** 金　%s　%d/%d%s", mark("weekly:"+o.CropCode), p.s(o.Name),
			money(o.Price), tag, o.Bought, o.Limit, soldOut))
	}
	titles := make([]string, len(d.Titles))
	for i, t := range d.Titles {
		own := p.f("💰 **%s** 金", money(t.Price))
		if t.Owned {
			own = p.s("✅ 已擁有")
		}
		if t.EndsAt != nil {
			own += p.s("　⏳ 限定，") + ts(t.EndsAt) + p.s("下架")
		}
		titles[i] = p.f("%s🎖️ **%s**　%s", mark("title:"+t.Title), t.Title, own)
	}
	dealText := strings.Join(deals, "\n")
	if dealText == "" {
		dealText = p.s("本週沒有特賣。")
	}
	e := &ui.Embed{Title: p.s("🎁 ✦ 特賣與升級 ✦"), Color: Gold, Description: runes(p.f(
		"💰 你的金幣：**%s**\n%s\n**🏡 溫室**\n%s\n\n**🎁 本週特賣**（%s換新商品，每人每週限購）\n%s\n\n**🎖️ 稱號商店**（買到後到「🏅 成就圖鑑 → 🎖️ 稱號」選用）\n%s",
		money(d.Gold), Line, greenhouse, tsv(w.EndsAt), dealText, strings.Join(titles, "\n")), 4000)}
	// makePicker 依目前資料建立選取的商品（2026-11-16：保留選取的商品每次重繪都重建，金幣不足、可買數量才會跟著購買後的金幣更新）
	makePicker := func(key string) (*Picker, error) {
		var pk *Picker
		kind, code, _ := strings.Cut(key, ":")
		pid := p.playerID
		switch kind {
		case "greenhouse":
			price := 0
			if g.NextPrice != nil {
				price = *g.NextPrice
			}
			pk = &Picker{Key: key, Label: p.f("🏡 溫室升到 %d 級", g.Level+1), PriceText: money(price) + p.s(" 金"), Confirm: true, Max: 1, Short: shortOf(d.Gold, price),
				Run: p.callQty("upgrade_greenhouse", func(ctx context.Context, _ int) (services.ActionResult, error) {
					return p.svc().UpgradeGreenhouse(ctx, pid)
				})}
		case "title":
			i := slices.IndexFunc(d.Titles, func(t services.TitleShopItem) bool { return t.Title == code })
			if i < 0 {
				return nil, gameerr.NotFoundf("找不到這個商品。")
			}
			pk = &Picker{Key: key, Label: p.f("🎖️ 稱號「%s」", code), PriceText: money(d.Titles[i].Price) + p.s(" 金"), Confirm: true, Max: 1, Short: shortOf(d.Gold, d.Titles[i].Price),
				Run: p.callQty("buy_title", func(ctx context.Context, _ int) (services.ActionResult, error) {
					return p.svc().BuyTitle(ctx, pid, code)
				})}
		default:
			i := slices.IndexFunc(w.Offers, func(o services.WeeklyOfferView) bool { return o.CropCode == code })
			if i < 0 {
				return nil, gameerr.NotFoundf("找不到這個商品。")
			}
			o := w.Offers[i]
			pk = &Picker{Key: key, Label: p.f("🌰 %s（本週特賣）", p.s(o.Name)), PriceText: p.f("每顆 %s 金", money(o.Price)), Verb: p.s("買"),
				Max: max(1, min(o.Limit-o.Bought, d.Gold/max(1, o.Price))), Short: shortOf(d.Gold, o.Price), Presets: []int{1, 3, 10}, Keep: true,
				Run: p.callQty("buy_weekly_deal", func(ctx context.Context, q int) (services.ActionResult, error) {
					return p.svc().BuyWeeklyDeal(ctx, pid, code, q)
				})}
			if o.Limit <= o.Bought {
				pk.Short = p.s("本週已達限購數量")
			}
		}
		return pk, nil
	}
	pick := func(ctx context.Context, it ui.Interaction, key string) error {
		pk, err := makePicker(key)
		if err != nil {
			return err
		}
		p.picker = pk
		p.refresh(ctx, it, "", nil, p.s("重繪"), time.Time{})
		return nil
	}
	if p.picker != nil && p.picker.Keep {
		p.picker, _ = makePicker(p.picker.Key) // 商品已經下架時取消選取
	}
	closed := p.shopClosed(e, d.SeaUntil, 0) // 出航中只能看，不能買（2026-12-26）
	if closed {
		// 說明與按鈕已經由 shopClosed 放好
	} else if p.picker != nil {
		hint := p.s("👇 按下方的數量按鈕購買")
		if p.picker.Confirm {
			hint = p.s("👇 按「確認購買」完成購買")
		}
		e.AddField(p.s("🛒 已選擇"), p.f("**%s**（%s）\n%s", p.picker.Label, p.picker.PriceText, hint), false)
	} else {
		e.Footer = p.s("👇 先從選單挑一樣商品")
	}
	var options []option
	if g.NextPrice != nil {
		options = append(options, option{p.f("溫室升到 %d 級", g.Level+1), "greenhouse",
			p.f("🏡 生長時間 -%d%%｜💰 %s 金", g.NextPct, money(*g.NextPrice)), "🏡"})
	}
	for _, o := range w.Offers {
		if o.Limit > o.Bought {
			options = append(options, option{p.s(o.Name) + p.s("（本週特賣）"), "weekly:" + o.CropCode,
				p.f("🎁 剩 %d 顆｜💰 %s 金", o.Limit-o.Bought, money(o.Price)), "🌰"})
		}
	}
	for _, t := range d.Titles {
		if !t.Owned {
			options = append(options, option{p.f("稱號「%s」", t.Title), "title:" + t.Title, p.f("🎖️ 稱號｜💰 %s 金", money(t.Price)), "🎖️"})
		}
	}
	if !closed {
		p.selectMenu(p.s("🛒 選擇要買的商品…"), options, pick, 0, selected)
		p.quantityButtons(1)
	}
	p.shopTabs(3, shopTabSpecial)
	p.nav(p.s("回總覽"), "main", btn{emoji: "🏠", row: 4})
	return e, nil
}

// ======================================================================
// 成就與圖鑑
// ======================================================================

const noTitle = "__none__"

var achievementStateIcon = map[string]string{"claimed": "✅", "ready": "🎁", "progress": "⬜"}

// pctOf Python _pct：整數百分比（無條件捨去）。
func pctOf(value, total int) int {
	if total <= 0 {
		return 0
	}
	return value * 100 / total
}

func (p *Panel) loadProgress(ctx context.Context) (any, error) {
	return p.svc().ProgressOverview(ctx, p.playerID)
}

func (p *Panel) buildProgress(_ context.Context, data any) (*ui.Embed, error) {
	d := data.(services.ProgressOverview)
	c, k, a, t := d.Codex, d.Checkin, d.Achievements, d.Titles
	sign := p.f("連續 **%d** 天（開啟面板自動簽到）", k.Streak)
	if k.CheckedToday {
		sign = p.f("✅ 今天已簽到｜連續 **%d** 天", k.Streak)
	}
	cats := make([]string, len(c.Categories))
	for i, x := range c.Categories {
		cats[i] = p.f("%s %s　%s **%d/%d**", x.Emoji, p.s(x.Name), bar(x.Discovered, x.Total, 8), x.Discovered, x.Total)
	}
	ready := ""
	if a.Ready != 0 {
		ready = p.f("　🎁 **%d 個可領取！**", a.Ready)
	}
	title := p.s("未設定")
	if t.Current != nil && *t.Current != "" {
		title = "**" + *t.Current + "**"
	}
	e := &ui.Embed{Title: p.s("🏅 ✦ 成就與圖鑑 ✦"), Color: Purple, Description: runes(p.f(
		"🏅 **成就**　%s %d/%d%s\n🎖️ 目前稱號：%s（擁有 %d 個）\n%s\n📅 每日簽到：%s\n🎁 下一次：%s\n%s\n📖 **圖鑑**　%d/%d（%d%%）\n%s",
		bar(a.Claimed, a.Total, 8), a.Claimed, a.Total, ready, title, len(t.Owned), Line, sign, k.NextRewardText, Line,
		c.Discovered, c.Total, pctOf(c.Discovered, c.Total), strings.Join(cats, "\n")), 4000),
		Footer: p.s("成就進度包含過去的紀錄；達成後到「成就」頁領取獎勵。取得物品會自動登記到圖鑑。")}
	// 2026-11-16 有成就獎勵可領時：按鈕寫出數量並改成綠色，footer（緊貼按鈕）也提示；沒有時入口一律灰色
	achLabel, achStyle := p.s("成就"), ui.Secondary
	if a.Ready != 0 {
		achLabel, achStyle = p.f("成就（🎁%d）", a.Ready), ui.Success
		e.Footer = p.f("🎁 有 %d 個成就獎勵可以領，按下方「成就」領取", a.Ready)
	}
	p.nav(achLabel, "achievements", btn{emoji: "🏅", row: 0, style: achStyle})
	p.nav(p.s("稱號"), "titles", btn{emoji: "🎖️", row: 0})
	p.nav(p.s("圖鑑"), "codex", btn{emoji: "📖", row: 0})
	p.nav(p.s("回總覽"), "main", btn{emoji: "🏠", row: 0})
	p.nav(p.s("名牌"), "badges", btn{emoji: "📛", row: 1}) // 2026-11-19 金幣回收第二波
	p.nav(p.s("農場外觀"), "looks", btn{emoji: "🖼️", row: 1})
	p.nav(p.s("每週拍賣"), "auction", btn{emoji: "🔨", row: 1})
	return e, nil
}

func (p *Panel) loadAchievements(ctx context.Context) (any, error) {
	return p.svc().Achievements(ctx, p.playerID)
}

func (p *Panel) buildAchievements(_ context.Context, data any) (*ui.Embed, error) {
	d := data.(services.AchievementView)
	cat := achievements.Categories[0]
	for _, c := range achievements.Categories {
		if c.Code == p.achCategory {
			cat = c
		}
	}
	var blocks []string
	type count struct{ done, total int }
	counts := map[string]*count{}
	for _, r := range d.Rows {
		if counts[r.Category] == nil {
			counts[r.Category] = &count{}
		}
		counts[r.Category].total++
		if r.State == "claimed" {
			counts[r.Category].done++
		}
		if r.Category != cat.Code {
			continue
		}
		var status string
		switch r.State {
		case "progress":
			status = fmt.Sprintf("%s %s/%s %s", bar(r.Value, r.Target, 8), money(r.Value), money(r.Target), r.Unit)
		case "ready":
			status = p.s("**可以領取！**")
		default:
			status = p.s("已領取")
		}
		blocks = append(blocks, p.f("%s %s **%s**　%s\n　%s　🎁 %s", achievementStateIcon[r.State], r.Emoji, p.s(r.Name), p.s(r.Description), status, r.RewardText))
	}
	ready := ""
	if d.Ready != 0 {
		ready = p.f("　🎁 可領取 **%d** 個", d.Ready)
	}
	e := &ui.Embed{Title: p.f("🏅 ✦ 成就｜%s %s ✦", cat.Emoji, p.s(cat.Name)), Color: Gold, Description: runes(p.f(
		"已完成 **%d/%d**%s\n%s\n%s", d.Claimed, d.Total, ready, Line, strings.Join(blocks, "\n\n")), 4000),
		Footer: p.s("✅ 已領取　🎁 可領取　⬜ 進行中｜進度包含成就上線前的紀錄。")}
	options := make([]option, len(achievements.Categories))
	for i, c := range achievements.Categories {
		n := counts[c.Code]
		if n == nil {
			n = &count{}
		}
		options[i] = option{p.f("%s（%d/%d）", p.s(c.Name), n.done, n.total), c.Code, "", c.Emoji}
	}
	p.selectMenu(p.s("選擇成就分類"), options, func(ctx context.Context, it ui.Interaction, value string) error {
		p.achCategory = value
		p.refresh(ctx, it, "", nil, p.s("重繪"), time.Time{})
		return nil
	}, 0, cat.Code)
	p.button(p.f("領取全部（%d）", d.Ready), func(ctx context.Context, it ui.Interaction) error {
		p.act(ctx, it, p.call("claim_achievements", func(ctx context.Context) (services.ActionResult, error) {
			return p.svc().ClaimAchievements(ctx, p.playerID)
		}), actOpts{})
		return nil
	}, btn{emoji: "🎁", row: 1, style: ui.Success, disabled: d.Ready == 0})
	p.nav(p.s("稱號"), "titles", btn{emoji: "🎖️", row: 1})
	p.nav(p.s("回成就與圖鑑"), "progress", btn{emoji: "📚", row: 1})
	p.nav(p.s("回總覽"), "main", btn{emoji: "🏠", row: 1})
	return e, nil
}

func (p *Panel) loadTitles(ctx context.Context) (any, error) { return p.svc().Titles(ctx, p.playerID) }

func (p *Panel) buildTitles(_ context.Context, data any) (*ui.Embed, error) {
	d := data.(services.TitlesView)
	current := deref(d.Current)
	// 最新拿到的排最前面；超過 25 個時選單內翻頁（2026-12-29 玩家反映：稱號太多時選不到新拿到的）
	owned := slices.Clone(d.Owned)
	slices.SortStableFunc(owned, func(a, b services.TitleInfo) int { return b.ObtainedAt.Compare(a.ObtainedAt) })
	lines := make([]string, len(owned))
	for i, t := range owned {
		mark := "🎖️"
		if t.Title == current {
			mark = "👉"
		}
		lines[i] = p.f("%s **%s**　來源：%s", mark, t.Title, t.Source)
	}
	cur := p.s("未設定")
	if current != "" {
		cur = "**" + current + "**"
	}
	list := strings.Join(lines, "\n")
	if list == "" {
		list = p.s("還沒有稱號。完成成就，或在世界 Boss 擊敗 Boss 並名列前茅就能取得。")
	}
	e := &ui.Embed{Title: p.s("🎖️ ✦ 稱號 ✦"), Color: Purple, Description: runes(p.f("目前顯示：%s\n%s\n%s", cur, Line, list), 4000),
		Footer: p.s("稱號會顯示在總覽、排行榜與世界 Boss 貢獻排行。")}
	if len(owned) > 0 {
		all := []option{{p.s("不顯示稱號"), noTitle, "", "🚫"}}
		for _, t := range owned {
			all = append(all, option{t.Title, t.Title, t.Source, "🎖️"})
		}
		options, page, pages := pagedOptions(all, p.titlePage)
		p.titlePage = page
		holder := p.s("選擇要顯示的稱號")
		if pages > 1 {
			holder = p.f("選擇要顯示的稱號（第 %d/%d 頁）", page+1, pages)
		}
		selected := current
		if selected == "" {
			selected = noTitle
		}
		p.selectMenu(holder, options, func(ctx context.Context, it ui.Interaction, value string) error {
			if turnPage(value, &p.titlePage, pages) {
				p.refresh(ctx, it, "", nil, p.s("重繪"), time.Time{})
				return nil
			}
			title := value
			if value == noTitle {
				title = ""
			}
			p.act(ctx, it, p.call("set_title", func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().SetTitle(ctx, p.playerID, title)
			}), actOpts{})
			return nil
		}, 0, selected)
	}
	p.nav(p.s("成就"), "achievements", btn{emoji: "🏅", row: 1})
	p.nav(p.s("回成就與圖鑑"), "progress", btn{emoji: "📚", row: 1})
	p.nav(p.s("回總覽"), "main", btn{emoji: "🏠", row: 1})
	return e, nil
}

func (p *Panel) loadCodex(ctx context.Context) (any, error) { return p.svc().Codex(ctx, p.playerID) }

func (p *Panel) buildCodex(_ context.Context, data any) (*ui.Embed, error) {
	d := data.(services.CodexView)
	if len(d.Categories) == 0 {
		return nil, fmt.Errorf("圖鑑沒有分類")
	}
	cat := d.Categories[0]
	for _, c := range d.Categories {
		if c.Key == p.codexCategory {
			cat = c
		}
	}
	var lines, hints []string // 2026-12-22 精簡：還沒取得的依「取得方式」合成一行（原本每種一行，64 種作物會重複 64 行一樣的提示）
	missing := map[string]int{}
	for _, x := range cat.Entries {
		if x.Got {
			best := ""
			if x.BestQuality != "" {
				best = p.s("　最高 ") + x.BestQuality
			}
			lines = append(lines, p.f("✅ **%s**　×%s%s", p.s(x.Name), money(x.Quantity), best))
		} else {
			// 2026-11-18：未取得的項目名稱仍然隱藏，但提示取得方式
			hint := codexHint(cat.Key, x)
			if missing[hint] == 0 {
				hints = append(hints, hint)
			}
			missing[hint]++
		}
	}
	for _, hint := range hints {
		lines = append(lines, p.f("❔ 還有 **%d** 種　💡 %s", missing[hint], p.s(hint)))
	}
	list := strings.Join(lines, "\n")
	if list == "" {
		list = p.s("這個分類目前沒有項目。")
	}
	e := &ui.Embed{Title: p.f("📖 ✦ 圖鑑｜%s %s ✦", cat.Emoji, p.s(cat.Name)), Color: Gold, Description: runes(p.f(
		"已收集 **%d/%d**　%s **%d%%**\n📚 全部圖鑑 %d/%d（%d%%）\n%s\n%s", cat.Discovered, cat.Total, bar(cat.Discovered, cat.Total, 10),
		donePct(cat.Discovered, cat.Total), d.Discovered, d.Total, donePct(d.Discovered, d.Total), Line, list), 4000),
		Footer: p.s("數量是累計取得數；💡 是還沒取得的東西怎麼拿。")}
	options := make([]option, len(d.Categories))
	for i, x := range d.Categories {
		options[i] = option{p.f("%s（%d/%d）", p.s(x.Name), x.Discovered, x.Total), x.Key, "", x.Emoji}
	}
	p.selectMenu(p.s("選擇圖鑑分類"), options, func(ctx context.Context, it ui.Interaction, value string) error {
		p.codexCategory = value
		p.refresh(ctx, it, "", nil, p.s("重繪"), time.Time{})
		return nil
	}, 0, cat.Key)
	p.nav(p.s("回成就與圖鑑"), "progress", btn{emoji: "📚", row: 1})
	if cat.Key == "lab" || cat.Key == "mushroom" { // 從種子實驗室進來的圖鑑分類
		p.labNav(1)
	}
	p.nav(p.s("回總覽"), "main", btn{emoji: "🏠", row: 1})
	return e, nil
}

// donePct 完成百分比（無條件捨去；total 為 0 時為 0）。
func donePct(value, total int) int {
	if total <= 0 {
		return 0
	}
	return value * 100 / total
}

// codexHint 圖鑑未取得項目的取得方式（不透露名稱；2026-11-18）。
func codexHint(category string, x services.CodexEntry) string {
	switch category {
	case "crop":
		if x.Variant {
			return "收成時有機率突變出珍稀變種"
		}
		return "到商店買種子種植後收成（部分作物有季節限制）"
	case "animal":
		return "到「🐔 動物」養動物、餵食後收集"
	case "goods":
		for _, code := range balance.RecipeOrder {
			if rc := balance.Recipes[code]; rc.Output == x.Code {
				return "在" + balance.BuildingOf(rc.Building).Name + "加工製作"
			}
		}
		return "加工或活動取得"
	case "mushroom":
		return "地下菇房栽培（投入木屑提高稀有菇機率）"
	case "material":
		if m, ok := exploration.Materials[x.Code]; ok && m.Rarity != "" {
			return m.Rarity + "素材，到山洞探險取得"
		}
		return "到山洞探險取得"
	case "fish":
		return "到釣魚中心釣魚（稀有魚要好釣具和魚餌）"
	case "lab":
		if x.Variant {
			return "在種子實驗室雜交培育"
		}
		return "在種子實驗室鑑定種子"
	}
	return "繼續遊玩就有機會取得"
}

// ======================================================================
// 古代遺跡（山洞 →「🏛️ 修復遺跡」）
// ======================================================================

func progressBar(pct int) string {
	const slots = 10
	filled := max(0, min(slots, pct*slots/100))
	return strings.Repeat("▰", filled) + strings.Repeat("▱", slots-filled) + fmt.Sprintf(" %d%%", pct)
}

func (p *Panel) loadRuins(ctx context.Context) (any, error) {
	return p.svc().RuinsStatus(ctx, p.playerID)
}

// guardianText 本週守護者（Python _guardian_text）。
func guardianText(g *services.GuardianView) string {
	if g == nil {
		return ""
	}
	if !g.Active {
		return fmt.Sprintf("🗿 **%s** 會在 %s 出現（之後每週一個）。整週沒打倒，遺跡就會崩塌回第三階段。", g.Name, tsv(g.AppearsAt, "F"))
	}
	left := g.HPMax - g.Damage
	head := fmt.Sprintf("🗿 **本週%s**　HP %s（%s/%s）\n⏳ %s前要打倒，否則遺跡崩塌", g.Name, progressBar(left*100/g.HPMax),
		money(left), money(g.HPMax), tsv(g.EndsAt))
	if g.Defeated {
		head = fmt.Sprintf("🗿 **本週%s已被打倒！** 🎉 本週遺跡探索每次多 %d 份獎勵；下一隻 %s出現。", g.Name, g.BonusRolls, tsv(g.EndsAt))
	}
	tops := make([]string, len(g.Top))
	for i, h := range g.Top {
		tops[i] = fmt.Sprintf("%s %s", h.Name, money(h.Damage))
	}
	top := strings.Join(tops, "、")
	if top == "" {
		top = "還沒有人出手"
	}
	return fmt.Sprintf("%s\n⚔️ 捐素材攻擊（越稀有傷害越高），每次探索遺跡也會自動造成 %d 傷害\n🙋 我本週造成 **%s** 傷害　🏅 %s",
		head, g.ExpeditionDamage, money(g.Mine), top)
}

// quantityPresets Python tuple(sorted({q for q in (10, 50, most) if q <= most}))。
func quantityPresets(most int) []int {
	var out []int
	for _, q := range []int{10, 50, most} {
		if q <= most && !slices.Contains(out, q) {
			out = append(out, q)
		}
	}
	slices.Sort(out)
	return out
}

func (p *Panel) buildRuins(_ context.Context, data any) (*ui.Embed, error) {
	d := data.(services.RuinsStatus)
	if d.GroupID == nil {
		p.nav(p.s("回山洞"), "cave", btn{emoji: "⛰️", row: 0})
		return &ui.Embed{Title: p.s("🏛️ ✦ 古代遺跡 ✦"), Color: Blue, Description: p.s("你的農場還沒有所屬群組，到 Discord 伺服器中開啟面板就會設定。")}, nil
	}
	stages := make([]string, len(d.StageNames))
	for i, name := range d.StageNames {
		mark := "🔒"
		if i < d.Stage {
			mark = "✅"
		} else if i == d.Stage {
			mark = "🔨"
		}
		stages[i] = p.f("%s 第 %d 階段：%s", mark, i+1, name)
	}
	var top []string
	for i, c := range d.Top {
		title := ""
		if c.Title != nil && *c.Title != "" {
			title = p.s("〔") + *c.Title + p.s("〕")
		}
		top = append(top, p.f("%d. %s%s　%s 個", i+1, p.s(c.Name), title, money(c.Quantity)))
	}
	if len(top) == 0 {
		top = []string{p.s("還沒有人捐獻，當第一個吧！")}
	}
	var body string
	var mats []string
	if d.Completed {
		body = p.s("🎉 **修復完成！** 群組每個人（Lv.4 起）每天都能到山洞**額外**探索一次「🏛️ 古代遺跡」，不佔一般探險的名額，立即拿到獎勵。\n") +
			p.f("出過力的成員都獲得了稱號「%s」。", d.Title)
	} else {
		body = p.f("🔨 目前階段：**%s**\n%s", deref(d.StageName), deref(d.StageDescription))
		if d.CollapsedAt != nil {
			body = p.f("🏚️ 遺跡在 %s 因為守護者沒被打倒而崩塌了，重新捐核心素材就能修好。\n", ts(d.CollapsedAt, "D")) + body
		}
		body += "\n" + p.f("👥 需要的數量依近 %d 天有玩的人數計算（現在 %d 人，%d 人以上就是全額）。", ruins.ActiveDays, d.People, ruins.FullPeople)
		for _, m := range d.Materials {
			mark := "🧱"
			if m.Donated >= m.Need {
				mark = "✅"
			}
			mats = append(mats, p.f("%s %s %s　%s/%s　（背包 %s）", mark, lookupOr(MaterialEmoji, m.Code, "📦"), p.s(m.Name),
				money(m.Donated), money(m.Need), money(m.Have)))
			if m.Extra > 0 {
				mats[len(mats)-1] += p.f("｜多捐 %d 個可以折抵 1 個還缺的", ruins.OffsetRate)
			}
		}
	}
	color := Blue
	if d.Completed {
		color = Gold
	}
	g := d.Guardian
	if g != nil && g.Active && !g.Defeated {
		color = Red
	}
	e := &ui.Embed{Title: p.f("🏛️ ✦ %s的古代遺跡 ✦", deref(d.GroupName)), Color: color, Description: sections(
		p.f("群組成員一起捐山洞素材修復遺跡；三個階段都完成後，所有成員都能進入新的探險區域，捐過素材的人還會得到稱號「%s」。", d.Title),
		p.f("📊 修復進度　%s\n%s", progressBar(d.Percent), strings.Join(stages, "\n")),
		body,
		Section{Title: p.s("🧱 這個階段需要"), Lines: mats},
		p.f("🙋 我累計捐了 **%s** 個素材", money(d.Mine)),
		Section{Title: p.s("🏅 修復貢獻排行"), Lines: top},
		guardianText(g),
	)}
	if p.picker != nil && (strings.HasPrefix(p.picker.Key, "ruins:") || strings.HasPrefix(p.picker.Key, "guardian:")) {
		e.AddField(p.s("🏛️ 已選擇"), p.f("**%s**\n👇 選擇數量", p.picker.Label), false)
	}
	selected := ""
	if p.picker != nil {
		k := p.picker.Key
		if _, rest, ok := strings.Cut(k, ":"); ok {
			k = rest
		}
		selected = k
	}
	var options []option
	for _, m := range d.Materials {
		if m.Donated < m.Need && m.Have > 0 {
			options = append(options, option{p.s(m.Name), m.Code, p.f("還差 %d，背包 %d", m.Need-m.Donated, m.Have), lookupOr(MaterialEmoji, m.Code, "📦")})
		} else if m.Extra > 0 && m.Have > 0 {
			options = append(options, option{p.s(m.Name), m.Code, p.f("已經夠了，%d 個折抵 1 個還缺的素材，背包 %d", ruins.OffsetRate, m.Have), "♻️"})
		}
	}
	if len(options) > 0 {
		p.selectMenu(p.s("🧱 選擇要捐的素材…"), options, func(ctx context.Context, it ui.Interaction, code string) error {
			i := slices.IndexFunc(d.Materials, func(m services.RuinsMaterial) bool { return m.Code == code })
			if i < 0 {
				return gameerr.NotFoundf("找不到這個項目。")
			}
			m := d.Materials[i]
			most := min(m.Have, max(m.Need-m.Donated, m.Extra), ruins.DonateMax) // 自己夠了時是折抵的數量
			p.picker = &Picker{Key: "ruins:" + code, Label: p.f("捐 %s（最多 %d）", p.s(m.Name), most), Verb: p.s("捐"), Max: most,
				Presets: quantityPresets(most), Run: p.callQty("donate_ruins", func(ctx context.Context, q int) (services.ActionResult, error) {
					return p.svc().DonateRuins(ctx, p.playerID, code, q)
				})}
			p.refresh(ctx, it, "", nil, p.s("重繪"), time.Time{})
			return nil
		}, 0, selected)
		p.quantityButtons(1)
	} else if g != nil && g.Active && !g.Defeated && len(g.Weapons) > 0 {
		var weapons []option
		for _, w := range g.Weapons {
			weapons = append(weapons, option{p.s(w.Name), w.Code, p.f("每個 %d 傷害，背包 %d", w.Damage, w.Have), lookupOr(MaterialEmoji, w.Code, "📦")})
		}
		p.selectMenu(p.s("⚔️ 選擇攻擊守護者的素材…"), weapons, func(ctx context.Context, it ui.Interaction, code string) error {
			i := slices.IndexFunc(g.Weapons, func(w services.GuardianWeapon) bool { return w.Code == code })
			if i < 0 {
				return gameerr.NotFoundf("找不到這個項目。")
			}
			w := g.Weapons[i]
			left := g.HPMax - g.Damage
			most := min(w.Have, (left+w.Damage-1)/w.Damage, ruins.AttackMax)
			p.picker = &Picker{Key: "guardian:" + code, Label: p.f("用 %s 攻擊（每個 %d 傷害，最多 %d）", p.s(w.Name), w.Damage, most), Verb: p.s("用"),
				Max: most, Presets: quantityPresets(most), Run: p.callQty("attack_guardian", func(ctx context.Context, q int) (services.ActionResult, error) {
					return p.svc().AttackGuardian(ctx, p.playerID, code, q)
				})}
			p.refresh(ctx, it, "", nil, p.s("重繪"), time.Time{})
			return nil
		}, 0, selected)
		p.quantityButtons(1)
	}
	p.nav(p.s("回山洞"), "cave", btn{emoji: "⛰️", row: 2})
	p.navBack(2)
	return e, nil
}
