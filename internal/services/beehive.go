package services

import (
	"context"
	"fmt"
	"slices"
	"time"

	"farmgm/internal/db"
	"farmgm/internal/db/models"
	"farmgm/internal/game/beehive"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/rules"
	"farmgm/internal/repositories/farms"
	"farmgm/internal/repositories/inventory"
)

// 蜂箱（Go 版新增，2026-11-20，規則見 game/beehive）。狀態存在 farm_tools 的 settings；
// 放置、升級、搬移的費用記成 buy_item，收蜂蜜記成 craft_collect（會登記圖鑑），都不需要 Migration。
// 2026-12-06 起每塊農田可以各放 1 個蜂箱（beehive.Hives）：各自升級、各自產蜜，效果不疊加、範圍合起來。

type hiveKey struct{ farmID int64 }

// hiveOf 所有蜂箱。農場等級還沒到開放等級時不查資料庫；批次操作（Bulk）中同一座農場只查一次。
func (s *GameService) hiveOf(ctx context.Context, t *db.Tx, farm *models.Farm) (beehive.Hives, error) {
	if farm.Level < beehive.UnlockLevel {
		return nil, nil
	}
	return db.Memo(t, hiveKey{farm.ID}, func() (beehive.Hives, error) {
		tool, err := settingsTool(ctx, t, farm.ID, beehive.ToolCode, false)
		return beehive.ParseAll(toolSettings(tool)), err
	})
}

// hivePlots 蜂箱所在的格子（沒有蜂箱時為空）。挑空地種植的地方都要跳過這些格子。
func (s *GameService) hivePlots(ctx context.Context, t *db.Tx, farm *models.Farm) ([]int, error) {
	h, err := s.hiveOf(ctx, t, farm)
	return h.Plots(), err
}

// lockedHive 鎖定並讀出所有蜂箱（farm 必須已鎖定）。
func lockedHive(ctx context.Context, t *db.Tx, farm *models.Farm) (*models.FarmTool, beehive.Hives, error) {
	tool, err := settingsTool(ctx, t, farm.ID, beehive.ToolCode, true)
	if err != nil {
		return nil, nil, err
	}
	return tool, beehive.ParseAll(toolSettings(tool)), nil
}

func hiveLocked(farm *models.Farm) error {
	return gameerr.Validationf("蜂箱在農場 Lv.%d 開放（目前 Lv.%d）。", beehive.UnlockLevel, farm.Level)
}

// pickHive 依蜂箱所在的格子找蜂箱（hivePlot 為 0 時是第一個）。
func pickHive(h beehive.Hives, hivePlot int) (int, error) {
	if len(h) == 0 {
		return -1, gameerr.Validationf("還沒有蜂箱，先選一格空地放蜂箱。")
	}
	if hivePlot == 0 {
		return 0, nil
	}
	i := h.At(hivePlot)
	if i < 0 {
		return -1, gameerr.NotFoundf("第 %d 格沒有蜂箱。", hivePlot)
	}
	return i, nil
}

// BeehiveView 蜂箱頁。
type BeehiveView struct {
	Now        time.Time
	FarmLevel  int
	Unlocked   bool
	Hive       beehive.State // 第一個蜂箱（沒有時是零值；Honey 已結算到現在，只顯示，不寫回）
	Hives      beehive.Hives // 所有蜂箱（2026-12-06；Honey 已結算到現在）
	NextAt     *time.Time    // 第一個蜂箱下一批蜂蜜的時間
	Neighbors  []int         // 第一個蜂箱授粉的格子（存在的）
	Covered    []int         // 所有蜂箱授粉的格子（存在的，2026-12-06）
	EmptyPlots []int         // 可以放置／搬移的空地
	Fields     int           // 農田有幾塊（每塊最多 1 個蜂箱）
	Gold       int
}

func (s *GameService) Beehive(ctx context.Context, playerID int64) (BeehiveView, error) {
	return inTx(ctx, s, func(t *db.Tx) (BeehiveView, error) {
		farm, err := s.farmOf(ctx, t, playerID)
		if err != nil {
			return BeehiveView{}, err
		}
		now := s.now()
		v := BeehiveView{Now: now, FarmLevel: farm.Level, Unlocked: farm.Level >= beehive.UnlockLevel, Gold: farm.Gold}
		if !v.Unlocked {
			return v, nil
		}
		tool, err := settingsTool(ctx, t, farm.ID, beehive.ToolCode, false)
		if err != nil {
			return v, err
		}
		plots, err := farms.ListPlots(ctx, t, farm.ID, false)
		if err != nil {
			return v, err
		}
		h := beehive.ParseAll(toolSettings(tool))
		exists := func(n int) bool {
			return slices.ContainsFunc(plots, func(p farms.PlotWithCrop) bool { return p.PlotNumber == n })
		}
		for _, p := range plots {
			if p.CropTypeID == nil && h.At(p.PlotNumber) < 0 {
				v.EmptyPlots = append(v.EmptyPlots, p.PlotNumber)
			}
			v.Fields = max(v.Fields, beehive.Field(p.PlotNumber)+1)
		}
		for i := range h {
			h[i].Accrue(now)
		}
		for _, n := range h.Covered() {
			if exists(n) {
				v.Covered = append(v.Covered, n)
			}
		}
		if len(h) > 0 {
			v.Hive = h[0]
			v.NextAt = h[0].NextAt()
			for _, n := range beehive.Neighbors(h[0].Plot) {
				if exists(n) {
					v.Neighbors = append(v.Neighbors, n)
				}
			}
		}
		v.Hives = h
		return v, nil
	})
}

// PlaceBeehive 在空地放蜂箱：那一塊農田已經有蜂箱時是搬過去（MoveFee，等級與蜂蜜存量保留）；
// 沒有時放一個新的（Prices[1]，2026-12-06 起每塊農田可以各放 1 個）。plot 必須是空地。
func (s *GameService) PlaceBeehive(ctx context.Context, playerID int64, plotNumber int) (ActionResult, error) {
	return inTx(ctx, s, func(t *db.Tx) (ActionResult, error) {
		farm, err := s.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		if farm.Level < beehive.UnlockLevel {
			return ActionResult{}, hiveLocked(farm)
		}
		tool, hives, err := lockedHive(ctx, t, farm)
		if err != nil {
			return ActionResult{}, err
		}
		if hives.At(plotNumber) >= 0 {
			return ActionResult{}, gameerr.Validationf("蜂箱已經在第 %d 格了。", plotNumber)
		}
		plot, err := farms.GetPlot(ctx, t, farm.ID, plotNumber, true)
		if err != nil {
			return ActionResult{}, err
		}
		if plot == nil {
			return ActionResult{}, gameerr.NotFoundf("沒有第 %d 格土地。", plotNumber)
		}
		if plot.CropTypeID != nil {
			return ActionResult{}, gameerr.New(gameerr.PlotOccupied, "第 %d 格土地已經種植作物，蜂箱只能放在空地。", plotNumber)
		}
		now := s.now()
		i := hives.InField(beehive.Field(plotNumber))
		fee, desc := beehive.Price(1), fmt.Sprintf("在第 %d 格放置蜂箱", plotNumber)
		old := 0
		if i >= 0 {
			hives[i].Accrue(now) // 搬家前先結算原本位置的蜂蜜
			old = hives[i].Plot
			fee, desc = beehive.MoveFee(), fmt.Sprintf("蜂箱從第 %d 格搬到第 %d 格", old, plotNumber)
		} else {
			hives = append(hives, beehive.State{Level: 1, Last: now})
			i = len(hives) - 1
		}
		if farm.Gold < fee {
			return ActionResult{}, gameerr.New(gameerr.InsufficientGold, "金幣不足：需要 %d，目前只有 %d。", fee, farm.Gold)
		}
		hives[i].Plot, hives[i].Since = plotNumber, now
		farm.Gold -= fee
		if err := s.saveFarm(ctx, t, farm, db.C("gold", farm.Gold)); err != nil {
			return ActionResult{}, err
		}
		if err := s.record(ctx, t, farm, rules.EvBuyItem, fmt.Sprintf("%s，金幣 -%d", desc, fee), rec{GoldDelta: -fee}); err != nil {
			return ActionResult{}, err
		}
		if err := saveSettingsTool(ctx, t, farm.ID, tool, beehive.ToolCode, hives.Encode(), now); err != nil {
			return ActionResult{}, err
		}
		msg := txf(ctx, "🐝 在第 %d 格放好蜂箱（花費 %d 金幣）！之後在周圍 8 格種下的作物收成 +%d%%、比較容易突變，每 %d 小時產一次蜂蜜。",
			plotNumber, fee, beehive.YieldPct(1), beehive.IntervalSeconds()/3600)
		if old > 0 {
			msg = txf(ctx, "🐝 蜂箱從第 %d 格搬到第 %d 格（花費 %d 金幣），蜂蜜存量保留；之後種下的作物才有收成加成。", old, plotNumber, fee)
		} else if len(hives) > 1 {
			msg += txf(ctx, "這是你的第 %d 個蜂箱：各自產蜜，兩個蜂箱都照顧到的格子取效果較高的那一個（不疊加）。", len(hives))
		}
		return result(msg, farm.Gold, -fee, "", 0), nil
	})
}

// UpgradeBeehive 第一個蜂箱升一級（同 UpgradeBeehiveAt(…, 0)）。
func (s *GameService) UpgradeBeehive(ctx context.Context, playerID int64) (ActionResult, error) {
	return s.UpgradeBeehiveAt(ctx, playerID, 0)
}

// UpgradeBeehiveAt 第 hivePlot 格的蜂箱升一級（Prices[下一級]；hivePlot 為 0 時是第一個）。
func (s *GameService) UpgradeBeehiveAt(ctx context.Context, playerID int64, hivePlot int) (ActionResult, error) {
	return inTx(ctx, s, func(t *db.Tx) (ActionResult, error) {
		farm, err := s.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		tool, hives, err := lockedHive(ctx, t, farm)
		if err != nil {
			return ActionResult{}, err
		}
		i, err := pickHive(hives, hivePlot)
		if err != nil {
			return ActionResult{}, err
		}
		h := &hives[i]
		if h.Level >= beehive.MaxLevel() {
			return ActionResult{}, gameerr.Validationf("蜂箱已經是最高等級（Lv.%d）。", beehive.MaxLevel())
		}
		price := beehive.Price(h.Level + 1)
		if farm.Gold < price {
			return ActionResult{}, gameerr.New(gameerr.InsufficientGold, "金幣不足：蜂箱升級需要 %d，目前只有 %d。", price, farm.Gold)
		}
		now := s.now()
		h.Accrue(now) // 升級前先結算
		h.Level++
		farm.Gold -= price
		if err := s.saveFarm(ctx, t, farm, db.C("gold", farm.Gold)); err != nil {
			return ActionResult{}, err
		}
		desc := fmt.Sprintf("蜂箱升級到 Lv.%d，金幣 -%d", h.Level, price)
		if len(hives) > 1 {
			desc = fmt.Sprintf("第 %d 格的蜂箱升級到 Lv.%d，金幣 -%d", h.Plot, h.Level, price)
		}
		if err := s.record(ctx, t, farm, rules.EvBuyItem, desc, rec{GoldDelta: -price}); err != nil {
			return ActionResult{}, err
		}
		if err := saveSettingsTool(ctx, t, farm.ID, tool, beehive.ToolCode, hives.Encode(), now); err != nil {
			return ActionResult{}, err
		}
		return result(txf(ctx, "🐝 蜂箱升級到 Lv.%d（花費 %d 金幣）：收成 +%d%%、突變 +%s%%、每次產 %d 罐蜂蜜、叮小偷 %s%%。",
			h.Level, price, beehive.YieldPct(h.Level), bpText(beehive.MutationBP(h.Level)), beehive.HoneyPerInterval(h.Level),
			bpText(beehive.StingBP(h.Level))), farm.Gold, -price, "", 0), nil
	})
}

// CollectHoney 把所有蜂箱存的蜂蜜收進倉庫（放不下時只收放得下的部分，依放置順序收）。
func (s *GameService) CollectHoney(ctx context.Context, playerID int64) (ActionResult, error) {
	return inTx(ctx, s, func(t *db.Tx) (ActionResult, error) {
		farm, err := s.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		tool, hives, err := lockedHive(ctx, t, farm)
		if err != nil {
			return ActionResult{}, err
		}
		if len(hives) == 0 {
			return ActionResult{}, gameerr.Validationf("還沒有蜂箱，先選一格空地放蜂箱。")
		}
		now := s.now()
		total := 0
		var next *time.Time
		for i := range hives {
			hives[i].Accrue(now)
			total += hives[i].Honey
			if at := hives[i].NextAt(); at != nil && (next == nil || at.Before(*next)) {
				next = at
			}
		}
		if total == 0 {
			return ActionResult{}, gameerr.Validationf("蜂箱裡還沒有蜂蜜，%s後產下一批。", nextText(next, now))
		}
		used, err := inventory.TotalQuantity(ctx, t, farm.ID)
		if err != nil {
			return ActionResult{}, err
		}
		take := min(total, farm.WarehouseCapacity-used)
		if take <= 0 {
			return ActionResult{}, gameerr.New(gameerr.WarehouseFull, "倉庫已滿（%d/%d），清出空間後再收蜂蜜。", used, farm.WarehouseCapacity)
		}
		if err := inventory.Add(ctx, t, farm.ID, beehive.Honey, take, "normal", "none"); err != nil {
			return ActionResult{}, err
		}
		if err := s.record(ctx, t, farm, rules.EvCraftCollect, fmt.Sprintf("蜂箱收成 %d 罐蜂蜜", take),
			rec{ItemCode: beehive.Honey, Quantity: take}); err != nil {
			return ActionResult{}, err
		}
		left := take
		for i := range hives {
			n := min(left, hives[i].Honey)
			hives[i].Honey -= n
			left -= n
		}
		if err := saveSettingsTool(ctx, t, farm.ID, tool, beehive.ToolCode, hives.Encode(), now); err != nil {
			return ActionResult{}, err
		}
		msg := txf(ctx, "🍯 收了 %d 罐蜂蜜！可以直接賣，或在烘焙坊、乳品工坊做成蜂蜜料理。", take)
		if rest := total - take; rest > 0 {
			msg += txf(ctx, "（倉庫空間不足，還有 %d 罐留在蜂箱）", rest)
		}
		return result(msg, farm.Gold, 0, beehive.Honey, take), nil
	})
}

// RemoveBeehive 拆除第一個蜂箱（同 RemoveBeehiveAt(…, 0)）。
func (s *GameService) RemoveBeehive(ctx context.Context, playerID int64) (ActionResult, error) {
	return s.RemoveBeehiveAt(ctx, playerID, 0)
}

// RemoveBeehiveAt 拆除第 hivePlot 格的蜂箱（2026-11-20 使用者要求；hivePlot 為 0 時是第一個）：那一格變回空地，
// 等級歸零（之後要重新花錢放置、升級），不退費。蜂箱裡的蜂蜜先收進倉庫；倉庫放不下全部時不拆，請玩家先清出空間，避免蜂蜜不見。
func (s *GameService) RemoveBeehiveAt(ctx context.Context, playerID int64, hivePlot int) (ActionResult, error) {
	return inTx(ctx, s, func(t *db.Tx) (ActionResult, error) {
		farm, err := s.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		tool, hives, err := lockedHive(ctx, t, farm)
		if err != nil {
			return ActionResult{}, err
		}
		if len(hives) == 0 {
			return ActionResult{}, gameerr.Validationf("還沒有蜂箱，不用拆除。")
		}
		i, err := pickHive(hives, hivePlot)
		if err != nil {
			return ActionResult{}, err
		}
		now := s.now()
		h := hives[i]
		h.Accrue(now)
		if h.Honey > 0 {
			used, err := inventory.TotalQuantity(ctx, t, farm.ID)
			if err != nil {
				return ActionResult{}, err
			}
			if free := farm.WarehouseCapacity - used; free < h.Honey {
				return ActionResult{}, gameerr.New(gameerr.WarehouseFull,
					"蜂箱裡還有 %d 罐蜂蜜，倉庫只剩 %d 格（%d/%d），清出空間後再拆除。", h.Honey, max(0, free), used, farm.WarehouseCapacity)
			}
			if err := inventory.Add(ctx, t, farm.ID, beehive.Honey, h.Honey, "normal", "none"); err != nil {
				return ActionResult{}, err
			}
			if err := s.record(ctx, t, farm, rules.EvCraftCollect, fmt.Sprintf("拆除蜂箱前收成 %d 罐蜂蜜", h.Honey),
				rec{ItemCode: beehive.Honey, Quantity: h.Honey}); err != nil {
				return ActionResult{}, err
			}
		}
		if err := s.record(ctx, t, farm, rules.EvBuyItem, fmt.Sprintf("拆除第 %d 格的蜂箱（Lv.%d）", h.Plot, h.Level), rec{}); err != nil {
			return ActionResult{}, err
		}
		hives = slices.Delete(hives, i, i+1)
		if err := saveSettingsTool(ctx, t, farm.ID, tool, beehive.ToolCode, hives.Encode(), now); err != nil {
			return ActionResult{}, err
		}
		msg := txf(ctx, "🐝 已拆除第 %d 格的蜂箱，那一格變回空地。", h.Plot)
		if h.Honey > 0 {
			msg += txf(ctx, "蜂箱裡的 %d 罐蜂蜜已收進倉庫。", h.Honey)
		}
		return result(msg, farm.Gold, 0, beehive.Honey, h.Honey), nil
	})
}

func nextText(at *time.Time, now time.Time) string {
	if at == nil {
		return rules.FormatDuration(beehive.IntervalSeconds())
	}
	return rules.FormatDuration(rules.RemainingSeconds(at, now))
}

// bpText 萬分比 → 百分比文字（例如 150 → 1.5）。
func bpText(bp int) string { return fmt.Sprintf("%g", float64(bp)/100) }
