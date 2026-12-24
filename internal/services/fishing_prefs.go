package services

// 釣魚的個人設定（2026-12-24 使用者要求）：目前只有「收竿放棄要不要按兩次確認」，每個人自己開關，預設要確認。
// 存在 farm_tools（tool_code = fishing_prefs）的 settings JSON，不需要 Migration；沒有紀錄列就是預設值。

import (
	"context"
	"maps"

	"farmgm/internal/db"
	"farmgm/internal/db/models"
)

const (
	fishPrefsTool = "fishing_prefs"
	giveUpNowKey  = "give_up_now" // true：按一次就放棄，不再確認
)

func giveUpConfirm(tool *models.FarmTool) bool {
	now, _ := toolSettings(tool)[giveUpNowKey].(bool)
	return !now
}

// SetGiveUpConfirm 開關「收竿放棄要按兩次確認」。
func (f *FishingService) SetGiveUpConfirm(ctx context.Context, playerID int64, on bool) (ActionResult, error) {
	now := f.now()
	return inTx(ctx, f.GameService, func(t *db.Tx) (ActionResult, error) {
		farm, err := f.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		tool, err := settingsTool(ctx, t, farm.ID, fishPrefsTool, true)
		if err != nil {
			return ActionResult{}, err
		}
		settings := maps.Clone(toolSettings(tool))
		if settings == nil {
			settings = map[string]any{}
		}
		settings[giveUpNowKey] = !on
		if err := saveSettingsTool(ctx, t, farm.ID, tool, fishPrefsTool, settings, now); err != nil {
			return ActionResult{}, err
		}
		msg := txt(ctx, "「收竿放棄」改成按一次就放棄，不再確認。")
		if on {
			msg = txt(ctx, "「收竿放棄」改成要按兩次確認。")
		}
		return result(msg, farm.Gold, 0, "", 0), nil
	})
}
