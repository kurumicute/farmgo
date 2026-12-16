package bot

// 面板頁面：蜂箱（Go 版新增，2026-11-20；2026-11-22 起從「🌱 農田」頁進入）。

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"farmgm/internal/bot/ui"
	"farmgm/internal/game/balance"
	"farmgm/internal/game/beehive"
	"farmgm/internal/services"
)

// Honey 蜂箱頁的顏色。
const Honey = 0xF5B700

type beehiveData struct {
	view   services.BeehiveView
	status services.FarmStatus // 農田圖（蜂箱畫在農田上）
}

func (p *Panel) loadBeehive(ctx context.Context) (any, error) {
	v, err := p.svc().Beehive(ctx, p.playerID)
	if err != nil {
		return nil, err
	}
	st, err := p.svc().GetFarmStatus(ctx, p.playerID)
	return beehiveData{v, st}, err
}

// hiveEffects 某個等級的效果說明（產蜜不分等級，寫在 honeyRule）。
func (p *Panel) hiveEffects(level int) string {
	return p.f("🌸 周圍 8 格種下的作物突變 +%s%%　🐝 叮小偷 %s%%", bpPct(beehive.MutationBP(level)), bpPct(beehive.StingBP(level)))
}

// honeyRule 產蜜規則（2026-11-21 改成固定，不分等級、天氣）。
func (p *Panel) honeyRule() string {
	return p.f("🍯 每 %d 小時產 %d 罐蜂蜜，最多存 %d 罐（每罐賣 %s 金幣）", beehive.IntervalSeconds()/3600, beehive.HoneyPerInterval(),
		beehive.Capacity(), money(balance.Goods[beehive.Honey].SellPrice))
}

// hiveName 蜂箱的稱呼：只有一個時是「蜂箱」，多個時加上格子（2026-12-06）。
func (p *Panel) hiveName(v services.BeehiveView, h beehive.State) string {
	if len(v.Hives) > 1 {
		return p.f("第 %d 格的蜂箱", h.Plot)
	}
	return p.s("蜂箱")
}

func (p *Panel) buildBeehive(_ context.Context, data any) (*ui.Embed, error) {
	d := data.(beehiveData)
	v := d.view
	e := &ui.Embed{Title: p.s("🐝 ✦ 蜂箱 ✦"), Color: Honey}
	if !v.Unlocked {
		e.Description = p.f("🔒 蜂箱在農場 **Lv.%d** 開放（目前 Lv.%d）。\n\n蜂箱放在一格空地上，那一格不能種植，但周圍的作物比較容易突變，還會產蜂蜜、幫忙叮跑小偷。\n%s\n%s",
			beehive.UnlockLevel, v.FarmLevel, p.hiveEffects(1), p.honeyRule())
		p.navBack(0)
		return e, nil
	}
	hives := v.Hives
	// 還能放新蜂箱的農田（每塊農田最多 1 個，2026-12-06）
	canAdd := len(hives) < v.Fields
	if len(hives) == 0 {
		e.Description = sections(
			p.f("選一格空地放蜂箱（**%s** 金幣）。那一格不能種植，但周圍的作物比較容易突變，還會產蜂蜜、幫忙叮跑小偷。", money(beehive.Price(1))),
			Section{Title: p.s("Lv.1 效果"), Lines: []string{p.hiveEffects(1)}},
			p.honeyRule(),
		)
	} else {
		var parts []any
		for _, h := range hives {
			var neighbors []string
			for _, n := range beehive.Neighbors(h.Plot) {
				if slices.Contains(v.Covered, n) {
					neighbors = append(neighbors, fmt.Sprintf("#%d", n))
				}
			}
			honey := p.f("🍯 蜂蜜 **%d／%d** 罐", h.Honey, v.Capacity)
			if at := h.NextAt(); at != nil {
				honey += p.f("，下一批 %s", tsv(*at))
			} else {
				honey += p.s("，**已經滿了**")
			}
			lines := []string{p.hiveEffects(h.Level), p.s("授粉的格子：") + strings.Join(neighbors, " "), honey}
			if h.Level < beehive.MaxLevel() {
				lines = append(lines, p.f("⬆️ 升到 Lv.%d（%s 金幣）：%s", h.Level+1, money(beehive.Price(h.Level+1)), p.hiveEffects(h.Level+1)))
			}
			parts = append(parts, Section{Title: p.f("🐝 第 %d 格的蜂箱　Lv.%d／%d", h.Plot, h.Level, beehive.MaxLevel()), Lines: lines})
		}
		switch {
		case len(hives) > 1:
			parts = append(parts, p.s("兩個蜂箱各自產蜜；兩個都照顧到的格子取效果較高的那一個（不疊加），範圍合起來變大。"))
		case canAdd:
			parts = append(parts, p.f("💡 第二塊農田也可以放 1 個蜂箱（**%s** 金幣）：各自產蜜，效果不疊加但授粉範圍變大。在下面的選單選第二塊農田的空地。",
				money(beehive.Price(1))))
		}
		parts = append(parts, p.honeyRule())
		e.Description = sections(parts...)
	}
	e.Footer = p.f("💰 持有 %s 金幣。蜂蜜可以直接賣，或做成蜂蜜蛋糕（烘焙坊）、蜂蜜牛奶（乳品工坊）。", money(v.Gold))
	p.attachImage(e, p.farmImage(d.status))

	if len(hives) > 0 {
		total := 0
		for _, h := range hives {
			total += h.Honey
		}
		p.button(p.f("收蜂蜜（%d 罐）", total), func(ctx context.Context, it ui.Interaction) error {
			p.act(ctx, it, p.call("collect_honey", func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().CollectHoney(ctx, p.playerID)
			}), actOpts{})
			return nil
		}, btn{emoji: "🍯", style: ui.Success, row: 0, disabled: total == 0})
	}
	p.button(p.s("重新整理"), func(ctx context.Context, it ui.Interaction) error {
		p.goTo(ctx, it, "beehive", "")
		return nil
	}, btn{emoji: "🔄", row: 0})
	for i, h := range hives {
		row := 2 + i // 每個蜂箱一列：升級、拆除
		name, plot := p.hiveName(v, h), h.Plot
		if h.Level < beehive.MaxLevel() {
			price := beehive.Price(h.Level + 1)
			key := fmt.Sprintf("beehive_upgrade:%d", plot)
			label, style := p.f("升級%s（%s 金幣）", name, money(price)), ui.Primary
			if p.confirm == key {
				label, style = p.f("確定花 %s 金幣升級？", money(price)), ui.Danger
			}
			level := h.Level
			p.button(label, func(ctx context.Context, it ui.Interaction) error {
				if p.confirm != key { // 同擴建：第一次點擊只換成確認按鈕（goTo 會清掉 confirm）
					p.confirm = key
					p.refresh(ctx, it, p.f("再按一次確定花 %s 金幣把%s升到 Lv.%d。", money(price), name, level+1), nil, p.s("重繪"), time.Time{})
					return nil
				}
				p.act(ctx, it, p.call("upgrade_beehive", func(ctx context.Context) (services.ActionResult, error) {
					return p.svc().UpgradeBeehiveAt(ctx, p.playerID, plot)
				}), actOpts{})
				return nil
			}, btn{emoji: "⬆️", style: style, row: row, disabled: v.Gold < price})
		}
		// 拆除（2026-11-20 使用者要求）：按兩次確認；不退費，蜂蜜先收進倉庫
		key := fmt.Sprintf("beehive_remove:%d", plot)
		label := p.f("拆除%s", name)
		if p.confirm == key {
			label = p.s("確定拆除？")
		}
		p.button(label, func(ctx context.Context, it ui.Interaction) error {
			if p.confirm != key {
				p.confirm = key
				p.refresh(ctx, it, p.f("⚠️ 拆除後第 %d 格變回空地，蜂箱等級歸零、不退費（之後要重新花 %s 金幣放置）；蜂箱裡的蜂蜜會先收進倉庫。再按一次「確定拆除？」。",
					plot, money(beehive.Price(1))), nil, p.s("重繪"), time.Time{})
				return nil
			}
			p.act(ctx, it, p.call("remove_beehive", func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().RemoveBeehiveAt(ctx, p.playerID, plot)
			}), actOpts{})
			return nil
		}, btn{emoji: "🪓", style: ui.Danger, row: row})
	}

	// 放置／搬移：那一塊農田已經有蜂箱時是搬過去，沒有時放一個新的（2026-12-06）
	var all []option
	newSpots := 0 // 可以放「新」蜂箱的空地（還沒有蜂箱的農田）
	for _, n := range v.EmptyPlots {
		if i := hives.InField(beehive.Field(n)); i >= 0 {
			all = append(all, option{p.f("把第 %d 格的蜂箱搬到第 %d 格", hives[i].Plot, n), fmt.Sprint(n),
				p.f("%s 金幣，等級與蜂蜜保留", money(beehive.MoveFee())), "🐝"})
		} else {
			newSpots++
			all = append(all, option{p.f("在第 %d 格放新蜂箱", n), fmt.Sprint(n), p.f("%s 金幣", money(beehive.Price(1))), "🐝"})
		}
	}
	// 2026-12-16 使用者反映：要在第二塊農田放蜂箱卻沒有選單。蜂箱只能放在空地，
	// 以前沒有空地時選單整個消失；現在留一個停用的選單說明原因。
	if canAdd && newSpots == 0 {
		reason := p.s("🐝 農田沒有空地：收成或剷除一格作物後才能放蜂箱")
		if len(hives) > 0 {
			reason = p.s("🐝 第二塊農田沒有空地：收成或剷除一格作物後才能放新蜂箱")
		}
		e.Description += "\n\n" + p.s("⚠️ 蜂箱只能放在**空地**上（不能放在種著作物的格子）。請先收成或剷除一格作物，空出來後這裡就會出現選項。")
		if len(all) == 0 {
			if s := p.selectMenu(reason, []option{{p.s("目前沒有空地"), "none", "", "🐝"}},
				func(context.Context, ui.Interaction, string) error { return nil }, 1, ""); s != nil {
				s.Disabled = true
			}
		}
	}
	if len(all) > 0 {
		opts, page, pages := pagedOptions(all, p.hivePage)
		p.hivePage = page
		holder := p.f("🐝 選一格空地放蜂箱（%s 金幣）…", money(beehive.Price(1)))
		switch {
		case len(hives) > 0 && canAdd:
			holder = p.s("🐝 放新蜂箱（第二塊農田）或搬到別格…")
		case len(hives) > 0:
			holder = p.f("🐝 把蜂箱搬到別格（%s 金幣，蜂蜜保留）…", money(beehive.MoveFee()))
		}
		if pages > 1 {
			holder += p.f("（第 %d／%d 頁）", page+1, pages)
		}
		p.selectMenu(holder, opts, func(ctx context.Context, it ui.Interaction, value string) error {
			if turnPage(value, &p.hivePage, pages) {
				p.refresh(ctx, it, "", nil, p.s("重繪"), time.Time{})
				return nil
			}
			n, ok := parseDigits(value)
			if !ok {
				return nil
			}
			p.act(ctx, it, p.call("place_beehive", func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().PlaceBeehive(ctx, p.playerID, n)
			}), actOpts{})
			return nil
		}, 1, "")
	}
	p.nav(p.s("回農田"), "plots", btn{emoji: "🌱", row: 4})
	p.navBack(4)
	return e, nil
}
