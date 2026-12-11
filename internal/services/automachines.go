package services

// 自動牧場機與自動菇房機（Go 版新增，2026-11-29，取代種子製造機與稀有作物培育器）。
//
// 兩台都在開啟面板時由 RunMachines 執行，呼叫端已鎖定農場；做的事和玩家手動按「收集全部」「全部餵食」
// 「收成」「木屑全部補滿」相同，交易紀錄也一樣，只是不會因為「沒有東西可做」回傳錯誤。

import (
	"context"
	"fmt"
	"strings"

	"farmgm/internal/db"
	"farmgm/internal/db/models"
	"farmgm/internal/game/exploration"
	"farmgm/internal/game/gameerr"
	"farmgm/internal/game/mushroom"
	"farmgm/internal/game/rules"
	"farmgm/internal/repositories/animals"
	"farmgm/internal/repositories/inventory"
	"farmgm/internal/repositories/ranch"
)

// autoRanch 收集所有產物已好的動物（背包放不下就停），再依編號餵食待餵食的動物（金幣不夠就停）。
func (x *ExplorationService) autoRanch(ctx context.Context, t *db.Tx, farm *models.Farm) (string, error) {
	now := x.now()
	list, err := ranch.ListAnimals(ctx, t, farm.ID, true)
	if err != nil || len(list) == 0 {
		return "", err
	}
	types, err := animals.ByCode(ctx, t)
	if err != nil {
		return "", err
	}
	types = academyAnimals(farm, types) // 學院：省飼料、健康牧群（2026-12-11）
	got := map[string]int{}             // 產物名稱 → 數量
	var order []string
	full := false
	for i := range list {
		a := &list[i]
		if rules.AnimalStateAt(a.FedAt, a.ReadyAt, now) != rules.AnimalReady {
			continue
		}
		at := types[a.AnimalCode]
		qty, _, err := x.collect(ctx, t, farm, a, at, true)
		if gameerr.Is(err, gameerr.WarehouseFull) {
			full = true
			break
		}
		if err != nil {
			return "", err
		}
		if got[at.ProductName] == 0 {
			order = append(order, at.ProductName)
		}
		got[at.ProductName] += qty
	}
	fed, spent, short := 0, 0, false
	for i := range list {
		a := &list[i]
		if rules.AnimalStateAt(a.FedAt, a.ReadyAt, now) != rules.AnimalHungry {
			continue
		}
		at := types[a.AnimalCode]
		if farm.Gold < at.FeedCost {
			short = true
			break
		}
		n, err := x.feed(ctx, t, farm, a, now, at)
		if err != nil {
			return "", err
		}
		fed++
		spent += n
	}
	var notes []string
	if len(order) > 0 {
		parts := make([]string, len(order))
		for i, name := range order {
			parts[i] = fmt.Sprintf("%s ×%d", txt(ctx, name), got[name])
		}
		notes = append(notes, txf(ctx, "🐄 自動牧場機收集了 %s。", strings.Join(parts, txt(ctx, "、"))))
	}
	if fed > 0 {
		notes = append(notes, txf(ctx, "🐄 自動牧場機餵食 %d 隻動物，花費 %d 金幣。", fed, spent))
	}
	if full {
		notes = append(notes, txt(ctx, "倉庫已滿，還有動物的產物沒收集。"))
	}
	if short {
		notes = append(notes, txt(ctx, "金幣不足，還有動物沒餵食。"))
	}
	return strings.Join(notes, " "), nil
}

// CellarSawdustOff 自動菇房機的設定（farm_tools.settings）：true 表示不使用木屑，只收成（2026-11-29 使用者要求）。
const CellarSawdustOff = "no_sawdust"

// cellarUsesSawdust 自動菇房機是否自動投入木屑（預設會）。
func cellarUsesSawdust(tool *models.FarmTool) bool {
	off, _ := tool.Settings[CellarSawdustOff].(bool)
	return !off
}

// autoCellar 收成長好的菇床（倉庫放不下就留著），再用素材背包的木屑把每個菇床補到上限（木屑不夠時能補多少補多少；
// 設定成不使用木屑時只收成）。
func (x *ExplorationService) autoCellar(ctx context.Context, t *db.Tx, farm *models.Farm, machine *models.FarmTool) (string, error) {
	if farm.Level < mushroom.Unlock() {
		return "", nil
	}
	now := x.now()
	tool, beds, err := x.lockedCellar(ctx, t, farm, now)
	if err != nil {
		return "", err
	}
	var notes []string
	ready := false
	for _, b := range beds {
		ready = ready || b.Ready(now)
	}
	if ready {
		msg, _, err := x.harvestMushrooms(ctx, t, farm, tool, beds, now)
		switch {
		case gameerr.Is(err, gameerr.WarehouseFull):
			notes = append(notes, txt(ctx, "倉庫已滿，菇會留在菇床上，清出空間後再收成。"))
		case err != nil:
			return "", err
		default:
			notes = append(notes, txt(ctx, "自動菇房機：")+msg)
		}
	}
	if !cellarUsesSawdust(machine) {
		return strings.Join(notes, " "), nil
	}
	room := 0
	for _, b := range beds {
		room += mushroom.MaxSawdust - b.Sawdust
	}
	have, err := inventory.GetQuantity(ctx, t, farm.ID, exploration.Sawdust, "normal", "none")
	if err != nil {
		return "", err
	}
	if room > 0 && have > 0 {
		_, total, err := x.addSawdust(ctx, t, farm, tool, beds, 0, 0)
		if err != nil {
			return "", err
		}
		notes = append(notes, txf(ctx, "🍄 自動菇房機投入 %d 個木屑。", total))
	}
	return strings.Join(notes, " "), nil
}

// SetCellarSawdust 設定自動菇房機是否自動投入木屑。
func (x *ExplorationService) SetCellarSawdust(ctx context.Context, playerID int64, use bool) (ActionResult, error) {
	return inTx(ctx, x.GameService, func(t *db.Tx) (ActionResult, error) {
		farm, err := x.lockedFarm(ctx, t, playerID)
		if err != nil {
			return ActionResult{}, err
		}
		tool, err := x.machine(ctx, t, farm, exploration.AutoCellar, false)
		if err != nil {
			return ActionResult{}, err
		}
		settings := map[string]any{}
		for k, v := range tool.Settings {
			settings[k] = v
		}
		settings[CellarSawdustOff] = !use
		if _, err := db.UpdateByID(ctx, t, models.TableFarmTool, tool.ID, db.C("settings", settings)); err != nil {
			return ActionResult{}, err
		}
		msg := txt(ctx, "自動菇房機改成只收成，不再自動投入木屑。")
		if use {
			msg = txt(ctx, "自動菇房機收成後會用素材背包的木屑把菇床補滿。")
		}
		return result(msg, farm.Gold, 0, "", 0), nil
	})
}
