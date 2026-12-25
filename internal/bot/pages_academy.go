package bot

// 農業學院（Go 版新增，2026-12-11；規則見 game/academy，服務見 services/academy.go）。
// 一頁顯示各路線的摘要與選取路線的技能樹；進行中的研究、大師技能放在最下面，貼近按鈕。

import (
	"context"
	"strings"
	"time"

	"farmgm/internal/bot/ui"
	"farmgm/internal/game/academy"
	"farmgm/internal/game/hourglass"
	"farmgm/internal/services"
)

func (p *Panel) loadAcademy(ctx context.Context) (any, error) {
	return p.svc().Academy(ctx, p.playerID)
}

func (p *Panel) academyBranchName(code string) string {
	b := academy.Branches[code]
	return b.Emoji + " " + p.s(b.Name)
}

// academyNeeds 素材清單與持有數量，例如「🪵 木材 5（有 12）」。
func (p *Panel) academyNeeds(list []academy.Material, have map[string]int) string {
	parts := make([]string, len(list))
	for i, m := range list {
		mark := "✅"
		if have[m.Code] < m.Qty {
			mark = "❌"
		}
		parts[i] = p.f("%s %s %d（有 %d）", mark, p.s(services.ItemName(m.Code, nil)), m.Qty, have[m.Code])
	}
	return strings.Join(parts, p.s("、"))
}

func (p *Panel) buildAcademy(_ context.Context, data any) (*ui.Embed, error) {
	v := data.(services.AcademyView)
	c := academy.Current()
	e := &ui.Embed{Title: p.s("🎓 ✦ 農業學院 ✦"), Color: Teal}
	intro := p.f("花金幣研究，每級都是永久加成；每 %d 級多一個特效（要交山洞素材）。一次研究一項。", academy.NodeStep)
	if v.Level < v.MinLevel {
		e.Description = intro + "\n\n" + p.f("🔒 農場 Lv.%d 以上才開放（目前 Lv.%d）。", v.MinLevel, v.Level)
		p.nav(p.s("增益總表"), "buffs", btn{emoji: "📊", row: 0}) // 天氣、活動、寵物的加成不用等學院開放
		p.navBack(0)
		return e, nil
	}
	if !academy.ValidBranch(p.academyBranch) {
		p.academyBranch = academy.BranchOrder[0]
		if v.Job != nil { // 第一次打開：先看正在研究的路線
			p.academyBranch = v.Job.Branch
		}
	}
	sel := p.academyBranch

	// 2026-12-22 精簡：五條路線的等級合成一行，加成只寫選取的那一條
	var summary []string
	var opts []option
	for _, b := range academy.BranchOrder {
		lv := v.Levels.Of(b)
		summary = append(summary, p.f("%s **%d**", p.academyBranchName(b), lv))
		opts = append(opts, option{p.s(academy.Branches[b].Name), b, p.f("Lv.%d／%d", lv, academy.MaxLevel), academy.Branches[b].Emoji})
	}

	level := v.Levels.Of(sel)
	effect := p.s("還沒開始研究")
	if level > 0 {
		format, args := c.LevelText(sel, level)
		effect = p.f(format, args...)
	}
	tree := []string{p.s("目前：") + effect}
	for _, n := range c.Nodes(sel) {
		mark := "🔒"
		if level >= n.Level {
			mark = "✅"
		}
		tree = append(tree, p.f("%s Lv.%d %s", mark, n.Level, services.NodeText(p.lang, n)))
	}
	doctor := p.f("👑 前四條路線都 Lv.%d：稱號「%s」，機率特效 ×%d", academy.MaxLevel, academy.DoctorTitle, c.DoctorMult)
	if sel == academy.Breed { // 植物育種家不算在農學博士內，也不加倍（2026-12-18）
		doctor = p.s("🧬 效果都用在種子實驗室（要先建造），不受農學博士加倍。")
	}

	var next []string
	canStart := v.Enabled && v.Job == nil && level < academy.MaxLevel
	price := 0
	if level >= academy.MaxLevel {
		next = append(next, p.s("✅ 這條路線已經滿級。"))
	} else {
		price = c.Price(level + 1)
		format, args := c.LevelText(sel, level+1)
		next = append(next, p.f("升到 Lv.%d：%s", level+1, p.f(format, args...)))
		mark := "✅"
		if v.Gold < price {
			mark, canStart = "❌", false
		}
		next = append(next, p.f("%s 💰 %s 金　🕒 %s", mark, money(price), p.dur(true, int(c.Duration(level+1).Seconds()))))
		if sel == academy.Breed && !v.LabBuilt {
			next = append(next, p.s("🔒 要先建造🧪 種子實驗室，才能研究植物育種家。"))
			canStart = false
		}
		if needs := c.Needs(sel, level+1); len(needs) > 0 {
			next = append(next, p.s("🪨 素材：")+p.academyNeeds(needs, v.Have))
			for _, m := range needs {
				canStart = canStart && v.Have[m.Code] >= m.Qty
			}
		} else if at, list := c.NextNeeds(sel, level+1); len(list) > 0 {
			next = append(next, p.f("🪨 這一級不用素材。Lv.%d 需要：%s", at, p.academyNeeds(list, v.Have)))
		}
	}

	var now []string // 進行中的研究與限時的大師技能：放最下面，貼近按鈕
	if v.Perks.Feast {
		switch {
		case v.Now.Before(v.FeastReady):
			now = append(now, p.f("🎆 豐收祭：%s可以再發動", ts(&v.FeastReady)))
		case v.FeastPlots == 0:
			now = append(now, p.s("🎆 豐收祭：可以發動，等作物成熟再用"))
		default:
			now = append(now, p.f("🎆 豐收祭：可以發動，現在有 %d 格成熟", v.FeastPlots))
		}
		switch { // 自動收割機會先把作物收走，豐收祭就沒有東西可以收（2026-12-22）
		case !v.AutoHarvest || v.Now.Before(v.FeastReady):
		case v.FeastHold:
			now = append(now, p.s("🚜 自動收割機先不收，作物留給豐收祭"))
		default:
			now = append(now, p.s("⚠️ 自動收割機會先把作物收走，先按「留給豐收祭」"))
		}
	}
	if v.Perks.Tide {
		switch {
		case !v.TideEnd.IsZero():
			now = append(now, p.f("🌊 **大漁汛進行中**，%s結束", ts(&v.TideEnd)))
		case v.Now.Before(v.TideReady):
			now = append(now, p.f("🌊 大漁汛：%s可以再發動", ts(&v.TideReady)))
		default:
			now = append(now, p.f("🌊 大漁汛：可以發動（%d 分鐘）", c.TideMinutes))
		}
	}
	switch {
	case v.Job != nil && v.Job.Ready:
		now = append(now, p.f("✅ **%s Lv.%d 研究完成**，按「領取研究」後生效", p.academyBranchName(v.Job.Branch), v.Job.Target))
	case v.Job != nil:
		now = append(now, p.f("🔬 正在研究 **%s Lv.%d**，%s完成", p.academyBranchName(v.Job.Branch), v.Job.Target, ts(&v.Job.ReadyAt)))
	case !v.Enabled:
		now = append(now, p.s("⏸️ 農業學院目前暫停招生，已經學會的效果不受影響。"))
	default:
		now = append(now, p.s("💤 研究位是空的，可以開始研究"))
	}

	e.Description = runes(sections(
		intro,
		Section{Title: p.s("研究路線（等級）"), Lines: []string{strings.Join(summary, "　")}},
		Section{Title: p.f("%s Lv.%d", p.academyBranchName(sel), level), Lines: append(tree, doctor)},
		Section{Title: p.f("下一級（%s）", p.academyBranchName(sel)), Lines: next},
		Section{Title: p.s("📌 目前"), Lines: now},
	), 4000)
	e.Footer = p.f("💳 金幣 %s", money(v.Gold))

	// 第 0 列：選路線
	p.selectMenu(p.s("🎓 選擇研究路線…"), opts, func(ctx context.Context, it ui.Interaction, val string) error {
		p.academyBranch, p.confirm = val, ""
		p.refresh(ctx, it, "", nil, p.s("重繪"), time.Time{})
		return nil
	}, 0, sel)
	// 第 1 列：開始／領取研究、沙漏
	switch {
	case v.Job != nil && v.Job.Ready:
		p.button(p.s("領取研究"), func(ctx context.Context, it ui.Interaction) error {
			p.act(ctx, it, p.call("claim_research", func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().ClaimResearch(ctx, p.playerID)
			}), actOpts{noProgress: true})
			return nil
		}, btn{emoji: "🎓", row: 1, style: ui.Success})
	case v.Job != nil:
		left := v.Job.ReadyAt.Sub(v.Now)
		if v.Glasses > 0 && hourglass.Usable(left) {
			p.button(p.f("使用加速沙漏（剩餘時間 -%d%%，有 %d 個）", hourglass.Current().CutPct, v.Glasses), func(ctx context.Context, it ui.Interaction) error {
				p.act(ctx, it, p.call("use_hourglass", func(ctx context.Context) (services.ActionResult, error) {
					return p.svc().UseHourglass(ctx, p.playerID, "academy")
				}), actOpts{noProgress: true})
				return nil
			}, btn{emoji: "⏳", row: 1})
		}
	case level < academy.MaxLevel:
		target := level + 1
		p.button(p.f("研究%s Lv.%d（%s 金）", p.s(academy.Branches[sel].Name), target, money(price)), func(ctx context.Context, it ui.Interaction) error {
			p.act(ctx, it, p.call("start_research", func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().StartResearch(ctx, p.playerID, sel, target)
			}), actOpts{noProgress: true})
			return nil
		}, btn{emoji: "🔬", row: 1, disabled: !canStart, style: ui.Success})
	}
	// 第 2 列：大師技能（豐收祭每 7 天只有一次，按兩次確認）
	if v.Perks.Feast && !v.Now.Before(v.FeastReady) && v.FeastPlots > 0 {
		confirming := p.confirm == "academy_feast"
		label := p.s("發動豐收祭")
		if confirming {
			label = p.f("確認發動（%d 格，數量 ×%d）", v.FeastPlots, c.FeastMult)
			warn := p.f("現在有 **%d** 格成熟，預估收成 **%s** 個，倉庫剩餘空間 **%s**。\n發動後 %d 天才能再用；放不下全部收成時不會發動。",
				v.FeastPlots, money(v.FeastTotal), money(v.FeastSpace), c.FeastDays)
			e.AddField(p.s("🎆 確認豐收祭"), warn, false)
		}
		p.button(label, func(ctx context.Context, it ui.Interaction) error {
			if !confirming {
				p.confirm = "academy_feast"
				p.refresh(ctx, it, "", nil, p.s("重繪"), time.Time{})
				return nil
			}
			p.act(ctx, it, p.call("harvest_feast", func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().HarvestFeast(ctx, p.playerID)
			}), actOpts{})
			return nil
		}, btn{emoji: "🎆", row: 2, style: ui.Danger})
	}
	if v.Perks.Feast && (v.AutoHarvest || v.FeastHold) {
		on := !v.FeastHold
		label := p.s("恢復自動收割")
		if on {
			label = p.s("留給豐收祭")
		}
		p.button(label, func(ctx context.Context, it ui.Interaction) error {
			p.act(ctx, it, p.call("set_feast_hold", func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().SetFeastHold(ctx, p.playerID, on)
			}), actOpts{noProgress: true})
			return nil
		}, btn{emoji: "🚜", row: 2})
	}
	if v.Perks.Tide && v.TideEnd.IsZero() && !v.Now.Before(v.TideReady) {
		confirming := p.confirm == "academy_tide"
		label := p.s("發動大漁汛")
		if confirming {
			label = p.f("確認發動（%d 分鐘）", c.TideMinutes)
			e.AddField(p.s("🌊 確認大漁汛"), p.f("%d 分鐘內手動釣魚不會出現普通魚。這段期間釣到的魚**不算**週末釣魚大賽的成績。", c.TideMinutes), false)
		}
		p.button(label, func(ctx context.Context, it ui.Interaction) error {
			if !confirming {
				p.confirm = "academy_tide"
				p.refresh(ctx, it, "", nil, p.s("重繪"), time.Time{})
				return nil
			}
			p.act(ctx, it, p.call("start_tide", func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().StartTide(ctx, p.playerID)
			}), actOpts{noProgress: true})
			return nil
		}, btn{emoji: "🌊", row: 2, style: ui.Primary})
	}
	if !v.TideEnd.IsZero() {
		p.nav(p.s("去釣魚"), "fishing", btn{emoji: "🎣", row: 2, style: ui.Primary})
	}
	p.nav(p.s("增益總表"), "buffs", btn{emoji: "📊", row: 3, style: ui.Primary})
	p.nav(p.s("山洞"), "cave", btn{emoji: "⛰️", row: 3})
	p.navBack(3)
	return e, nil
}

// academyHint 待辦區：研究完成時的提示與按鈕。
func academyHint(t func(key string, args ...any) string, td services.TodoSummary) (string, bool) {
	switch {
	case td.AcademyReady:
		return t("academy_ready"), true
	case td.AcademyNextAt != nil:
		return t("academy_next", "time", ts(td.AcademyNextAt)), false
	}
	return "", false
}

// caravanHint 待辦區：商隊回來時的提示與按鈕。
func caravanHint(t func(key string, args ...any) string, td services.TodoSummary) (string, bool) {
	switch {
	case td.CaravanReady > 0:
		return t("caravan_back", "n", td.CaravanReady), true
	case td.CaravanReturnAt != nil:
		return t("caravan_out", "time", ts(td.CaravanReturnAt)), false
	}
	return "", false
}
