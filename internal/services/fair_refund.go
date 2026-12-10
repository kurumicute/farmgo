package services

import (
	"context"
	"fmt"
	"slices"

	"farmgm/internal/db"
	"farmgm/internal/db/models"
	"farmgm/internal/game/rules"
	"farmgm/internal/repositories/farms"
	"farmgm/internal/repositories/inventory"
)

// 品評會（Go 版新增，2026-11-20，Migration 0048）已在 2026-12-10 停辦：面板入口、報名、投票與結算都已移除。
// fair_entries／fair_votes 資料表與 fair_entry／fair_reward 交易類型保留（舊的交易紀錄仍會用到）。
// 停辦時還沒結算（status = 'active'）的報名，由背景結算退回報名費與作品，並改成 refunded。

// RefundActiveFairs 退回所有還沒結算的品評會報名；回傳退回的件數。
func (s *GameService) RefundActiveFairs(ctx context.Context) (int, error) {
	groupIDs, err := inTx(ctx, s, func(t *db.Tx) ([]int64, error) {
		return db.QueryValues[int64](ctx, t, "SELECT DISTINCT group_id FROM fair_entries WHERE status = 'active' ORDER BY group_id")
	})
	if err != nil {
		return 0, err
	}
	total := 0
	for _, gid := range groupIDs {
		n, err := inTx(ctx, s, func(t *db.Tx) (int, error) { return s.refundFairGroup(ctx, t, gid) })
		if err != nil {
			return total, err
		}
		total += n
	}
	return total, nil
}

func (s *GameService) refundFairGroup(ctx context.Context, t *db.Tx, groupID int64) (int, error) {
	entries, err := db.QueryStructs[models.FairEntry](ctx, t,
		"SELECT * FROM fair_entries WHERE group_id = $1 AND status = 'active' ORDER BY id FOR UPDATE", groupID)
	if err != nil || len(entries) == 0 {
		return 0, err
	}
	// 依農場 ID 由小到大鎖定（和其他同時改多座農場的操作一樣，避免死結）
	ids := make([]int64, 0, len(entries))
	for _, e := range entries {
		ids = append(ids, e.FarmID)
	}
	slices.Sort(ids)
	locked := map[int64]*models.Farm{}
	for _, id := range slices.Compact(ids) {
		f, err := farms.GetByID(ctx, t, id, true)
		if err != nil {
			return 0, err
		}
		locked[id] = f
	}
	now := s.now()
	for _, e := range entries {
		if f := locked[e.FarmID]; f != nil { // nil：農場已被刪除
			if err := inventory.Add(ctx, t, f.ID, e.ItemCode, 1, e.Quality, e.Mutation); err != nil {
				return 0, err
			}
			f.Gold += e.Fee
			if err := s.saveFarm(ctx, t, f, db.C("gold", f.Gold)); err != nil {
				return 0, err
			}
			r := ctxGroup(groupID)
			r.GoldDelta, r.ItemCode, r.Quantity, r.Quality, r.Mutation = e.Fee, e.ItemCode, 1, e.Quality, e.Mutation
			if err := s.record(ctx, t, f, rules.EvFairReward,
				truncRunes(fmt.Sprintf("品評會停辦：退回報名費 %d 與作品 %s", e.Fee, e.ItemName), 200), r); err != nil {
				return 0, err
			}
		}
		if _, err := t.Exec(ctx, "UPDATE fair_entries SET status = 'refunded', settled_at = $2 WHERE id = $1",
			e.ID, now); err != nil {
			return 0, err
		}
	}
	return len(entries), nil
}
