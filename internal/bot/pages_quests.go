package bot

// 子面板：📜 漁會委託（2026-12-21 釣魚深化第 8 批，規則見 game/boat/quests.go）。
// 入口在釣魚中心；可以領的委託按鈕是綠色，換委託的費用放最下面貼近選單。

import (
	"context"
	"strconv"
	"strings"

	"farmgm/internal/bot/ui"
	"farmgm/internal/services"
)

func (p *Panel) loadFishQuests(ctx context.Context) (any, error) {
	return p.svc().FishingQuests(ctx, p.playerID)
}

// questHints 還沒領的委託，直接列在釣魚中心與結算畫面：題目、進度、去哪裡釣（2026-12-24 使用者要求）。沒有委託時為空。
func (p *Panel) questHints(quests []services.FishQuestView) string {
	var lines []string
	for _, q := range quests {
		if q.Done {
			lines = append(lines, p.f("🎁 %s：完成了，到「📜 委託」領獎", q.Text))
			continue
		}
		line := p.f("📜 %s（%s / %s）", q.Text, money(q.Have), money(q.Need)) // 交魚委託是價值，可能上千
		if q.Where != "" {
			line += " 📍 " + q.Where
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		return ""
	}
	return strings.Join(lines, "\n") + "\n"
}

func (p *Panel) buildFishQuests(_ context.Context, data any) (*ui.Embed, error) {
	b := data.(services.QuestBoard)
	e := &ui.Embed{Title: p.s("📜 ✦ 漁會委託 ✦"), Color: Sea}
	questLine := func(n string, q services.FishQuestView) string {
		mark, progress := "⬜", p.f("進度 **%d / %d**", q.Have, q.Need)
		switch {
		case q.Claimed:
			mark, progress = "✔️", p.s("已領取")
		case q.Done:
			mark = "🎁"
		}
		if q.Kind == "deliver" && !q.Claimed {
			progress = p.f("魚簍裡有 %d 條，價值 **%s／%s**", q.InBasket, money(q.Have), money(q.Need))
		}
		line := p.f("%s **%s.** %s\n　%s｜%s", mark, n, q.Text, progress, q.Reward)
		if q.Where != "" && !q.Claimed && !q.Done { // 去哪裡釣（2026-12-24）
			line += "\n　📍 " + q.Where
		}
		if q.Expires != "" {
			line += "｜⏳ " + q.Expires
		}
		return line
	}
	var lines, tutorials []string
	for i, q := range b.Quests {
		lines = append(lines, questLine(strconv.Itoa(i+1), q))
	}
	for i, q := range b.Tutorials { // 📘 教學委託（第 9 批）
		tutorials = append(tutorials, questLine(string(rune('A'+i)), q))
	}
	cost := p.s("免費")
	if b.RerollCost > 0 {
		cost = p.f("💰 %s", money(b.RerollCost))
	}
	parts := []any{p.f("%s：「每天 00:00 我會給你 3 個委託，釣到魚會自動算進度，完成後回來找我領獎勵。」", b.NPC)}
	if len(tutorials) > 0 {
		parts = append(parts, Section{Title: p.s("📘 教學委託（新玩法開放時給，不算在每天 3 個裡）"), Lines: tutorials})
	}
	if b.DailyLocked {
		parts = append(parts, p.s("🔒 買了 🚤 漁船（海岸）之後，每天會有 3 個委託。先把教學委託做完，熟悉釣魚吧！"))
	} else {
		parts = append(parts, Section{Title: p.s("今天的委託"), Lines: lines},
			p.f("🔄 換委託：下一次 %s（每天 00:00 重置；第 1 次免費，之後越換越貴）", cost))
	}
	e.Description = runes(sections(parts...), 4000)
	claim := func(label string, q services.FishQuestView, row int) {
		id := q.ID
		p.button(label, func(ctx context.Context, it ui.Interaction) error {
			p.act(ctx, it, p.call("claim_fish_quest", func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().ClaimFishingQuest(ctx, p.playerID, id)
			}), actOpts{})
			return nil
		}, btn{emoji: "🎁", style: ui.Success, row: row, disabled: q.Claimed || !q.Done})
	}
	for i, q := range b.Quests {
		claim(p.f("領取 %d", i+1), q, 0)
	}
	for i, q := range b.Tutorials {
		claim(p.f("領取 %s", string(rune('A'+i))), q, 3)
	}
	var reroll []option
	for i, q := range b.Quests {
		if !q.Claimed {
			reroll = append(reroll, option{p.f("換掉第 %d 個（%s）", i+1, cost), strconv.Itoa(q.ID), runes(q.Text, 100), ""})
		}
	}
	p.selectMenu(p.s("🔄 換委託…"), reroll, func(ctx context.Context, it ui.Interaction, value string) error {
		id, _ := strconv.Atoi(value)
		p.act(ctx, it, p.call("reroll_fish_quest", func(ctx context.Context) (services.ActionResult, error) {
			return p.svc().RerollFishingQuest(ctx, p.playerID, id)
		}), actOpts{})
		return nil
	}, 2, "")
	p.nav(p.s("回釣魚中心"), "fishing", btn{emoji: "🎣", row: 1})
	p.navBack(1)
	return e, nil
}
