package bot

// 面板頁面：群組合作訂單（Go 版新增，2026-12-06，規則見 game/grouporder）。從「🧑‍🌾 NPC 訂單」與「🤝 互助」頁進入；
// 只能在伺服器頻道打開的面板使用（私訊沒有群組）。

import (
	"context"
	"fmt"

	"farmgm/internal/bot/ui"
	"farmgm/internal/game/grouporder"
	"farmgm/internal/game/questboard"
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
	intro := p.f("整個伺服器一起完成的大訂單！每交一個馬上拿基準售價的 %d%%；交齊後，有交貨的人再領完成獎勵（自己交的價值 ×%d%%，交滿 %d 金幣的價值再加 %d 金幣）。",
		grouporder.PayPct, grouporder.BonusPct, grouporder.FlatMinValue, grouporder.FlatBonus) +
		"\n" + p.f("✨ 交齊後全伺服器隨機獲得一個委託增益 %d 小時（和委託板完成的同一種增益不重複疊加）。", grouporder.BuffHours)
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
			if v.BuffTier != "" {
				status += "\n" + p.f("✨ 全伺服器增益：%s %s（%s結束）", questboard.TierEmoji[v.BuffTier],
					p.s(questboard.Buffs[v.BuffTier].Text), tsv(v.BuffUntil))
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
			if l.Delivered >= l.Qty {
				mark = "✅"
			}
			items = append(items, p.f("%s %s %s **%d／%d**（你有 %d）", mark, cropEmoji(l.Code), p.s(l.Name), l.Delivered, l.Qty, l.Have))
		}
		parts = append(parts, Section{Title: p.s("需要的物品"), Lines: items})
		if len(v.Top) > 0 {
			var top []string
			for i, c := range v.Top {
				top = append(top, p.f("%d. %s：交了 %d 個（價值 %s 金幣）", i+1, escapeMD(c.Name), c.Quantity, money(c.Value)))
			}
			title := p.f("貢獻排行（共 %d 人／群組 %d 人）", v.Contributors, v.Members)
			parts = append(parts, Section{Title: title, Lines: top})
		}
		mine := p.s("你還沒有交貨。")
		if v.MyQty > 0 {
			mine = p.f("你交了 %d 個（價值 %s 金幣），已經拿到 %s 金幣。", v.MyQty, money(v.MyValue), money(v.MyPaid))
		}
		parts = append(parts, mine)
	}
	if v.Claimable > 0 {
		parts = append(parts, p.f("🎁 有 **%s** 金幣的完成獎勵可以領（交齊後 %d 天內有效）。", money(v.Claimable), grouporder.ClaimDays))
	}
	e.Description = runes(sections(parts...), 4096)
	e.Footer = p.s("交貨時先交品質最低的作物；黃金、珍稀變種不會被交出去。一次交到還差的數量，多的留在倉庫。")

	if v.Status == "open" {
		var options []option
		for _, l := range v.Lines {
			left := l.Qty - l.Delivered
			if left <= 0 || l.Have <= 0 {
				continue
			}
			n := min(left, l.Have)
			options = append(options, option{p.f("交 %s ×%d（還差 %d）", p.s(l.Name), n, left), l.Code,
				p.f("馬上拿 %s 金幣", money(grouporder.Pay(l.Price, n))), cropEmoji(l.Code)})
		}
		id := v.ID
		if p.selectMenu(p.s("📦 選要交的物品…"), options, func(ctx context.Context, it ui.Interaction, code string) error {
			p.act(ctx, it, p.call("deliver_group_order", func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().DeliverGroupOrder(ctx, *p.groupID, p.playerID, id, code)
			}), actOpts{})
			return nil
		}, 0, "") == nil {
			e.Footer = p.s("你身上沒有這張訂單要的物品，去種一些再來交吧！") + "\n" + e.Footer
		}
	}
	if v.Claimable > 0 {
		p.button(p.f("領完成獎勵（%s 金幣）", money(v.Claimable)), func(ctx context.Context, it ui.Interaction) error {
			p.act(ctx, it, p.call("claim_group_order", func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().ClaimGroupOrders(ctx, *p.groupID, p.playerID)
			}), actOpts{})
			return nil
		}, btn{emoji: "🎁", style: ui.Success, row: 1})
	}
	p.button(p.s("重新整理"), func(ctx context.Context, it ui.Interaction) error {
		p.goTo(ctx, it, "group_order", "")
		return nil
	}, btn{emoji: "🔄", row: 1})
	p.nav(p.s("NPC 訂單"), "orders", btn{emoji: "🧑‍🌾", row: 2})
	p.navBack(2)
	return e, nil
}
