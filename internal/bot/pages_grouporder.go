package bot

// 面板頁面：群組合作訂單（Go 版新增，2026-12-06，規則見 game/grouporder）。從「🧑‍🌾 NPC 訂單」與「🤝 互助」頁進入；
// 只能在伺服器頻道打開的面板使用（私訊沒有群組）。

import (
	"context"
	"fmt"
	"strings"
	"time"

	"farmgm/internal/bot/ui"
	"farmgm/internal/game/grouporder"
	"farmgm/internal/game/questboard"
	"farmgm/internal/game/reminder"
	"farmgm/internal/services"
)

func (p *Panel) loadGroupOrder(ctx context.Context) (any, error) {
	if p.groupID == nil {
		return nil, nil
	}
	return p.svc().GroupOrder(ctx, *p.groupID, p.playerID)
}

func (p *Panel) buildGroupOrder(_ context.Context, data any) (*ui.Embed, error) {
	e := &ui.Embed{Title: p.s("🤝 ✦ 群組合作訂單 ✦"), Color: Teal}
	intro := p.f("整個伺服器一起交貨：馬上拿交出價值的 %d%%，品質越好價值越高、需要的數量越少。\n🎉 交齊後再領自己交的價值 ×%d%%（交滿 %d 金再加 %d 金），全伺服器還有 %d 小時的 %d 種增益，可以和委託增益疊加。",
		grouporder.PayPct, grouporder.BonusPct, grouporder.FlatMinValue, grouporder.FlatBonus, grouporder.BuffHours, grouporder.BuffCount)
	v, ok := data.(services.GroupOrderView)
	if !ok || p.groupID == nil {
		e.Description = intro + "\n\n" + p.s("⚠️ 合作訂單要在伺服器頻道裡打開面板才能使用（私訊沒有群組）。")
		p.nav(p.s("NPC 訂單"), "orders", btn{emoji: "🧑‍🌾", row: 0})
		p.navBack(0)
		return e, nil
	}
	parts := []any{intro}
	if v.ID == 0 {
		parts = append(parts, p.s("這一季沒有可以要的作物，暫時沒有合作訂單。"))
	} else {
		var status string
		switch v.Status {
		case "open":
			status = p.f("⏰ %s到期（%d 小時內交齊）", tsv(v.Expires), grouporder.DurationHours)
		case "done":
			status = p.s("🎉 已經交齊了！謝謝大家。")
			if len(v.BuffTiers) > 0 {
				status += "\n" + p.f("✨ 全伺服器增益：%s（%s結束）", p.buffTexts(v.BuffTiers), tsv(v.BuffUntil))
			}
		default:
			status = p.s("⌛ 時間到了，這張沒有交齊（交貨時拿到的金幣照算）。")
		}
		if v.NextAt != nil {
			status += "\n" + p.f("🕓 下一張合作訂單 %s出現", tsv(*v.NextAt))
		}
		parts = append(parts, Section{Title: fmt.Sprintf("%s %s", v.Client.Emoji, p.s(v.Client.Name)),
			Lines: []string{"> " + p.s(v.Client.Line), status}})
		var items []string
		for _, l := range v.Lines {
			mark := "📦"
			if l.Full {
				mark = "✅"
			}
			items = append(items, p.f("%s %s %s 價值 **%s／%s**（你有 %d 個，價值 %s）", mark, cropEmoji(l.Code), p.s(l.Name),
				money(l.Done), money(l.Need), l.Have, money(l.HaveValue)))
		}
		parts = append(parts, Section{Title: p.s("需要的物品"), Lines: items})
		if len(v.Top) > 0 {
			var top []string
			for i, c := range v.Top {
				top = append(top, p.f("%d. %s：交了 %d 個（價值 %s 金幣）", i+1, escapeMD(c.Name), c.Quantity, money(c.Value)))
			}
			title := p.f("貢獻排行（共 %d 人／近 7 天有玩的 %d 人）", v.Contributors, v.Members)
			parts = append(parts, Section{Title: title, Lines: top})
		}
		mine := p.s("你還沒有交貨。")
		if v.MyQty > 0 {
			mine = p.f("你交了 %d 個（價值 %s 金幣），已經拿到 %s 金幣。", v.MyQty, money(v.MyValue), money(v.MyPaid))
		}
		var short [][2]string
		for _, l := range v.Lines {
			short = append(short, [2]string{l.Code, l.Name})
		}
		if hint := p.marketHint(v.Market, short); hint != "" { // 2026-12-25
			mine += "\n" + hint
		}
		parts = append(parts, mine)
	}
	if v.Claimable > 0 {
		parts = append(parts, p.f("🎁 有 **%s** 金幣的完成獎勵可以領（交齊後 %d 天內有效）。", money(v.Claimable), grouporder.ClaimDays))
	}
	e.Description = runes(sections(parts...), 4096)
	e.Footer = p.s("先交品質最低的作物，黃金、珍稀變種不會交出去。")

	// 選了物品後再選數量（2026-12-19 使用者要求；以前一次交到還差的數量）
	const pickerPrefix = "group_order:"
	selected := ""
	if p.picker != nil && strings.HasPrefix(p.picker.Key, pickerPrefix) {
		selected = strings.TrimPrefix(p.picker.Key, pickerPrefix)
	}
	if v.Status == "open" {
		id := v.ID
		deliver := func(code string) func(ctx context.Context, q int) (string, error) {
			return p.callQty("deliver_group_order", func(ctx context.Context, q int) (services.ActionResult, error) {
				return p.svc().DeliverGroupOrder(ctx, *p.groupID, p.playerID, id, code, q)
			})
		}
		var options []option
		var picked *services.GroupOrderLine
		for i, l := range v.Lines {
			n := l.Most
			if l.Full || n <= 0 {
				continue
			}
			if l.Code == selected {
				picked = &v.Lines[i]
			}
			options = append(options, option{p.f("交 %s（最多 %d 個，還差價值 %s）", p.s(l.Name), n, money(l.Need-l.Done)), l.Code,
				p.f("全部交馬上拿 %s 金幣", money(l.PayFor(n))), cropEmoji(l.Code)})
		}
		if picked == nil { // 選的物品已經交齊或沒有了
			selected = ""
			if p.picker != nil && strings.HasPrefix(p.picker.Key, pickerPrefix) {
				p.picker = nil
			}
		}
		if p.selectMenu(p.s("📦 選要交的物品…"), options, func(ctx context.Context, it ui.Interaction, code string) error {
			for _, l := range v.Lines {
				if l.Code != code {
					continue
				}
				most := l.Most
				if most <= 1 { // 只能交 1 個時直接交
					p.act(ctx, it, func(ctx context.Context) (string, error) { return deliver(code)(ctx, 1) }, actOpts{})
					return nil
				}
				p.picker = &Picker{Key: pickerPrefix + code, Label: p.f("📦 交 %s", p.s(l.Name)), Verb: p.s("交"), Max: most,
					Presets: []int{1, 10, 50}, Run: deliver(code)}
			}
			p.refresh(ctx, it, "", nil, p.s("重繪"), time.Time{})
			return nil
		}, 0, selected) == nil {
			e.Footer = p.s("你身上沒有這張訂單要的物品，去種一些再來交吧！") + "\n" + e.Footer
		}
		if picked != nil && p.picker != nil {
			most := picked.Most
			p.picker.Max = most
			p.picker.Presets = presetsUpTo([]int{1, 10, 50}, most)
			p.picker.LabelFor = func(q int) string {
				if q == most {
					return p.f("全部交（%d）", q)
				}
				return p.f("交 %d", q)
			}
			e.AddField(p.f("📦 交 %s", p.s(picked.Name)), p.f("還差價值 **%s**，你有 **%d** 個，最多交 **%d** 個（全部交馬上拿 %s 金幣）\n👇 選擇要交的數量",
				money(picked.Need-picked.Done), picked.Have, most, money(picked.PayFor(most))), false)
			p.quantityButtons(1)
		}
	}
	if v.Claimable > 0 {
		p.button(p.f("領完成獎勵（%s 金幣）", money(v.Claimable)), func(ctx context.Context, it ui.Interaction) error {
			p.act(ctx, it, p.call("claim_group_order", func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().ClaimGroupOrders(ctx, *p.groupID, p.playerID)
			}), actOpts{})
			return nil
		}, btn{emoji: "🎁", style: ui.Success, row: 2})
	}
	p.button(p.s("重新整理"), func(ctx context.Context, it ui.Interaction) error {
		p.goTo(ctx, it, "group_order", "")
		return nil
	}, btn{emoji: "🔄", row: 2})
	if v.Status == "open" && !v.Reminding { // 2026-12-25：快到期還沒交齊時私訊提醒
		p.button(p.s("快到期提醒我"), func(ctx context.Context, it ui.Interaction) error {
			p.updateReminder(ctx, it, services.ReminderChange{AddKind: reminder.KindCoop})
			return nil
		}, btn{emoji: "🔔", row: 2})
	}
	p.nav(p.s("NPC 訂單"), "orders", btn{emoji: "🧑‍🌾", row: 3})
	p.marketHintButton(v.Market, btn{row: 3})
	p.navBack(3)
	return e, nil
}

// buffTexts 委託板、合作訂單的增益（questboard 的難度）寫成一行。
func (p *Panel) buffTexts(tiers []string) string {
	var out []string
	for _, tier := range tiers {
		out = append(out, questboard.TierEmoji[tier]+" "+p.s(questboard.Buffs[tier].Text))
	}
	return strings.Join(out, p.s("、"))
}

// presetsUpTo 數量按鈕：比最多數量小的預設值，最後加上「全部」（最多數量）。
func presetsUpTo(base []int, most int) []int {
	var out []int
	for _, q := range base {
		if q < most {
			out = append(out, q)
		}
	}
	return append(out, most)
}
