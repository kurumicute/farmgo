package bot

// 🌠 傳說海域與深海的釣法選擇（Go 版新增，2026-12-28 使用者要求，設計見「傳說海域_流程圖.md」）。
//
//   - 拋竿前（aim）：🌀 深海看魚群動向、🌠 傳說海域看魚影，「開始釣魚／再釣一次」換成 3 顆釣法按鈕，按了就用那種釣法拋竿。
//   - 引魚（tease）：選對釣法、拉竿之後，看魚影的反應選動作。
//   - 拉扯時的換層按鈕與 ✨ 絕招（buildFight 呼叫）。
// 答案都在後端，畫面只有描述。

import (
	"context"
	"strings"

	"farmgm/internal/bot/ui"
	"farmgm/internal/game/fishing"
	"farmgm/internal/services"
)

// aimLines 拋竿前要看的提示（放在最下面，貼近釣法按鈕）。
func (p *Panel) aimLines(a *services.AimView) string {
	if a.School != "" {
		return p.f("🧭 魚群動向：**%s**（%s換地方）", p.s(a.School), tsv(a.SchoolUntil, "R"))
	}
	var lines []string
	if a.Combo > 0 {
		lines = append(lines, p.f("🔮 共鳴 %s", strings.Repeat("●", a.Resonance)+strings.Repeat("○", max(0, a.Combo-a.Resonance))))
	}
	if a.Clue != "" {
		lines = append(lines, p.f("👁️ 魚影 %s **%s**：%s", fishing.RarityEmoji[a.Rarity], p.s(a.Size), p.s(a.Clue)))
	}
	return strings.Join(lines, "\n")
}

// aimButtons 3 顆釣法按鈕：按哪一顆就用哪種釣法拋竿（魚餌由後端自動換好）。
func (p *Panel) aimButtons(a *services.AimView, row int, disabled bool) {
	for _, c := range a.Choices {
		emoji, name, _ := strings.Cut(p.s(c.Label), " ")
		p.button(name, func(ctx context.Context, it ui.Interaction) error {
			p.fishCall(ctx, it, "start_fishing", func(ctx context.Context) (services.FishingView, error) {
				return p.svc().StartFishingWith(ctx, p.playerID, c.Method)
			})
			return nil
		}, btn{emoji: emoji, style: ui.Success, row: row, disabled: disabled})
	}
}

// aimDue 深海的魚群換地方時自動更新畫面。
func (p *Panel) aimDue(a *services.AimView) {
	if a != nil && a.School != "" {
		p.fishDue = &fishDue{a.SchoolUntil, timerSlack}
	}
}

// reloadAim 結算畫面自動更新：只換魚群動向，釣到的魚和這一竿的說明照樣留著（loadFishGame 重讀的話，碎片、委託等說明會不見）。
func (p *Panel) reloadAim(ctx context.Context) {
	if p.fishEnded == nil {
		return
	}
	v := *p.fishEnded
	aim, err := Call(ctx, p.cmds.Runner, "fishing_aim", func(ctx context.Context) (*services.AimView, error) {
		return p.svc().FishingAim(ctx, p.playerID)
	})
	if err != nil {
		return
	}
	v.Aim = aim
	p.fishCache = &v
}

// buildAim 剛出發、還沒拋竿：說明怎麼選釣法。
func (p *Panel) buildAim(v services.FishingView) *ui.Embed {
	e := &ui.Embed{Title: p.s(fishing.SpotLabel(v.Spot)), Color: Sea}
	hint := p.s("👇 選跟得上魚群的釣法，按了就拋竿。跟對：稀有、史詩比較多，上鉤比較快")
	if v.Spot == fishing.SpotLegend {
		hint = p.s("👇 看線索選釣法，按了就拋竿：🎈 海面、⚓ 海底、🎣 正在追獵物。選錯只會釣到普通魚")
	}
	parts := []string{}
	if v.Trip != "" {
		parts = append(parts, v.Trip)
	}
	if v.Aim != nil {
		parts = append(parts, p.aimLines(v.Aim))
		p.aimButtons(v.Aim, 0, false)
		p.aimDue(v.Aim)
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

// legendHelp 說明按鈕：深海、傳說海域直接打開「選釣法」的主題。
func (p *Panel) legendHelp(spot, row int) {
	p.button(p.s("說明"), func(ctx context.Context, it ui.Interaction) error {
		if spot == fishing.SpotAbyss || spot == fishing.SpotLegend {
			p.fishHelpTopic = legendTopic
		}
		p.goTo(ctx, it, "fish_help", "")
		return nil
	}, btn{emoji: "❓", row: row})
}

// buildTease 🪝 引魚：看魚影的反應選動作，三種釣法的動作名稱不同。
func (p *Panel) buildTease(v services.FishingView) *ui.Embed {
	last := ""
	if v.LastText != nil && *v.LastText != "" {
		last = p.s(*v.LastText) + "\n"
	}
	e := &ui.Embed{Title: p.s("🪝 把魚引過來！"), Color: rarityColor[v.Rarity], Description: p.crewBlock(v.Crew) + p.f(
		"🐟 **%s**級的魚\n%s引魚 **%d / %d**　%s\n%s\n💬 **%s**", rarityTag(v.Rarity), last, v.TeaseDone+1, v.Tease,
		strings.Repeat("❤️", v.TeaseGood)+strings.Repeat("🤍", max(0, v.Tease-v.TeaseGood)), Line, p.s(v.TeaseText))}
	for _, action := range fishing.TeaseActions {
		p.fightButton(v, action, p.s(fishing.TeaseNames[v.Method][action]), btn{emoji: fishing.TeaseEmoji[v.Method][action], row: 0, style: ui.Primary})
	}
	p.giveUpButton(v, 1)
	p.legendHelp(v.Spot, 1)
	return e
}

// fightButton 拉扯、引魚的操作按鈕。
func (p *Panel) fightButton(v services.FishingView, action, label string, o btn) {
	id, turn := v.ID, v.Turn
	p.button(label, func(ctx context.Context, it ui.Interaction) error {
		p.fishCall(ctx, it, "fishing_action", func(ctx context.Context) (services.FishingView, error) {
			return p.svc().FishingAction(ctx, p.playerID, id, action, turn)
		})
		return nil
	}, o)
}

// shiftButtons 🌀 換層：第一排換成提竿、沉竿、抽竿。
func (p *Panel) shiftButtons(v services.FishingView, row int) {
	for _, action := range fishing.ShiftActions {
		p.fightButton(v, action, p.s(fishing.ShiftNames[action]), btn{emoji: fishing.ShiftEmoji[action], row: row, style: ui.Primary})
	}
}

// skillButton ✨ 絕招：選對釣法才有；現在不能用時停用。
func (p *Panel) skillButton(v services.FishingView, row int) {
	if v.SkillsLeft <= 0 {
		return
	}
	p.fightButton(v, fishing.ActionSkill, p.f("%s ×%d", p.s(fishing.SkillNames[v.Method]), v.SkillsLeft),
		btn{emoji: "✨", row: row, style: ui.Success, disabled: !v.SkillReady})
}
