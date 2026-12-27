package services

// 只要珍稀鏟（Go 版新增，2026-12-27 使用者要求）：商店的永久工具（10 萬），設定要留下哪些品質、特殊變種，
// 按一下就把農田上不符合的作物一次剷掉。
//   - 作物的品質、變種在播種當下就決定了（plantWith），所以還沒澆水、生長中的都能判斷。
//   - 符合任一項就留下；乾枯的一律剷掉；成熟的不剷（收成有東西拿，剷掉只有損失）。
//   - 和「🪓 剷除作物」一樣不退種子、交易記成 clear，剷完不觸發自動播種機。
//   - 預設留下稀有、傳說、全部特殊變種，以及用特殊種子種的（種子只能用一次）。設定記在 farm_tools.settings 的 keep。

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"farmgm/internal/db"
	"farmgm/internal/db/models"
	"farmgm/internal/game/balance"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/rules"
	"farmgm/internal/repositories/farms"
	"farmgm/internal/repositories/items"
)

const (
	shovelKeepKey = "keep"
	// ShovelKeepLab 留下的條件「用特殊種子種的」。
	ShovelKeepLab = "lab"
)

// ShovelChoices 只要珍稀鏟可以選擇留下的：各品質（不含普通）、各特殊變種（不含無）、特殊種子種的。
func ShovelChoices() []AutoSellOption {
	var out []AutoSellOption
	for _, q := range balance.QualityOrder[1:] {
		out = append(out, AutoSellOption{Code: "q:" + q, Name: balance.Qualities[q] + "品質"})
	}
	for _, m := range balance.MutationOrder[1:] {
		out = append(out, AutoSellOption{Code: "m:" + m, Name: balance.Mutations[m]})
	}
	return append(out, AutoSellOption{Code: ShovelKeepLab, Name: "用特殊種子種的"})
}

// shovelKeep 要留下的條件；沒有設定過時是預設：除了優良品質以外都留。
func shovelKeep(tool *models.FarmTool) []string {
	raw, ok := tool.Settings[shovelKeepKey].([]any)
	var out []string
	for _, c := range ShovelChoices() {
		if (!ok && c.Code != "q:good") || slices.Contains(raw, any(c.Code)) {
			out = append(out, c.Code)
		}
	}
	return out
}

// shovelPlan 依設定分類農田上的作物。
type shovelPlan struct {
	Uproot      []*models.FarmPlot // 要剷掉的土地
	Kept, Ready int                // 留下的（不含成熟的）、成熟而不剷的
	Lab         int                // 要剷掉的裡面，用特殊種子種的
}

func planShovel(plots []farms.PlotWithCrop, keep []string, now time.Time) shovelPlan {
	var out shovelPlan
	for i := range plots {
		p := &plots[i].FarmPlot
		state := rules.PlotStateAt(p.CropTypeID, p.WateredAt, p.ReadyAt, now)
		switch state {
		case rules.PlotEmpty:
			continue
		case rules.PlotReady:
			out.Ready++
			continue
		}
		special := p.Quality != nil && slices.Contains(keep, "q:"+*p.Quality) ||
			p.Mutation != nil && slices.Contains(keep, "m:"+*p.Mutation) ||
			p.LabSeedID != nil && slices.Contains(keep, ShovelKeepLab)
		if special && state != rules.PlotWithered {
			out.Kept++
			continue
		}
		out.Uproot = append(out.Uproot, p)
		if p.LabSeedID != nil {
			out.Lab++
		}
	}
	return out
}

// RareShovelView 只要珍稀鏟的設定，與現在按下去會剷掉哪些。
type RareShovelView struct {
	Owned       bool
	Options     []AutoSellOption // Selected = 留下
	Uproot      []int            // 會剷掉的土地
	Kept, Ready int
	Lab         int // 會剷掉的裡面，用特殊種子種的
}

// RareShovel 只要珍稀鏟的設定與預覽（沒有時 Owned 為 false）。
func (s *GameService) RareShovel(ctx context.Context, playerID int64) (RareShovelView, error) {
	return inTx(ctx, s, func(t *db.Tx) (RareShovelView, error) {
		farm, err := s.farmOf(ctx, t, playerID)
		if err != nil {
			return RareShovelView{}, err
		}
		tool, err := items.GetTool(ctx, t, farm.ID, balance.ToolRareShovel)
		if err != nil || tool == nil {
			return RareShovelView{}, err
		}
		plots, err := farms.ListPlots(ctx, t, farm.ID, false)
		if err != nil {
			return RareShovelView{}, err
		}
		keep := shovelKeep(tool)
		plan := planShovel(plots, keep, s.now())
		v := RareShovelView{Owned: true, Options: ShovelChoices(), Kept: plan.Kept, Ready: plan.Ready, Lab: plan.Lab}
		for _, p := range plan.Uproot {
			v.Uproot = append(v.Uproot, p.PlotNumber)
		}
		for i := range v.Options {
			v.Options[i].Selected = slices.Contains(keep, v.Options[i].Code)
		}
		return v, nil
	})
}

func (s *GameService) ownedShovel(ctx context.Context, t *db.Tx, farmID int64) (*models.FarmTool, error) {
	tool, err := items.GetTool(ctx, t, farmID, balance.ToolRareShovel)
	if err == nil && tool == nil {
		err = gameerr.NotFoundf("你還沒有只要珍稀鏟。")
	}
	return tool, err
}

// SetRareShovelKeep 設定要留下哪些品質、特殊變種（至少一項）。
func (s *GameService) SetRareShovelKeep(ctx context.Context, playerID int64, codes []string) (ActionResult, error) {
	return inTx(ctx, s, func(t *db.Tx) (ActionResult, error) {
		farm, err := s.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		tool, err := s.ownedShovel(ctx, t, farm.ID)
		if err != nil {
			return ActionResult{}, err
		}
		var picked []any
		var names []string
		for _, c := range ShovelChoices() {
			if slices.Contains(codes, c.Code) {
				picked = append(picked, c.Code)
				names = append(names, txt(ctx, c.Name))
			}
		}
		if len(picked) == 0 {
			return ActionResult{}, gameerr.Validationf("至少要選一種留下的品質或特殊變種。")
		}
		if err := saveToolSettings(ctx, t, tool, func(m map[string]any) { m[shovelKeepKey] = picked }); err != nil {
			return ActionResult{}, err
		}
		return result(txf(ctx, "⛏️ 只要珍稀鏟會留下：%s，其他的按「一次剷掉」就剷光。", strings.Join(names, txt(ctx, "、"))), farm.Gold, 0, "", 0), nil
	})
}

// UseRareShovel 一次剷掉不符合設定的作物（依按下當時的農田判斷）。
func (s *GameService) UseRareShovel(ctx context.Context, playerID int64) (ActionResult, error) {
	return inTx(ctx, s, func(t *db.Tx) (ActionResult, error) {
		farm, err := s.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		tool, err := s.ownedShovel(ctx, t, farm.ID)
		if err != nil {
			return ActionResult{}, err
		}
		plots, err := farms.ListPlots(ctx, t, farm.ID, true)
		if err != nil {
			return ActionResult{}, err
		}
		plan := planShovel(plots, shovelKeep(tool), s.now())
		if len(plan.Uproot) == 0 {
			return ActionResult{}, gameerr.Validationf("現在沒有要剷掉的作物。")
		}
		done, err := s.uprootPlots(ctx, t, farm, plan.Uproot)
		if err != nil {
			return ActionResult{}, err
		}
		count := map[string]int{}
		var order []string
		for _, d := range done {
			if count[d.Crop] == 0 {
				order = append(order, d.Crop)
			}
			count[d.Crop]++
		}
		parts := make([]string, len(order))
		for i, name := range order {
			parts[i] = fmt.Sprintf("%s×%d", txt(ctx, name), count[name])
		}
		return result(txf(ctx, "⛏️ 一次剷掉 %d 格（%s），土地恢復為空地，不退種子。", len(done), strings.Join(parts, txt(ctx, "、"))),
			farm.Gold, 0, "", len(done)), nil
	})
}
