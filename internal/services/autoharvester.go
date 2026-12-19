package services

// 自動收割機-改（Go 版新增，2026-12-19 使用者要求）：自動收割機的升級品（商店 200 萬，要先有自動收割機）。
// 原本的自動收割機只在玩家開啟面板時收成；「改」由背景結算定時收成，玩家不在也會收。
//   - 每座農場最多每 balance.AutoHarvestInterval（30 分鐘）收一次：上次執行的時間記在「改」的 farm_tools.settings.last_run。
//   - 只挑有成熟（或成熟後乾枯）作物的農場，每次最多 autoHarvestBatch 座，每座一筆交易。
//   - 做的事和開面板時相同（runMachineTools）：有啟用自動菇房機時先收菇床（長出什麼菇看上方農田的作物），再收成；
//     成熟後才乾枯的作物照收（以自動收割機的取得時間判斷），收成後接著自動播種機（空地空滿 1 小時才種）、自動販售機。
//   - 背景執行不發 Discord 訊息、不產生圖片。

import (
	"context"
	"log/slog"
	"time"

	"farmgm/internal/db"
	"farmgm/internal/db/models"
	"farmgm/internal/game/balance"
	"farmgm/internal/game/exploration"
	"farmgm/internal/repositories/items"
)

const (
	harvesterLastKey = "last_run"
	autoHarvestBatch = 200
)

type harvestTarget struct {
	FarmID   int64 `db:"farm_id"`
	PlayerID int64 `db:"player_id"`
}

// SettleAutoHarvesters 背景收成：回傳這次處理的農場數。
func (x *ExplorationService) SettleAutoHarvesters(ctx context.Context) (int, error) {
	now := x.now()
	targets, err := inTx(ctx, x.GameService, func(t *db.Tx) ([]harvestTarget, error) {
		return db.QueryStructs[harvestTarget](ctx, t, `
			SELECT ft.farm_id, f.player_id FROM farm_tools ft JOIN farms f ON f.id = ft.farm_id
			WHERE ft.tool_code = $1 AND ft.enabled
			  AND (ft.settings->>'last_run' IS NULL OR (ft.settings->>'last_run')::timestamptz <= $2)
			  AND EXISTS (SELECT 1 FROM farm_plots p WHERE p.farm_id = ft.farm_id AND p.crop_type_id IS NOT NULL AND p.ready_at <= $3)
			ORDER BY ft.farm_id LIMIT $4`, balance.ToolAutoHarvesterPlus, now.Add(-balance.AutoHarvestInterval), now, autoHarvestBatch)
	})
	if err != nil {
		return 0, err
	}
	done := 0
	for _, target := range targets {
		_, err := inTx(ctx, x.GameService, func(t *db.Tx) (bool, error) {
			return x.autoHarvestFarm(ctx, t, target)
		})
		if err != nil {
			if ctx.Err() != nil {
				return done, err
			}
			// 一座農場失敗不影響其他農場；記下時間，30 分鐘後再試，不會每分鐘重試
			slog.Error("自動收割機-改背景收成失敗", "farm_id", target.FarmID, "error", err)
			if _, err := inTx(ctx, x.GameService, func(t *db.Tx) (bool, error) {
				return true, x.markHarvested(ctx, t, target.FarmID, now)
			}); err != nil {
				return done, err
			}
			continue
		}
		done++
	}
	return done, nil
}

// autoHarvestFarm 一座農場的背景收成（和開面板時的自動菇房機、自動收割機相同），並記下執行時間。
func (x *ExplorationService) autoHarvestFarm(ctx context.Context, t *db.Tx, target harvestTarget) (bool, error) {
	if _, err := x.lockedFarm(ctx, t, target.PlayerID); err != nil {
		return false, err
	}
	list, err := items.ListTools(ctx, t, target.FarmID)
	if err != nil {
		return false, err
	}
	byCode := map[string]*models.FarmTool{}
	for i := range list {
		byCode[list[i].ToolCode] = &list[i]
	}
	plus := byCode[balance.ToolAutoHarvesterPlus]
	if plus == nil || !plus.Enabled {
		return false, nil
	}
	base := byCode[balance.MachineAutoHarvester] // 乾枯作物照收的判斷用自動收割機的取得時間
	if base == nil {
		base = plus
	}
	run := map[string]*models.FarmTool{balance.MachineAutoHarvester: base}
	if c := byCode[exploration.AutoCellar]; c != nil && c.Enabled {
		run[exploration.AutoCellar] = c
	}
	if _, err := x.runMachineTools(ctx, t, target.PlayerID, run); err != nil {
		return false, err
	}
	return true, x.markHarvested(ctx, t, target.FarmID, x.now())
}

// markHarvested 記下「改」這次執行的時間。
func (x *ExplorationService) markHarvested(ctx context.Context, t *db.Tx, farmID int64, at time.Time) error {
	tool, err := items.GetTool(ctx, t, farmID, balance.ToolAutoHarvesterPlus)
	if err != nil || tool == nil {
		return err
	}
	return saveToolSettings(ctx, t, tool, func(m map[string]any) { m[harvesterLastKey] = at.UTC().Format(time.RFC3339Nano) })
}
