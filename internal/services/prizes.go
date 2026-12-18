package services

// 賭場獎品（Python prize_views）。賭場已在 2026-12-18 移除（使用者要求），不能再下注；
// 玩家倉庫裡原本贏到的獎品照樣顯示在背包、可以在販售頁賣掉（gamble_prizes 表與資料不動）。

import (
	"context"
	"fmt"

	"farmgm/internal/db"
	"farmgm/internal/db/models"
	"farmgm/internal/game/balance"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/genetics"
	"farmgm/internal/game/rules"
	"farmgm/internal/repositories/crops"
	"farmgm/internal/repositories/inventory"

	eventrules "farmgm/internal/game/events"
	generepo "farmgm/internal/repositories/genetics"
)

// ListPrizes 自己倉庫裡的賭場獎品。
func (s *GameService) ListPrizes(ctx context.Context, playerID int64) ([]PrizeView, error) {
	return inTx(ctx, s, func(t *db.Tx) ([]PrizeView, error) {
		farm, err := s.farmOf(ctx, t, playerID)
		if err != nil {
			return nil, err
		}
		return prizeViews(ctx, t, farm, nil)
	})
}

// SellPrize 賣出賭場獎品：單價 = 價目表單價 × 倍率（再套用活動售價加成）。只能賣自己農場的獎品。
func (s *GameService) SellPrize(ctx context.Context, playerID, prizeID int64, quantity int) (ActionResult, error) {
	quantity, err := rules.ValidateQuantity(quantity)
	if err != nil {
		return ActionResult{}, err
	}
	return inTx(ctx, s, func(t *db.Tx) (ActionResult, error) {
		farm, err := s.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		list, err := inventory.ListPrizes(ctx, t, farm.ID, true)
		if err != nil {
			return ActionResult{}, err
		}
		var prize *models.GamblePrize
		for i := range list {
			if list[i].ID == prizeID {
				prize = &list[i]
				break
			}
		}
		if prize == nil {
			return ActionResult{}, gameerr.NotFoundf("找不到這個賭場獎品。")
		}
		produce, err := crops.ProduceMap(ctx, t)
		if err != nil {
			return ActionResult{}, err
		}
		c := produce[prize.ItemCode].Crop
		name := genetics.ProduceName(c.Name, c.VariantName, prize.Mutation) + GeneticsLabel(prize.Quality, prize.Mutation)
		if prize.Quantity < quantity {
			return ActionResult{}, gameerr.New(gameerr.InsufficientItems, "%s（×%d）只有 %d 個。", name, prize.Multiplier, prize.Quantity)
		}
		settings, err := s.geneticsSettings(ctx, t)
		if err != nil {
			return ActionResult{}, err
		}
		base := genetics.UnitPrice(c.Code, c.SellPrice, prize.Quality, prize.Mutation, settings)
		price, sell, err := s.sellPrice(ctx, t, farm, &c, base*prize.Multiplier)
		if err != nil {
			return ActionResult{}, err
		}
		income := price * quantity
		prize.Quantity -= quantity
		if _, err := t.Exec(ctx, "UPDATE gamble_prizes SET quantity = $2, updated_at = now() WHERE id = $1",
			prize.ID, prize.Quantity); err != nil {
			return ActionResult{}, err
		}
		farm.Gold += income
		if err := s.saveFarm(ctx, t, farm, db.C("gold", farm.Gold)); err != nil {
			return ActionResult{}, err
		}
		applied := eventrules.MergeApplied(sell)
		if err := s.record(ctx, t, farm, rules.EvSell,
			fmt.Sprintf("出售 %d 個%s（賭場 ×%d 獎品，單價 %d），金幣 +%d%s", quantity, name, prize.Multiplier, price, income,
				eventsNote(applied)),
			rec{ItemCode: prize.ItemCode, Quantity: quantity, GoldDelta: income, Quality: prize.Quality, Mutation: prize.Mutation,
				UnitPrice: &price, Applied: applied}); err != nil {
			return ActionResult{}, err
		}
		return result(txf(ctx, "已出售 %d 個%s（賭場 ×%d，單價 %d），獲得 %d 金幣。", quantity, name, prize.Multiplier, price, income),
			farm.Gold, income, prize.ItemCode, quantity), nil
	})
}

// prizeViews 賭場獎品（顯示用）：名稱、數量、倍率與目前單價（價目表單價 × 倍率，不含活動加成）。
// settings 為 nil 時讀取目前設定。
func prizeViews(ctx context.Context, t *db.Tx, farm *models.Farm, settings *balance.GeneticsSettings) ([]PrizeView, error) {
	if settings == nil {
		_, cur, err := generepo.Current(ctx, t)
		if err != nil {
			return nil, err
		}
		settings = &cur
	}
	produce, err := crops.ProduceMap(ctx, t)
	if err != nil {
		return nil, err
	}
	list, err := inventory.ListPrizes(ctx, t, farm.ID, false)
	if err != nil {
		return nil, err
	}
	rows := []PrizeView{}
	for _, p := range list {
		c := produce[p.ItemCode].Crop
		rows = append(rows, PrizeView{
			ID: p.ID, ItemCode: p.ItemCode, CropCode: c.Code, Quality: p.Quality, Mutation: p.Mutation,
			Multiplier: p.Multiplier, Quantity: p.Quantity,
			Name:      genetics.ProduceName(c.Name, c.VariantName, p.Mutation) + GeneticsLabel(p.Quality, p.Mutation),
			UnitPrice: genetics.UnitPrice(c.Code, c.SellPrice, p.Quality, p.Mutation, *settings) * p.Multiplier,
		})
	}
	return rows, nil
}
