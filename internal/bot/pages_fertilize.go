package bot

// 面板頁面：施化肥（Go 版新增，2026-12-15 使用者要求）。
// 原本化肥選單直接放在農田頁第 2 列，和特殊種子的選單、作物篩選搶元件列（有化肥選單時篩選只能塞回種子選單第一項），
// 所以改成從農田頁的「🧪 施肥」按鈕進入這一頁：「全部施肥」一次施完（化肥不夠時剩餘時間最久的先施），
// 或在選單勾選要施肥的土地。農田頁同時有化肥可用時，蚯蚓按鈕也搬到這一頁（農田頁第 1 列只剩一個位置）。

import (
	"context"
	"fmt"

	"farmgm/internal/bot/ui"
	"farmgm/internal/game/balance"
	"farmgm/internal/game/rules"
	"farmgm/internal/services"
)

type fertilizeData struct {
	status   services.FarmStatus
	backpack services.Backpack
}

func (p *Panel) loadFertilize(ctx context.Context) (any, error) {
	var d fertilizeData
	var err error
	if d.status, err = p.svc().GetFarmStatus(ctx, p.playerID); err != nil {
		return nil, err
	}
	d.backpack, err = p.svc().GetBackpack(ctx, p.playerID)
	return d, err
}

// fertilizable 可以施化肥的土地：生長中、這次種植還沒施過。
func fertilizable(plots []services.PlotInfo) []services.PlotInfo {
	var out []services.PlotInfo
	for _, pl := range plots {
		if pl.State == rules.PlotGrowing && !pl.Fertilized {
			out = append(out, pl)
		}
	}
	return out
}

func (p *Panel) useFertilizerAll(ctx context.Context, it ui.Interaction) error {
	p.act(ctx, it, p.call("use_fertilizer_all", func(ctx context.Context) (services.ActionResult, error) {
		return p.svc().UseFertilizerAll(ctx, p.playerID)
	}), actOpts{})
	return nil
}

func (p *Panel) useEarthworm(ctx context.Context, it ui.Interaction) error {
	p.act(ctx, it, p.call("use_earthworm", func(ctx context.Context) (services.ActionResult, error) {
		return p.svc().UseEarthworm(ctx, p.playerID)
	}), actOpts{})
	return nil
}

func (p *Panel) buildFertilize(_ context.Context, data any) (*ui.Embed, error) {
	d := data.(fertilizeData)
	fert := lineQty(d.backpack.Consumables, balance.ItemFertilizer)
	worms := lineQty(d.backpack.Consumables, balance.ItemEarthworm)
	growing := fertilizable(d.status.Plots)

	e := &ui.Embed{Title: p.s("🧪 施化肥"), Color: Green}
	lines := make([]string, 0, len(growing))
	for _, pl := range growing {
		line := p.uprootLabel(pl)
		if pl.RemainingSeconds > 0 {
			line += p.t("ui.plots.fertilize_left") + services.DurationLang(p.lang, pl.RemainingSeconds, false)
		}
		lines = append(lines, "• "+line)
	}
	if len(lines) == 0 {
		lines = []string{p.s("目前沒有可以施肥的土地。")}
	}
	e.Description = sections(
		p.f("🧪 持有化肥 **%d** 個：每格剩餘的生長時間 **-%d%%**，每次種植只能施一次。", fert, balance.FertilizerPct),
		Section{Title: p.f("可以施肥的土地（%d 格）", len(growing)), Lines: lines},
	)
	n := min(len(growing), fert)
	switch {
	case len(growing) == 0:
		e.Footer = p.s("種下並澆水後的作物才能施肥。")
	case fert == 0:
		e.Footer = p.s("沒有化肥了，可以到商店購買。")
	case fert < len(growing):
		e.Footer = p.f("化肥只夠 %d 格：按「施肥」會先施剩餘時間最久的土地，也可以在選單自己勾選。", n)
	default:
		e.Footer = p.s("按「全部施肥」一次施完，或在選單勾選要施肥的土地（可以複選）。")
	}

	if n > 0 {
		opts := growing[:min(len(growing), ui.MaxOptions)]
		multi := &ui.Select{Placeholder: p.t("ui.plots.fertilize_placeholder", "have", fert, "pct", balance.FertilizerPct),
			Row: 0, MinValues: 1, MaxValues: min(len(opts), fert),
			OnSelectMany: func(ctx context.Context, it ui.Interaction, values []string) error {
				plots := make([]int, 0, len(values))
				for _, v := range values {
					if n, ok := parseDigits(v); ok {
						plots = append(plots, n)
					}
				}
				p.act(ctx, it, p.call("use_fertilizer", func(ctx context.Context) (services.ActionResult, error) {
					return p.svc().UseFertilizerPlots(ctx, p.playerID, plots)
				}), actOpts{})
				return nil
			}}
		for _, pl := range opts {
			desc := p.t("ui.plots.fertilize_desc", "pct", balance.FertilizerPct)
			if pl.RemainingSeconds > 0 {
				desc += p.t("ui.plots.fertilize_left") + services.DurationLang(p.lang, pl.RemainingSeconds, false)
			}
			multi.Options = append(multi.Options, ui.SelectOption{Label: cut(fmt.Sprintf("#%d %s", pl.PlotNumber,
				services.CropName(p.lang, deref(pl.CropCode), p.s(deref(pl.CropName)))), 100),
				Value: fmt.Sprint(pl.PlotNumber), Emoji: "🧪", Description: cut(desc, 100)})
		}
		p.add(multi)
		label := p.f("全部施肥（%d 格）", n)
		if n < len(growing) {
			label = p.f("施肥 %d 格（化肥只有 %d 個）", n, fert)
		}
		p.button(label, p.useFertilizerAll, btn{emoji: "🧪", style: ui.Success, row: 1})
	}
	if worms > 0 {
		p.button(p.t("ui.plots.earthworm", "n", worms), p.useEarthworm, btn{emoji: "🪱", row: 1})
	}
	p.nav(p.s("回農田"), "plots", btn{emoji: "🌱", row: 2})
	p.navBack(2)
	return e, nil
}
