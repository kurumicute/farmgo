package bot

// 面板頁面：🕶️ 黑市商人（2027-01-02，規則見 game/blackmarket），以及山洞頁、區域頁共用的賄賂嚮導按鈕。

import (
	"context"
	"time"

	"farmgm/internal/bot/ui"
	"farmgm/internal/game/town"
	"farmgm/internal/game/treasure"
	"farmgm/internal/services"
)

func (p *Panel) loadBlackMarket(ctx context.Context) (any, error) {
	return p.svc().BlackMarket(ctx, p.playerID)
}

func (p *Panel) buildBlackMarket(_ context.Context, data any) (*ui.Embed, error) {
	v := data.(services.BlackMarketView)
	var weekly, once []string
	var options []option
	var picked *services.BlackMarketItem
	for i, it := range v.Items {
		name := p.s(it.Name)
		state := ""
		switch {
		case it.Owned:
			state = p.s("✅ 已擁有")
		case it.Weekly == 0:
			state = p.s("每人 1 次")
		case it.Left == 0:
			state = p.s("✅ 這週買滿了")
		default:
			state = p.f("這週還能買 %d／%d", it.Left, it.Weekly)
		}
		line := p.f("%s **%s**　🪙 %d　%s\n　%s", it.Emoji, name, it.Cost, state, it.Desc)
		if it.Weekly == 0 {
			once = append(once, line)
		} else {
			weekly = append(weekly, line)
		}
		if it.Owned || it.Weekly > 0 && it.Left == 0 { // 買過的收藏、這週買滿的不放進選單
			continue
		}
		options = append(options, option{p.f("%s（🪙 %d）", name, it.Cost), it.Code, runes(it.Desc, 100), it.Emoji})
		if it.Code == p.blackItem {
			picked = &v.Items[i]
		}
	}
	intro := p.f("這位商人只收假幣。假幣從探險和藏寶圖得到，也可以在「🎒 背包」換金幣（1 個 = %s 金）。", money(v.CoinRate))
	if len(v.Items) == 0 {
		intro = p.s("黑市商人今天沒有出現。")
	}
	guide := ""
	if v.GuideCost > 0 {
		guide = p.f("🤝 假幣還可以賄賂嚮導：在「⛰️ 山洞」出發前按一下，花 %d 個假幣，那一趟多抽 %d 份獎勵。", v.GuideCost, v.GuideRolls)
	}
	e := &ui.Embed{Title: p.s("🕶️ ✦ 黑市商人 ✦"), Color: Purple, Description: runes(sections(
		intro, guide,
		Section{Title: p.s("🏅 黑市收藏（每人 1 次）"), Lines: once},
		Section{Title: p.s("✨ 每週限量（週一 00:00 重置）"), Lines: weekly},
	), 4000), Footer: p.f("🪙 你有 %d 個假幣", v.Coins)}
	p.selectMenu(p.s("🕶️ 選擇要買的商品…"), options, func(ctx context.Context, it ui.Interaction, code string) error {
		p.blackItem = code
		p.refresh(ctx, it, "", nil, p.s("重繪"), time.Time{})
		return nil
	}, 0, p.blackItem)
	if picked != nil {
		p.blackButtons(*picked, v.Coins)
	}
	p.nav(p.s("回山洞"), "cave", btn{emoji: "⛰️", row: 2, back: true})
	p.nav(p.s("背包"), "backpack", btn{emoji: "🎒", row: 2})
	p.navBack(2)
	return e, nil
}

// blackButtons 選取的商品的購買按鈕：碎片選方位（一次 1 片），其他買 1 個或這週剩下的全部；假幣不夠時停用。
func (p *Panel) blackButtons(it services.BlackMarketItem, coins int) {
	buy := func(label, piece string, n int) {
		p.button(label, func(ctx context.Context, i ui.Interaction) error {
			p.act(ctx, i, p.call("buy_black_market", func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().BuyFromBlackMarket(ctx, p.playerID, it.Code, piece, n)
			}), actOpts{noProgress: true})
			return nil
		}, btn{emoji: it.Emoji, row: 1, style: ui.Success, disabled: coins < n*it.Cost})
	}
	switch {
	case it.Kind == town.KindPiece:
		for _, piece := range treasure.Pieces {
			buy(p.f("買%s方碎片（🪙 %d）", p.s(treasure.PieceNames[piece]), it.Cost), piece, 1)
		}
	case it.Weekly == 0:
		buy(p.f("買「%s」（🪙 %d）", p.s(it.Name), it.Cost), "", 1)
	default:
		buy(p.f("買 %d 個（🪙 %d）", 1, it.Cost), "", 1)
		if it.Left > 1 {
			buy(p.f("買 %d 個（🪙 %d）", it.Left, it.Left*it.Cost), "", it.Left)
		}
	}
}

// guideToggle 賄賂嚮導的切換按鈕（山洞頁、區域頁）：出發時才付假幣，出發後自動關掉。回傳寫在「目前狀態」裡的說明；
// 現在不能出發、沒有開放時不顯示。
func (p *Panel) guideToggle(ov services.ExplorationOverview, ready bool, row int) string {
	if ov.GuideCost == 0 || ov.Coins < ov.GuideCost { // 設定關掉、假幣被花掉：不能留著打開的狀態
		p.caveGuide = false
	}
	if ov.GuideCost == 0 || !ready {
		return ""
	}
	label, emoji, style := p.f("賄賂嚮導（🪙 %d）", ov.GuideCost), "🤝", ui.Secondary
	if p.caveGuide {
		label, emoji, style = p.s("賄賂嚮導：開"), "✅", ui.Primary
	}
	p.button(label, func(ctx context.Context, it ui.Interaction) error {
		p.caveGuide = !p.caveGuide
		p.refresh(ctx, it, "", nil, p.s("重繪"), time.Time{})
		return nil
	}, btn{emoji: emoji, row: row, style: style, short: p.s("嚮導"), disabled: ov.Coins < ov.GuideCost})
	if p.caveGuide {
		return p.f("🤝 **出發時會賄賂嚮導**：花 %d 個假幣，這一趟多抽 %d 份（你有 %d 個）", ov.GuideCost, ov.GuideRolls, ov.Coins)
	}
	return p.f("🤝 出發前可以花 %d 個假幣賄賂嚮導，這一趟多抽 %d 份（你有 %d 個）", ov.GuideCost, ov.GuideRolls, ov.Coins)
}

// guidePaid 出發訊息後面的「賄賂嚮導」說明；沒有賄賂時是 ""。
func (p *Panel) guidePaid(cost, rolls int) string {
	if rolls == 0 {
		return ""
	}
	return p.f("（🤝 賄賂嚮導：假幣 -%d，多抽 %d 份）", cost, rolls)
}
