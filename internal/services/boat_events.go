package services

// 隨機事件（2026-12-21 釣魚深化第 5-1 批；規則在 game/boat/events.go）：海岸以上手動釣到魚時擲骰，
// 結算畫面多一行說明。金幣進出寫交易紀錄（寶箱、網子換金幣、觀光客沿用 fish_sell，修理費併入 fishing_buy）。

import (
	"context"
	"fmt"
	"time"

	"farmgm/internal/db"
	"farmgm/internal/db/models"
	"farmgm/internal/game/boat"
	"farmgm/internal/game/fishing"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/rules"
	"farmgm/internal/game/seasons"
	"farmgm/internal/numfmt"
	fishrepo "farmgm/internal/repositories/fishing"
)

// boatEvent 套用剛擲到的事件（st 已鎖定，由呼叫端存回）；回傳結算畫面的說明。
func (f *FishingService) boatEvent(ctx context.Context, t *db.Tx, farm *models.Farm, st *boat.State, info boatInfo, fish landedFish,
	event string, now time.Time) (string, error) {
	c, spot := boat.Current().Events, info.Spot
	label := txt(ctx, boat.EventLabel(event))
	switch event {
	case boat.EvChest:
		gold := boat.ChestGold(spot, f.FishingRng)
		if err := f.eventGold(ctx, t, farm, gold, rules.EvFishSell, boat.EvChest, fmt.Sprintf("隨機事件：漂流寶箱 +%d 金幣", gold)); err != nil {
			return "", err
		}
		return txf(ctx, "%s！撿到 %s 金幣", label, numfmt.Comma(gold)), nil
	case boat.EvTourist:
		st.TouristFish, st.TouristPrice = fish.ID, boat.TouristPrice(fish.Row.Price)
		return txf(ctx, "%s！想用 %s 金幣買下這條魚（下一竿前按「💰 賣給觀光客」）", label, numfmt.Comma(st.TouristPrice)), nil
	case boat.EvDolphin:
		st.ApplyEvent(event, now)
		return txf(ctx, "%s！接下來 %d 竿上鉤更快", label, c.DolphinCasts), nil
	case boat.EvSchool:
		st.ApplyEvent(event, now)
		return txf(ctx, "%s！接下來 %d 竿稀有、史詩魚比較多", label, c.SchoolCasts), nil
	case boat.EvGull:
		st.ApplyEvent(event, now)
		return txf(ctx, "%s！下一竿至少是稀有魚", label), nil
	case boat.EvDealer:
		st.ApplyEvent(event, now)
		return txf(ctx, "%s！%d 分鐘內釣到的魚售價 +%d%%", label, c.DealerMinutes, c.DealerPct), nil
	case boat.EvNet:
		return f.netFish(ctx, t, farm, info, label, now)
	case boat.EvRainbow:
		st.ApplyEvent(event, now)
		return txf(ctx, "%s！下一竿釣到的話品相直接 ⭐⭐⭐", label), nil
	case boat.EvHotHand:
		st.ApplyEvent(event, now)
		return txf(ctx, "%s！連竿變成 %d（+%d%%）", label, st.Streak, boat.StreakBonusPct(st.Streak)), nil
	case boat.EvTailwind:
		st.ApplyEvent(event, now)
		if info.Party != 0 { // 組隊出航：只有自己晚一點回航，結算會等所有人
			if _, err := t.Exec(ctx, "UPDATE fishing_party_members SET ends_at = $3 WHERE party_id = $1 AND farm_id = $2 AND active",
				info.Party, farm.ID, st.TripEnd()); err != nil {
				return "", err
			}
		}
		return txf(ctx, "%s！這次出航多 %d 分鐘，%s回到海岸", label, c.TailwindMinutes, tsText(st.TripEnd())), nil
	case boat.EvSeaLion: // 售價已經在寫入魚之前改好
		return txf(ctx, "%s！這條魚被咬了一口，售價 −%d%%", label, c.SeaLionPct), nil
	case boat.EvWave:
		return f.waveBait(ctx, t, farm, label, c.WaveBait)
	case boat.EvJelly:
		st.ApplyEvent(event, now)
		return txf(ctx, "%s！接下來 %d 竿上鉤比較慢", label, c.JellyCasts), nil
	case boat.EvEngine:
		fee := min(farm.Gold, boat.EngineFee(spot)) // 金幣不夠就扣到 0，不會變負數
		if err := f.eventGold(ctx, t, farm, -fee, rules.EvFishingBuy, boat.EvEngine, fmt.Sprintf("隨機事件：引擎故障修理費 %d 金幣", fee)); err != nil {
			return "", err
		}
		return txf(ctx, "%s！付了 %s 金幣修理費", label, numfmt.Comma(fee)), nil
	}
	return "", nil
}

// eventGold 事件的金幣進出（寫交易紀錄）。
// eventGold 隨機事件的金幣：交易紀錄的 item_code 是「event_事件代碼」（釣魚經濟儀表板分開統計，第 10 批）。
func (f *FishingService) eventGold(ctx context.Context, t *db.Tx, farm *models.Farm, delta int, ev rules.EventType, code, desc string) error {
	if delta == 0 {
		return nil
	}
	farm.Gold += delta
	if err := f.saveFarm(ctx, t, farm, db.C("gold", farm.Gold)); err != nil {
		return err
	}
	return f.record(ctx, t, farm, ev, desc, rec{ItemCode: "event_" + code, GoldDelta: delta})
}

// netFish 🕸️ 網子纏到魚：多 1 條這個釣點的普通或稀有魚（不算排行榜與大賽）；魚簍滿了改給等值金幣。
// 組隊出航時放進魚艙，魚艙滿了就不給。
func (f *FishingService) netFish(ctx context.Context, t *db.Tx, farm *models.Farm, info boatInfo, label string, now time.Time) (string, error) {
	spot := info.Spot
	types, err := fishrepo.ListFishTypes(ctx, t, true)
	if err != nil {
		return "", err
	}
	rarity := "common"
	if f.FishingRng() < 0.3 {
		rarity = "rare"
	}
	var pool []models.FishType
	for _, ft := range types {
		if ft.Spot == spot && len(ft.RequiredBaits) == 0 && seasons.Available(ft.Seasons, ft.HourStart, ft.HourEnd, now) &&
			(ft.Rarity == rarity || ft.Rarity == "common") {
			pool = append(pool, ft)
		}
	}
	if len(pool) == 0 {
		return txf(ctx, "%s！可惜網子裡是空的", label), nil
	}
	ft := pool[int(f.FishingRng()*float64(len(pool)))%len(pool)]
	weight := fishing.RollWeight(ft.MinWeightG, ft.MaxWeightG, f.FishingRng)
	price := fishing.FishPrice(ft.MinPrice, ft.MaxPrice, ft.MinWeightG, ft.MaxWeightG, weight)
	hold, err := sailingHold(ctx, t, info.Party)
	if err != nil {
		return "", err
	}
	if hold != nil && hold.full() {
		return txf(ctx, "%s！可惜魚艙滿了，只好放回海裡", label), nil
	}
	capacity, err := f.fishBasketCapacity(ctx, t, farm)
	if err != nil {
		return "", err
	}
	n, err := fishrepo.BasketCount(ctx, t, farm.ID)
	if err != nil {
		return "", err
	}
	if hold == nil && n >= capacity {
		if err := f.eventGold(ctx, t, farm, price, rules.EvFishSell, boat.EvNet, fmt.Sprintf("隨機事件：網子纏到%s（魚簍滿了換成 %d 金幣）", ft.Name, price)); err != nil {
			return "", err
		}
		return txf(ctx, "%s！纏到 %s %s，魚簍滿了直接換成 %s 金幣", label, ft.Emoji, txt(ctx, ft.Name), numfmt.Comma(price)), nil
	}
	if err := db.Insert(ctx, t, "farm_fish", db.C("farm_id", farm.ID), db.C("fish_code", ft.Code), db.C("rarity", ft.Rarity),
		db.C("weight_g", weight), db.C("price", price), db.C("caught_at", now), db.C("auto", true), db.C("party_id", hold.partyID())); err != nil {
		return "", err
	}
	return txf(ctx, "%s！多得 1 條 %s %s（%s）", label, ft.Emoji, txt(ctx, ft.Name), fishing.WeightText(weight)), nil
}

// waveBait 🌊 大浪：沖走裝備中的魚餌（不夠就沖走剩下的）；假餌很貴、平常也不會用掉，最多沖走 1 個（2026-12-22）。
func (f *FishingService) waveBait(ctx context.Context, t *db.Tx, farm *models.Farm, label string, n int) (string, error) {
	equipped, err := fishrepo.EquippedGear(ctx, t, farm.ID)
	if err != nil {
		return "", err
	}
	bait, ok := equipped["bait"]
	lost := 0
	if ok {
		if fishing.IsLure(bait.Gear.Code) {
			n = min(n, 1)
		}
		lost = min(n, bait.Owned.Quantity)
	}
	if lost <= 0 {
		return txf(ctx, "%s！還好沒有魚餌可以沖走", label), nil
	}
	if _, err := db.UpdateByID(ctx, t, "farm_fishing_gear", bait.Owned.ID, db.C("quantity", bait.Owned.Quantity-lost)); err != nil {
		return "", err
	}
	return txf(ctx, "%s！%s被沖走 %d 個", label, txt(ctx, bait.Gear.Name), lost), nil
}

// SellToTourist 🛥️ 觀光客買魚：把剛釣到的魚用觀光客的出價賣掉（下一竿前有效，只能賣一次）。
func (f *FishingService) SellToTourist(ctx context.Context, playerID int64) (ActionResult, error) {
	now := f.now()
	return inTx(ctx, f.GameService, func(t *db.Tx) (ActionResult, error) {
		farm, err := f.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		tool, st, err := lockedBoat(ctx, t, farm.ID)
		if err != nil {
			return ActionResult{}, err
		}
		if st.TouristFish == 0 {
			return ActionResult{}, gameerr.Validationf("觀光客已經離開了。")
		}
		fishID, price := st.TouristFish, st.TouristPrice
		st.TouristFish, st.TouristPrice = 0, 0
		if err := saveBoat(ctx, t, farm.ID, tool, st, now); err != nil {
			return ActionResult{}, err
		}
		rows, err := fishrepo.LockUnsold(ctx, t, farm.ID, []int64{fishID}) // 只鎖得到自己魚簍裡的魚
		if err != nil {
			return ActionResult{}, err
		}
		if len(rows) != 1 {
			return ActionResult{}, gameerr.Validationf("這條魚已經不在魚簍裡了。")
		}
		if _, err := t.Exec(ctx, "UPDATE farm_fish SET sold_at = $2, sold_price = $3 WHERE id = $1", fishID, now, price); err != nil {
			return ActionResult{}, err
		}
		if err := f.eventGold(ctx, t, farm, price, rules.EvFishSell, boat.EvTourist, fmt.Sprintf("隨機事件：賣給觀光客 %d 金幣", price)); err != nil {
			return ActionResult{}, err
		}
		return result(txf(ctx, "🛥️ 觀光客開心地買走了魚，得到 %s 金幣。", numfmt.Comma(price)), farm.Gold, price, "", 1), nil
	})
}
