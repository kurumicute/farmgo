package bot

// 增益道具頁（Go 版新增，2026-11-18；從「🎒 背包」進入）：雨衣稻草人、灑水器、幸運香包、寵物零食的持有數量、
// 效果狀態與使用按鈕。雨衣稻草人、灑水器在道具商店購買；幸運香包、寵物零食用加工製作。

import (
	"context"

	"farmgm/internal/bot/ui"
	"farmgm/internal/services"
)

func (p *Panel) loadBoosts(ctx context.Context) (any, error) { return p.svc().Boosts(ctx, p.playerID) }

func (p *Panel) buildBoosts(_ context.Context, data any) (*ui.Embed, error) {
	list := data.([]services.BoostView)
	blocks := make([]string, len(list))
	for i, b := range list {
		// 2026-12-22 精簡：沒有的才寫怎麼取得，有的才寫現在適不適合用
		blocks[i] = p.f("%s **%s**　持有 **%d**\n　%s", b.Emoji, p.s(b.Name), b.Have, p.s(b.Desc))
		switch {
		case b.ActiveUntil != nil:
			blocks[i] += "\n　" + p.s("✨ 效果中，") + ts(b.ActiveUntil) + p.s("結束")
		case b.Have > 0 && b.Tip != "":
			blocks[i] += "\n　" + b.Tip
		case b.Have > 0:
		case b.Recipe != "":
			blocks[i] += "\n　🏭 " + b.Recipe
		default:
			blocks[i] += "\n　" + p.f("🏪 道具商店 %s 金", money(b.Price))
		}
	}
	e := &ui.Embed{Title: p.s("✨ ✦ 增益道具 ✦"), Color: Blue, Description: sections(
		Section{Lines: blocks, Sep: "\n\n"},
		p.s("效果中再用一次可以延長。"),
	)}
	for _, b := range list {
		label := p.f("使用%s", p.s(b.Name))
		if b.ActiveUntil != nil {
			label = p.f("延長%s", p.s(b.Name))
		}
		p.button(p.f("%s（%d）", label, b.Have), func(ctx context.Context, it ui.Interaction) error {
			p.act(ctx, it, p.call("use_boost", func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().UseBoost(ctx, p.playerID, b.Code)
			}), actOpts{})
			return nil
		}, btn{emoji: b.Emoji, row: 0, style: ui.Primary, disabled: b.Have == 0})
	}
	p.nav(p.s("商店"), "shop", btn{emoji: "🏪", row: 1})
	p.nav(p.s("加工"), "craft", btn{emoji: "🏭", row: 1})
	p.nav(p.s("回背包"), "backpack", btn{emoji: "🎒", row: 1})
	p.navBack(1)
	return e, nil
}
