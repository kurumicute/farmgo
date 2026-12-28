package services

// 自動釣魚機與魚簍升級（Go 版新增，2026-11-15；規則與數值在 game/autofish）。
//
//   - 不用背景排程：玩家打開釣魚中心、魚簍或拋竿時（settleAutoFish），依上次結算的時間補算這段時間釣到的魚。
//     結算時間與加速等級記在 farm_tools.settings 的 last_at、speed_level（自動釣魚機那一列）。
//   - 每次間隔釣 1 條，消耗 BaitPerCatch 個魚餌（ConsumeBait）：預設用裝備中的，也可以在釣魚機頁指定牠自己的魚餌
//     （settings 的 bait，2026-12-22：手動換上龍涎香餌、假餌時，釣魚機不會跟著吃掉或停下來）；釣到的魚跟手動釣魚一樣依魚餌決定
//     （稀有度加成、特定魚餌才釣得到的魚），而且是那條魚釣到時的季節與時段有的魚。
//   - 魚簍滿了或魚餌用完就暫停，結算時間直接推到現在（暫停的期間不會累積）。
//   - 自動販售機也啟用（且設定允許）時：釣到的魚直接賣掉，最多補算 AutoSellMaxHours 小時。
//   - farm_fish.session_id 為 NULL、auto = true（不算進釣魚排行榜，圖鑑照算）。

import (
	"context"
	"fmt"
	"strings"
	"time"

	"farmgm/internal/db"
	"farmgm/internal/db/models"
	"farmgm/internal/game/autofish"
	"farmgm/internal/game/balance"
	"farmgm/internal/game/boat"
	"farmgm/internal/game/fishing"
	"farmgm/internal/game/gameerr"
	petrules "farmgm/internal/game/pets"
	"farmgm/internal/game/rules"
	"farmgm/internal/game/seasons"
	"farmgm/internal/game/weather"
	"farmgm/internal/numfmt"
	fishrepo "farmgm/internal/repositories/fishing"
	"farmgm/internal/repositories/items"
)

// AutoFishStatus 自動釣魚機的狀態（釣魚中心與魚簍顯示用）。
type AutoFishStatus struct {
	Owned, Enabled bool
	AutoSell       bool       // 自動販售機也啟用：釣到直接賣掉
	Paused         bool       // 魚簍滿了（沒有自動販售）
	NoBait         bool       // 魚餌用完（或沒有裝備魚餌）而暫停
	NextAt         *time.Time // 下一條的時間（沒有運作時為 nil）
	Interval       time.Duration
	SpeedLevel     int
	// 下一級加速的間隔與價格（已滿級時 NextSpeedMinutes 為 0）
	NextSpeedMinutes, NextSpeedPrice int
	BaitName                         string // 裝備中的魚餌（沒有時為 ""）
	BaitLeft                         int    // 魚餌還能釣幾條（不消耗魚餌時為 -1）
	Caught, Sold                     int    // 這次結算釣到的魚、其中直接賣掉的
	Kept                             int    // 自動販售時依保留條件放進魚簍的（Caught 的一部分）
	SoldGold                         int
	BaitUsed                         int // 這次結算用掉的魚餌
	// 組件與釣點（2026-12-21 第 4 批）
	Spot        int      // 釣魚機目前的釣點（小溪、海岸、外海）
	SpotLabel   string   //
	Modules     []string // 裝了哪些組件
	PricePct    int      // 釣到的魚售價 %（小溪 100）
	Fuel        int      // 每條油錢（只有外海）
	FuelUsed    int      // 這次結算付的油錢
	BaitSaved   int      // 這次結算省下的魚餌（省餌模組）
	NeedSeaBait bool     // 在外海但沒有裝深海誘餌以上，暫停中
	NoFuel      bool     // 金幣不夠付下一條的油錢，暫停中
	// 魚餌（2026-12-22）
	Bait     string // 指定給釣魚機的魚餌代碼（"" = 跟著裝備中的魚餌）
	LureOnly bool   // 跟著裝備，而裝備的是假餌：釣魚機不能用，暫停中
}

// Note 這次結算的提示（沒有新的魚時為 ""）。
func (a AutoFishStatus) Note() string {
	bait := ""
	if a.BaitUsed > 0 {
		bait = fmt.Sprintf("（用掉 %d 個魚餌）", a.BaitUsed)
	}
	if a.FuelUsed > 0 { // 外海的油錢（2026-12-21）
		bait += fmt.Sprintf("（油錢 %s 金幣）", numfmt.Comma(a.FuelUsed))
	}
	switch {
	case a.Sold > 0 && a.Kept > 0:
		return fmt.Sprintf("🤖 自動釣魚機釣到 %d 條魚%s，自動販售機賣出 %d 條，獲得 %s 金幣；保留 %d 條放進魚簍。",
			a.Caught, bait, a.Sold, numfmt.Comma(a.SoldGold), a.Kept)
	case a.Sold > 0:
		return fmt.Sprintf("🤖 自動釣魚機釣到 %d 條魚%s，自動販售機賣出，獲得 %s 金幣。", a.Sold, bait, numfmt.Comma(a.SoldGold))
	case a.Caught > 0:
		return fmt.Sprintf("🤖 自動釣魚機釣到 %d 條魚%s，已放進魚簍。", a.Caught, bait)
	}
	return ""
}

const (
	autoFishLastKey  = "last_at"
	autoFishSpeedKey = "speed_level"
	autoFishBaitKey  = "bait" // 指定的魚餌代碼（2026-12-22；沒有或 "" = 跟著裝備）
)

// autoFishBait 自動釣魚機要用的魚餌：指定的（用完了照樣回傳，數量 0），沒指定時是裝備中的。
func autoFishBait(ctx context.Context, t *db.Tx, farmID int64, tool *models.FarmTool) (bait fishrepo.Equipped, ok bool, code string, err error) {
	if code, _ = tool.Settings[autoFishBaitKey].(string); code == "" {
		equipped, err := fishrepo.EquippedGear(ctx, t, farmID)
		bait, ok = equipped["bait"]
		return bait, ok, "", err
	}
	list, err := fishrepo.OwnedBaits(ctx, t, farmID)
	for _, b := range list {
		if b.Gear.Code == code {
			return b, true, code, err
		}
	}
	return fishrepo.Equipped{}, false, code, err
}

func autoFishLast(tool *models.FarmTool) time.Time {
	if s, ok := tool.Settings[autoFishLastKey].(string); ok {
		if at, err := time.Parse(time.RFC3339Nano, s); err == nil {
			return at
		}
	}
	return tool.AcquiredAt
}

func autoFishSpeed(tool *models.FarmTool) int {
	n, _ := toInt(tool.Settings[autoFishSpeedKey])
	return max(0, n)
}

// setAutoFishSetting 更新自動釣魚機的一個設定（保留其他設定）。
func setAutoFishSetting(ctx context.Context, t *db.Tx, tool *models.FarmTool, key string, value any) error {
	settings := map[string]any{}
	for k, v := range tool.Settings {
		settings[k] = v
	}
	settings[key] = value
	tool.Settings = settings
	_, err := db.UpdateByID(ctx, t, models.TableFarmTool, tool.ID, db.C("settings", settings))
	return err
}

func setAutoFishLast(ctx context.Context, t *db.Tx, tool *models.FarmTool, at time.Time) error {
	return setAutoFishSetting(ctx, t, tool, autoFishLastKey, at.UTC().Format(time.RFC3339Nano))
}

// fishBasketCapacity 這座農場的魚簍容量（升級等級 + 釣魚設定的基本容量）。
func (s *GameService) fishBasketCapacity(ctx context.Context, t *db.Tx, farm *models.Farm) (int, error) {
	_, raw, err := fishrepo.CurrentSettings(ctx, t)
	if err != nil {
		return 0, err
	}
	settings, err := decodeSettings(raw)
	if err != nil {
		return 0, err
	}
	return basketCapacity(farm, settings.BasketCapacity), nil
}

// autoFishFarm 讀農場；有自動釣魚機時鎖定農場並結算。沒有自動釣魚機時不鎖定（讀取畫面不用排隊）。
func (s *GameService) autoFishFarm(ctx context.Context, t *db.Tx, playerID int64) (*models.Farm, AutoFishStatus, error) {
	farm, err := s.farmOf(ctx, t, playerID)
	if err != nil {
		return nil, AutoFishStatus{}, err
	}
	tool, err := items.GetTool(ctx, t, farm.ID, balance.ToolAutoFisher)
	if err != nil || tool == nil {
		return farm, AutoFishStatus{}, err
	}
	if farm, err = s.lockedFarm(ctx, t, playerID); err != nil {
		return nil, AutoFishStatus{}, err
	}
	st, err := s.settleAutoFish(ctx, t, farm)
	return farm, st, err
}

// settleAutoFish 結算自動釣魚機（農場必須已鎖定）。沒有自動釣魚機時回傳零值。
func (s *GameService) settleAutoFish(ctx context.Context, t *db.Tx, farm *models.Farm) (AutoFishStatus, error) {
	var st AutoFishStatus
	tool, err := items.GetTool(ctx, t, farm.ID, balance.ToolAutoFisher)
	if err != nil || tool == nil {
		return st, err
	}
	now := s.now()
	cfg := autofish.Current()
	st.SpeedLevel = autoFishSpeed(tool)
	// 組件與釣點（2026-12-21 第 4 批）：外海比較慢（照加速等級縮短）、要付油錢；海上的魚售價打折
	st.Modules = autoFishModules(tool)
	st.Spot = autoFishSpot(tool, st.Modules)
	st.SpotLabel, st.PricePct = fishing.SpotLabel(st.Spot), autofish.PricePct(st.Modules, st.Spot)
	st.Fuel = autofish.FuelPerFish(st.Modules, st.Spot)
	interval := autofish.SpotInterval(st.Spot, st.SpeedLevel)
	st.Owned, st.Enabled, st.Interval = true, tool.Enabled, interval
	st.NextSpeedMinutes, st.NextSpeedPrice, _ = autofish.NextSpeed(st.SpeedLevel)
	bait, hasBait, own, err := autoFishBait(ctx, t, farm.ID, tool)
	if err != nil {
		return st, err
	}
	st.Bait = own
	st.BaitLeft = -1
	if hasBait {
		st.BaitName = bait.Gear.Name
	}
	if hasBait && fishing.IsLure(bait.Gear.Code) { // 假餌只能手動用路亞釣（第 7 批）：釣魚機當作沒有魚餌，不會把假餌用掉
		hasBait, st.LureOnly = false, cfg.ConsumeBait
	}
	if cfg.ConsumeBait {
		st.BaitLeft = 0
		if hasBait {
			st.BaitLeft = bait.Owned.Quantity / cfg.BaitPerCatch
		}
	}
	last := autoFishLast(tool)
	if !tool.Enabled { // 停用期間不累積：重新啟用時從啟用的時間開始算
		if now.Sub(last) >= interval {
			return st, setAutoFishLast(ctx, t, tool, now)
		}
		return st, nil
	}
	if last.After(now) {
		last = now
	}
	if st.AutoSell, err = s.autoSells(ctx, t, farm.ID, AutoSellFish); err != nil { // 販售項目沒勾魚時放進魚簍
		return st, err
	}
	st.AutoSell = st.AutoSell && cfg.AutoSellFish
	due := int(now.Sub(last) / interval)
	capacity, err := s.fishBasketCapacity(ctx, t, farm)
	if err != nil {
		return st, err
	}
	inBasket, err := fishrepo.BasketCount(ctx, t, farm.ID)
	if err != nil {
		return st, err
	}
	catches, nextLast := due, last.Add(time.Duration(due)*interval)
	if st.AutoSell {
		if limit := cfg.AutoSellMaxHours * 60 / max(1, int(interval/time.Minute)); catches > limit {
			catches = max(1, limit)
		}
	} else if space := max(0, capacity-inBasket); catches > space {
		catches, nextLast = space, now // 魚簍滿了：只釣到放得下的，之後暫停（滿的期間不累積）
	}
	if st.BaitLeft >= 0 && catches > st.BaitLeft {
		catches, nextLast = st.BaitLeft, now // 魚餌不夠：用完就暫停（沒有魚餌的期間不累積）
	}
	if st.Spot == fishing.SpotOffshore && !(hasBait && boat.SeaBait(bait.Gear.Code)) {
		st.NeedSeaBait = true // 外海要深海誘餌以上：暫停（不累積）
		catches, nextLast = 0, now
	}
	if st.Fuel > 0 && catches > farm.Gold/st.Fuel {
		catches, nextLast = farm.Gold/st.Fuel, now // 油錢不夠：付得起的釣完就暫停
	}
	if catches > 0 {
		baitCode, effects := "", fishing.Effects{}
		if hasBait {
			baitCode, effects = bait.Gear.Code, bait.Gear.Effects
		}
		var keep map[string]bool // 自動販售時依保留條件放進魚簍的稀有度
		if st.AutoSell {
			if keep, err = s.autoSellFishKeep(ctx, t, farm.ID); err != nil {
				return st, err
			}
		}
		space := max(0, capacity-inBasket)
		if err := s.autoCatch(ctx, t, farm, last, interval, catches, baitCode, effects, st.AutoSell, keep, space, now, &st); err != nil {
			return st, err
		}
		if st.Fuel > 0 && st.Caught > 0 { // 外海油錢
			st.FuelUsed = st.Caught * st.Fuel
			farm.Gold -= st.FuelUsed
			if err := s.saveFarm(ctx, t, farm, db.C("gold", farm.Gold)); err != nil {
				return st, err
			}
			if err := s.record(ctx, t, farm, rules.EvFishingBuy, fmt.Sprintf("自動釣魚機在外海釣了 %d 條，油錢 -%d", st.Caught, st.FuelUsed),
				rec{GoldDelta: -st.FuelUsed}); err != nil {
				return st, err
			}
		}
		if cfg.ConsumeBait && hasBait && st.Caught-st.BaitSaved > 0 {
			st.BaitUsed = (st.Caught - st.BaitSaved) * cfg.BaitPerCatch
			if _, err := db.UpdateByID(ctx, t, "farm_fishing_gear", bait.Owned.ID,
				db.C("quantity", bait.Owned.Quantity-st.BaitUsed)); err != nil {
				return st, err
			}
			st.BaitLeft = (bait.Owned.Quantity - st.BaitUsed) / cfg.BaitPerCatch
		}
	}
	if due > 0 {
		if err := setAutoFishLast(ctx, t, tool, nextLast); err != nil {
			return st, err
		}
	}
	st.Paused = !st.AutoSell && inBasket+st.Caught >= capacity
	st.NoBait = st.BaitLeft == 0
	st.NoFuel = st.Fuel > 0 && farm.Gold < st.Fuel
	if !st.Paused && !st.NoBait && !st.NeedSeaBait && !st.NoFuel {
		next := nextLast.Add(interval)
		st.NextAt = &next
	}
	return st, nil
}

// autoCatch 新增 n 條自動釣到的魚（第 i 條的釣到時間 = last + i × interval）；sell 時直接賣掉並入帳，
// 但稀有度在 keep 裡的魚放進魚簍（最多 space 條，魚簍滿了照常賣出）。
// 魚種依魚餌決定（baitCode 為 "" 時只有不需要特定魚餌的魚），稀有度套用魚餌的加成。
func (s *GameService) autoCatch(ctx context.Context, t *db.Tx, farm *models.Farm, last time.Time, interval time.Duration, n int,
	baitCode string, effects fishing.Effects, sell bool, keep map[string]bool, space int, now time.Time, st *AutoFishStatus) error {
	_, raw, err := fishrepo.CurrentSettings(ctx, t)
	if err != nil {
		return err
	}
	settings, err := decodeSettings(raw)
	if err != nil {
		return err
	}
	types, err := fishrepo.ListFishTypes(ctx, t, true)
	if err != nil {
		return err
	}
	rng := fishing.RNG(s.AutoFishRng)
	bird, err := s.petPctAt(ctx, t, farm.ID, petrules.Bird) // 小鳥（2026-11-18）：自動釣魚機也適用；寵物零食看每條魚釣到的時間
	if err != nil {
		return err
	}
	total, names := 0, map[string]bool{}
	var nameOrder []string
	for i := 1; i <= n; i++ {
		at := last.Add(time.Duration(i) * interval)
		if at.After(now) {
			at = now
		}
		pools := map[string][]models.FishType{}
		for _, ft := range types { // 只從釣魚機所在釣點的魚抽（2026-12-21 起每種魚只屬於一個釣點）
			if ft.Spot == st.Spot && fishing.BaitAllows(ft.RequiredBaits, baitCode) &&
				seasons.Available(ft.Seasons, ft.HourStart, ft.HourEnd, at) {
				pools[ft.Rarity] = append(pools[ft.Rarity], ft)
			}
		}
		luck, err := s.eventEffect(ctx, t, "fish_luck_bp", at) // 限時活動：看這條魚釣到的時間（2026-12-25）
		if err != nil {
			return err
		}
		fx := withBird(withEventLuck(weather.Today(at).FishEffects(effects), luck.Value), bird(at)) // 雨天、小鳥：稀有魚機率提高
		rarityBP := boat.RarityBP(st.Spot, settings.RarityBP)
		var rarity string
		if boat.IsSea(st.Spot) { // 外海：傳說魚固定機率（和手動出航一樣）
			rarity = boat.RollSeaRarity(rarityBP, fx, boat.Current().RarityBP[st.Spot]["legendary"], len(pools["legendary"]) > 0, rng)
		} else {
			rarity = fishing.RollRarity(rarityBP, fx, rng)
		}
		ftype, ok := pickFish(pools, rarity, rng, nil)
		if !ok {
			continue // 這個時段沒有魚可以釣（不扣魚餌）
		}
		weight := fishing.RollWeight(ftype.MinWeightG, ftype.MaxWeightG, rng)
		price := fishing.FishPrice(ftype.MinPrice, ftype.MaxPrice, ftype.MinWeightG, ftype.MaxWeightG, weight)
		if st.PricePct < 100 { // 海上：沒有人在船上處理，售價打折（冷藏模組好一點）
			price = numfmt.Round(float64(price) * float64(st.PricePct) / 100)
		}
		if pct := autofish.BaitSaverPct(st.Modules); pct > 0 && rng()*100 < float64(pct) {
			st.BaitSaved++ // 省餌模組：這條不消耗魚餌
		}
		cols := []db.Col{db.C("farm_id", farm.ID), db.C("fish_code", ftype.Code), db.C("rarity", ftype.Rarity),
			db.C("weight_g", weight), db.C("price", price), db.C("caught_at", at), db.C("auto", true)}
		if sell && keep[ftype.Rarity] && st.Kept < space {
			st.Kept++
		} else if sell {
			cols = append(cols, db.C("sold_at", now), db.C("sold_price", price))
			total += price
			st.Sold++
			if !names[ftype.Name] {
				names[ftype.Name] = true
				nameOrder = append(nameOrder, ftype.Name)
			}
		}
		if err := db.Insert(ctx, t, "farm_fish", cols...); err != nil {
			return err
		}
		st.Caught++
	}
	if sell && st.Sold > 0 {
		farm.Gold += total
		if err := s.saveFarm(ctx, t, farm, db.C("gold", farm.Gold)); err != nil {
			return err
		}
		st.SoldGold = total
		if err := s.record(ctx, t, farm, rules.EvFishSell,
			truncRunes(fmt.Sprintf("自動販售機賣出自動釣魚機釣到的 %d 隻魚（%s），獲得 %d 金幣", st.Sold, strings.Join(nameOrder, "、"), total), 200),
			rec{Quantity: st.Sold, GoldDelta: total}); err != nil {
			return err
		}
	}
	return nil
}

// UpgradeAutoFisherSpeed 自動釣魚機加速：每一級的間隔與價格在管理網站調整（autofish.NextSpeed）。
func (s *GameService) UpgradeAutoFisherSpeed(ctx context.Context, playerID int64) (ActionResult, error) {
	return inTx(ctx, s, func(t *db.Tx) (ActionResult, error) {
		farm, err := s.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		tool, err := items.GetTool(ctx, t, farm.ID, balance.ToolAutoFisher)
		if err != nil {
			return ActionResult{}, err
		}
		if tool == nil {
			return ActionResult{}, gameerr.Validationf("還沒有自動釣魚機，先到商店購買。")
		}
		if _, err := s.settleAutoFish(ctx, t, farm); err != nil { // 先用原本的速度結算到現在
			return ActionResult{}, err
		}
		level := autoFishSpeed(tool)
		minutes, price, ok := autofish.NextSpeed(level)
		if !ok {
			return ActionResult{}, gameerr.Validationf("自動釣魚機已經是最快的 %d 分鐘 1 條了。", int(autofish.Interval(level)/time.Minute))
		}
		if farm.Gold < price {
			return ActionResult{}, gameerr.New(gameerr.InsufficientGold, "金幣不足：自動釣魚機加速需要 %d，目前只有 %d。", price, farm.Gold)
		}
		before := int(autofish.Interval(level) / time.Minute)
		farm.Gold -= price
		if err := s.saveFarm(ctx, t, farm, db.C("gold", farm.Gold)); err != nil {
			return ActionResult{}, err
		}
		if err := setAutoFishSetting(ctx, t, tool, autoFishSpeedKey, level+1); err != nil {
			return ActionResult{}, err
		}
		if err := s.record(ctx, t, farm, rules.EvBuyItem,
			fmt.Sprintf("自動釣魚機加速：每 %d 分鐘 → 每 %d 分鐘釣 1 條，金幣 -%d", before, minutes, price),
			rec{ItemCode: "auto_fisher_speed", Quantity: 1, GoldDelta: -price}); err != nil {
			return ActionResult{}, err
		}
		tail := txt(ctx, "已經是最快了。")
		if m, p, ok := autofish.NextSpeed(level + 1); ok {
			tail = txf(ctx, "下一級每 %d 分鐘 1 條，需要 %s 金幣。", m, numfmt.Comma(p))
		}
		return result(txf(ctx, "⚡ 自動釣魚機加速：每 %d 分鐘 → 每 **%d** 分鐘釣 1 條，花費 %s 金幣。%s", before, minutes,
			numfmt.Comma(price), tail), farm.Gold, -price, "", 0), nil
	})
}

// AutoFishing 自動釣魚機的狀態（會先結算）。
func (s *GameService) AutoFishing(ctx context.Context, playerID int64) (AutoFishStatus, error) {
	return inTx(ctx, s, func(t *db.Tx) (AutoFishStatus, error) {
		_, st, err := s.autoFishFarm(ctx, t, playerID)
		return st, err
	})
}

// UpgradeFishBasket 魚簍升級：每一級的容量與價格在管理網站調整（autofish.NextBasket）。
func (s *GameService) UpgradeFishBasket(ctx context.Context, playerID int64) (ActionResult, error) {
	return inTx(ctx, s, func(t *db.Tx) (ActionResult, error) {
		farm, err := s.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		before, err := s.fishBasketCapacity(ctx, t, farm)
		if err != nil {
			return ActionResult{}, err
		}
		_, price, ok := autofish.NextBasket(farm.FishBasketLevel)
		if !ok {
			return ActionResult{}, gameerr.Validationf("魚簍已經是最大的 %d 格了。", before)
		}
		if farm.Gold < price {
			return ActionResult{}, gameerr.New(gameerr.InsufficientGold, "金幣不足：魚簍升級需要 %d，目前只有 %d。", price, farm.Gold)
		}
		farm.Gold -= price
		farm.FishBasketLevel++
		if err := s.saveFarm(ctx, t, farm, db.C("gold", farm.Gold), db.C("fish_basket_level", farm.FishBasketLevel)); err != nil {
			return ActionResult{}, err
		}
		after, err := s.fishBasketCapacity(ctx, t, farm)
		if err != nil {
			return ActionResult{}, err
		}
		if err := s.record(ctx, t, farm, rules.EvBuyItem,
			fmt.Sprintf("魚簍升級：%d → %d 格，金幣 -%d", before, after, price),
			rec{ItemCode: "fish_basket", Quantity: 1, GoldDelta: -price}); err != nil {
			return ActionResult{}, err
		}
		tail := txt(ctx, "已經是最大的魚簍了。")
		if c, p, ok := autofish.NextBasket(farm.FishBasketLevel); ok {
			tail = txf(ctx, "下一級 %d 格，需要 %s 金幣。", c, numfmt.Comma(p))
		}
		return result(txf(ctx, "🧺 魚簍升級：%d → **%d** 格，花費 %s 金幣。%s", before, after, numfmt.Comma(price), tail),
			farm.Gold, -price, "", 0), nil
	})
}
