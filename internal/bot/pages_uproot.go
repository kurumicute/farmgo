package bot

// 面板頁面：剷除作物（Go 版新增，2026-12-06 使用者要求：按「收成並重種」不小心重種了西瓜，想剷掉改種別的）。
// 從「🌱 農田」頁進入（沒有乾枯作物時「🥀 清除乾枯」換成「🪓 剷除作物」）。勾選土地後要再按一次紅色的確認按鈕才會剷除；
// 剷除一律不退種子。
// 有「⛏️ 只要珍稀鏟」（2026-12-27 使用者要求）時，上面多一個選單選要留下的品質、特殊變種，和一次剷掉的按鈕。

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"farmgm/internal/bot/ui"
	"farmgm/internal/game/balance"
	"farmgm/internal/game/rules"
	"farmgm/internal/services"
)

type uprootData struct {
	status services.FarmStatus
	shovel services.RareShovelView
}

func (p *Panel) loadUproot(ctx context.Context) (any, error) {
	var d uprootData
	var err error
	if d.status, err = p.svc().GetFarmStatus(ctx, p.playerID); err != nil {
		return nil, err
	}
	d.shovel, err = p.svc().RareShovel(ctx, p.playerID)
	return d, err
}

// uprootLabel 選項與確認文字裡的一格：「#3 🍉 西瓜（生長中）」。
func (p *Panel) uprootLabel(pl services.PlotInfo) string {
	name := services.CropName(p.lang, deref(pl.CropCode), p.s(deref(pl.CropName)))
	return fmt.Sprintf("#%d %s %s（%s）", pl.PlotNumber, cropEmoji(deref(pl.CropCode)), name, p.s(rules.PlotStateLabels[pl.State]))
}

func (p *Panel) buildUproot(_ context.Context, data any) (*ui.Embed, error) {
	d := data.(uprootData)
	s, shovel := d.status, d.shovel
	var planted []services.PlotInfo
	for _, pl := range s.Plots {
		if pl.State != rules.PlotEmpty && pl.CropCode != nil {
			planted = append(planted, pl)
		}
	}
	// 勾選的土地只留還有作物的（別的地方收成或剷掉了就拿掉）
	p.uprootSel = slices.DeleteFunc(p.uprootSel, func(n int) bool {
		return !slices.ContainsFunc(planted, func(pl services.PlotInfo) bool { return pl.PlotNumber == n })
	})
	e := &ui.Embed{Title: p.s("🪓 剷除作物"), Color: Green}
	parts := []any{
		p.s("把種錯的作物剷掉，土地恢復為空地，就能改種別的。\n⚠️ 剷除後作物直接消失，**不退種子**，成熟的作物也不會收成（要收成請先回農田按「收成」）。"),
		Section{Title: p.s("目前的農田"), Lines: plotLines(p.lang, s.Plots, true)},
	}
	row := 0 // 勾選土地的選單放第幾列（有只要珍稀鏟時，前兩列是鏟子的）
	if shovel.Owned {
		row = 2
		parts = append(parts, Section{Title: p.s("⛏️ 只要珍稀鏟"), Lines: p.shovelLines(shovel, planted)})
		p.shovelControls(shovel)
	} else {
		parts = append(parts, p.f("⛏️ 商店的「只要珍稀鏟」（%s 金）可以選要留下的品質和特殊變種，其他的一次剷掉。",
			money(balance.ItemPrice(balance.ToolRareShovel))))
	}
	if len(p.uprootSel) > 0 {
		var lines []string
		for _, pl := range planted {
			if slices.Contains(p.uprootSel, pl.PlotNumber) {
				lines = append(lines, "• "+p.uprootLabel(pl))
			}
		}
		parts = append(parts, Section{Title: p.f("要剷除的 %d 格", len(p.uprootSel)), Lines: lines})
	}
	e.Description = sections(parts...)
	if len(planted) == 0 {
		e.Footer = p.s("農田上沒有作物可以剷除。")
	} else if len(p.uprootSel) == 0 && shovel.Owned {
		e.Footer = p.s("按「一次剷掉」剷光不要的作物，或在下面的選單自己勾選土地。剷除後不能復原，也不退種子。")
	} else if len(p.uprootSel) == 0 {
		e.Footer = p.s("在下面的選單勾選要剷除的土地（可以複選）。")
	} else {
		e.Footer = p.s("確認無誤後按紅色的「確定剷除」。剷除後不能復原，也不退種子。")
	}

	if len(planted) > 0 {
		all := make([]option, 0, len(planted))
		for _, pl := range planted {
			desc := p.s(rules.PlotStateLabels[pl.State])
			if pl.State == rules.PlotGrowing && pl.RemainingSeconds > 0 {
				desc += p.t("ui.plots.fertilize_left") + services.DurationLang(p.lang, pl.RemainingSeconds, false)
			}
			name := services.CropName(p.lang, deref(pl.CropCode), p.s(deref(pl.CropName)))
			all = append(all, option{fmt.Sprintf("#%d %s", pl.PlotNumber, name), fmt.Sprint(pl.PlotNumber), desc, cropEmoji(deref(pl.CropCode))})
		}
		opts, page, pages := pagedOptions(all, p.uprootPage)
		p.uprootPage = page
		holder := p.s("🪓 勾選要剷除的土地（可複選）…")
		if pages > 1 {
			holder = p.f("🪓 勾選要剷除的土地（第 %d／%d 頁）…", page+1, pages)
		}
		real := 0
		for _, o := range opts {
			if o.value != pagePrev && o.value != pageNext {
				real++
			}
		}
		multi := &ui.Select{Placeholder: holder, Row: row, MinValues: 1, MaxValues: len(opts),
			OnSelectMany: func(ctx context.Context, it ui.Interaction, values []string) error {
				var nums []int
				turn := ""
				for _, v := range values {
					if v == pagePrev || v == pageNext {
						turn = v
					} else if n, ok := parseDigits(v); ok {
						nums = append(nums, n)
					}
				}
				if len(nums) == 0 {
					turnPage(turn, &p.uprootPage, pages)
				} else {
					// 這一頁的選擇取代這一頁原本勾的，其他頁勾的保留
					p.uprootSel = slices.DeleteFunc(p.uprootSel, func(n int) bool {
						return slices.ContainsFunc(opts, func(o option) bool { return o.value == fmt.Sprint(n) })
					})
					p.uprootSel = append(p.uprootSel, nums...)
					slices.Sort(p.uprootSel)
				}
				p.refresh(ctx, it, "", nil, p.s("重繪"), time.Time{})
				return nil
			}}
		if real == 0 {
			multi.MaxValues = 1
		}
		for _, o := range opts {
			multi.Options = append(multi.Options, ui.SelectOption{Label: cut(o.label, 100), Value: o.value,
				Emoji: o.emoji, Description: cut(o.desc, 100), Default: slices.Contains(p.uprootSel, func() int { n, _ := parseDigits(o.value); return n }())})
		}
		p.add(multi)
	}
	if n := len(p.uprootSel); n > 0 {
		sel := slices.Clone(p.uprootSel)
		p.button(p.f("確定剷除 %d 格（不退種子）", n), func(ctx context.Context, it ui.Interaction) error {
			p.uprootSel = nil
			p.act(ctx, it, p.call("uproot_plots", func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().UprootPlots(ctx, p.playerID, sel)
			}), actOpts{noProgress: true})
			return nil
		}, btn{emoji: "🪓", style: ui.Danger, row: row + 1})
		p.button(p.s("取消勾選"), func(ctx context.Context, it ui.Interaction) error {
			p.uprootSel = nil
			p.refresh(ctx, it, "", nil, p.s("重繪"), time.Time{})
			return nil
		}, btn{emoji: "↩️", row: row + 1})
	}
	p.nav(p.s("回農田"), "plots", btn{emoji: "🌱", row: row + 2})
	p.navBack(row + 2)
	return e, nil
}

// shovelLines 只要珍稀鏟：留下哪些、會剷掉哪些。
func (p *Panel) shovelLines(v services.RareShovelView, planted []services.PlotInfo) []string {
	var keep []string
	for _, o := range v.Options {
		if o.Selected {
			keep = append(keep, p.s(o.Name))
		}
	}
	lines := []string{p.f("留下：%s", strings.Join(keep, p.s("、")))}
	// 同一種作物合成一行：「🌾 小麥 ×3（#1、#2、#5）」
	nums := map[string][]string{}
	var order []services.PlotInfo
	for _, pl := range planted {
		if !slices.Contains(v.Uproot, pl.PlotNumber) {
			continue
		}
		code := deref(pl.CropCode)
		if nums[code] == nil {
			order = append(order, pl)
		}
		nums[code] = append(nums[code], fmt.Sprintf("#%d", pl.PlotNumber))
	}
	if len(order) == 0 {
		lines = append(lines, p.s("現在沒有要剷掉的作物。"))
	} else {
		lines = append(lines, p.f("會剷掉 **%d** 格：", len(v.Uproot)))
	}
	for _, pl := range order {
		list := nums[deref(pl.CropCode)]
		lines = append(lines, p.f("• %s %s ×%d（%s）", cropEmoji(deref(pl.CropCode)),
			services.CropName(p.lang, deref(pl.CropCode), p.s(deref(pl.CropName))), len(list), strings.Join(list, p.s("、"))))
	}
	if v.Lab > 0 {
		lines = append(lines, p.f("⚠️ 其中 %d 格是用特殊種子種的，剷掉種子就沒了。", v.Lab))
	}
	if v.Ready > 0 {
		lines = append(lines, p.f("🧺 成熟的 %d 格不會剷，請回農田收成。", v.Ready))
	}
	return lines
}

// shovelControls 只要珍稀鏟的兩列：要留下哪些（可複選）、一次剷掉。
func (p *Panel) shovelControls(v services.RareShovelView) {
	keep := &ui.Select{Placeholder: p.s("⛏️ 要留下哪些品質、特殊變種（可複選）…"), Row: 0, MinValues: 1, MaxValues: len(v.Options),
		OnSelectMany: func(ctx context.Context, it ui.Interaction, values []string) error {
			p.act(ctx, it, p.call("set_rare_shovel_keep", func(ctx context.Context) (services.ActionResult, error) {
				return p.svc().SetRareShovelKeep(ctx, p.playerID, values)
			}), actOpts{})
			return nil
		}}
	for _, o := range v.Options {
		emoji := keepEmoji(o.Code)
		if o.Code == services.ShovelKeepLab {
			emoji = "🧪"
		}
		keep.Options = append(keep.Options, ui.SelectOption{Label: p.f("留下%s", p.s(o.Name)), Value: o.Code, Emoji: emoji, Default: o.Selected})
	}
	p.add(keep)
	label := p.f("一次剷掉 %d 格（不退種子）", len(v.Uproot))
	if len(v.Uproot) == 0 {
		label = p.s("沒有要剷掉的作物")
	}
	p.button(label, func(ctx context.Context, it ui.Interaction) error {
		p.act(ctx, it, p.call("use_rare_shovel", func(ctx context.Context) (services.ActionResult, error) {
			return p.svc().UseRareShovel(ctx, p.playerID)
		}), actOpts{noProgress: true})
		return nil
	}, btn{emoji: "⛏️", style: ui.Danger, row: 1, disabled: len(v.Uproot) == 0})
}
