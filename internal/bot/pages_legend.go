package bot

// 海岸以上的釣法選擇（Go 版新增，2026-12-28 使用者要求，設計見「傳說海域_流程圖.md」；2026-12-30 起海岸、外海也用釣法按鈕拋竿）。
//
//   - 拋竿前（aim）：🌊 海岸、外海、🌀 深海看魚群動向；🌠 傳說海域看魚影的大小，選一種釣法。「開始釣魚／再釣一次」換成 3 顆按鈕，按了就用那種釣法拋竿。
//   - 拉扯時的 ✨ 絕招、🌀 換層（buildFight 呼叫）。

import (
	"context"
	"fmt"
	"strings"
	"time"

	"farmgm/i18n"
	"farmgm/internal/bot/ui"
	"farmgm/internal/game/boat"
	"farmgm/internal/game/fishing"
	"farmgm/internal/services"
)

// aimLines 拋竿前要看的提示（放在最下面，貼近釣法按鈕）。
func (p *Panel) aimLines(a *services.AimView) string {
	if a.School != "" {
		return p.f("🧭 魚群動向：**%s**（%s換地方）｜跟對釣法 %s", p.s(a.School), tsv(a.SchoolUntil, "R"), matchText(a.RareBP, a.EpicBP))
	}
	var lines []string
	if a.Combo > 0 {
		lines = append(lines, p.f("🔮 共鳴 %s", strings.Repeat("●", a.Resonance)+strings.Repeat("○", max(0, a.Combo-a.Resonance))))
	}
	for _, c := range a.Choices {
		if c.Bet.Win > 0 { // 🌌 星光：只寫氣氛和魚價的範圍，機率寫在說明頁
			lines = append(lines, p.starLine(c.Method, c.Bet))
		}
	}
	if a.Size != "" {
		lines = append(lines, p.f("👁️ 魚影 %s **%s**（%s）", fishing.RarityEmoji[a.Rarity], p.s(a.Size), p.s(fishing.RarityNames[a.Rarity])))
	}
	return strings.Join(lines, "\n")
}

// matchText 跟對魚群的稀有度加成，例如「🔵 +5% 🟣 +3%」。
func matchText(rareBP, epicBP int) string {
	return fmt.Sprintf("%s +%s%% %s +%s%%", fishing.RarityEmoji["rare"], bpPct(rareBP), fishing.RarityEmoji["epic"], bpPct(epicBP))
}

// starLine 拋竿前的說明，例如「⚓ 沉入星溝：星光忽明忽暗（魚價 ×0.5～×1.6）」。
func (p *Panel) starLine(method string, b boat.Bet) string {
	name, hint := p.s(fishing.BetNames[method]), p.s(fishing.StarHints[method])
	if b.Sure() {
		return p.f("%s：%s（魚價不變）", name, hint)
	}
	return p.f("%s：%s（魚價 ×%s～×%s）", name, hint, boat.BPText(b.Lose), boat.BPText(b.Win))
}

// betLine 一種釣法的星光：亮起來的機率與魚價。
func (p *Panel) betLine(method string, b boat.Bet) string {
	name := p.s(fishing.BetNames[method])
	if b.Sure() {
		return p.f("%s：魚價不變", name)
	}
	return p.f("%s：**%d%%** 機率亮起來 **×%s**，暗下去 ×%s", name, b.Pct, boat.BPText(b.Win), boat.BPText(b.Lose))
}

// betLines 三種釣法的星光（說明頁）。
func (p *Panel) betLines() string {
	var out []string
	for _, m := range fishing.Methods {
		out = append(out, "　"+p.betLine(m, boat.BetOf(m)))
	}
	return strings.Join(out, "\n")
}

// aimButtons 3 顆釣法按鈕：按哪一顆就用哪種釣法拋竿（魚餌由後端自動換好）。v 是結算畫面：有特殊事件還沒選時先提醒。
func (p *Panel) aimButtons(a *services.AimView, v services.FishingView, row int, disabled bool) {
	for _, c := range a.Choices {
		emoji, name, _ := strings.Cut(p.s(c.Label), " ")
		p.button(name, p.castGuard(v, func(ctx context.Context, it ui.Interaction) error {
			p.fishCall(ctx, it, "start_fishing", func(ctx context.Context) (services.FishingView, error) {
				return p.svc().StartFishingAt(ctx, p.playerID, a.Spot, c.Method)
			})
			return nil
		}), btn{emoji: emoji, style: p.castStyle(v), row: row, disabled: disabled})
	}
}

// aimIdle 結算畫面放著多久就不再自動更新：Discord 的互動只能編輯 15 分鐘；而且每次更新都算一次使用，海岸沒有結束時間，
// 會讓沒人看的面板一直留著。
const aimIdle = 12 * time.Minute

// aimDue 魚群換地方時自動更新畫面。
func (p *Panel) aimDue(a *services.AimView, ended *time.Time) {
	if a == nil || a.School == "" || ended != nil && a.SchoolUntil.Sub(*ended) > aimIdle {
		return
	}
	p.fishDue = &fishDue{a.SchoolUntil, timerSlack}
}

// reloadAim 結算畫面自動更新：只換魚群動向和道具狀態。
func (p *Panel) reloadAim(ctx context.Context) {
	if p.fishEnded == nil {
		return
	}
	next, err := Call(i18n.WithLang(ctx, p.lang), p.cmds.Runner, "fishing_next", func(ctx context.Context) (services.NextCast, error) {
		return p.svc().FishingNext(ctx, p.playerID)
	})
	if err == nil {
		p.setNext(*p.fishEnded, next)
	}
}

// buildAim 剛出發、還沒拋竿：說明怎麼選釣法。
func (p *Panel) buildAim(v services.FishingView) *ui.Embed {
	e := &ui.Embed{Title: p.s(fishing.SpotLabel(v.Spot)), Color: Sea}
	hint := p.s("👇 選跟得上魚群的釣法，按了就拋竿。跟對：稀有、史詩比較多，上鉤比較快，拉扯時多 1 次絕招")
	if v.Spot == fishing.SpotLegend {
		hint = p.s("👇 選一種釣法拋竿，沒有對錯。這裡的魚鱗會映出星光，釣上來才知道有多亮")
	}
	parts := []string{}
	if v.Trip != "" {
		parts = append(parts, v.Trip)
	}
	if v.Aim != nil {
		parts = append(parts, p.aimLines(v.Aim))
		p.aimButtons(v.Aim, v, 0, false)
		p.aimDue(v.Aim, nil)
	}
	e.Description = p.crewBlock(v.Crew) + strings.Join(append(parts, hint), "\n")
	p.holdNav(v, 1)
	p.nav(p.s("回釣魚中心"), "fishing", btn{emoji: "🎣", row: 1})
	p.legendHelp(v.Spot, 1)
	return e
}

// holdNav 釣魚結果、拋竿前的畫面：組隊時看魚艙，單人看魚簍；旁邊是商店。
func (p *Panel) holdNav(v services.FishingView, row int) {
	if v.Crew != nil {
		p.nav(p.s("魚艙"), "party_hold", btn{emoji: "📦", row: row})
	} else {
		p.nav(p.s("我的魚簍"), "fish_basket", btn{emoji: "🎒", row: row})
	}
	p.merchantNav(v.Spot != fishing.SpotCreek, btn{row: row})
}

// legendHelp 說明按鈕：深海、傳說海域直接打開「選釣法」的主題，海岸、外海打開「釣法」。
func (p *Panel) legendHelp(spot, row int) {
	p.button(p.s("說明"), func(ctx context.Context, it ui.Interaction) error {
		if spot == fishing.SpotAbyss || spot == fishing.SpotLegend {
			p.fishHelpTopic = legendTopic
		} else if boat.AimAt(spot) {
			p.fishHelpTopic = methodTopic
		}
		p.goTo(ctx, it, "fish_help", "")
		return nil
	}, btn{emoji: "❓", row: row})
}

// fightButton 拉扯的操作按鈕。
func (p *Panel) fightButton(v services.FishingView, action, label string, o btn) {
	id, turn := v.ID, v.Turn
	p.button(label, func(ctx context.Context, it ui.Interaction) error {
		p.fishCall(ctx, it, "fishing_action", func(ctx context.Context) (services.FishingView, error) {
			return p.svc().FishingAction(ctx, p.playerID, id, action, turn)
		})
		return nil
	}, o)
}

// shiftPrompt 🌀 換層的說明：魚游到哪裡，三種跟法各有什麼好處。
func (p *Panel) shiftPrompt(scene string) string {
	out := []string{p.f("🌀 **%s**", p.s(scene)), p.s("👇 選一個跟上去，都算拉到 1 下：")}
	for _, a := range fishing.ShiftActions {
		out = append(out, p.f("%s %s：%s", fishing.ShiftEmoji[a], p.s(fishing.ShiftNames[a]), p.s(fishing.ShiftHints[a])))
	}
	return strings.Join(out, "\n")
}

// shiftHints 三種跟法的好處寫成一行（說明頁）。
func (p *Panel) shiftHints() string {
	var out []string
	for _, a := range fishing.ShiftActions {
		out = append(out, p.f("%s %s＝%s", fishing.ShiftEmoji[a], p.s(fishing.ShiftNames[a]), p.s(fishing.ShiftHints[a])))
	}
	return strings.Join(out, p.s("；"))
}

// shiftButtons 🌀 換層：第一排換成提竿、沉竿、抽竿。
func (p *Panel) shiftButtons(v services.FishingView, row int) {
	for _, action := range fishing.ShiftActions {
		p.fightButton(v, action, p.s(fishing.ShiftNames[action]), btn{emoji: fishing.ShiftEmoji[action], row: row, style: ui.Primary})
	}
}

// skillButton ✨ 絕招（傳說海域）；現在不能用時停用。
func (p *Panel) skillButton(v services.FishingView, row int) {
	if v.SkillsLeft <= 0 {
		return
	}
	p.fightButton(v, fishing.ActionSkill, p.f("%s ×%d", p.s(fishing.SkillNames[v.Method]), v.SkillsLeft),
		btn{emoji: "✨", row: row, style: ui.Success, disabled: !v.SkillReady})
}
