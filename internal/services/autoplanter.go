package services

// 自動播種機-改的設定（Go 版新增，2026-12-19 使用者要求，仿照自動販售機的設定頁）：
//   - 要種哪些作物：記在 farm_tools.settings 的 skip_crops（不種的作物代碼）。記「不種的」而不是「要種的」，
//     之後新拿到的作物預設會種。特殊種子和背包的一般種子都只種有勾選的作物。
//   - 鎖定的特殊種子：記在 keep_seeds（種子 ID），播種機不會種這些種子，玩家可以留著育苗、雜交。
//     種子種下、丟棄或送人後，下次儲存時從清單移除。
// 一般的自動播種機沒有這些設定，照舊隨機種背包的一般種子。

import (
	"context"
	"slices"
	"strings"

	"farmgm/internal/db"
	"farmgm/internal/db/models"
	"farmgm/internal/game/balance"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/rules"
	"farmgm/internal/repositories/crops"
	"farmgm/internal/repositories/inventory"
	"farmgm/internal/repositories/items"
	labrepo "farmgm/internal/repositories/seedlab"
)

const (
	planterSkipKey = "skip_crops"
	planterKeepKey = "keep_seeds"
)

// AutoPlanterView 自動播種機-改的設定頁。
type AutoPlanterView struct {
	Owned, Enabled bool
	All            bool             // 沒有不種的作物
	Options        []AutoSellOption // 有種子的作物（背包的一般種子、種子庫的特殊種子）與設成不種的作物；Selected = 會種
	Locked         []LabSeedView    // 鎖定（不會被種）的特殊種子
}

// planterSkip 不種的作物代碼。
func planterSkip(tool *models.FarmTool) []string {
	raw, _ := tool.Settings[planterSkipKey].([]any)
	out := make([]string, 0, len(raw))
	for _, v := range raw {
		if s, ok := v.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// planterKeep 鎖定的特殊種子 ID。
func planterKeep(tool *models.FarmTool) map[int64]bool {
	raw, _ := tool.Settings[planterKeepKey].([]any)
	out := make(map[int64]bool, len(raw))
	for _, v := range raw {
		if n, ok := toInt(v); ok {
			out[int64(n)] = true
		}
	}
	return out
}

// planterPlus 自動播種機-改（沒有時為 nil）。
func planterPlus(ctx context.Context, t *db.Tx, farmID int64) (*models.FarmTool, error) {
	return items.GetTool(ctx, t, farmID, balance.ToolAutoPlanterPlus)
}

func (s *GameService) ownedPlanterPlus(ctx context.Context, t *db.Tx, farmID int64) (*models.FarmTool, error) {
	tool, err := planterPlus(ctx, t, farmID)
	if err == nil && tool == nil {
		err = gameerr.NotFoundf("你還沒有自動播種機-改。")
	}
	return tool, err
}

// planterOptions 設定頁的作物選單（依作物順序）：背包有一般種子、種子庫有特殊種子的作物，加上已經設成不種的作物。
func (s *GameService) planterOptions(ctx context.Context, t *db.Tx, farmID int64, skip []string) ([]AutoSellOption, error) {
	all, err := crops.ListAll(ctx, t, false)
	if err != nil {
		return nil, err
	}
	have := map[string]bool{}
	inv, err := inventory.ListItems(ctx, t, farmID)
	if err != nil {
		return nil, err
	}
	for _, x := range inv {
		if x.Quantity > 0 && x.Quality == "normal" && x.Mutation == "none" {
			have[x.ItemCode] = true
		}
	}
	seeds, err := labrepo.ListSeeds(ctx, t, farmID)
	if err != nil {
		return nil, err
	}
	for _, x := range seeds {
		have[rules.SeedItemCode(x.CropCode)] = true
	}
	var out []AutoSellOption
	for _, c := range all {
		skipped := slices.Contains(skip, c.Code)
		if skipped || (c.Active && have[rules.SeedItemCode(c.Code)]) {
			out = append(out, AutoSellOption{Code: c.Code, Name: c.Name, Selected: !skipped})
		}
	}
	return out, nil
}

// AutoPlanter 自動播種機-改的設定頁（沒有時 Owned 為 false）。
func (s *GameService) AutoPlanter(ctx context.Context, playerID int64) (AutoPlanterView, error) {
	return inTx(ctx, s, func(t *db.Tx) (AutoPlanterView, error) {
		farm, err := s.farmOf(ctx, t, playerID)
		if err != nil {
			return AutoPlanterView{}, err
		}
		tool, err := planterPlus(ctx, t, farm.ID)
		if err != nil || tool == nil {
			return AutoPlanterView{}, err
		}
		skip := planterSkip(tool)
		v := AutoPlanterView{Owned: true, Enabled: tool.Enabled, All: len(skip) == 0}
		if v.Options, err = s.planterOptions(ctx, t, farm.ID, skip); err != nil {
			return v, err
		}
		keep := planterKeep(tool)
		if len(keep) == 0 {
			return v, nil
		}
		cropsByCode, err := s.cropMap(ctx, t)
		if err != nil {
			return v, err
		}
		seeds, err := labrepo.ListSeeds(ctx, t, farm.ID)
		if err != nil {
			return v, err
		}
		for i := range seeds {
			if keep[seeds[i].ID] {
				v.Locked = append(v.Locked, seedView(&seeds[i], cropsByCode))
			}
		}
		return v, nil
	})
}

// saveToolSettings 把設定寫回 farm_tools.settings（複製一份再改，不動到其他設定）。
func saveToolSettings(ctx context.Context, t *db.Tx, tool *models.FarmTool, change func(map[string]any)) error {
	settings := map[string]any{}
	for k, v := range tool.Settings {
		settings[k] = v
	}
	change(settings)
	if len(settings) == 0 {
		settings = nil
	}
	_, err := db.UpdateByID(ctx, t, models.TableFarmTool, tool.ID, db.C("settings", settings))
	return err
}

// SetAutoPlanterCrops 設定自動播種機-改要種哪些作物。codes：勾選的作物；shown：畫面上這一頁列出的作物，沒列出的
// （別頁的、打開畫面之後才拿到的）照原本的設定，nil 表示全部都列出了。
// 2026-12-29 修正：原本選單只列前 25 種，儲存時沒列出來的作物都被當成不種。
func (s *GameService) SetAutoPlanterCrops(ctx context.Context, playerID int64, codes, shown []string) (ActionResult, error) {
	return inTx(ctx, s, func(t *db.Tx) (ActionResult, error) {
		farm, err := s.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		tool, err := s.ownedPlanterPlus(ctx, t, farm.ID)
		if err != nil {
			return ActionResult{}, err
		}
		old := planterSkip(tool)
		options, err := s.planterOptions(ctx, t, farm.ID, old)
		if err != nil {
			return ActionResult{}, err
		}
		var skip, names []string
		for _, o := range options {
			picked := slices.Contains(codes, o.Code)
			if shown != nil && !slices.Contains(shown, o.Code) {
				picked = o.Selected
			}
			if picked {
				names = append(names, txt(ctx, o.Name))
			} else {
				skip = append(skip, o.Code)
			}
		}
		if len(names) == 0 {
			return ActionResult{}, gameerr.Validationf("請至少勾選一種作物；不想自動播種時可以到背包停用自動播種機-改。")
		}
		if err := saveToolSettings(ctx, t, tool, func(m map[string]any) {
			if len(skip) == 0 {
				delete(m, planterSkipKey)
				return
			}
			list := make([]any, len(skip))
			for i, c := range skip {
				list[i] = c
			}
			m[planterSkipKey] = list
		}); err != nil {
			return ActionResult{}, err
		}
		msg := txt(ctx, "🤖 自動播種機-改會種所有作物（之後拿到的新作物也會種）。")
		if len(skip) > 0 {
			msg = txf(ctx, "🤖 自動播種機-改只種：%s。沒勾選的作物不會種（特殊種子和一般種子都一樣）。", strings.Join(names, txt(ctx, "、")))
		}
		return result(msg, farm.Gold, 0, "", 0), nil
	})
}

// SetAutoPlanterSeedLock 鎖定（lock = true）或解除鎖定特殊種子：鎖定的種子自動播種機-改不會種。
func (s *GameService) SetAutoPlanterSeedLock(ctx context.Context, playerID int64, seedIDs []int64, lock bool) (ActionResult, error) {
	if len(seedIDs) == 0 {
		return ActionResult{}, gameerr.Validationf("請選擇種子。")
	}
	return inTx(ctx, s, func(t *db.Tx) (ActionResult, error) {
		farm, err := s.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		tool, err := s.ownedPlanterPlus(ctx, t, farm.ID)
		if err != nil {
			return ActionResult{}, err
		}
		seeds, err := labrepo.ListSeeds(ctx, t, farm.ID)
		if err != nil {
			return ActionResult{}, err
		}
		keep := planterKeep(tool)
		for _, id := range seedIDs {
			if !slices.ContainsFunc(seeds, func(x models.LabSeed) bool { return x.ID == id }) {
				return ActionResult{}, gameerr.NotFoundf("種子庫裡沒有這顆種子（可能已經種下、丟棄或送人）。")
			}
			if lock {
				keep[id] = true
			} else {
				delete(keep, id)
			}
		}
		var list []any // 依種子庫順序；已經不在種子庫的種子順便移除
		for _, x := range seeds {
			if keep[x.ID] {
				list = append(list, x.ID)
			}
		}
		if err := saveToolSettings(ctx, t, tool, func(m map[string]any) {
			if len(list) == 0 {
				delete(m, planterKeepKey)
			} else {
				m[planterKeepKey] = list
			}
		}); err != nil {
			return ActionResult{}, err
		}
		msg := txf(ctx, "🔒 已鎖定 %d 顆種子：自動播種機-改不會種下，可以留著育苗、雜交（目前共鎖定 %d 顆）。", len(seedIDs), len(list))
		if !lock {
			msg = txf(ctx, "🔓 已解除鎖定 %d 顆種子：自動播種機-改之後可能會種下（目前共鎖定 %d 顆）。", len(seedIDs), len(list))
		}
		return result(msg, farm.Gold, 0, "", 0), nil
	})
}
