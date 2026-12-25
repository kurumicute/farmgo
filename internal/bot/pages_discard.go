package bot

// 面板頁面：丟棄背包裡的東西（Go 版新增，2026-12-25 使用者要求）。從「🎒 背包」頁進入：勾選（可跨頁、可只看一類，選用）、
// 需要時改數量，按兩次紅色按鈕才會丟。

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"farmgm/i18n"
	"farmgm/internal/bot/ui"
	"farmgm/internal/services"
)

// discardState 丟棄頁的勾選。從背包頁進入時清空，翻頁、換分類時保留。
type discardState struct {
	picks []string
	qty   map[string]int // 只丟一部分時的數量；沒有設定就是全部
	group string         // 只看哪一類（"" = 全部）
	page  int
}

// discardGroups 分類的顯示名稱（依背包頁的順序）。
var discardGroups = []struct{ code, emoji, name string }{
	{services.DiscardSeeds, "🌰", "種子"},
	{services.DiscardProduce, "🧺", "農產品"},
	{services.DiscardGoods, "🥚", "動物產品與加工品"},
	{services.DiscardItems, "🧪", "道具"},
	{services.DiscardPrizes, "🏆", "賭場獎品"},
	{services.DiscardMaterials, "⛰️", "素材"},
}

func (p *Panel) loadDiscard(ctx context.Context) (any, error) {
	return p.svc().GetBackpack(ctx, p.playerID)
}

func discardEmoji(x services.DiscardStack) string {
	switch x.Group {
	case services.DiscardSeeds, services.DiscardProduce, services.DiscardPrizes:
		return cropEmoji(x.Code)
	case services.DiscardItems:
		return lookupOr(ItemEmoji, x.Code, "🎁")
	case services.DiscardMaterials:
		return lookupOr(MaterialEmoji, x.Code, "🪨")
	}
	return "🥚"
}

func (p *Panel) buildDiscard(_ context.Context, data any) (*ui.Embed, error) {
	bp := data.(services.Backpack)
	st := &p.discard
	stacks := bp.DiscardStacks()
	lang := i18n.WithLang(context.Background(), p.lang)
	byKey := map[string]services.DiscardStack{}
	for _, x := range stacks {
		byKey[x.Key] = x
	}
	// 已經賣掉或用完的勾選要拿掉
	st.picks = slices.DeleteFunc(st.picks, func(k string) bool { _, ok := byKey[k]; return !ok })
	maps.DeleteFunc(st.qty, func(k string, _ int) bool { return !slices.Contains(st.picks, k) }) // 取消勾選的數量不留著
	var picks []services.DiscardPick                                                             // 這個畫面上寫的數量；確認時照這個丟，之後才增加的不會一起丟掉
	var lines []string
	total, worth := 0, 0
	for _, k := range st.picks {
		x := byKey[k]
		n := x.Quantity
		if q, ok := st.qty[k]; ok {
			n = min(q, n)
		}
		picks = append(picks, services.DiscardPick{Key: k, Quantity: n})
		total, worth = total+n, worth+n*x.Price
		text := fmt.Sprintf("%s %s ×**%d**", discardEmoji(x), x.Label(lang), n)
		if left := x.Quantity - n; left > 0 {
			text += p.f("（留下 %d）", left)
		}
		lines = append(lines, text)
	}

	e := &ui.Embed{Title: p.s("🗑️ ✦ 丟棄物品 ✦"), Color: Blue}
	parts := []any{
		p.s("丟掉不要的東西，空出倉庫或素材背包。丟棄後**不會退金幣，也不能復原**。\n特殊種子到「🌰 種子庫」丟，魚到「🎣 魚簍」賣。"),
		p.f("📦 倉庫 **%d/%d**　⛰️ 素材背包 **%d/%d**", bp.Used, bp.Capacity, bp.MaterialUsed, bp.MaterialCapacity),
	}
	switch {
	case len(stacks) == 0:
		parts = append(parts, p.s("背包是空的，沒有可以丟棄的東西。"))
	case len(picks) == 0:
		parts = append(parts, p.s("👇 用下方選單勾選要丟棄的東西（可以複選；勾好後可以改數量）。"))
	default:
		if worth > 0 {
			lines = append(lines, p.f("💰 其中有些可以換錢，共約 **%s** 金：到「💰 販售」賣掉比較划算（假幣在背包兌換）。", money(worth)))
		}
		parts = append(parts, Section{Title: p.f("準備丟棄 %d 種、共 %d 個", len(picks), total), Lines: lines})
	}
	e.Description = runes(sections(parts...), 4000)
	e.Footer = p.f("一次最多丟棄 %d 種。沒有改數量就是全部丟掉。", services.MaxDiscardStacks)

	redraw := func(ctx context.Context, it ui.Interaction, notice string) {
		p.confirm = ""
		p.refresh(ctx, it, notice, nil, p.s("重繪"), time.Time{})
	}
	// 分類（選用）：目前看的分類已經沒有東西時回到全部
	counts := map[string]int{}
	for _, x := range stacks {
		counts[x.Group]++
	}
	if counts[st.group] == 0 {
		st.group = ""
	}
	shown := stacks
	if st.group != "" {
		shown = slices.DeleteFunc(slices.Clone(stacks), func(x services.DiscardStack) bool { return x.Group != st.group })
	}
	rows, page, pages := pageOf(shown, st.page)
	st.page = page
	if len(rows) > 0 {
		holder := p.s("🗑️ 勾選要丟棄的東西（可複選）…")
		if pages > 1 {
			holder = p.f("🗑️ 勾選要丟棄的東西（第 %d/%d 頁）…", page+1, pages)
		}
		onPage := map[string]bool{}
		multi := &ui.Select{Placeholder: holder, Row: 0, MinValues: 1, MaxValues: len(rows),
			OnSelectMany: func(ctx context.Context, it ui.Interaction, values []string) error {
				// 這一頁的勾選以這次選的為準，其他頁、其他分類的勾選保留
				keep := slices.DeleteFunc(slices.Clone(st.picks), func(k string) bool { return onPage[k] })
				keep = append(keep, values...)
				notice := ""
				if len(keep) > services.MaxDiscardStacks {
					keep = keep[:services.MaxDiscardStacks]
					notice = p.f("⚠️ 一次最多丟棄 %d 種，超過的沒有勾選。", services.MaxDiscardStacks)
				}
				st.picks = keep
				redraw(ctx, it, notice)
				return nil
			}}
		for _, x := range rows {
			onPage[x.Key] = true
			desc := ""
			if x.Price > 0 {
				desc = p.f("可以換 %s 金／個", money(x.Price))
			}
			multi.Options = append(multi.Options, ui.SelectOption{Label: cut(fmt.Sprintf("%s ×%d", x.Label(lang), x.Quantity), 100),
				Value: x.Key, Description: desc, Emoji: discardEmoji(x), Default: slices.Contains(st.picks, x.Key)})
		}
		p.add(multi)
	}
	if len(counts) > 1 {
		options := []option{{p.f("全部（%d 種）", len(stacks)), "all", "", "🎒"}}
		for _, g := range discardGroups {
			if n := counts[g.code]; n > 0 {
				options = append(options, option{p.f("只看%s（%d 種）", p.s(g.name), n), g.code, "", g.emoji})
			}
		}
		selected := st.group
		if selected == "" {
			selected = "all"
		}
		p.selectMenu(p.s("🔎 只看一類…"), options, func(ctx context.Context, it ui.Interaction, value string) error {
			if value == "all" {
				value = ""
			}
			st.group, st.page = value, 0
			redraw(ctx, it, "")
			return nil
		}, 1, selected)
	}
	p.pageButtons("", &st.page, pages, 2, "discard")

	confirming := p.confirm == "discard"
	label := p.f("丟棄 %d 種", len(picks))
	if confirming {
		label = p.f("確認丟棄 %d 種", len(picks))
	}
	p.button(label, func(ctx context.Context, it ui.Interaction) error {
		if !confirming {
			p.confirm = "discard"
			p.refresh(ctx, it, p.f("⚠️ 丟棄後不能復原，也不退金幣。確定要丟棄這 %d 種、共 %d 個的話，再按一次「確認丟棄」。", len(picks), total),
				nil, p.s("重繪"), time.Time{})
			return nil
		}
		st.picks, st.qty = nil, nil
		p.act(ctx, it, p.call("discard_items", func(ctx context.Context) (services.ActionResult, error) {
			return p.svc().Discard(ctx, p.playerID, picks)
		}), actOpts{noProgress: true})
		return nil
	}, btn{emoji: "🗑️", style: ui.Danger, row: 3, disabled: len(picks) == 0})
	setQty := func(k string, n int) {
		if st.qty == nil {
			st.qty = map[string]int{}
		}
		st.qty[k] = n
	}
	switch {
	case len(picks) == 1:
		x := byKey[picks[0].Key]
		p.button(p.s("改數量…"), func(ctx context.Context, it ui.Interaction) error {
			return it.SendModal(ctx, p.quantityModal(p.f("丟棄 %s", x.Label(lang)), p.f("要丟幾個？（1–%d）", x.Quantity), x.Quantity,
				func(ctx context.Context, mit ui.Interaction, q int) {
					setQty(x.Key, q)
					redraw(ctx, mit, "")
				}))
		}, btn{emoji: "✏️", row: 3})
	case len(picks) > 1: // 勾了好幾種：輸入每種要留下幾個
		p.button(p.s("每種留幾個…"), func(ctx context.Context, it ui.Interaction) error {
			return it.SendModal(ctx, &ui.Modal{
				Title:  p.s("每種留幾個"),
				Inputs: []ui.TextInput{{Label: p.s("每種要留下幾個？（0 = 全部丟掉）"), Default: "0", MaxLength: 6, Required: true}},
				OnSubmit: func(ctx context.Context, mit ui.Interaction, values []string) error {
					keep, ok := parseDigits(strings.TrimSpace(first(values)))
					if !ok {
						return mit.SendMessage(ctx, ui.Message{Content: ptr(p.s("請輸入 0 以上的整數。")), Ephemeral: true})
					}
					var left []string
					for _, k := range st.picks {
						if n := byKey[k].Quantity - keep; n > 0 {
							setQty(k, n)
							left = append(left, k)
						}
					}
					notice := ""
					if n := len(st.picks) - len(left); n > 0 {
						notice = p.f("ℹ️ 有 %d 種沒有超過 %d 個，已經取消勾選。", n, keep)
					}
					st.picks = left
					redraw(ctx, mit, notice)
					return nil
				},
			})
		}, btn{emoji: "✏️", row: 3})
	}
	if len(picks) > 0 {
		p.button(p.s("清除勾選"), func(ctx context.Context, it ui.Interaction) error {
			st.picks, st.qty = nil, nil
			redraw(ctx, it, "")
			return nil
		}, btn{emoji: "↩️", row: 3})
	}
	p.nav(p.s("回背包"), "backpack", btn{emoji: "🎒", row: 4})
	p.nav(p.s("前往販售"), "sell", btn{emoji: "💰", row: 4})
	p.navBack(4)
	return e, nil
}
