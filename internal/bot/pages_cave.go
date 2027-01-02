package bot

// 面板頁面：山洞冒險（總覽、區域、探索結果、探索紀錄）、機器、操作紀錄（對應 Python panels.py 的「山洞冒險」
// 「機器」「紀錄」區段：_build_cave、_build_cave_area、_build_cave_result、_build_cave_log、_build_machines、_build_log）。

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"farmgm/i18n"
	"farmgm/internal/bot/farmimage"
	"farmgm/internal/bot/ui"
	"farmgm/internal/game/balance"
	"farmgm/internal/game/exploration"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/rules"
	"farmgm/internal/numfmt"
	"farmgm/internal/services"
)

// ======================================================================
// 山洞冒險
// ======================================================================

func areaStatus(a services.AreaView, trip *services.TripView) string {
	if !a.Unlocked {
		if a.NeedsRuins && !a.RuinsOpen {
			return fmt.Sprintf("🔒 群組修好遺跡後開放（Lv.%d 起）", a.UnlockLevel)
		}
		return fmt.Sprintf("🔒 農場 Lv.%d 解鎖", a.UnlockLevel)
	}
	if a.NeedsRuins { // 額外的探索：不受一般探險影響，只看自己的冷卻
		if a.Ready {
			return "✅ 可以探索（不佔一般探險，立即拿到獎勵）"
		}
		return "⏳ " + ts(a.NextAt) + "可再探索"
	}
	if a.Exploring {
		if trip.Finished {
			return "📦 已經回來了，等你領取獎勵"
		}
		return fmt.Sprintf("🧭 探險中，%s回來", tsv(trip.EndsAt))
	}
	if trip != nil {
		return fmt.Sprintf("⏸️ 正在%s探險，回來後才能出發", trip.AreaName)
	}
	return "✅ 可以出發"
}

func tripText(trip *services.TripView) string {
	if trip == nil {
		return "🏕️ 目前沒有在探險，選一個區域出發吧！"
	}
	if trip.Finished {
		return fmt.Sprintf("📦 %s **%s**探險回來了！按「領取探險獎勵」把物品放進背包。", trip.Emoji, trip.AreaName)
	}
	return fmt.Sprintf("🧭 正在 %s **%s**探險，%s回來（%s）", trip.Emoji, trip.AreaName, tsv(trip.EndsAt), tsv(trip.EndsAt, "f"))
}

func (p *Panel) claimButton(trip *services.TripView, row int) {
	if trip == nil || !trip.Finished {
		return
	}
	p.button(p.s("領取探險獎勵"), func(ctx context.Context, it ui.Interaction) error {
		p.act(ctx, it, p.claimExploration, actOpts{page: "cave_result"})
		return nil
	}, btn{emoji: "📦", row: row, style: ui.Success})
}

func (p *Panel) areaImage(code string) []byte {
	return p.image(p.s("探險區域"), func() ([]byte, error) { return farmimage.ExplorePNG(code) })
}

type caveData struct {
	ov    services.ExplorationOverview
	area  services.AreaView // 區域頁
	image []byte
}

func (p *Panel) loadCave(ctx context.Context) (any, error) {
	ov, err := p.svc().ExplorationOverview(ctx, p.playerID)
	if err != nil {
		return nil, err
	}
	d := caveData{ov: ov}
	if ov.Trip != nil { // 探險中顯示所在區域
		d.image = p.areaImage(ov.Trip.Area)
	}
	return d, nil
}

func (p *Panel) buildCave(_ context.Context, data any) (*ui.Embed, error) {
	d := data.(caveData)
	trip := d.ov.Trip
	e := &ui.Embed{Title: p.s("⛰️ ✦ 山洞冒險 ✦"), Color: Gold, Description: sections(
		p.s("帶回素材、稀有種子與假幣；素材可以做「🔧 機器」。一次只能去一個地方。"),
	)}
	for _, a := range d.ov.Areas {
		when := p.dur(true, a.DurationSeconds)
		if d.ov.DogPct > 0 {
			when += p.f("（🐶 -%d%%）", d.ov.DogPct)
		}
		if a.NeedsRuins {
			when = p.s("每天一次，立即拿獎勵")
		}
		e.AddField(p.f("%s %s（Lv.%d）", a.Emoji, p.s(a.Name), a.UnlockLevel),
			p.f("%s　🕒 %s\n🪨 %s", areaStatus(a, trip), when, strings.Join(a.Common[:min(3, len(a.Common))], p.s("、"))), false)
	}
	// 2026-11-16 可以出發的區域按一下就出發（原本要先進區域頁再按「出發探險」）；其他狀態（探險中、未解鎖…）打開區域頁。
	// 區域的詳細資訊改從「ℹ️ 查看區域詳情」選單進入。連點保護與區域頁相同：重繪後舊按鈕失效，後端也限制一次一趟。
	var details []option
	for _, a := range d.ov.Areas {
		code := a.Code
		details = append(details, option{p.s(a.Name), code, areaStatusShort(a, trip), a.Emoji})
		if a.Ready {
			target := "cave"
			if a.NeedsRuins {
				target = "cave_result"
			}
			p.button(p.s("出發：")+p.s(a.Name), func(ctx context.Context, it ui.Interaction) error {
				p.caveArea = code
				p.act(ctx, it, func(ctx context.Context) (string, error) { return p.explore(ctx, code) }, actOpts{page: target})
				return nil
			}, btn{emoji: "🧭", row: 0, style: ui.Success, short: p.s(a.Name)})
			continue
		}
		style := ui.Secondary
		if a.Exploring {
			style = ui.Primary
		}
		p.button(p.s(a.Name), func(ctx context.Context, it ui.Interaction) error {
			p.caveArea = code
			p.goTo(ctx, it, "cave_area", "")
			return nil
		}, btn{emoji: a.Emoji, row: 0, style: style})
	}
	status := tripText(trip)
	if line := p.guideToggle(d.ov, slices.ContainsFunc(d.ov.Areas, func(a services.AreaView) bool { return a.Ready }), 0); line != "" {
		status += "\n" + line
	}
	e.AddField(p.s("🧭 目前探險"), status, false) // 目前狀態放在最後一個欄位，貼近出發／領取按鈕
	p.selectMenu(p.s("ℹ️ 查看區域詳情（素材、稀有種子、等級解鎖）…"), details, func(ctx context.Context, it ui.Interaction, code string) error {
		p.caveArea = code
		p.goTo(ctx, it, "cave_area", "")
		return nil
	}, 2, "")
	p.claimButton(trip, 1)
	p.foldHolder = p.s("📂 更多：探索紀錄、修復遺跡、機器、商隊、黑市…")
	p.nav(p.s("探索紀錄"), "cave_log", btn{emoji: "📖", row: 1, fold: 1})
	p.nav(p.s("機器"), "machines", btn{emoji: "🔧", row: 1, fold: 2})
	p.nav(p.s("修復遺跡"), "ruins", btn{emoji: "🏛️", row: 1, fold: 1})
	p.navBack(1)
	p.nav(p.s("商隊貿易"), "caravan", btn{emoji: "🐫", row: 3, fold: 3})       // 2026-12-11
	p.nav(p.s("黑市商人"), "black_market", btn{emoji: "🕶️", row: 3, fold: 3}) // 2027-01-02
	p.attachImage(e, d.image)
	return e, nil
}

func (p *Panel) loadCaveArea(ctx context.Context) (any, error) {
	ov, err := p.svc().ExplorationOverview(ctx, p.playerID)
	if err != nil {
		return nil, err
	}
	code := p.caveArea
	if code == "" {
		code = exploration.AreaOrder[0]
	}
	i := slices.IndexFunc(ov.Areas, func(a services.AreaView) bool { return a.Code == code })
	if i < 0 {
		return nil, gameerr.NotFoundf("找不到這個探索區域。")
	}
	return caveData{ov: ov, area: ov.Areas[i], image: p.areaImage(code)}, nil
}

func (p *Panel) buildCaveArea(_ context.Context, data any) (*ui.Embed, error) {
	d := data.(caveData)
	a, level, trip := d.area, d.ov.Level, d.ov.Trip
	notes := make([]string, len(a.LevelNotes))
	for i, n := range a.LevelNotes {
		mark := "🔒"
		if level >= n.Level {
			mark = "✅"
		}
		notes[i] = fmt.Sprintf("%s Lv.%d %s", mark, n.Level, n.Text)
	}
	kind := p.f("普通探索（Lv.%d 起高級探索）", a.AdvancedLevel)
	if a.Advanced {
		kind = p.s("🌟 高級探索")
	}
	orDash := func(list []string, empty string) string {
		if s := strings.Join(list, p.s("、")); s != "" {
			return s
		}
		return empty
	}
	var events []string
	for _, ev := range a.Events {
		lock := ""
		if level < ev.MinLevel {
			lock = p.f("（Lv.%d）", ev.MinLevel)
		}
		events = append(events, p.s(ev.Name)+lock)
	}
	events = append(events, p.s("🪙 假幣"))
	color := Grey
	if a.Ready {
		color = Green
	}
	e := &ui.Embed{Title: fmt.Sprintf("%s ✦ %s ✦", a.Emoji, p.s(a.Name)), Color: color, Description: sections(
		p.s(a.Description),
		p.f("🔑 解鎖：農場 **Lv.%d**（你是 Lv %d）\n🕒 探險時間：%s　🎲 每次 %d 份獎勵　%s\n📌 狀態：%s",
			a.UnlockLevel, level, p.dur(true, a.DurationSeconds), a.Rolls, kind, areaStatus(a, trip)),
		Section{Title: p.s("🪨 主要素材"), Lines: []string{strings.Join(a.Common, p.s("、"))}},
		Section{Title: p.s("💎 稀有素材"), Lines: []string{orDash(a.Rare, "—")}},
		Section{Title: p.s("🌰 稀有種子"), Lines: []string{orDash(a.Seeds, p.s("這裡沒有稀有種子"))}},
		Section{Title: p.s("🎁 特殊發現"), Lines: events},
		Section{Title: p.s("⭐ 等級解鎖"), Lines: notes},
	)}
	if a.Exploring && trip != nil && trip.Finished {
		p.claimButton(trip, 0)
	} else {
		var label string
		switch {
		case !a.Unlocked:
			label = p.s("尚未解鎖")
		case a.NeedsRuins && a.Ready:
			label = p.s("探索遺跡")
		case a.NeedsRuins:
			label = p.s("冷卻中")
		case a.Exploring:
			label = p.s("探險中")
		case trip != nil:
			label = p.s("正在其他區域探險")
		default:
			label = p.s("出發探險")
		}
		style := ui.Secondary
		if a.Ready {
			style = ui.Success
		}
		code, target := a.Code, "cave"
		if a.NeedsRuins {
			target = "cave_result"
		}
		// 同一面板連點：Python 以 self.exploring 忽略後續點擊；Go 的回呼依序執行，第一次完成後畫面已重繪、
		// 舊按鈕的 custom_id 失效，第二次點擊不會再執行（後端另有一次一趟的保護）。
		p.button(label, func(ctx context.Context, it ui.Interaction) error {
			p.act(ctx, it, func(ctx context.Context) (string, error) { return p.explore(ctx, code) }, actOpts{page: target})
			return nil
		}, btn{emoji: "🧭", row: 0, disabled: !a.Ready, style: style})
		if line := p.guideToggle(d.ov, a.Ready, 0); line != "" {
			e.AddField(p.s("🤝 嚮導"), line, false)
		}
	}
	p.nav(p.s("回山洞"), "cave", btn{emoji: "⛰️", row: 0})
	p.navBack(0)
	p.attachImage(e, d.image)
	return e, nil
}

func (p *Panel) explore(ctx context.Context, code string) (string, error) {
	guide := p.caveGuide                     // 賄賂嚮導只算這一趟，出發後關掉
	if exploration.AreaOf(code).NeedsRuins { // 古代遺跡：立即拿到獎勵，直接顯示探索結果
		r, err := Call(i18n.WithLang(ctx, p.lang), p.cmds.Runner, "explore_ruins", func(ctx context.Context) (services.ExploreReward, error) {
			return p.svc().ExploreRuinsGuided(ctx, p.playerID, guide)
		})
		if err != nil {
			return "", err
		}
		p.caveResult, p.caveGuide = &r, false
		return p.f("%s 探索了%s！", r.Emoji, p.s(r.AreaName)) + p.guidePaid(r.GuideCost, r.GuideRolls), nil
	}
	out, err := Call(i18n.WithLang(ctx, p.lang), p.cmds.Runner, "explore", func(ctx context.Context) (services.ExploreOutcome, error) {
		return p.svc().ExploreGuided(ctx, p.playerID, code, guide)
	})
	if err != nil {
		return "", err
	}
	if out.Trip == nil {
		return "", fmt.Errorf("探險沒有回傳行程")
	}
	p.caveGuide = false
	r := out.Trip
	msg := p.f("%s 出發前往%s！探險 %s，%s回來後記得領取獎勵。", r.Emoji, p.s(r.AreaName), p.dur(true, r.DurationSeconds), tsv(r.EndsAt))
	if r.StewRolls > 0 {
		msg += p.f("（🥘 山珍鍋：多抽 %d 份）", r.StewRolls)
	}
	msg += p.guidePaid(r.GuideCost, r.GuideRolls)
	return msg, nil
}

func (p *Panel) claimExploration(ctx context.Context) (string, error) {
	r, err := Call(i18n.WithLang(ctx, p.lang), p.cmds.Runner, "claim_exploration", func(ctx context.Context) (services.ExploreReward, error) {
		return p.svc().ClaimExploration(ctx, p.playerID)
	})
	if err != nil {
		return "", err
	}
	p.caveResult = &r
	return p.f("%s 從%s探險回來了！", r.Emoji, p.s(r.AreaName)), nil
}

type caveResultData struct {
	r     services.ExploreReward
	image []byte
}

func (p *Panel) loadCaveResult(context.Context) (any, error) {
	if p.caveResult == nil {
		return nil, gameerr.Validationf("目前沒有探索結果，請回冒險介面選擇區域探索。")
	}
	return caveResultData{*p.caveResult, p.areaImage(p.caveResult.Area)}, nil
}

func (p *Panel) buildCaveResult(_ context.Context, data any) (*ui.Embed, error) {
	d := data.(caveResultData)
	r := d.r
	var items, seeds []string
	for _, i := range r.Items {
		emoji := lookupOr(MaterialEmoji, i.Code, cropEmoji(strings.TrimPrefix(i.Code, "seed_")))
		items = append(items, p.f("%s %s　×**%d**　（%s）", emoji, p.s(i.Name), i.Quantity, i.Rarity))
		if q, ok := r.Seeds[p.s(i.Name)]; ok { // Seeds 依掉落順序（Python dict 的順序）
			seeds = append(seeds, fmt.Sprintf("%s ×%d", p.s(i.Name), q))
		}
	}
	if len(items) == 0 {
		items = []string{p.s("這次什麼都沒找到…")}
	}
	seedText := p.s("沒有")
	if len(seeds) > 0 {
		seedText = "🎉 " + strings.Join(seeds, p.s("、"))
	}
	coins := p.s("沒有")
	if r.FakeCoins != 0 {
		coins = p.f("🎉 %d 個", r.FakeCoins)
	}
	events := p.s("沒有")
	if len(r.Events) > 0 {
		events = strings.Join(r.Events, p.s("、"))
	}
	summary := p.f("🌰 稀有種子：%s\n🪙 假幣：%s\n🎁 特殊事件：%s", seedText, coins, events)
	if r.Advanced {
		summary += p.s("\n🌟 高級探索")
	}
	if r.Fragment != "" {
		summary += "\n" + r.Fragment
	}
	if r.GuardianNote != "" {
		summary += "\n" + r.GuardianNote
	}
	tail := p.s("🧭 獎勵已放進背包，現在可以再出發探險了！")
	if r.Instant {
		tail = p.f("🏛️ 遺跡裡多找到 %d 份", r.ExtraRolls)
		if r.BonusRolls != 0 {
			tail += p.f("，守護者已被打倒再多 %d 份", r.BonusRolls)
		}
		if r.StewRolls != 0 {
			tail += p.f("（🥘 山珍鍋：多抽 %d 份）", r.StewRolls)
		}
		tail += p.f("！獎勵已放進背包，%s可再探索遺跡（一般探險不受影響）。", ts(r.NextAt))
	}
	e := &ui.Embed{Title: p.f("%s ✦ %s探索結果 ✦", r.Emoji, p.s(r.AreaName)), Color: Gold, Description: sections(
		Section{Title: p.s("🎒 獲得物品"), Lines: items}, summary, tail)}
	p.nav(p.s("回山洞"), "cave", btn{emoji: "⛰️", row: 0})
	p.navBack(0)
	p.attachImage(e, d.image)
	return e, nil
}

func (p *Panel) loadCaveLog(ctx context.Context) (any, error) {
	return p.svc().ExplorationLogs(ctx, p.playerID, 10)
}

func (p *Panel) buildCaveLog(_ context.Context, data any) (*ui.Embed, error) {
	logs := data.([]services.ExplorationLogView)
	var lines []string
	for _, x := range logs {
		adv := ""
		if x.Advanced {
			adv = p.s("　🌟高級")
		}
		rewards := make([]string, len(x.Rewards))
		for i, r := range x.Rewards {
			rewards[i] = fmt.Sprintf("%s ×%d", p.s(r.Name), r.Quantity)
		}
		got := strings.Join(rewards, p.s("、"))
		if got == "" {
			got = p.s("一無所獲")
		}
		line := p.f("%s **%s**　%s%s\n　🎒 %s", x.Emoji, p.s(x.AreaName), tsv(x.ExploredAt), adv, got)
		if len(x.Events) > 0 {
			line += p.s("\n　🎁 ") + strings.Join(x.Events, p.s("、"))
		}
		lines = append(lines, line)
	}
	empty := ""
	if len(lines) == 0 {
		empty = p.s("還沒有探索紀錄。")
	}
	e := &ui.Embed{Title: p.s("📖 ✦ 探索紀錄 ✦"), Color: Blue, Description: sections(Section{Title: p.s("最近 10 次探索"), Lines: lines, Sep: "\n\n"}, empty)}
	p.nav(p.s("回山洞"), "cave", btn{emoji: "⛰️", row: 0})
	p.navBack(0)
	return e, nil
}

// ======================================================================
// 機器（素材製作、啟用／停用、自動加工機設定）
// ======================================================================

type machinesData struct {
	status  services.MachinesStatus
	recipes []services.RecipeView
}

func (p *Panel) loadMachines(ctx context.Context) (any, error) {
	svc, pid := p.svc(), p.playerID
	var d machinesData
	var err error
	if d.status, err = svc.MachinesStatus(ctx, pid); err != nil {
		return nil, err
	}
	d.recipes, err = svc.Recipes(ctx, &pid)
	return d, err
}

func (p *Panel) buildMachines(_ context.Context, data any) (*ui.Embed, error) {
	d := data.(machinesData)
	st := d.status
	machines := map[string]services.MachineView{}
	var blocks []string
	for _, m := range st.Machines {
		machines[m.Code] = m
		var state string
		switch {
		case m.Owned:
			state = p.s("⏸️ 已停用")
			if m.Enabled {
				state = p.s("✅ 啟用中")
			}
		case !m.Unlocked:
			state = p.f("🔒 農場 Lv.%d 解鎖", m.UnlockLevel)
		case len(m.Missing) > 0:
			state = p.s("🧺 材料不足")
		default:
			state = p.s("🛠️ 可以製作")
		}
		mats := make([]string, len(m.Materials))
		for i, mat := range m.Materials {
			mark := "❌"
			if mat.Have >= mat.Need {
				mark = "✅"
			}
			mats[i] = fmt.Sprintf("%s%s %d/%d", mark, p.s(mat.Name), mat.Have, mat.Need)
		}
		block := p.f("%s **%s**　%s\n　%s", m.Emoji, p.s(m.Name), state, p.s(m.Description))
		if !m.Owned && m.Unlocked {
			block += p.s("\n　🧱 ") + strings.Join(mats, p.s("、"))
		}
		if m.Code == "auto_processor" && m.Owned {
			name := p.s("不自動開單")
			if code, _ := m.Settings["recipe"].(string); code != "" {
				if r, ok := balance.Recipes[code]; ok {
					name = p.s(r.Name) + p.processorStatus(m, code, d.recipes)
				}
			}
			collect := p.s("📦 自動領取")
			if !processorCollects(m) {
				collect = p.s("📦 不自動領取")
			}
			loss := p.s("📉 賠錢也照做")
			if processorSkipsLoss(m) {
				loss = p.s("📉 賠錢時暫停")
			}
			grade := p.s("⭐ 只用普通品質")
			if processorQuality(m) {
				grade = p.s("⭐ 各品質都做")
			}
			block += p.s("\n　⚙️ 加工項目：") + name + "\n　" + collect + "　" + loss + "　" + grade
		}
		if m.Code == exploration.AutoCellar && m.Owned {
			block += p.s("\n　⚙️ 木屑：") + p.s(cellarSawdustLabel(m))
		}
		blocks = append(blocks, block)
	}
	e := &ui.Embed{Title: p.s("🔧 ✦ 機器 ✦"), Color: Blue, Description: sections(
		p.s("機器在你打開面板時自動執行；素材從「⛰️ 山洞」探險取得。"),
		Section{Lines: blocks, Sep: "\n\n"},
	)}
	// 2026-11-16 選單整理：
	//   - 「製作機器」只列現在做得出來的機器（等級不足、缺素材的原因已寫在上方清單，以前選了才進錯誤畫面）
	//   - 自動加工設定標出目前的設定，「不自動開單」放第一項（不會被 25 項上限截掉）
	//   - 2026-11-29 種子製造機、稀有作物培育器移除（換成自動牧場機、自動菇房機），培育選單與數量按鈕一起拿掉
	var builds []option
	for _, m := range st.Machines {
		if m.Owned || !m.Unlocked || len(m.Missing) > 0 {
			continue
		}
		builds = append(builds, option{p.s(m.Name), m.Code, p.f("Lv.%d｜材料足夠，可以製作", m.UnlockLevel), m.Emoji})
	}
	p.selectMenu(p.s("🛠️ 製作機器（消耗素材）…"), builds, func(ctx context.Context, it ui.Interaction, code string) error {
		p.act(ctx, it, p.call("build_machine", func(ctx context.Context) (services.ActionResult, error) {
			return p.svc().BuildMachine(ctx, p.playerID, code)
		}), actOpts{})
		return nil
	}, 0, "")

	if m := machines[exploration.AutoCellar]; m.Owned { // 2026-11-29 使用者要求：可以設定不使用木屑
		use := !cellarUsesSawdust(m)
		label := p.s("自動菇房機：改成不使用木屑")
		if use {
			label = p.s("自動菇房機：改成自動補木屑")
		}
		p.button(label, func(ctx context.Context, it ui.Interaction) error {
			p.act(ctx, it, p.call("set_cellar_sawdust", func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().SetCellarSawdust(ctx, p.playerID, use)
			}), actOpts{})
			return nil
		}, btn{emoji: "🪵", row: 1, fold: 1})
	}
	if m := machines["auto_processor"]; m.Owned {
		on := !processorCollects(m) // 2026-12-08 使用者要求：自動領取與自動加工分開設定
		label := p.s("自動加工機：改成不自動領取")
		if on {
			label = p.s("自動加工機：改成自動領取")
		}
		p.button(label, func(ctx context.Context, it ui.Interaction) error {
			p.act(ctx, it, p.call("set_processor_collect", func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().SetProcessorCollect(ctx, p.playerID, on)
			}), actOpts{})
			return nil
		}, btn{emoji: "📦", row: 1, fold: 1})
		skip := !processorSkipsLoss(m) // 2026-12-22：成品比原料便宜的那幾天先不做
		lossLabel := p.s("自動加工機：改成賠錢也照做")
		if skip {
			lossLabel = p.s("自動加工機：改成賠錢時暫停")
		}
		p.button(lossLabel, func(ctx context.Context, it ui.Interaction) error {
			p.act(ctx, it, p.call("set_processor_skip_loss", func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().SetProcessorSkipLoss(ctx, p.playerID, skip)
			}), actOpts{})
			return nil
		}, btn{emoji: "📉", row: 1, fold: 1})
		quality := !processorQuality(m) // 2026-12-23：優良以上的作物也拿來加工
		gradeLabel := p.s("自動加工機：改成只用普通品質")
		if quality {
			gradeLabel = p.s("自動加工機：改成各品質都做")
		}
		p.button(gradeLabel, func(ctx context.Context, it ui.Interaction) error {
			p.act(ctx, it, p.call("set_processor_quality", func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().SetProcessorQuality(ctx, p.playerID, quality)
			}), actOpts{})
			return nil
		}, btn{emoji: "⭐", row: 1, fold: 1})
		current, _ := m.Settings["recipe"].(string)
		procs := []option{{p.s("不自動開單"), "none", p.s("不自動開始加工，自動領取另外設定"), "⏸️"}}
		for _, r := range d.recipes {
			procs = append(procs, option{p.s(r.Name), r.Code, p.s(r.BuildingName), "🏭"})
		}
		selected := current
		if selected == "" {
			selected = "none"
		}
		p.selectMenu(p.s("🏭 自動加工機要做什麼…"), procs, func(ctx context.Context, it ui.Interaction, code string) error {
			if code == "none" {
				code = ""
			}
			p.act(ctx, it, p.call("set_processor_recipe", func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().SetProcessorRecipe(ctx, p.playerID, code)
			}), actOpts{})
			return nil
		}, 2, selected)
	}
	for _, m := range st.Machines {
		if !m.Owned {
			continue
		}
		label := p.f("啟用%s", p.s(m.Name))
		if m.Enabled {
			label = p.f("停用%s", p.s(m.Name))
		}
		code, enable := m.Code, !m.Enabled
		p.button(label, func(ctx context.Context, it ui.Interaction) error {
			p.act(ctx, it, p.call("set_machine_enabled", func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().SetMachineEnabled(ctx, p.playerID, code, enable)
			}), actOpts{})
			return nil
		}, btn{emoji: m.Emoji, row: 3, fold: 1})
	}
	p.foldHolder = p.s("⚙️ 機器開關與設定…")
	p.nav(p.s("加工"), "craft", btn{emoji: "🏭", row: 4})
	p.nav(p.s("山洞"), "cave", btn{emoji: "⛰️", row: 4})
	p.navBack(4)
	return e, nil
}

// ======================================================================
// 操作紀錄
// ======================================================================

func (p *Panel) loadLog(ctx context.Context) (any, error) {
	return p.svc().GetRecentTransactions(ctx, p.playerID, logMaxRecords)
}

// 操作紀錄與培育紀錄：一次讀最近的 logMaxRecords 筆，每頁 logPerPage 筆（2026-11-14 從只顯示 15 筆改成分頁）。
const (
	logMaxRecords = 100
	logPerPage    = 10
)

// signedComma Python f"{n:+,}"。
func signedComma(n int) string {
	if n >= 0 {
		return "+" + numfmt.Comma(n)
	}
	return numfmt.Comma(n)
}

func (p *Panel) buildLog(_ context.Context, data any) (*ui.Embed, error) {
	all := data.([]services.TransactionInfo)
	txs, page, pages := pageSlice(all, p.logPage, logPerPage)
	p.logPage = page
	var lines []string
	for _, t := range txs {
		delta := ""
		if t.GoldDelta != 0 {
			delta = "`" + signedComma(t.GoldDelta) + "`"
		}
		label, ok := rules.EventTypeLabels[rules.EventType(t.EventType)]
		if !ok {
			label = t.EventType
		}
		lines = append(lines, p.f("🕒 %s　**%s** %s\n　%s", tsv(t.CreatedAt), label, delta, cut(p.s(t.Description), 120)))
	}
	p.nav(p.s("排行榜"), "board", btn{emoji: "🏆", row: 0})
	p.navBack(0)
	p.pageButtons("", &p.logPage, pages, 0, "log")
	e := &ui.Embed{Title: p.s("🧾 ✦ 最近的操作紀錄 ✦"), Color: Grey, Description: p.s("目前沒有紀錄。")}
	if len(lines) > 0 {
		e.Description = sections(Section{Lines: lines, Sep: "\n\n"})
		e.Footer = p.f("第 %d/%d 頁，共 %d 筆（可翻閱最近 %d 筆）", page+1, pages, len(all), logMaxRecords)
	}
	return e, nil
}

// areaStatusShort 選單說明用的區域狀態：選單說明不會轉換 Discord 時間戳，所以不含時間戳。
func areaStatusShort(a services.AreaView, trip *services.TripView) string {
	switch {
	case !a.Unlocked:
		return strings.TrimPrefix(areaStatus(a, trip), "🔒 ")
	case a.NeedsRuins && !a.Ready:
		return "冷卻中，之後可再探索"
	case a.Exploring && trip != nil && trip.Finished:
		return "已經回來了，等你領取獎勵"
	case a.Exploring:
		return "探險中"
	default:
		return strings.TrimPrefix(areaStatus(a, trip), "✅ ")
	}
}

// cellarUsesSawdust 自動菇房機是否自動投入木屑（設定 services.CellarSawdustOff，預設會）。
func cellarUsesSawdust(m services.MachineView) bool {
	off, _ := m.Settings[services.CellarSawdustOff].(bool)
	return !off
}

// processorCollects 自動加工機是否自動領取完成的加工品（預設會）。
func processorCollects(m services.MachineView) bool {
	off, _ := m.Settings[services.ProcessorCollectOff].(bool)
	return !off
}

// processorSkipsLoss 自動加工機是否在「做了會賠」時暫停（預設不會）。
func processorSkipsLoss(m services.MachineView) bool {
	on, _ := m.Settings[services.ProcessorSkipLoss].(bool)
	return on
}

// processorQuality 自動加工機是否也加工優良以上的作物（預設不會）。
func processorQuality(m services.MachineView) bool {
	on, _ := m.Settings[services.ProcessorQuality].(bool)
	return on
}

// processorStatus 自動加工機目前沒有開單的原因（機器在讀取頁面前已經執行過，做得出來卻沒開單就是設施正在忙）。
func (p *Panel) processorStatus(m services.MachineView, code string, recipes []services.RecipeView) string {
	for _, r := range recipes {
		if r.Code != code || !m.Enabled {
			continue
		}
		switch {
		case !r.Built:
			return p.f("（⚠️ 還沒建造%s）", p.s(r.BuildingName))
		case r.CanMake != nil && *r.CanMake < 1:
			need := make([]string, len(r.InputOrder))
			for i, n := range r.InputOrder {
				need[i] = fmt.Sprintf("%s ×%d", p.s(n), r.Inputs[n])
			}
			if processorQuality(m) {
				return p.f("（⚠️ 原料不夠 1 份：%s，要同一種品質）", strings.Join(need, p.s("、")))
			}
			return p.f("（⚠️ 原料不夠 1 份：%s，作物只用普通品質）", strings.Join(need, p.s("、")))
		case processorSkipsLoss(m) && recipeLoses(r):
			return p.f("（📉 現在做會賠，先暫停；%s換價）", ts(&r.PriceUntil))
		}
		return p.f("（%s有空時自動開單）", p.s(r.BuildingName))
	}
	return ""
}

func cellarSawdustLabel(m services.MachineView) string {
	if cellarUsesSawdust(m) {
		return "收成後自動補滿"
	}
	return "不使用（只收成）"
}
