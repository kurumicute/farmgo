package services

// 🧭 航海船商與「出航中不能在岸上買東西」（2026-12-26 使用者要求）。
//
//   - 出航中（單人、組隊都算）人在海上：岸上的商店都不能買——農場商店（種子、道具、工具、倉庫）、每週特賣、稱號、市集、寵物、動物、
//     擺設、名牌、外觀、防守設施。以前在另一個頻道再開一個面板，就能照原價買東西。擋在服務層，從哪個面板買都一樣。
//   - 海上只能跟航海船商買：魚餌、釣具、船上道具，貴 MerchantPct%。漁船 Lv.3（專業漁船）起船上就有；組隊時看大家搭的那艘船。
//   - 種田、照顧動物、升級、賣東西不受影響；回岸（或提早下船）後就恢復。

import (
	"context"
	"time"

	"farmgm/internal/db"
	"farmgm/internal/game/boat"
	"farmgm/internal/game/gameerr"
)

// SeaShop 釣具商店、漁船頁現在的賣法。
type SeaShop struct {
	Until time.Time // 幾點回岸（零值 = 在岸上，照原價賣）
	Open  bool      // 船上有航海船商
	Boat  bool      // 自己有漁船（沒有船的船員不能用船上道具）
}

// AtSea 現在在海上。
func (s SeaShop) AtSea() bool { return !s.Until.IsZero() }

// Cost 原價 total 的東西現在要多少金幣。
func (s SeaShop) Cost(total int) int {
	if s.AtSea() {
		return boat.MerchantCost(total)
	}
	return total
}

// Affordable gold 最多買得起幾個原價 price 的東西。
func (s SeaShop) Affordable(gold, price int) int {
	if price <= 0 {
		return 0
	}
	if s.AtSea() {
		return gold * 100 / (price * (100 + boat.Current().MerchantPct))
	}
	return gold / price
}

func seaShopOf(st boat.State, now time.Time) SeaShop {
	if !st.OnTrip(now) {
		return SeaShop{}
	}
	return SeaShop{Until: st.TripEnd(), Open: st.HasMerchant(now), Boat: st.Level >= boat.LevelCoast}
}

func seaShop(ctx context.Context, t *db.Tx, farmID int64, now time.Time) (SeaShop, error) {
	tool, err := settingsTool(ctx, t, farmID, boat.ToolCode, false)
	if err != nil {
		return SeaShop{}, err
	}
	return seaShopOf(boat.Parse(toolSettings(tool)), now), nil
}

// ashore 出航中不能在岸上的商店買東西（farm 必須已鎖定，才不會和出航同時發生）。
func (s *GameService) ashore(ctx context.Context, t *db.Tx, farmID int64) error {
	sea, err := seaShop(ctx, t, farmID, s.now())
	if err != nil || !sea.AtSea() {
		return err
	}
	return gameerr.Validationf("⛵ 你正在出航，不能在岸上的商店買東西（%s 回岸）。要補魚餌、船上道具，到「🎣 釣魚」→「🧭 航海船商」。",
		tsText(sea.Until))
}

// buyError 現在能不能買釣具、船上道具（在岸上時一律可以）。
func (s SeaShop) buyError() error {
	if s.AtSea() && !s.Open {
		return gameerr.Validationf("這艘船上沒有 🧭 航海船商（漁船 Lv.%d 起才有），%s 回岸後再買。", boat.LevelMerchant, tsText(s.Until))
	}
	return nil
}

// SeaUntil 商店頁用：出航中時是回岸的時間，在岸上時是 nil。
func (s *GameService) SeaUntil(ctx context.Context, playerID int64) (*time.Time, error) {
	return inTx(ctx, s, func(t *db.Tx) (*time.Time, error) {
		farm, err := s.farmOf(ctx, t, playerID)
		if err != nil {
			return nil, err
		}
		sea, err := seaShop(ctx, t, farm.ID, s.now())
		if err != nil || !sea.AtSea() {
			return nil, err
		}
		return &sea.Until, nil
	})
}
