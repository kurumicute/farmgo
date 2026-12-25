// Package events 限時全服事件的資料存取（對應 Python app/repositories/events.py）。
package events

import (
	"context"
	"time"

	"farmgm/internal/db"
	"farmgm/internal/db/models"
	eventrules "farmgm/internal/game/events"
)

// ListAll 全部事件（ID 由新到舊）。
func ListAll(ctx context.Context, t *db.Tx) ([]models.GameEvent, error) {
	return db.QueryStructs[models.GameEvent](ctx, t, "SELECT * FROM game_events ORDER BY id DESC")
}

// Get 依 ID 取得（forUpdate 預設 false）。
func Get(ctx context.Context, t *db.Tx, eventID int64, forUpdate bool) (*models.GameEvent, error) {
	sql := "SELECT * FROM game_events WHERE id = $1"
	if forUpdate {
		sql += " FOR UPDATE"
	}
	return db.QueryStruct[models.GameEvent](ctx, t, sql, eventID)
}

// Enabled 啟用的事件（不管現在是不是在時段內）。回傳規則套件用的 *events.Event。
func Enabled(ctx context.Context, t *db.Tx) ([]*eventrules.Event, error) {
	rows, err := db.QueryStructs[models.GameEvent](ctx, t, "SELECT * FROM game_events WHERE enabled IS TRUE ORDER BY id")
	if err != nil {
		return nil, err
	}
	out := make([]*eventrules.Event, len(rows))
	for i := range rows {
		out[i] = ToRule(&rows[i])
	}
	return out, nil
}

// Active 目前生效中的事件（事件數量少，先取出啟用的事件再判斷時段）。
func Active(ctx context.Context, t *db.Tx, now time.Time) ([]*eventrules.Event, error) {
	list, err := Enabled(ctx, t)
	return eventrules.ActiveAt(list, now), err
}

// ToRule 把資料列轉成規則套件的事件。
func ToRule(g *models.GameEvent) *eventrules.Event {
	return &eventrules.Event{
		ID: g.ID, Name: g.Name, Description: g.Description, CropTypeID: g.CropTypeID,
		SellPricePct: g.SellPricePct, GrowReductionPct: g.GrowReductionPct, QualityBonusBP: g.QualityBonusBP,
		MutationBonusBP: g.MutationBonusBP, HarvestBonusPct: g.HarvestBonusPct, FreeWater: g.FreeWater,
		HarvestLoss: g.HarvestLoss, CraftCutPct: g.CraftCutPct, StudyCutPct: g.LabTimePct, FishLuckBP: g.FishLuckBP, ScheduleType: g.ScheduleType, StartsAt: g.StartsAt, EndsAt: g.EndsAt,
		StartMinute: g.StartMinute, EndMinute: g.EndMinute, Weekdays: g.Weekdays, Enabled: g.Enabled,
		CreatedBy: g.CreatedBy, UpdatedAt: g.UpdatedAt,
	}
}
