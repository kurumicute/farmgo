package services

// 訂單直接顯示在相關頁面（2026-12-24 使用者要求）：NPC 訂單與群組合作訂單要的作物列在農田頁，
// 加工品、動物產品、菇類列在加工頁，不用再打開訂單頁才知道要種什麼、做什麼。交貨仍在訂單頁。

import (
	"context"
	"slices"
	"time"

	"farmgm/internal/db"
	"farmgm/internal/db/models"
	"farmgm/internal/game/npcorder"
	"farmgm/internal/repositories/catalog"
	"farmgm/internal/repositories/crops"
)

// OrderHint 訂單還要的一種物品。
type OrderHint struct {
	NPC     npcorder.NPC // 合作訂單時是空的
	Group   bool         // 群組合作訂單
	Name    string
	Qty     int  // NPC 訂單：要幾個；合作訂單：大家合計還差幾個（都以普通品質計）
	Have    int  // 持有幾個（可以交的，所有品質）
	Enough  bool // 這種物品夠了（合作訂單：手上有可以交的）
	Ready   bool // 整張訂單現在就能交
	Expires time.Time
}

// OrderHints 依頁面分好的訂單提示。
type OrderHints struct {
	Crops []OrderHint // 作物（農田頁）
	Goods []OrderHint // 加工品、動物產品、菇類（加工頁）
}

// currentOrders 目前的 NPC 訂單：有逾時或到了補單時間才鎖定農場並寫回。create 為 false 時，還沒打開過訂單頁的玩家不會建立訂單。
func (r *RanchService) currentOrders(ctx context.Context, t *db.Tx, playerID int64, farm *models.Farm, create bool) (npcorder.State, error) {
	now := r.now()
	tool, err := settingsTool(ctx, t, farm.ID, npcorder.ToolCode, false)
	if err != nil || (tool == nil && !create) {
		return npcorder.State{}, err
	}
	st := npcorder.Parse(toolSettings(tool))
	expired := slices.ContainsFunc(st.Orders, func(o npcorder.Order) bool { return !now.Before(o.Expires) })
	if !expired && now.Before(st.RefillAt) {
		return st, nil
	}
	if farm, err = r.lockedFarm(ctx, t, playerID); err != nil {
		return st, err
	}
	if tool, st, _, err = r.lockedOrders(ctx, t, farm); err != nil {
		return st, err
	}
	return st, r.saveOrders(ctx, t, farm.ID, tool, st)
}

// OrderHints 這位玩家的 NPC 訂單、以及目前群組進行中的合作訂單還要什麼（groupID 為 nil 時不看合作訂單）。
func (r *RanchService) OrderHints(ctx context.Context, playerID int64, groupID *int64) (OrderHints, error) {
	return inTx(ctx, r.GameService, func(t *db.Tx) (OrderHints, error) {
		var out OrderHints
		farm, err := r.farmOf(ctx, t, playerID)
		if err != nil {
			return out, err
		}
		st, err := r.currentOrders(ctx, t, playerID, farm, false)
		if err != nil {
			return out, err
		}
		var group *groupOrderRow
		if groupID != nil {
			if group, err = db.QueryStruct[groupOrderRow](ctx, t, "SELECT "+groupOrderCols+` FROM group_orders
				WHERE group_id = $1 AND status = 'open' AND expires_at > $2`, *groupID, r.now()); err != nil {
				return out, err
			}
		}
		var codes []string
		for _, o := range st.Orders {
			for _, l := range o.Items {
				codes = append(codes, l.Code)
			}
		}
		if group != nil {
			for _, l := range group.lines() {
				codes = append(codes, l.Code)
			}
		}
		if len(codes) == 0 {
			return out, nil
		}
		piles, err := r.orderPiles(ctx, t, farm.ID, codes)
		if err != nil {
			return out, err
		}
		names, err := catalog.ItemNames(ctx, t)
		if err != nil {
			return out, err
		}
		cropList, err := crops.ListAll(ctx, t, false)
		if err != nil {
			return out, err
		}
		add := func(code string, h OrderHint) {
			h.Name, h.Have = ItemName(code, names), piles[code].count()
			if slices.ContainsFunc(cropList, func(c models.CropType) bool { return c.Code == code }) {
				out.Crops = append(out.Crops, h)
			} else {
				out.Goods = append(out.Goods, h)
			}
		}
		for _, o := range st.Orders {
			enough := func(l npcorder.Line) bool { return piles[l.Code].points() >= l.Qty*100 }
			ready := !slices.ContainsFunc(o.Items, func(l npcorder.Line) bool { return !enough(l) })
			for _, l := range o.Items {
				add(l.Code, OrderHint{NPC: npcorder.NPCs[o.NPC], Qty: l.Qty, Enough: enough(l), Ready: ready, Expires: o.Expires})
			}
		}
		if group != nil {
			for _, l := range group.lines() {
				if left := l.Left(); left > 0 { // 交齊的不列
					have := piles[l.Code].count() > 0
					add(l.Code, OrderHint{Group: true, Qty: (left + 99) / 100, Enough: have, Ready: have, Expires: group.ExpiresAt})
				}
			}
		}
		return out, nil
	})
}
